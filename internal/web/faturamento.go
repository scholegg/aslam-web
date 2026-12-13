package web

import (
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"time"

	"aslam/internal/clientes"
	"aslam/internal/danfe"
	"aslam/internal/ops"
	"aslam/internal/store"
)

// ─────────────────────────────────────────────────────────────
//  FATURAMENTO DO WMS: as DANFEs importadas no relógio do Faturamento
//  gravam no painel e calculam a descarga (ops/descarga.go). Aqui ficam a
//  leitura dos PDFs (o mesmo leitor do Importar DANFE, um lote por vez), o
//  R$/t do cadastro de clientes, o pedido de cadastro na tela principal e
//  a nova tentativa das notas que esperam o painel.
// ─────────────────────────────────────────────────────────────

// tonDosClientes: o R$/t de descarga dos CNPJs no cadastro de clientes.
func (s *Server) tonDosClientes(ctx context.Context, cnpjs []string) (map[string]*float64, error) {
	out := map[string]*float64{}
	if s.cli == nil || len(cnpjs) == 0 {
		return out, nil
	}
	cad, err := s.cli.PorCNPJ(ctx, cnpjs)
	if err != nil {
		return nil, err
	}
	for c, cl := range cad {
		out[c] = cl.DescargaTon
	}
	return out, nil
}

// ImportarNotasFaturamento lê as DANFEs do campo "arquivos" (o relógio do
// Faturamento da carga, AE), cadastra os CNPJs novos dos clientes, grava no
// painel e calcula a descarga. Sem nenhuma nota lida, nada é gravado. Com
// cliente sem R$/t, a tela principal de quem tem acesso total em Clientes
// recebe o pedido de cadastro.
func (h *Host) ImportarNotasFaturamento(w http.ResponseWriter, r *http.Request, carga string, cargaID int64) (*ops.Faturamento, error) {
	s := h.s
	if !s.danfeMu.TryLock() {
		return nil, &userMsg{"Já há uma importação de DANFE em andamento. Aguarde terminar e envie de novo."}
	}
	defer s.danfeMu.Unlock()
	defer debug.FreeOSMemory()
	if err := s.readUpload(w, r, s.cfg.MaxUploadMB*4); err != nil {
		return nil, err
	}
	var files []ops.DanfeFile
	for _, fh := range r.MultipartForm.File["arquivos"] {
		if !strings.EqualFold(filepath.Ext(fh.Filename), ".pdf") {
			continue
		}
		if len(files) == maxDanfeArquivos {
			return nil, &userMsg{fmt.Sprintf("Envie no máximo %d PDFs por vez.", maxDanfeArquivos)}
		}
		fh := fh
		files = append(files, ops.DanfeFile{Name: filepath.Base(fh.Filename), Abrir: func() ([]byte, error) {
			if fh.Size > maxDanfeArquivoMB<<20 {
				return nil, fmt.Errorf("arquivo com mais de %d MB", maxDanfeArquivoMB)
			}
			f, err := fh.Open()
			if err != nil {
				return nil, err
			}
			defer f.Close()
			return io.ReadAll(io.LimitReader(f, maxDanfeArquivoMB<<20))
		}})
	}
	if len(files) == 0 {
		return nil, &userMsg{"Escolha as notas fiscais (DANFEs em PDF)."}
	}
	lidas := ops.LerDanfes(r.Context(), s.pdf, files)
	if len(lidas.Notas) == 0 {
		return nil, &userMsg{fmt.Sprintf("Nenhuma nota fiscal foi lida nos %d PDF(s): o Faturamento não foi registrado. Confira se são as DANFEs da carga.", len(files))}
	}
	var cnpjs []string
	vistos := map[string]bool{}
	for _, n := range lidas.Notas {
		if c, _ := n.Cliente(); c != "" && !vistos[c] {
			vistos[c] = true
			cnpjs = append(cnpjs, c)
		}
	}
	if s.cli != nil && len(cnpjs) > 0 {
		u := userOf(r)
		if _, err := s.cli.Incluir(r.Context(), clientes.Autor{Login: u.Login, Nome: u.Nome}, cnpjs, "Faturamento do WMS (AE "+carga+")"); err != nil {
			return nil, s.erroClientes(err)
		}
	}
	ton, err := s.tonDosClientes(r.Context(), cnpjs)
	if err != nil {
		return nil, err
	}
	f, err := ops.ImportarFaturamento(r.Context(), s.st, actorOf(r), lidas.Notas, ton, carga, cargaID)
	if err != nil {
		return nil, err
	}
	f.ArquivosIlegiveis = len(lidas.ArquivosComErro)
	if len(f.SemTon) > 0 {
		s.hub.AvisarDescarga()
	}
	return f, nil
}

// ImportarCTesFrete lê os DACTEs do campo "arquivos" (a coluna Número CTe
// da carga do WMS) e grava o CTe do frete nas notas do Faturamento da carga
// que cada CT-e cita (ops/cte.go). Sem nenhum CT-e lido, nada é gravado.
func (h *Host) ImportarCTesFrete(w http.ResponseWriter, r *http.Request, cargaID int64) (*ops.ResultadoCTe, error) {
	s := h.s
	if !s.danfeMu.TryLock() {
		return nil, &userMsg{"Já há uma leitura de PDF em andamento. Aguarde terminar e envie de novo."}
	}
	defer s.danfeMu.Unlock()
	defer debug.FreeOSMemory()
	if err := s.readUpload(w, r, s.cfg.MaxUploadMB*4); err != nil {
		return nil, err
	}
	var dactes []*danfe.Dacte
	var ilegiveis, semCTe []string
	n, escaneados := 0, 0
	for _, fh := range r.MultipartForm.File["arquivos"] {
		if !strings.EqualFold(filepath.Ext(fh.Filename), ".pdf") {
			continue
		}
		if n++; n > maxDanfeArquivos {
			return nil, &userMsg{fmt.Sprintf("Envie no máximo %d PDFs por vez.", maxDanfeArquivos)}
		}
		nome := filepath.Base(fh.Filename)
		data, err := lerArquivoPDF(fh)
		if err == nil {
			var pages []string
			if pages, err = s.pdf.Pages(r.Context(), data); err == nil {
				lidos := danfe.LerDactes(nome, pages)
				switch {
				case len(lidos) > 0:
				case danfe.SemTexto(pages):
					escaneados++
					semCTe = append(semCTe, nome+" (PDF sem texto, imagem escaneada)")
				default:
					semCTe = append(semCTe, nome)
				}
				dactes = append(dactes, lidos...)
				continue
			}
		}
		ilegiveis = append(ilegiveis, nome)
	}
	if n == 0 {
		return nil, &userMsg{"Escolha os CTes (DACTEs em PDF)."}
	}
	if len(dactes) == 0 {
		if escaneados == n {
			return nil, &userMsg{"Nenhum CT-e foi lido: o PDF é uma imagem escaneada, sem texto. Peça à transportadora o PDF original do DACTE."}
		}
		return nil, &userMsg{fmt.Sprintf("Nenhum CT-e foi lido nos %d PDF(s): confira se são os DACTEs do frete da carga.", n)}
	}
	res, err := ops.ImportarCTesFrete(r.Context(), s.st, actorOf(r), dactes, cargaID)
	if err != nil {
		return nil, err
	}
	res.ArquivosIlegiveis, res.SemCTe = ilegiveis, semCTe
	return res, nil
}

// lerArquivoPDF: o conteúdo de um PDF enviado, com o teto de tamanho.
func lerArquivoPDF(fh *multipart.FileHeader) ([]byte, error) {
	if fh.Size > maxDanfeArquivoMB<<20 {
		return nil, fmt.Errorf("arquivo com mais de %d MB", maxDanfeArquivoMB)
	}
	f, err := fh.Open()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxDanfeArquivoMB<<20))
}

// FaturamentoDaCarga: o resultado do Faturamento de uma carga do WMS como
// está agora (nil: a carga não tem nota importada).
func (h *Host) FaturamentoDaCarga(ctx context.Context, cargaID int64) (*ops.Faturamento, error) {
	return ops.FaturamentoDaCarga(ctx, h.s.st, cargaID)
}

// SoltarFaturamento: o horário do Faturamento da carga foi apagado; as
// notas importadas com ele saem do resultado da carga (a descarga já
// gravada no painel fica).
func (h *Host) SoltarFaturamento(r *http.Request, cargaID int64) error {
	return h.s.st.Write(r.Context(), actorOf(r), func(tx *store.Tx) error { return tx.SoltarDescargasDaCarga(cargaID) })
}

// handleClientesPedidos: a janela de cadastro de Valor de Descarga que a
// tela principal abre para quem tem acesso total em Clientes, com os
// clientes das notas que esperam o R$/t (do Faturamento do WMS e do
// Importar DANFE). Sem pedido, nada.
func (s *Server) handleClientesPedidos(w http.ResponseWriter, r *http.Request) {
	if s.cli == nil {
		s.done(w, triggers{})
		return
	}
	sem, err := s.st.DescargasSemTon(r.Context())
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	notas := map[string][]string{}
	var ordem []string
	for _, d := range sem {
		if notas[d.CNPJ] == nil {
			ordem = append(ordem, d.CNPJ)
		}
		notas[d.CNPJ] = append(notas[d.CNPJ], d.Numero)
	}
	cad, err := s.cli.PorCNPJ(r.Context(), ordem)
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	var itens []clienteJanela
	for _, c := range ordem {
		cl := cad[c]
		if cl == nil || cl.DescargaTon != nil {
			continue // já tem o R$/t: a nova tentativa calcula
		}
		ns := notas[c]
		sort.Strings(ns)
		if len(ns) > 6 {
			ns = append(ns[:5:5], fmt.Sprintf("+%d", len(ns)-5))
		}
		itens = append(itens, clienteJanela{Cliente: cl, Notas: strings.Join(ns, ", ")})
	}
	if len(itens) == 0 {
		s.done(w, triggers{})
		return
	}
	s.fragment(w, r, "modal_clientes", janelaClientesView{Itens: itens, Titulo: "Cadastro de Valor de Descarga",
		Sub: fmt.Sprintf("As notas importadas (Faturamento do WMS e Importar DANFE) esperam o valor da descarga por tonelada de %d cliente(s)", len(itens))})
}

// preencherDescargaDosClientes: depois de gravar clientes, as notas (do
// Faturamento e do Importar DANFE) que esperavam o R$/t deles recebem a
// descarga. Devolve o
// texto para o aviso ("" quando não havia nota esperando).
func (s *Server) preencherDescargaDosClientes(r *http.Request, cnpjs []string) string {
	ton, err := s.tonDosClientes(r.Context(), cnpjs)
	if err != nil {
		s.logf("descarga do Faturamento: R$/t dos clientes: %v", err)
		return ""
	}
	n, err := ops.PreencherDescarga(r.Context(), s.st, actorOf(r), ton)
	if err != nil {
		s.logf("descarga do Faturamento: %v", err)
		return " A descarga das notas do Faturamento não foi calculada: tente gravar de novo."
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprintf(" Descarga de %d nota(s) importada(s) calculada e gravada no painel.", n)
}

// IniciarFaturamento põe para rodar a nova tentativa das notas do
// Faturamento que esperam o painel: logo depois de cada alteração do
// painel (o CSV do roteamento traz as linhas) e a cada 10 minutos, quando
// também saem as que passaram de 7 dias.
func (s *Server) IniciarFaturamento(ctx context.Context) {
	sinal := make(chan struct{}, 1)
	s.st.Subscribe(func(store.ChangeEvent) {
		select {
		case sinal <- struct{}{}:
		default:
		}
	})
	go func() {
		tick := time.NewTicker(10 * time.Minute)
		defer tick.Stop()
		tentar := func() {
			if err := ops.ReaplicarFaturamento(ctx, s.st, s.tonDosClientes); err != nil && ctx.Err() == nil {
				s.logf("descarga do Faturamento (nova tentativa): %v", err)
			}
		}
		espera := time.NewTimer(30 * time.Second)
		for {
			select {
			case <-ctx.Done():
				return
			case <-sinal:
				// Junta as alterações em sequência (uma importação grava várias vezes).
				espera.Reset(20 * time.Second)
			case <-espera.C:
				tentar()
			case <-tick.C:
				tentar()
			}
		}
	}()
}

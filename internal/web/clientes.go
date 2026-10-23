package web

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"

	"aslam/internal/clientes"
	"aslam/internal/danfe"
	"aslam/internal/domain"
	"aslam/internal/store"
)

// ─────────────────────────────────────────────────────────────
//  ADMINISTRAÇÃO → CLIENTES: o cadastro de clientes de vendas do mercado
//  interno (banco clientes.db). Cada CNPJ vem das DANFEs importadas aqui;
//  o administrador põe o vendedor, o representante e a descarga por
//  tonelada na janela que abre com os CNPJs novos.
// ─────────────────────────────────────────────────────────────

// UsarClientes liga o banco de clientes (Administração → Clientes).
func (s *Server) UsarClientes(b *clientes.Banco) { s.cli = b }

// raizCNPJ: a raiz do CNPJ da própria empresa (as unidades): venda para ela
// não é cliente.
const raizCNPJ = "06088741"

type clientesView struct {
	Lista      []*clientes.Cliente
	Pendentes  int
	PodeEditar bool
}

// clienteJanela: um CNPJ na janela de cadastro, com as notas em que veio.
type clienteJanela struct {
	*clientes.Cliente
	Novo  bool
	Notas string
}

type janelaClientesView struct {
	Itens  []clienteJanela
	Titulo string
	Sub    string
}

func (s *Server) semClientes(w http.ResponseWriter, r *http.Request) bool {
	if s.cli != nil {
		return false
	}
	s.fail(w, r, &userMsg{"O banco de clientes não está ligado neste servidor."}, http.StatusServiceUnavailable)
	return true
}

func (s *Server) viewClientes(r *http.Request) (*clientesView, error) {
	lista, err := s.cli.Lista(r.Context())
	if err != nil {
		return nil, err
	}
	v := &clientesView{Lista: lista, PodeEditar: userOf(r).Pode("admin_clientes", store.AcessoTotal)}
	for _, c := range lista {
		if c.Pendente() {
			v.Pendentes++
		}
	}
	return v, nil
}

func (s *Server) handleClientes(w http.ResponseWriter, r *http.Request) {
	if s.semClientes(w, r) {
		return
	}
	v, err := s.viewClientes(r)
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	s.page(w, r, "admin_clientes", "Clientes", v)
}

// handleClientesTabela: a tabela, recarregada depois de importar ou gravar.
func (s *Server) handleClientesTabela(w http.ResponseWriter, r *http.Request) {
	if s.semClientes(w, r) {
		return
	}
	v, err := s.viewClientes(r)
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	s.fragment(w, r, "clientes_tabela", v)
}

// resumoImportacao: o que as DANFEs trouxeram.
type resumoImportacao struct {
	notas, vendas, semCFOP, exportacao, aOrdem, outras, cpf, semCNPJ, propria, arquivosErro int
	porCNPJ                                                                                 map[string][]string // CNPJ -> notas
	ordem                                                                                   []string
}

func (ri *resumoImportacao) texto(novos, pendentes int) string {
	p := []string{fmt.Sprintf("%d nota(s) lida(s), %d CNPJ(s) de clientes", ri.notas, len(ri.ordem))}
	if novos > 0 {
		p = append(p, fmt.Sprintf("%d novo(s)", novos))
	}
	if pendentes > 0 {
		p = append(p, fmt.Sprintf("%d sem dados", pendentes))
	}
	var fora []string
	if ri.exportacao > 0 {
		fora = append(fora, fmt.Sprintf("%d exportação", ri.exportacao))
	}
	if ri.aOrdem > 0 {
		fora = append(fora, fmt.Sprintf("%d venda com remessa na mesma importação (entra quem recebe, pela nota de remessa)", ri.aOrdem))
	}
	if ri.outras > 0 {
		fora = append(fora, fmt.Sprintf("%d não é venda", ri.outras))
	}
	if ri.semCFOP > 0 {
		fora = append(fora, fmt.Sprintf("%d sem a natureza da operação (CFOP)", ri.semCFOP))
	}
	if ri.semCNPJ > 0 {
		fora = append(fora, fmt.Sprintf("%d sem CNPJ do destinatário", ri.semCNPJ))
	}
	if ri.cpf > 0 {
		fora = append(fora, fmt.Sprintf("%d para pessoa física", ri.cpf))
	}
	if ri.propria > 0 {
		fora = append(fora, fmt.Sprintf("%d para a própria empresa", ri.propria))
	}
	if ri.arquivosErro > 0 {
		fora = append(fora, fmt.Sprintf("%d arquivo(s) ilegível(is)", ri.arquivosErro))
	}
	t := strings.Join(p, ", ") + "."
	if len(fora) > 0 {
		t += " Fora: " + strings.Join(fora, ", ") + "."
	}
	return t
}

// vendasComRemessa: as vendas com remessa por conta e ordem cuja nota de
// remessa (5923/6923) veio na mesma importação, ligadas pela referência
// impressa numa das duas ("NFe de remessa No ...", "NFe de venda a ordem No
// ...") e pela mesma unidade emitente, quando lida nas duas.
func vendasComRemessa(notas []*danfe.Record) map[*danfe.Record]bool {
	com := map[*danfe.Record]bool{}
	for _, v := range notas {
		if !v.IsVendaAOrdem() {
			continue
		}
		for _, x := range notas {
			if !x.IsRemessa() || (v.Unidade != "" && x.Unidade != "" && v.Unidade != x.Unidade) {
				continue
			}
			if (v.RefRemessa != "" && x.NumeroNf == v.RefRemessa) || (x.RefVenda != "" && x.RefVenda == v.NumeroNf) {
				com[v] = true
				break
			}
		}
	}
	return com
}

// handleClientesImportar lê as DANFEs (PDF), separa os CNPJs dos
// destinatários das vendas no Brasil (pelo CFOP), grava os novos no
// cadastro (sem dados) e abre a janela para o vendedor, o representante e
// a descarga dos novos e dos que ainda estão sem dados. Na venda com
// remessa por conta e ordem com a nota de remessa na mesma importação, o
// cliente é quem recebe a mercadoria (o destinatário da remessa), não quem
// comprou; a venda sem a remessa traz o comprador.
func (s *Server) handleClientesImportar(w http.ResponseWriter, r *http.Request) {
	if s.semClientes(w, r) {
		return
	}
	// O mesmo PDFium da importação de DANFE do painel: um lote por vez.
	if !s.danfeMu.TryLock() {
		s.fail(w, r, &userMsg{"Já há uma importação de DANFE em andamento. Aguarde terminar e envie de novo."}, http.StatusConflict)
		return
	}
	defer s.danfeMu.Unlock()
	defer debug.FreeOSMemory()
	if err := s.readUpload(w, r, s.cfg.MaxUploadMB*4); err != nil {
		s.fail(w, r, err, http.StatusBadRequest)
		return
	}
	ri := &resumoImportacao{porCNPJ: map[string][]string{}}
	var notas []*danfe.Record
	arquivos := 0
	for _, fh := range r.MultipartForm.File["arquivos"] {
		if !strings.EqualFold(filepath.Ext(fh.Filename), ".pdf") {
			continue
		}
		if arquivos == maxDanfeArquivos {
			s.fail(w, r, &userMsg{fmt.Sprintf("Envie no máximo %d PDFs por vez.", maxDanfeArquivos)}, http.StatusBadRequest)
			return
		}
		arquivos++
		if fh.Size > maxDanfeArquivoMB<<20 {
			ri.arquivosErro++
			continue
		}
		f, err := fh.Open()
		if err != nil {
			ri.arquivosErro++
			continue
		}
		data, err := io.ReadAll(io.LimitReader(f, maxDanfeArquivoMB<<20))
		f.Close()
		if err != nil {
			ri.arquivosErro++
			continue
		}
		pages, err := s.pdf.Pages(r.Context(), data)
		if err != nil {
			ri.arquivosErro++
			continue
		}
		notas, _ = danfe.ParseFile(filepath.Base(fh.Filename), pages, notas, nil)
	}
	if arquivos == 0 {
		s.fail(w, r, &userMsg{"Escolha as DANFEs em PDF."}, http.StatusBadRequest)
		return
	}
	ri.notas = len(notas)
	comRemessa := vendasComRemessa(notas)
	for _, n := range notas {
		switch {
		case n.Cfop == "":
			ri.semCFOP++
		case !n.MercadoInterno():
			ri.exportacao++
		case comRemessa[n]:
			ri.aOrdem++
		case !n.EhVenda() && !n.IsRemessa():
			ri.outras++
		case n.DestCPF:
			ri.cpf++
		case n.DestCNPJ == "":
			ri.semCNPJ++
		case strings.HasPrefix(n.DestCNPJ, raizCNPJ):
			ri.propria++
		default:
			ri.vendas++
			if ri.porCNPJ[n.DestCNPJ] == nil {
				ri.ordem = append(ri.ordem, n.DestCNPJ)
			}
			ri.porCNPJ[n.DestCNPJ] = append(ri.porCNPJ[n.DestCNPJ], n.NumeroNf)
		}
	}
	u := userOf(r)
	autor := clientes.Autor{Login: u.Login, Nome: u.Nome}
	novos, err := s.cli.Incluir(r.Context(), autor, ri.ordem, fmt.Sprintf("importação de %d DANFE(s)", arquivos))
	if err != nil {
		s.fail(w, r, s.erroClientes(err), http.StatusUnprocessableEntity)
		return
	}
	cad, err := s.cli.PorCNPJ(r.Context(), ri.ordem)
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	eNovo := map[string]bool{}
	for _, c := range novos {
		eNovo[c] = true
	}
	var itens []clienteJanela
	pendentes := 0
	for _, c := range ri.ordem {
		cl := cad[c]
		if cl == nil || (!eNovo[c] && !cl.Pendente()) {
			continue
		}
		if !eNovo[c] {
			pendentes++
		}
		ns := ri.porCNPJ[c]
		sort.Slice(ns, func(i, j int) bool { return len(ns[i]) < len(ns[j]) || len(ns[i]) == len(ns[j]) && ns[i] < ns[j] })
		if len(ns) > 6 {
			ns = append(ns[:5:5], fmt.Sprintf("+%d", len(ns)-5))
		}
		itens = append(itens, clienteJanela{Cliente: cl, Novo: eNovo[c], Notas: strings.Join(ns, ", ")})
	}
	msg := ri.texto(len(novos), pendentes)
	t := triggers{"toast": toastOK(msg), "clientes-changed": true}
	if len(ri.ordem) == 0 {
		t["toast"] = toastWarn(msg)
	}
	if len(itens) == 0 {
		s.done(w, t)
		return
	}
	trigger(w, t)
	sub := fmt.Sprintf("%d CNPJ(s) novo(s)", len(novos))
	if pendentes > 0 {
		sub += fmt.Sprintf(" e %d já no cadastro sem dados", pendentes)
	}
	s.fragment(w, r, "modal_clientes", janelaClientesView{Itens: itens, Titulo: "Clientes das DANFEs", Sub: sub})
}

// handleClientesEditar: a janela de um CNPJ do cadastro.
func (s *Server) handleClientesEditar(w http.ResponseWriter, r *http.Request) {
	if s.semClientes(w, r) {
		return
	}
	c := domain.SoDigitos(r.URL.Query().Get("cnpj"))
	cad, err := s.cli.PorCNPJ(r.Context(), []string{c})
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	cl := cad[c]
	if cl == nil {
		s.fail(w, r, &userMsg{"CNPJ fora do cadastro. Recarregue a tela."}, http.StatusNotFound)
		return
	}
	s.fragment(w, r, "modal_clientes", janelaClientesView{Itens: []clienteJanela{{Cliente: cl}}, Titulo: "Cliente " + cl.CNPJFmt(),
		Sub: "Vendedor, representante e descarga por tonelada"})
}

// handleClientesGravar grava a janela: para cada CNPJ, o vendedor
// (v_<cnpj>), o representante (r_<cnpj>) e a descarga (d_<cnpj>).
func (s *Server) handleClientesGravar(w http.ResponseWriter, r *http.Request) {
	if s.semClientes(w, r) {
		return
	}
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, &userMsg{"Formulário inválido. Feche a janela e abra de novo."}, http.StatusBadRequest)
		return
	}
	var alts []clientes.Alteracao
	for _, c := range r.PostForm["cnpj"] {
		c = domain.SoDigitos(c)
		if len(alts) >= 1000 || len(c) != 14 {
			continue
		}
		alts = append(alts, clientes.Alteracao{CNPJ: c, Vendedor: r.PostFormValue("v_" + c), Representante: r.PostFormValue("r_" + c),
			Descarga: r.PostFormValue("d_" + c)})
	}
	if len(alts) == 0 {
		s.fail(w, r, &userMsg{"Nenhum cliente na janela."}, http.StatusBadRequest)
		return
	}
	u := userOf(r)
	n, err := s.cli.Gravar(r.Context(), clientes.Autor{Login: u.Login, Nome: u.Nome}, alts)
	if err != nil {
		s.fail(w, r, s.erroClientes(err), http.StatusUnprocessableEntity)
		return
	}
	msg := fmt.Sprintf("%d cliente(s) gravado(s).", n)
	if n == 0 {
		msg = "Nada mudou."
	}
	s.done(w, triggers{"toast": toastOK(msg), "modal-fechar": "clientesOverlay", "clientes-changed": true})
}

// erroClientes: a validação do cadastro vira mensagem da tela.
func (s *Server) erroClientes(err error) error {
	var e *clientes.Erro
	if errors.As(err, &e) {
		return &userMsg{e.Msg}
	}
	return err
}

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

// colunaCliente: um cabeçalho da tabela, com o filtro (Tipo "num" ordena a
// lista do filtro pelo valor).
type colunaCliente struct {
	Key, Nome, Tipo string
	Direita         bool
}

var colunasClientes = []colunaCliente{
	{Key: "cnpj", Nome: "CNPJ"},
	{Key: "vendedor", Nome: "Vendedor"},
	{Key: "representante", Nome: "Representante"},
	{Key: "descarga", Nome: "Descarga (R$/t)", Tipo: "num", Direita: true},
	{Key: "atualizado", Nome: "Atualizado"},
}

// Colunas: os cabeçalhos da tabela de clientes.
func (clientesView) Colunas() []colunaCliente { return colunasClientes }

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

// fora: o que ficou fora do cadastro e por quê ("1 exportação, 1 não é
// venda"); vazio quando nada ficou de fora.
func (ri *resumoImportacao) fora() string {
	var fora []string
	if ri.exportacao > 0 {
		fora = append(fora, fmt.Sprintf("%d exportação", ri.exportacao))
	}
	if ri.aOrdem > 0 {
		fora = append(fora, fmt.Sprintf("%d venda com remessa (entra quem recebe, pela nota de remessa)", ri.aOrdem))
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
	return strings.Join(fora, ", ")
}

// listaCNPJs: "A, B e C" (até 5; depois, "e mais N").
func listaCNPJs(cnpjs []string) string {
	const max = 5
	var fs []string
	for _, c := range cnpjs {
		if len(fs) == max {
			break
		}
		fs = append(fs, domain.FmtCNPJ(c))
	}
	if n := len(cnpjs) - len(fs); n > 0 {
		return strings.Join(fs, ", ") + fmt.Sprintf(" e mais %d", n)
	}
	if len(fs) == 1 {
		return fs[0]
	}
	return strings.Join(fs[:len(fs)-1], ", ") + " e " + fs[len(fs)-1]
}

// clientesDaImportacao: a parte de Clientes de uma importação de DANFEs,
// do botão de Administração → Clientes ou do da tela principal.
type clientesDaImportacao struct {
	ri        *resumoImportacao
	novos     int
	ja        []string            // os CNPJs das notas que já estavam no cadastro
	pendentes int                 // quantos deles ainda sem dados
	janela    *janelaClientesView // nil: nenhum CNPJ novo
}

// cnpjs: "3 CNPJ(s) de clientes, 1 novo(s), 2 já cadastrado(s): A e B".
func (ci *clientesDaImportacao) cnpjs() string {
	p := []string{fmt.Sprintf("%d CNPJ(s) de clientes", len(ci.ri.ordem))}
	if ci.novos > 0 {
		p = append(p, fmt.Sprintf("%d novo(s)", ci.novos))
	}
	if len(ci.ja) > 0 {
		j := fmt.Sprintf("%d já cadastrado(s): %s", len(ci.ja), listaCNPJs(ci.ja))
		if ci.pendentes > 0 {
			j += fmt.Sprintf(" (%d sem dados: complete em Editar)", ci.pendentes)
		}
		p = append(p, j)
	}
	return strings.Join(p, ", ")
}

// nadaNovo: as notas trouxeram CNPJs, todos já cadastrados.
func (ci *clientesDaImportacao) nadaNovo() bool { return ci.novos == 0 && len(ci.ja) > 0 }

// texto: o aviso do botão de Administração → Clientes.
func (ci *clientesDaImportacao) texto() string {
	t := fmt.Sprintf("%d nota(s) lida(s), %s.", ci.ri.notas, ci.cnpjs())
	if ci.nadaNovo() {
		t = "Nenhum CNPJ novo. " + t
	}
	if f := ci.ri.fora(); f != "" {
		t += " Fora: " + f + "."
	}
	return t
}

// textoPainel: a parte de Clientes no aviso da importação da tela principal.
func (ci *clientesDaImportacao) textoPainel() string {
	t := "Clientes: " + ci.cnpjs() + "."
	if ci.nadaNovo() {
		t = "Clientes: nenhum CNPJ novo; " + ci.cnpjs() + "."
	}
	if f := ci.ri.fora(); f != "" {
		t += " Fora do cadastro de clientes: " + f + "."
	}
	return t
}

// cadastrarClientes separa os CNPJs dos destinatários das vendas no Brasil
// (pelo CFOP), verifica quais já estão no cadastro, grava os novos (sem
// dados) e monta a janela para o vendedor, o representante e a descarga só
// deles; os já cadastrados vão no aviso (os sem dados se completam em
// Editar, na tabela). Na venda com remessa por conta e ordem, o cliente é
// quem recebe a mercadoria (o destinatário da remessa), não quem comprou
// (o da venda).
func (s *Server) cadastrarClientes(r *http.Request, notas []*danfe.Record, origem string) (*clientesDaImportacao, error) {
	ri := &resumoImportacao{porCNPJ: map[string][]string{}, notas: len(notas)}
	for _, n := range notas {
		cnpj, fora := n.Cliente()
		switch fora {
		case danfe.SemCFOP:
			ri.semCFOP++
		case danfe.Exportacao:
			ri.exportacao++
		case danfe.VendaAOrdem:
			ri.aOrdem++
		case danfe.NaoVenda:
			ri.outras++
		case danfe.PessoaFisica:
			ri.cpf++
		case danfe.SemCNPJ:
			ri.semCNPJ++
		case danfe.PropriaEmpresa:
			ri.propria++
		default:
			ri.vendas++
			if ri.porCNPJ[cnpj] == nil {
				ri.ordem = append(ri.ordem, cnpj)
			}
			ri.porCNPJ[cnpj] = append(ri.porCNPJ[cnpj], n.NumeroNf)
		}
	}
	u := userOf(r)
	novos, err := s.cli.Incluir(r.Context(), clientes.Autor{Login: u.Login, Nome: u.Nome}, ri.ordem, origem)
	if err != nil {
		return nil, s.erroClientes(err)
	}
	cad, err := s.cli.PorCNPJ(r.Context(), ri.ordem)
	if err != nil {
		return nil, err
	}
	eNovo := map[string]bool{}
	for _, c := range novos {
		eNovo[c] = true
	}
	ci := &clientesDaImportacao{ri: ri, novos: len(novos)}
	// A verificação vem antes da janela: só os CNPJs que não existiam vão
	// para ela.
	var itens []clienteJanela
	for _, c := range ri.ordem {
		cl := cad[c]
		if !eNovo[c] {
			ci.ja = append(ci.ja, c)
			if cl != nil && cl.Pendente() {
				ci.pendentes++
			}
			continue
		}
		if cl == nil {
			continue
		}
		ns := ri.porCNPJ[c]
		sort.Slice(ns, func(i, j int) bool { return len(ns[i]) < len(ns[j]) || len(ns[i]) == len(ns[j]) && ns[i] < ns[j] })
		if len(ns) > 6 {
			ns = append(ns[:5:5], fmt.Sprintf("+%d", len(ns)-5))
		}
		itens = append(itens, clienteJanela{Cliente: cl, Novo: true, Notas: strings.Join(ns, ", ")})
	}
	if len(itens) > 0 {
		sub := fmt.Sprintf("%d CNPJ(s) novo(s)", len(itens))
		if len(ci.ja) > 0 {
			sub += " · já cadastrado(s), fora da janela: " + listaCNPJs(ci.ja)
		}
		ci.janela = &janelaClientesView{Itens: itens, Titulo: "Clientes das DANFEs", Sub: sub}
	}
	return ci, nil
}

// handleClientesImportar: o botão de importar DANFEs de Administração →
// Clientes (lê os PDFs e faz a parte de Clientes; ver cadastrarClientes).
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
	var notas []*danfe.Record
	arquivos, arquivosErro := 0, 0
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
			arquivosErro++
			continue
		}
		f, err := fh.Open()
		if err != nil {
			arquivosErro++
			continue
		}
		data, err := io.ReadAll(io.LimitReader(f, maxDanfeArquivoMB<<20))
		f.Close()
		if err != nil {
			arquivosErro++
			continue
		}
		pages, err := s.pdf.Pages(r.Context(), data)
		if err != nil {
			arquivosErro++
			continue
		}
		notas, _ = danfe.ParseFile(filepath.Base(fh.Filename), pages, notas, nil)
	}
	if arquivos == 0 {
		s.fail(w, r, &userMsg{"Escolha as DANFEs em PDF."}, http.StatusBadRequest)
		return
	}
	ci, err := s.cadastrarClientes(r, notas, fmt.Sprintf("importação de %d DANFE(s)", arquivos))
	if err != nil {
		s.fail(w, r, err, http.StatusUnprocessableEntity)
		return
	}
	ci.ri.arquivosErro = arquivosErro
	msg := ci.texto()
	t := triggers{"toast": toastOK(msg), "clientes-changed": true}
	if ci.novos == 0 {
		t["toast"] = toastWarn(msg)
	}
	if ci.janela == nil {
		s.done(w, t)
		return
	}
	trigger(w, t)
	s.fragment(w, r, "modal_clientes", *ci.janela)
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
	cnpjs := make([]string, 0, len(alts))
	for _, a := range alts {
		cnpjs = append(cnpjs, a.CNPJ)
	}
	msg += s.preencherDescargaDosClientes(r, cnpjs)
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

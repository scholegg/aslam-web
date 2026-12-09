// Package webui é a tela do Orçamento de Logística MI em /orcamento. Usa o
// login, o layout, o CSS e a grade de acessos do Aslam (tela "orcamento"),
// mas o banco (orcamento.db) e os templates (web/orcamento) são próprios.
package webui

import (
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"path"
	"strconv"
	"sync"

	"aslam/internal/orcamento"
	"aslam/internal/store"
	"aslam/internal/web"
)

const scriptOrcamento = "/static/orcamento/orcamento.js"

// Tela: a chave da tela na grade de acessos.
const Tela = "orcamento"

// Modulo é o Orçamento de Logística pendurado no servidor do Aslam.
type Modulo struct {
	b    *orcamento.Banco
	fsys fs.FS // web/orcamento (embutido)
	host *web.Host

	mu    sync.RWMutex
	pages map[string]*template.Template
	base  *template.Template
}

// Novo cria o módulo. fsys é o conteúdo de web/orcamento (templates/).
func Novo(b *orcamento.Banco, fsys fs.FS) *Modulo { return &Modulo{b: b, fsys: fsys} }

// Menu: a tela aparece para quem tem acesso a ela na grade.
func (m *Modulo) Menu(r *http.Request, u *store.User) *web.MenuItem {
	if !u.Pode(Tela, store.Visualizacao) {
		return nil
	}
	return &web.MenuItem{Href: "/orcamento", Rotulo: "Orçamento Logística", Icone: "orcamento"}
}

// RotaImportar: o envio da planilha (rota fixa: o envio de arquivo só é
// aceito em rotas registradas pelo caminho exato).
const RotaImportar = "/orcamento/importar"

// Rotas registra a tela, as gravações e as saídas.
func (m *Modulo) Rotas(mux *http.ServeMux, h *web.Host) {
	m.host = h
	if err := m.carregar(); err != nil {
		panic(fmt.Errorf("templates do Orçamento de Logística: %w", err))
	}
	ver := func(fn handler) http.HandlerFunc { return h.Logado(m.nivel(store.Visualizacao, fn)) }
	editar := func(fn handler) http.HandlerFunc { return h.Logado(m.nivel(store.Edicao, fn)) }
	total := func(fn handler) http.HandlerFunc { return h.Logado(m.nivel(store.AcessoTotal, fn)) }

	mux.HandleFunc("GET /orcamento", ver(m.inicio))
	mux.HandleFunc("GET /orcamento/{$}", ver(m.inicio))
	mux.HandleFunc("GET /orcamento/{id}", ver(m.tela))
	mux.HandleFunc("GET /orcamento/{id}/memoria", ver(m.memoria))
	mux.HandleFunc("GET /orcamento/{id}/planilha", ver(m.planilha))
	mux.HandleFunc("GET /orcamento/{id}/erp", ver(m.erp))
	mux.HandleFunc("GET /orcamento/{id}/frete-venda", ver(m.freteVenda))
	mux.HandleFunc("POST /orcamento/{id}/gravar", editar(m.gravar))
	mux.HandleFunc("POST /orcamento/nova", total(m.nova))
	mux.HandleFunc("POST /orcamento/{id}/editar", total(m.editarRev))
	mux.HandleFunc("POST /orcamento/{id}/fechar", total(m.fechar))
	mux.HandleFunc("POST /orcamento/{id}/reabrir", total(m.reabrir))
	mux.HandleFunc("POST /orcamento/{id}/excluir", total(m.excluir))
	h.AceitarArquivo(RotaImportar)
	mux.HandleFunc("POST "+RotaImportar, total(m.importar))
}

// req: a requisição com o usuário e o nível dele na tela.
type req struct {
	w     http.ResponseWriter
	r     *http.Request
	u     *store.User
	nivel int
}

func (q *req) autor() orcamento.Autor { return orcamento.Autor{Login: q.u.Login, Nome: q.u.Nome} }

type handler func(q *req)

// nivel: exige o nível na tela "orcamento" da grade de acessos.
func (m *Modulo) nivel(minimo int, fn handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := m.host.Usuario(r)
		if !u.Pode(Tela, minimo) {
			msg := "Seu usuário não tem acesso ao Orçamento de Logística. Peça acesso ao administrador."
			if u.Pode(Tela, store.Visualizacao) {
				msg = "O seu acesso ao Orçamento de Logística não permite esta ação."
			}
			m.host.Falha(w, r, web.MsgUsuario(msg), http.StatusForbidden)
			return
		}
		fn(&req{w: w, r: r, u: u, nivel: u.Nivel(Tela)})
	}
}

func (m *Modulo) carregar() error {
	var fsys fs.FS = m.fsys
	if m.host.Dev() && m.host.WebDir() != "" {
		fsys = m.host.DirFS("orcamento")
	}
	layout, err := m.host.Layout()
	if err != nil {
		return err
	}
	base := template.New("base").Funcs(m.host.Funcs()).Funcs(funcoes)
	if _, err := base.New("layout.html").Parse(layout); err != nil {
		return err
	}
	parts, _ := fs.Glob(fsys, "templates/partials/*.html")
	for _, p := range parts {
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		if _, err := base.New(path.Base(p)).Parse(string(b)); err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
	}
	pages := map[string]*template.Template{}
	files, _ := fs.Glob(fsys, "templates/pages/*.html")
	for _, p := range files {
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		t, err := base.Clone()
		if err != nil {
			return err
		}
		if _, err := t.New(path.Base(p)).Parse(string(b)); err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		nome := path.Base(p)
		pages[nome[:len(nome)-len(path.Ext(nome))]] = t
	}
	m.mu.Lock()
	m.pages, m.base = pages, base
	m.mu.Unlock()
	return nil
}

func (m *Modulo) recarregarDev(q *req) bool {
	if !m.host.Dev() {
		return true
	}
	if err := m.carregar(); err != nil {
		m.host.Falha(q.w, q.r, err, http.StatusInternalServerError)
		return false
	}
	return true
}

func (m *Modulo) pagina(q *req, page, titulo string, data any) {
	if !m.recarregarDev(q) {
		return
	}
	m.mu.RLock()
	t := m.pages[page]
	m.mu.RUnlock()
	if t == nil {
		m.host.Falha(q.w, q.r, fmt.Errorf("página inexistente: %s", page), http.StatusInternalServerError)
		return
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "layout.html", m.host.Dados(q.r, page, titulo, data, scriptOrcamento)); err != nil {
		m.host.Falha(q.w, q.r, err, http.StatusInternalServerError)
		return
	}
	escrever(q.w, buf.Bytes())
}

func (m *Modulo) fragmento(q *req, nome string, data any) {
	if !m.recarregarDev(q) {
		return
	}
	m.mu.RLock()
	t := m.base
	m.mu.RUnlock()
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, nome, m.host.Dados(q.r, "", "", data)); err != nil {
		m.host.Falha(q.w, q.r, err, http.StatusInternalServerError)
		return
	}
	escrever(q.w, buf.Bytes())
}

func escrever(w http.ResponseWriter, b []byte) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(b)
}

// falha: erro de validação vira aviso na página; revisão inexistente, 404.
func (m *Modulo) falha(q *req, err error) {
	var e *orcamento.Erro
	switch {
	case errors.As(err, &e):
		m.host.Falha(q.w, q.r, web.MsgUsuario(e.Msg), http.StatusUnprocessableEntity)
	case errors.Is(err, orcamento.ErrNaoEncontrada):
		m.host.Falha(q.w, q.r, web.MsgUsuario("Revisão não encontrada. Ela pode ter sido excluída; volte para o Orçamento."), http.StatusNotFound)
	default:
		m.host.Falha(q.w, q.r, err, http.StatusInternalServerError)
	}
}

// voltar: depois de um formulário, volta para a revisão com a mensagem.
func (m *Modulo) voltar(q *req, id int64, aba string, err error, ok string) {
	var e *orcamento.Erro
	switch {
	case err == nil:
		m.host.Avisar(q.w, ok, "")
	case errors.As(err, &e):
		m.host.Avisar(q.w, "", e.Msg)
	case errors.Is(err, orcamento.ErrNaoEncontrada):
		m.host.Avisar(q.w, "", "Revisão não encontrada.")
		id = 0
	default:
		m.falha(q, err)
		return
	}
	dest := "/orcamento"
	if id > 0 {
		dest += "/" + strconv.FormatInt(id, 10)
		if aba != "" && aba != "resumo" && orcamento.AbaValida(aba) {
			dest += "?aba=" + aba
		}
	}
	http.Redirect(q.w, q.r, dest, http.StatusSeeOther)
}

func idDaRota(q *req) (int64, bool) {
	id, err := strconv.ParseInt(q.r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

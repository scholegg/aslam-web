// Package webui é a tela de conferência da averbação em /averbacao. Usa o
// login, o layout, o CSS e a grade de acessos do Aslam (tela "averbacao").
// Não tem banco: o relatório enviado é conferido na hora; os dados lidos
// vão e voltam assinados na página para recalcular e gerar o PDF.
package webui

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"path"
	"sync"

	"aslam/internal/averbacao"
	"aslam/internal/domain"
	"aslam/internal/store"
	"aslam/internal/web"
)

const scriptAverbacao = "/static/averbacao/averbacao.js"

// Modulo é a conferência da averbação pendurada no servidor do Aslam.
type Modulo struct {
	fsys    fs.FS // web/averbacao (embutido)
	host    *web.Host
	segredo []byte // assina os dados da conferência (vale até o servidor reiniciar)

	mu    sync.RWMutex
	pages map[string]*template.Template
	base  *template.Template
}

// Novo cria o módulo. fsys é o conteúdo de web/averbacao (templates/).
func Novo(fsys fs.FS) *Modulo {
	s := make([]byte, 32)
	if _, err := rand.Read(s); err != nil {
		panic(err)
	}
	return &Modulo{fsys: fsys, segredo: s}
}

// Menu: a tela aparece para quem tem acesso a ela na grade.
func (m *Modulo) Menu(r *http.Request, u *store.User) *web.MenuItem {
	if !u.Pode("averbacao", store.Visualizacao) {
		return nil
	}
	return &web.MenuItem{Href: "/averbacao", Rotulo: "Conferência da Averbação", Icone: "averbacao"}
}

// Rotas registra a tela, a conferência, o recálculo e o PDF.
func (m *Modulo) Rotas(mux *http.ServeMux, h *web.Host) {
	m.host = h
	if err := m.carregar(); err != nil {
		panic(fmt.Errorf("templates da conferência da averbação: %w", err))
	}
	ver := func(fn handler) http.HandlerFunc { return h.Logado(m.nivel(store.Visualizacao, fn)) }
	mux.HandleFunc("GET /averbacao", ver(m.tela))
	mux.HandleFunc("GET /averbacao/{$}", ver(m.tela))
	h.AceitarArquivo("/averbacao/conferir")
	mux.HandleFunc("POST /averbacao/conferir", ver(m.conferir))
	mux.HandleFunc("POST /averbacao/recalcular", ver(m.recalcular))
	mux.HandleFunc("POST /averbacao/pdf", ver(m.pdf))
}

// req: a requisição com o usuário.
type req struct {
	w http.ResponseWriter
	r *http.Request
	u *store.User
}

type handler func(q *req)

// nivel: exige o nível na tela "averbacao" da grade de acessos.
func (m *Modulo) nivel(minimo int, fn handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := m.host.Usuario(r)
		if !u.Pode("averbacao", minimo) {
			m.host.Falha(w, r, web.MsgUsuario("Seu usuário não tem acesso à Conferência da Averbação. Peça acesso ao administrador."), http.StatusForbidden)
			return
		}
		fn(&req{w: w, r: r, u: u})
	}
}

func (m *Modulo) carregar() error {
	var fsys fs.FS = m.fsys
	if m.host.Dev() && m.host.WebDir() != "" {
		fsys = m.host.DirFS("averbacao")
	}
	layout, err := m.host.Layout()
	if err != nil {
		return err
	}
	base := template.New("base").Funcs(m.host.Funcs()).Funcs(template.FuncMap{
		"valor":     averbacao.FmtValor,
		"num":       func(v float64) string { return domain.FormatNumberBR(v, 2) },
		"dataBR":    averbacao.FmtData,
		"moeda":     domain.FmtCurrency,
		"diaSemana": diaSemana,
	})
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
	if err := t.ExecuteTemplate(&buf, "layout.html", m.host.Dados(q.r, page, titulo, data, scriptAverbacao)); err != nil {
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

// falha: erro de leitura ou validação vira toast (a tela fica como estava);
// o resto, a página de erro do Aslam.
func (m *Modulo) falha(q *req, err error) {
	var e *averbacao.Erro
	if errors.As(err, &e) {
		m.host.Avisos(q.w, map[string]any{"toast": web.Toast(e.Msg, "danger")})
		q.w.WriteHeader(http.StatusUnprocessableEntity)
		return
	}
	m.host.Falha(q.w, q.r, err, http.StatusInternalServerError)
}

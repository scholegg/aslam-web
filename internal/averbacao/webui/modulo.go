// Package webui é a tela do Controle de Averbação em /averbacao. Usa o
// login, o layout, o CSS e a grade de acessos do Aslam (tela "averbacao"),
// mas o banco (averbacao.db) e os templates (web/averbacao) são próprios.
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
	"strings"
	"sync"

	"aslam/internal/averbacao"
	"aslam/internal/domain"
	"aslam/internal/store"
	"aslam/internal/web"
)

const scriptAverbacao = "/static/averbacao/averbacao.js"

// Modulo é o Controle de Averbação pendurado no servidor do Aslam.
type Modulo struct {
	b    *averbacao.Banco
	fsys fs.FS // web/averbacao (embutido)
	host *web.Host

	mu    sync.RWMutex
	pages map[string]*template.Template
	base  *template.Template
}

// Novo cria o módulo. fsys é o conteúdo de web/averbacao (templates/).
func Novo(b *averbacao.Banco, fsys fs.FS) *Modulo {
	return &Modulo{b: b, fsys: fsys}
}

// Menu: a tela aparece para quem tem acesso a ela na grade.
func (m *Modulo) Menu(r *http.Request, u *store.User) *web.MenuItem {
	if !u.Pode("averbacao", store.Visualizacao) {
		return nil
	}
	return &web.MenuItem{Href: "/averbacao", Rotulo: "Controle de Averbação", Icone: "averbacao"}
}

// Rotas registra a tela, as gravações e a importação.
func (m *Modulo) Rotas(mux *http.ServeMux, h *web.Host) {
	m.host = h
	if err := m.carregar(); err != nil {
		panic(fmt.Errorf("templates do Controle de Averbação: %w", err))
	}
	ver := func(fn handler) http.HandlerFunc { return h.Logado(m.nivel(store.Visualizacao, fn)) }
	editar := func(fn handler) http.HandlerFunc { return h.Logado(m.nivel(store.Edicao, fn)) }
	total := func(fn handler) http.HandlerFunc { return h.Logado(m.nivel(store.AcessoTotal, fn)) }

	mux.HandleFunc("GET /averbacao", ver(m.tela))
	mux.HandleFunc("GET /averbacao/{$}", ver(m.tela))
	mux.HandleFunc("GET /averbacao/tabela", ver(m.tabela))
	mux.HandleFunc("GET /averbacao/notas", ver(m.notas))
	mux.HandleFunc("POST /averbacao/dia", editar(m.dia))
	mux.HandleFunc("POST /averbacao/ocorrencias", editar(m.incluirOcorrencia))
	mux.HandleFunc("POST /averbacao/ocorrencias/{id}/campo", editar(m.campoOcorrencia))
	mux.HandleFunc("POST /averbacao/ocorrencias/{id}/excluir", editar(m.excluirOcorrencia))
	h.AceitarArquivo("/averbacao/importar")
	mux.HandleFunc("POST /averbacao/importar", total(m.importar))
}

// req: a requisição com o usuário e o nível dele na tela.
type req struct {
	w     http.ResponseWriter
	r     *http.Request
	u     *store.User
	nivel int
}

func (q *req) autor() averbacao.Autor { return averbacao.Autor{Login: q.u.Login, Nome: q.u.Nome} }

type handler func(q *req)

// nivel: exige o nível na tela "averbacao" da grade de acessos.
func (m *Modulo) nivel(minimo int, fn handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := m.host.Usuario(r)
		if !u.Pode("averbacao", minimo) {
			msg := "Seu usuário não tem acesso ao Controle de Averbação. Peça acesso ao administrador."
			if u.Pode("averbacao", store.Visualizacao) {
				msg = "O seu acesso ao Controle de Averbação não permite esta alteração."
			}
			m.host.Falha(w, r, web.MsgUsuario(msg), http.StatusForbidden)
			return
		}
		fn(&req{w: w, r: r, u: u, nivel: u.Nivel("averbacao")})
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

// falha: erro de validação vira toast; o resto, a página de erro do Aslam.
func (m *Modulo) falha(q *req, err error) {
	var e *averbacao.Erro
	switch {
	case errors.As(err, &e):
		m.host.Avisos(q.w, map[string]any{"toast": web.Toast(e.Msg, "danger")})
		q.w.WriteHeader(http.StatusUnprocessableEntity)
	case errors.Is(err, averbacao.ErrNaoEncontrada):
		m.host.Falha(q.w, q.r, web.MsgUsuario("Ocorrência não encontrada. Atualize a tela."), http.StatusNotFound)
	default:
		m.host.Falha(q.w, q.r, err, http.StatusInternalServerError)
	}
}

// voltar: depois de um formulário comum (importação), a tela com o aviso.
func (m *Modulo) voltar(q *req, destino, ok string, err error) {
	erro := ""
	if err != nil {
		ok = ""
		var e *averbacao.Erro
		if errors.As(err, &e) {
			erro = e.Msg
		} else {
			code := strings.ToUpper(strconv.FormatInt(domain.Now().UnixNano()%1e8, 36))
			m.host.Logf("ERRO averbação [%s] %s %s: %v", code, q.r.Method, q.r.URL.Path, err)
			erro = "Não foi possível concluir (código " + code + "). O detalhe foi gravado no log."
		}
	}
	m.host.Avisar(q.w, ok, erro)
	http.Redirect(q.w, q.r, destino, http.StatusSeeOther)
}

func idDaRota(q *req) (int64, bool) {
	id, err := strconv.ParseInt(q.r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

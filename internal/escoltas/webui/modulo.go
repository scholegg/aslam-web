// Package webui é a tela do Controle de Escoltas em /escoltas. Usa o
// login, o layout, o CSS e a grade de acessos do Aslam (tela "escoltas"),
// mas o banco (escoltas.db) e os templates (web/escoltas) são próprios.
// Os documentos de cada viagem vêm do painel, pela AE.
package webui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"path"
	"strconv"
	"sync"

	"aslam/internal/escoltas"
	"aslam/internal/store"
	"aslam/internal/web"
)

const scriptEscoltas = "/static/escoltas/escoltas.js"

// Modulo é o Controle de Escoltas pendurado no servidor do Aslam.
type Modulo struct {
	b     *escoltas.Banco
	aslam *store.Store // linhas do painel (documentos da viagem), só leitura
	fsys  fs.FS        // web/escoltas (embutido)
	host  *web.Host

	mu    sync.RWMutex
	pages map[string]*template.Template
	base  *template.Template
}

// Novo cria o módulo. fsys é o conteúdo de web/escoltas (templates/).
func Novo(b *escoltas.Banco, aslam *store.Store, fsys fs.FS) *Modulo {
	return &Modulo{b: b, aslam: aslam, fsys: fsys}
}

// Menu: a tela aparece para quem tem acesso a ela na grade.
func (m *Modulo) Menu(r *http.Request, u *store.User) *web.MenuItem {
	if !u.Pode("escoltas", store.Visualizacao) {
		return nil
	}
	return &web.MenuItem{Href: "/escoltas", Rotulo: "Controle de Escoltas", Icone: "escolta"}
}

// Rotas registra a tela e as gravações.
func (m *Modulo) Rotas(mux *http.ServeMux, h *web.Host) {
	m.host = h
	if err := m.carregar(); err != nil {
		panic(fmt.Errorf("templates do Controle de Escoltas: %w", err))
	}
	ver := func(fn handler) http.HandlerFunc { return h.Logado(m.nivel(store.Visualizacao, fn)) }
	editar := func(fn handler) http.HandlerFunc { return h.Logado(m.nivel(store.Edicao, fn)) }
	total := func(fn handler) http.HandlerFunc { return h.Logado(m.nivel(store.AcessoTotal, fn)) }

	mux.HandleFunc("GET /escoltas", ver(m.tela))
	mux.HandleFunc("GET /escoltas/{$}", ver(m.tela))
	mux.HandleFunc("GET /escoltas/tabela", ver(m.tabela))
	mux.HandleFunc("POST /escoltas/{id}/campo", editar(m.campo))
	mux.HandleFunc("POST /escoltas/{id}/situacao", editar(m.situacao))
	mux.HandleFunc("POST /escoltas/{id}/entregue", editar(m.entregue))
	mux.HandleFunc("POST /escoltas/reservar", total(m.reservar))
}

// req: a requisição com o usuário e o nível dele na tela.
type req struct {
	w     http.ResponseWriter
	r     *http.Request
	u     *store.User
	nivel int
}

func (q *req) autor() escoltas.Autor { return escoltas.Autor{Login: q.u.Login, Nome: q.u.Nome} }

type handler func(q *req)

// nivel: exige o nível na tela "escoltas" da grade de acessos.
func (m *Modulo) nivel(minimo int, fn handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := m.host.Usuario(r)
		if !u.Pode("escoltas", minimo) {
			msg := "Seu usuário não tem acesso ao Controle de Escoltas. Peça acesso ao administrador."
			if u.Pode("escoltas", store.Visualizacao) {
				msg = "O seu acesso ao Controle de Escoltas não permite esta alteração."
			}
			m.host.Falha(w, r, web.MsgUsuario(msg), http.StatusForbidden)
			return
		}
		fn(&req{w: w, r: r, u: u, nivel: u.Nivel("escoltas")})
	}
}

func (m *Modulo) carregar() error {
	var fsys fs.FS = m.fsys
	if m.host.Dev() && m.host.WebDir() != "" {
		fsys = m.host.DirFS("escoltas")
	}
	layout, err := m.host.Layout()
	if err != nil {
		return err
	}
	base := template.New("base").Funcs(m.host.Funcs()).Funcs(template.FuncMap{
		"rotuloEscolta": func(k string) string {
			if c, ok := escoltas.CampoPorChave(k); ok {
				return c.Rotulo
			}
			return k
		},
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
	if err := t.ExecuteTemplate(&buf, "layout.html", m.host.Dados(q.r, page, titulo, data, scriptEscoltas)); err != nil {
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
	var e *escoltas.Erro
	switch {
	case errors.As(err, &e):
		m.host.Avisos(q.w, map[string]any{"toast": web.Toast(e.Msg, "danger")})
		q.w.WriteHeader(http.StatusUnprocessableEntity)
	case errors.Is(err, escoltas.ErrNaoEncontrada):
		m.host.Falha(q.w, q.r, web.MsgUsuario("Escolta não encontrada. Atualize a tela."), http.StatusNotFound)
	default:
		m.host.Falha(q.w, q.r, err, http.StatusInternalServerError)
	}
}

func idDaRota(q *req) (int64, bool) {
	id, err := strconv.ParseInt(q.r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

// sincronizar: as viagens do painel com entrega no RJ entram sozinhas no
// controle, a cada abertura e recarga da tela. Uma falha aqui fica no log e
// não impede a tela.
func (m *Modulo) sincronizar(ctx context.Context) {
	linhas, err := m.aslam.LinhasComEntregaNoEstado(ctx, escoltas.UFPainel, escoltas.InicioPainel)
	if err == nil {
		_, err = m.b.IncluirViagens(ctx, escoltas.ViagensDoPainel(linhas))
	}
	if err != nil {
		m.host.Logf("Controle de Escoltas: viagens do painel: %v", err)
	}
}

// documentosDe: as linhas do painel de cada viagem (AE) informada.
func (m *Modulo) documentosDe(ctx context.Context, viagens []string) (map[string][]docPainel, error) {
	linhas, err := m.aslam.LinhasDasAEs(ctx, viagens)
	if err != nil {
		return nil, err
	}
	out := map[string][]docPainel{}
	for ae, ts := range linhas {
		for _, t := range ts {
			out[ae] = append(out[ae], docDoPainel(t))
		}
	}
	return out, nil
}

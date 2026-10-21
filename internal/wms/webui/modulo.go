// Package webui é a interface do WMS de Expedição em /wms: telas, rotas e
// tempo real. Usa o login, o layout e o CSS do Aslam (pelo web.Host), mas
// o banco (wms.db), os templates (web/wms) e o script (static/wms) são
// próprios.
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
	"strings"
	"sync"
	"time"

	"aslam/internal/domain"
	"aslam/internal/store"
	"aslam/internal/web"
	"aslam/internal/wms"
	"aslam/internal/wms/banco"
	"aslam/internal/wms/ops"
)

// Modulo é o WMS pendurado no servidor do Aslam.
type Modulo struct {
	svc       *ops.Servico
	aslam     *store.Store // usuários (só leitura) e notas da AE no banco fiscal (CTe do frete)
	fsys      fs.FS        // web/wms (embutido)
	host      *web.Host
	hub       *hub
	backupDir string
	backupMu  sync.Mutex // uma cópia do banco por vez

	mu    sync.RWMutex
	pages map[string]*template.Template
	base  *template.Template
}

// Novo cria o módulo. fsys é o conteúdo de web/wms (templates/).
func Novo(svc *ops.Servico, aslam *store.Store, fsys fs.FS, backupDir string) *Modulo {
	m := &Modulo{svc: svc, aslam: aslam, fsys: fsys, hub: novoHub(), backupDir: backupDir}
	svc.B.Assinar(m.hub.publicar)
	// Notas e linhas do painel mudaram (CTe, DANFE, CSV, Dados Fiscais): as
	// cargas das AEs afetadas trocam de linha. Fora da gravação de quem mudou.
	aslam.Subscribe(func(ev store.ChangeEvent) { go m.notasMudaram(ev) })
	return m
}

// Encerrar fecha as conexões de tempo real (desligamento).
func (m *Modulo) Encerrar() { m.hub.fecharTodos() }

// Menu: o WMS aparece para quem tem acesso.
func (m *Modulo) Menu(r *http.Request, u *store.User) *web.MenuItem {
	if p, _ := m.perfil(r.Context(), u); p == nil {
		return nil
	}
	return &web.MenuItem{Href: "/wms", Rotulo: "WMS Expedição", Icone: "wms"}
}

// Rotas registra as telas do WMS.
func (m *Modulo) Rotas(mux *http.ServeMux, h *web.Host) {
	m.host = h
	if err := m.carregar(); err != nil {
		panic(fmt.Errorf("templates do WMS: %w", err))
	}
	// Cargas com Saída que já têm todos os CTe (de antes desta subida) saem da tela.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	m.concluirPendentes(ctx, nil)
	cancel()
	g := func(fn handler) http.HandlerFunc { return h.Logado(m.wms(fn, false)) }
	adm := func(fn handler) http.HandlerFunc { return h.Logado(m.wms(fn, true)) }

	mux.HandleFunc("GET /wms", g(m.tela))
	mux.HandleFunc("GET /wms/{$}", g(m.tela))
	mux.HandleFunc("GET /wms/tabela", g(m.tabela))
	mux.HandleFunc("GET /wms/eventos", g(m.eventos))
	mux.HandleFunc("GET /wms/cargas/nova", g(m.novaForm))
	mux.HandleFunc("POST /wms/cargas", g(m.novaSalvar))
	mux.HandleFunc("GET /wms/resumo", g(m.resumo))
	mux.HandleFunc("GET /wms/cargas/{id}", g(m.detalhe))
	mux.HandleFunc("GET /wms/cargas/{id}/linha", g(m.linhaAtual))
	mux.HandleFunc("POST /wms/cargas/{id}/campo", g(m.campoSalvar))
	mux.HandleFunc("POST /wms/cargas/{id}/apontar", g(m.apontar))
	mux.HandleFunc("GET /wms/cargas/{id}/cte", g(m.cteForm))
	mux.HandleFunc("POST /wms/cargas/{id}/cte", g(m.cteSalvar))
	mux.HandleFunc("POST /wms/cargas/{id}/excluir", adm(m.excluir))
	mux.HandleFunc("POST /wms/manutencao/sinal", adm(m.sinal))

	mux.HandleFunc("GET /wms/admin", adm(m.adminRaiz))
	mux.HandleFunc("GET /wms/admin/usuarios", adm(m.adminUsuarios))
	mux.HandleFunc("POST /wms/admin/usuarios", adm(m.adminUsuarioSalvar))
	mux.HandleFunc("POST /wms/admin/usuarios/remover", adm(m.adminUsuarioRemover))
	mux.HandleFunc("GET /wms/admin/permissoes", adm(m.adminPermissoes))
	mux.HandleFunc("POST /wms/admin/permissoes", adm(m.adminPermissoesSalvar))
	mux.HandleFunc("GET /wms/admin/listas", adm(m.adminListas))
	mux.HandleFunc("POST /wms/admin/listas", adm(m.adminListaAdicionar))
	mux.HandleFunc("POST /wms/admin/listas/{id}", adm(m.adminListaAtivar))
	mux.HandleFunc("GET /wms/admin/parametros", adm(m.adminParametros))
	mux.HandleFunc("POST /wms/admin/parametros", adm(m.adminParametrosSalvar))
	mux.HandleFunc("POST /wms/admin/manutencao", adm(m.adminManutencao))
	mux.HandleFunc("GET /wms/admin/log", adm(m.adminLog))
	mux.HandleFunc("GET /wms/admin/importar", adm(m.adminImportar))
	mux.HandleFunc("POST /wms/admin/importar", adm(m.adminImportarEnviar))
	h.AceitarArquivo("/wms/admin/importar")
	mux.HandleFunc("POST /wms/admin/backup", adm(m.adminBackup))
}

// ─────────────────────────────────────────────────────────────
//  PERFIL: quem é o usuário do Aslam dentro do WMS
// ─────────────────────────────────────────────────────────────

// perfil: cadastro do WMS para o usuário. O administrador do Aslam sem
// cadastro entra como ADMIN (para conseguir montar o cadastro); os demais
// só entram depois de cadastrados e ativos.
func (m *Modulo) perfil(ctx context.Context, u *store.User) (*wms.Perfil, error) {
	if u == nil || !u.Ativo {
		return nil, nil
	}
	cad, err := m.svc.B.Usuario(ctx, u.Login)
	if errors.Is(err, banco.ErrNaoEncontrado) {
		if u.IsAdmin() {
			return &wms.Perfil{Login: u.Login, Nome: u.Nome, Grupo: wms.GrupoAdmin, Ativo: true}, nil
		}
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !cad.Ativo {
		return nil, nil
	}
	return &wms.Perfil{Login: u.Login, Nome: u.Nome, Grupo: cad.Grupo, Unidade: cad.Unidade, Ativo: true, PodeCTe: cad.PodeCTe}, nil
}

type req struct {
	w   http.ResponseWriter
	r   *http.Request
	p   *wms.Perfil
	cid string // ID da aba, já validado pelo host
}

func (q *req) quem() ops.Quem { return ops.Quem{Perfil: q.p, ClientID: q.cid} }

type handler func(q *req)

func (m *Modulo) wms(fn handler, soAdmin bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, err := m.perfil(r.Context(), m.host.Usuario(r))
		if err != nil {
			m.host.Falha(w, r, err, http.StatusInternalServerError)
			return
		}
		if p == nil {
			m.host.Falha(w, r, web.MsgUsuario("Seu usuário não está cadastrado no WMS. Peça acesso ao administrador."), http.StatusForbidden)
			return
		}
		if soAdmin && !p.EhAdmin() {
			m.host.Falha(w, r, web.MsgUsuario("Área restrita ao administrador do WMS."), http.StatusForbidden)
			return
		}
		fn(&req{w: w, r: r, p: p, cid: m.host.ClientID(r)})
	}
}

// falha traduz os erros do WMS para a tela.
func (m *Modulo) falha(q *req, err error) {
	var e *wms.Erro
	switch {
	case errors.As(err, &e):
		m.host.Falha(q.w, q.r, web.MsgUsuario(e.Msg), http.StatusUnprocessableEntity)
	case errors.Is(err, banco.ErrNaoEncontrado):
		m.host.Falha(q.w, q.r, web.MsgUsuario("Carga não encontrada (pode ter sido excluída). Recarregue a tela."), http.StatusNotFound)
	default:
		m.host.Falha(q.w, q.r, err, http.StatusInternalServerError)
	}
}

// ─────────────────────────────────────────────────────────────
//  TEMPLATES: layout do Aslam + web/wms/templates
// ─────────────────────────────────────────────────────────────

var funcsWMS = template.FuncMap{
	"exibir": func(chave, v string) string {
		c, _ := wms.CampoPorChave(chave)
		return wms.Exibir(c, v)
	},
	"grupoNome": func(g string) string { return wms.GrupoNome[g] },
	"horas":     func(h float64) string { return domain.FormatNumberBR(h, 2) },
	"hm": func(h float64) string {
		min := int(h*60 + 0.5)
		return fmt.Sprintf("%dh%02d", min/60, min%60)
	},
	"listaNome": func(l string) string { return wms.ListasNomes[l] },
	"mul":       func(a, b int) int { return a * b },
}

func (m *Modulo) carregar() error {
	var fsys fs.FS = m.fsys
	if m.host.Dev() && m.host.WebDir() != "" {
		fsys = m.host.DirFS("wms")
	}
	layout, err := m.host.Layout()
	if err != nil {
		return err
	}
	base := template.New("base").Funcs(m.host.Funcs()).Funcs(funcsWMS)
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
		pages[strings.TrimSuffix(path.Base(p), ".html")] = t
	}
	m.mu.Lock()
	m.base, m.pages = base, pages
	m.mu.Unlock()
	return nil
}

const scriptWMS = "/static/wms/wms.js"

func (m *Modulo) pagina(q *req, page, titulo string, data any) {
	if m.host.Dev() {
		if err := m.carregar(); err != nil {
			m.host.Falha(q.w, q.r, err, http.StatusInternalServerError)
			return
		}
	}
	m.mu.RLock()
	t := m.pages[page]
	m.mu.RUnlock()
	if t == nil {
		m.host.Falha(q.w, q.r, fmt.Errorf("página inexistente: %s", page), http.StatusInternalServerError)
		return
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "layout.html", m.host.Dados(q.r, page, titulo, data, scriptWMS)); err != nil {
		m.host.Falha(q.w, q.r, err, http.StatusInternalServerError)
		return
	}
	q.w.Header().Set("Content-Type", "text/html; charset=utf-8")
	q.w.Header().Set("Cache-Control", "no-store")
	q.w.Write(buf.Bytes())
}

func (m *Modulo) fragmento(q *req, nome string, data any) {
	if m.host.Dev() {
		if err := m.carregar(); err != nil {
			m.host.Falha(q.w, q.r, err, http.StatusInternalServerError)
			return
		}
	}
	m.mu.RLock()
	t := m.base
	m.mu.RUnlock()
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, nome, m.host.Dados(q.r, "", "", data)); err != nil {
		m.host.Falha(q.w, q.r, err, http.StatusInternalServerError)
		return
	}
	q.w.Header().Set("Content-Type", "text/html; charset=utf-8")
	q.w.Header().Set("Cache-Control", "no-store")
	q.w.Write(buf.Bytes())
}

// aviso responde a uma gravação sem trocar HTML: só eventos e toast.
func (m *Modulo) aviso(q *req, msg, tipo string, extra map[string]any) {
	t := map[string]any{"toast": web.Toast(msg, tipo)}
	for k, v := range extra {
		t[k] = v
	}
	m.host.Avisos(q.w, t)
}

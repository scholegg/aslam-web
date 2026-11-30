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
	aslam     *store.Store // usuários (só leitura) e as notas do Faturamento das cargas (banco fiscal)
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
	// Tempo real só do que muda nas cargas (wms.db) e nas notas delas
	// (Faturamento e CTe, publicados por quem importa). Alterações no painel
	// principal não mexem mais nas linhas do WMS (26/11/2026): nenhuma
	// coluna da tela vem mais dele.
	svc.B.Assinar(m.hub.publicar)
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
	// Cadastros antigos viram níveis da grade (uma vez). A conclusão das
	// cargas com Saída e CTe está suspensa (notas.go).
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	m.migrarAcessos(ctx)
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
	mux.HandleFunc("GET /wms/imprimir", g(m.imprimir)) // a programação de carregamentos em PDF
	mux.HandleFunc("GET /wms/cargas/{id}", g(m.detalhe))
	mux.HandleFunc("GET /wms/cargas/{id}/linha", g(m.linhaAtual))
	mux.HandleFunc("POST /wms/cargas/{id}/campo", g(m.campoSalvar))
	mux.HandleFunc("POST /wms/cargas/{id}/apontar", g(m.apontar))
	mux.HandleFunc("GET /wms/cargas/{id}/transporte", g(m.transporteForm))
	mux.HandleFunc("POST /wms/cargas/{id}/transporte", g(m.transporteSalvar))
	mux.HandleFunc("GET /wms/cargas/{id}/locais/{seq}", g(m.localForm))
	mux.HandleFunc("POST /wms/cargas/{id}/locais", g(m.localSalvar))
	mux.HandleFunc("POST /wms/cargas/{id}/locais/{seq}/remover", g(m.localRemover))
	mux.HandleFunc("POST /wms/cargas/{id}/observacoes", g(m.observacaoSalvar))
	mux.HandleFunc("GET /wms/cargas/{id}/locais/{seq}/confirmar", g(m.localConfirmarForm))
	mux.HandleFunc("POST /wms/cargas/{id}/locais/{seq}/confirmar", g(m.localConfirmar))
	h.AceitarArquivo("/wms/faturamento")
	mux.HandleFunc("POST /wms/faturamento", g(m.faturamento))
	mux.HandleFunc("GET /wms/faturamento/resultado", g(m.faturamentoResultado))
	h.AceitarArquivo("/wms/cte")
	mux.HandleFunc("POST /wms/cte", g(m.cte))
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

// perfil: o usuário do Aslam dentro do WMS. O nível vem da grade de
// acessos (Administração → Usuários): Visualização é o grupo Consulta,
// Acesso total é ADMIN e Edição usa o grupo do cadastro do WMS (que define
// as colunas); unidade e "Pode inserir CTe" também vêm do cadastro.
func (m *Modulo) perfil(ctx context.Context, u *store.User) (*wms.Perfil, error) {
	if u == nil || !u.Ativo || !u.Pode("wms", store.Visualizacao) {
		return nil, nil
	}
	cad, err := m.svc.B.Usuario(ctx, u.Login)
	if errors.Is(err, banco.ErrNaoEncontrado) {
		cad, err = nil, nil
	}
	if err != nil {
		return nil, err
	}
	p := &wms.Perfil{Login: u.Login, Nome: u.Nome, Ativo: true, Grupo: wms.GrupoConsulta}
	if cad != nil {
		p.Unidade, p.PodeCTe = cad.Unidade, cad.PodeCTe
	}
	switch u.Nivel("wms") {
	case store.AcessoTotal:
		p.Grupo = wms.GrupoAdmin
	case store.Edicao:
		if cad != nil && cad.Grupo != wms.GrupoAdmin && wms.GrupoValido(cad.Grupo) {
			p.Grupo = cad.Grupo
		} else {
			p.SemGrupo = true // edição sem grupo no cadastro do WMS: consulta até definir
		}
	}
	return p, nil
}

// marcaAcessos: os cadastros antigos do WMS já viraram níveis da grade.
const marcaAcessos = "acessos_na_grade_do_aslam"

// migrarAcessos (uma vez): cada cadastro do WMS vira o nível da tela WMS na
// grade do Aslam, com o mesmo efeito de antes: inativo = sem acesso, ADMIN
// = acesso total, Consulta = visualização, os demais grupos = edição.
func (m *Modulo) migrarAcessos(ctx context.Context) {
	if m.svc.B.MarcaFeita(ctx, marcaAcessos) {
		return
	}
	cads, err := m.svc.B.Usuarios(ctx)
	if err != nil {
		m.host.Logf("WMS: níveis de acesso: %v", err)
		return
	}
	for _, c := range cads {
		u, err := m.aslam.UserByLogin(ctx, c.Login)
		if err != nil {
			continue
		}
		nivel := store.Edicao
		switch {
		case !c.Ativo:
			nivel = store.SemAcesso
		case c.Grupo == wms.GrupoAdmin:
			nivel = store.AcessoTotal
		case c.Grupo == wms.GrupoConsulta:
			nivel = store.Visualizacao
		}
		if err := m.aslam.DefinirNivel(ctx, store.Actor{Nome: "sistema"}, u.ID, "wms", nivel); err != nil {
			m.host.Logf("WMS: nível de acesso de %s: %v", c.Login, err)
			return
		}
	}
	if err := m.svc.B.Escrever(ctx, autorSistema, func(tx *banco.Tx) error { return tx.Marcar(marcaAcessos) }); err != nil {
		m.host.Logf("WMS: marca dos níveis de acesso: %v", err)
	}
}

// UsuarioExcluido: o usuário saiu do Aslam; o cadastro dele no WMS sai junto.
func (m *Modulo) UsuarioExcluido(ctx context.Context, login, por string) error {
	err := m.svc.B.Escrever(ctx, banco.Autor{Login: por, Nome: por}, func(tx *banco.Tx) error { return tx.RemoverUsuario(login) })
	if errors.Is(err, banco.ErrNaoEncontrado) {
		return nil
	}
	return err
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
			m.host.Falha(w, r, web.MsgUsuario("Seu usuário não tem acesso ao WMS. Peça acesso ao administrador."), http.StatusForbidden)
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

package web

import (
	"context"
	"html/template"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"

	"aslam/internal/store"
)

// ─────────────────────────────────────────────────────────────
//  MÓDULOS: áreas do site com banco e código próprios (o WMS em /wms).
//  Usam o mesmo login, sessão, CSRF, layout e CSS do Aslam; o resto
//  (rotas, templates, banco, tempo real) fica no pacote do módulo.
// ─────────────────────────────────────────────────────────────

// MenuItem: atalho de um módulo no menu do usuário.
type MenuItem struct {
	Href, Rotulo, Icone string
}

// Modulo registra suas rotas e diz se aparece no menu de um usuário.
type Modulo interface {
	Rotas(mux *http.ServeMux, h *Host)
	Menu(r *http.Request, u *store.User) *MenuItem
}

// AdicionarModulo inclui um módulo (antes de Handler).
func (s *Server) AdicionarModulo(m Modulo) { s.modulos = append(s.modulos, m) }

// DadosPagina é o envelope que o layout.html espera.
type DadosPagina = pageData

// Host é o que o servidor empresta aos módulos.
type Host struct{ s *Server }

// Logado: exige sessão válida (qualquer perfil) e confere o CSRF.
func (h *Host) Logado(next http.HandlerFunc) http.HandlerFunc { return h.s.logado(next) }

// AceitarArquivo libera o envio de arquivo (multipart) para uma rota POST do
// módulo. As demais rotas recusam multipart.
func (h *Host) AceitarArquivo(path string) { h.s.rotasArquivo[path] = true }

// Usuario da sessão.
func (h *Host) Usuario(r *http.Request) *store.User { return userOf(r) }

// UsuarioAtual relê a sessão no banco (para conexões longas, como o tempo
// real): nil quando ela foi encerrada, venceu ou o usuário foi desativado.
func (h *Host) UsuarioAtual(r *http.Request) *store.User { return h.s.usuarioAtual(r) }

// ReservarTempoReal ocupa uma vaga de conexão de tempo real, aberta na tela
// informada (o teto é o mesmo do Aslam, somando as duas telas); ok=false
// quando não há vaga. A tela entra na presença da tela de acessos.
func (h *Host) ReservarTempoReal(r *http.Request, tela string) (liberar func(), ok bool) {
	u := userOf(r)
	if u == nil {
		return nil, false
	}
	return h.s.reservarSSE(u.ID, telaValida(tela))
}

// ClientID: aba do navegador que fez a requisição.
func (h *Host) ClientID(r *http.Request) string { return clientID(r) }

// Funcs: as funções de template do Aslam (icon, dict, dateHM...).
func (h *Host) Funcs() template.FuncMap { return funcs }

// Layout: o texto de templates/layout.html (relido do disco no modo dev).
func (h *Host) Layout() (string, error) {
	var fsys fs.FS = h.s.views.fsys
	b, err := fs.ReadFile(fsys, "templates/layout.html")
	return string(b), err
}

// Dev: modo desenvolvimento (relê templates do disco).
func (h *Host) Dev() bool { return h.s.cfg.Dev }

// WebDir: pasta web/ do modo dev.
func (h *Host) WebDir() string { return h.s.cfg.WebDir }

// DirFS: sistema de arquivos de uma pasta sob web/ no modo dev.
func (h *Host) DirFS(sub string) fs.FS { return os.DirFS(filepath.Join(h.s.cfg.WebDir, sub)) }

// Dados monta o envelope de página, com scripts extras.
func (h *Host) Dados(r *http.Request, page, title string, data any, scripts ...string) DadosPagina {
	pd := h.s.pageData(r, page, title, data)
	pd.Scripts = scripts
	return pd
}

// Falha mostra o erro como as telas do Aslam (aviso ou texto).
func (h *Host) Falha(w http.ResponseWriter, r *http.Request, err error, status int) {
	h.s.fail(w, r, err, status)
}

// MsgUsuario: erro com mensagem pronta para a tela.
func MsgUsuario(msg string) error { return &userMsg{msg} }

// Avisos: dispara eventos no navegador (HX-Trigger), como o "toast".
func (h *Host) Avisos(w http.ResponseWriter, t map[string]any) { trigger(w, t) }

// Toast: mensagem curta no rodapé (tipo: "", success, warning, danger).
func Toast(msg, tipo string) any { return toast{Msg: msg, Type: tipo} }

// Avisar guarda uma mensagem (sucesso ou erro) para a próxima página, num
// cookie de vida curta: nunca na URL, onde um link forjado a exibiria.
func (h *Host) Avisar(w http.ResponseWriter, ok, erro string) { h.s.avisar(w, ok, erro) }

// LerAviso devolve (uma vez) a mensagem guardada por Avisar.
func (h *Host) LerAviso(w http.ResponseWriter, r *http.Request) (ok, erro string) {
	a := h.s.lerAviso(w, r)
	return a.Ok, a.Erro
}

// Logf grava no log do servidor.
func (h *Host) Logf(format string, a ...any) { h.s.log.Printf(format, a...) }

// ─────────────────────────────────────────────────────────────
//  COLUNAS EXTERNAS: dados de um módulo mostrados (e corrigidos pelo
//  administrador) em Administração → Dados completos, ligados às linhas do
//  painel pela AE. Ficam no banco do módulo: nada é copiado para o painel.
// ─────────────────────────────────────────────────────────────

// ColunaExterna: coluna de Dados completos que vem de um módulo. Não é
// coluna da planilha (não tem letra).
type ColunaExterna struct {
	Key    string // única entre os módulos (ex.: "wms_h_chegada")
	Header string
	Apos   string // campo da planilha depois do qual a coluna aparece
	Dica   string
	Tipo   string // data, num ou texto (ordem dos valores no filtro)
	Origem string // marca no lugar da letra da planilha (ex.: "WMS")
}

// EdicaoExterna: célula de coluna externa alterada em Dados completos.
type EdicaoExterna struct {
	ID    int64 // linha do painel (onde a tela aponta o erro)
	AE    string
	Key   string
	Valor string
	Orig  string // o que a tela mostrava (conflito)
}

// FonteExterna: módulo com colunas em Dados completos.
type FonteExterna interface {
	ColunasExternas() []ColunaExterna
	// ValoresExternos: AE (domain.AeKey) → coluna → texto exibido. A AE sem
	// registro no módulo fica fora do mapa (a célula não se edita).
	ValoresExternos(ctx context.Context, aes []string) (map[string]map[string]string, error)
	// GravarExternos confere todas as edições e, sem simular e sem erro,
	// grava; devolve quantas células mudaram. Erros por edição: índice em
	// eds → mensagem.
	GravarExternos(ctx context.Context, u *store.User, clientID string, eds []EdicaoExterna, simular bool) (int, map[int]string, error)
}

// ModuloComUsuarios: módulo com cadastro próprio por login (o WMS),
// avisado quando o usuário é excluído do Aslam.
type ModuloComUsuarios interface {
	UsuarioExcluido(ctx context.Context, login, por string) error
}

func (s *Server) fontesExternas() []FonteExterna {
	var out []FonteExterna
	for _, m := range s.modulos {
		if f, ok := m.(FonteExterna); ok {
			out = append(out, f)
		}
	}
	return out
}

func (s *Server) menu(r *http.Request, u *store.User) []MenuItem {
	if u == nil {
		return nil
	}
	var out []MenuItem
	for _, m := range s.modulos {
		if it := m.Menu(r, u); it != nil {
			out = append(out, *it)
		}
	}
	return out
}

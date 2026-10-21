package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"math"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"aslam/internal/domain"
	"aslam/internal/ops"
	"aslam/internal/store"
)

// views guarda os templates: um conjunto base (layout + parciais) e uma
// cópia dele por página.
type views struct {
	mu    sync.RWMutex
	dev   bool
	dir   string
	fsys  fs.FS
	base  *template.Template
	pages map[string]*template.Template
}

func newViews(webFS fs.FS, dev bool, dir string) (*views, error) {
	v := &views{dev: dev, dir: dir, fsys: webFS}
	if dev && dir != "" {
		v.fsys = os.DirFS(dir)
	}
	return v, v.load()
}

func (v *views) load() error {
	base := template.New("base").Funcs(funcs)
	parts, err := fs.Glob(v.fsys, "templates/partials/*.html")
	if err != nil {
		return err
	}
	parts = append([]string{"templates/layout.html"}, parts...)
	for _, p := range parts {
		b, err := fs.ReadFile(v.fsys, p)
		if err != nil {
			return err
		}
		if _, err := base.New(path.Base(p)).Parse(string(b)); err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
	}
	pagesFiles, err := fs.Glob(v.fsys, "templates/pages/*.html")
	if err != nil {
		return err
	}
	pages := map[string]*template.Template{}
	for _, p := range pagesFiles {
		b, err := fs.ReadFile(v.fsys, p)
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
	v.mu.Lock()
	v.base, v.pages = base, pages
	v.mu.Unlock()
	return nil
}

func (v *views) get(page string) (*template.Template, error) {
	if v.dev {
		if err := v.load(); err != nil {
			return nil, err
		}
	}
	v.mu.RLock()
	defer v.mu.RUnlock()
	if page == "" {
		return v.base, nil
	}
	t, ok := v.pages[page]
	if !ok {
		return nil, fmt.Errorf("página inexistente: %s", page)
	}
	return t, nil
}

// pageData é o envelope de toda página.
type pageData struct {
	Title   string
	Page    string
	User    *store.User
	CSRF    string
	AssetV  string
	Data    any
	Menu    []MenuItem // atalhos dos módulos (WMS) no menu do usuário
	Scripts []string   // scripts extras da página (módulos)
}

func (s *Server) pageData(r *http.Request, page, title string, data any) pageData {
	pd := pageData{Title: title, Page: page, AssetV: s.assetV, Data: data}
	if sess := sessionOf(r); sess != nil {
		pd.User, pd.CSRF = sess.User, sess.CSRF
		pd.Menu = s.menu(r, sess.User)
	}
	return pd
}

// page renderiza uma página completa (layout + conteúdo).
func (s *Server) page(w http.ResponseWriter, r *http.Request, page, title string, data any) {
	s.pageStatus(w, r, http.StatusOK, page, title, data)
}

// pageStatus é page com outro código HTTP (login recusado, erro de
// formulário). O código vai depois dos cabeçalhos: escrito antes, a
// resposta sai sem Content-Type e, com nosniff, o navegador mostra o HTML
// como texto.
func (s *Server) pageStatus(w http.ResponseWriter, r *http.Request, status int, page, title string, data any) {
	t, err := s.views.get(page)
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "layout.html", s.pageData(r, page, title, data)); err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	w.Write(buf.Bytes())
}

// fragment renderiza um template parcial (resposta do htmx).
func (s *Server) fragment(w http.ResponseWriter, r *http.Request, name string, data any) {
	t, err := s.views.get("")
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, name, s.pageData(r, "", "", data)); err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(buf.Bytes())
}

// ─────────────────────────────────────────────────────────────
//  AVISOS E EVENTOS (HX-Trigger)
// ─────────────────────────────────────────────────────────────

type triggers map[string]any

func trigger(w http.ResponseWriter, t triggers) {
	if len(t) == 0 {
		return
	}
	b, _ := json.Marshal(t)
	w.Header().Set("HX-Trigger", asciiJSON(b))
}

// asciiJSON escapa todo caractere não ASCII como \uXXXX. Cabeçalho HTTP não
// é UTF-8: o navegador lê os bytes como Latin-1 e "Observações" chegaria
// como "ObservaÃ§Ãµes". O JSON escapado é decodificado de volta pelo htmx.
func asciiJSON(b []byte) string {
	var sb strings.Builder
	for _, r := range string(b) {
		switch {
		case r < 0x80:
			sb.WriteRune(r)
		case r > 0xFFFF:
			r -= 0x10000
			fmt.Fprintf(&sb, `\u%04x\u%04x`, 0xD800+(r>>10), 0xDC00+(r&0x3FF))
		default:
			fmt.Fprintf(&sb, `\u%04x`, r)
		}
	}
	return sb.String()
}

type toast struct {
	Msg  string `json:"msg"`
	Type string `json:"type,omitempty"` // "", success, warning, danger
}

func toastOK(msg string) toast   { return toast{Msg: msg, Type: "success"} }
func toastWarn(msg string) toast { return toast{Msg: msg, Type: "warning"} }

// done responde a uma gravação: aviso, eventos e nenhuma troca de HTML.
func (s *Server) done(w http.ResponseWriter, t triggers) {
	w.Header().Set("HX-Reswap", "none")
	trigger(w, t)
	w.WriteHeader(http.StatusOK)
}

func errorCode() string { return strings.ToUpper(randomID(6))[:8] }

// userMessage: mensagem segura para a tela (ValidationException do C#).
func userMessage(err error) (string, bool) {
	var um *userMsg
	if errors.As(err, &um) {
		return um.msg, true
	}
	if ops.IsUserError(err) {
		return err.Error(), true
	}
	var me *store.MsgErro
	if errors.As(err, &me) {
		return me.Msg, true
	}
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, errNotFound) {
		return "Registro não encontrado. Recarregue o painel.", true
	}
	return "", false
}

// textoErro: mensagem para mostrar num formulário. Erro que não é de
// validação (SQLite, disco) não vai para a tela: vira código, e o detalhe
// fica no log.
func (s *Server) textoErro(r *http.Request, err error) string {
	if msg, ok := userMessage(err); ok {
		return msg
	}
	code := errorCode()
	s.log.Printf("ERRO [%s] %s %s: %v", code, r.Method, r.URL.Path, err)
	return "Não foi possível concluir a ação (código " + code + "). O detalhe técnico foi gravado no log."
}

// fail mostra o erro: mensagem de negócio inteira; qualquer outro vira
// mensagem genérica com código, e o detalhe vai só para o log.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error, status int) {
	msg, safe := userMessage(err)
	if !safe {
		code := errorCode()
		s.log.Printf("ERRO [%s] %s %s: %v", code, r.Method, r.URL.Path, err)
		msg = "Não foi possível concluir a ação (código " + code + "). O detalhe técnico foi gravado no log."
		if status < 500 {
			status = http.StatusInternalServerError
		}
	} else if status >= 500 || status == 0 {
		status = http.StatusUnprocessableEntity
	}
	if isHX(r) {
		w.Header().Set("HX-Reswap", "none")
		trigger(w, triggers{"toast": toast{Msg: msg, Type: "danger"}})
		w.WriteHeader(status)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	w.Write([]byte(msg))
}

// ─────────────────────────────────────────────────────────────
//  ARQUIVOS ESTÁTICOS
// ─────────────────────────────────────────────────────────────

func assetVersion(fsys fs.FS) string {
	h := sha256.New()
	var files []string
	fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, p)
		}
		return nil
	})
	sort.Strings(files)
	for _, f := range files {
		b, _ := fs.ReadFile(fsys, f)
		h.Write([]byte(f))
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil))[:10]
}

func (s *Server) staticHandler() http.Handler {
	var fsys fs.FS = s.static
	if s.cfg.Dev && s.cfg.WebDir != "" {
		fsys = os.DirFS(filepath.Join(s.cfg.WebDir, "static"))
	}
	fileServer := http.FileServer(http.FS(fsys))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Sem listagem de pastas: só arquivos.
		if r.URL.Path == "" || strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("v") == s.assetV && !s.cfg.Dev {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		if strings.HasSuffix(r.URL.Path, ".woff2") {
			w.Header().Set("Content-Type", "font/woff2")
		}
		fileServer.ServeHTTP(w, r)
	})
}

// ─────────────────────────────────────────────────────────────
//  FUNÇÕES DE TEMPLATE
// ─────────────────────────────────────────────────────────────

func derefF(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case *float64:
		if x == nil {
			return 0, false
		}
		return *x, true
	case int:
		return float64(x), true
	case *int:
		if x == nil {
			return 0, false
		}
		return float64(*x), true
	case int64:
		return float64(x), true
	}
	return 0, false
}

func derefT(v any) *time.Time {
	switch x := v.(type) {
	case *time.Time:
		return x
	case time.Time:
		if x.IsZero() {
			return nil
		}
		return &x
	}
	return nil
}

var funcs = template.FuncMap{
	"money": func(v any) string {
		if f, ok := derefF(v); ok {
			return domain.FmtCurrency(f)
		}
		return ""
	},
	"num": func(v any) string {
		if f, ok := derefF(v); ok {
			return domain.FmtInt(f)
		}
		return "0"
	},
	"dec": func(v any, casas int) string {
		if f, ok := derefF(v); ok {
			return domain.FormatNumberBR(f, casas)
		}
		return ""
	},
	"nivelNome": store.NomeNivel,
	// telasTour: nome e o que cada nível libera, por tela (apresentações).
	"telasTour": func() map[string]map[string]string {
		m := map[string]map[string]string{}
		for _, t := range store.Telas {
			m[t.Key] = map[string]string{"nome": t.Nome, "ajuda": t.Ajuda}
		}
		return m
	},
	"pct":       func(v float64) string { return domain.FmtPct(v) },
	"pesoKg":    func(v *float64) string { return domain.FmtPesoKg(v) },
	"dateFull":  func(v any) string { return domain.FmtDateFull(derefT(v)) },
	"dateShort": func(v any) string { return domain.FmtDate(derefT(v)) },
	"dateOnly":  func(v any) string { return domain.FmtDateOnly(derefT(v)) },
	"dateHM": func(v any) string {
		if t := derefT(v); t != nil {
			return domain.FmtDateHM(*t)
		}
		return ""
	},
	"dash":   domain.OrDash,
	"orDash": func(v string) string { return domain.OrDash(v) },
	"pad2": func(n int) string {
		if n < 10 {
			return fmt.Sprintf("0%d", n)
		}
		return fmt.Sprint(n)
	},
	"monthName":  domain.MonthName,
	"monthShort": func(m int) string { return domain.MonthsShortPtBR[(m+11)%12] },
	"add":        func(a, b int) int { return a + b },
	"sub":        func(a, b int) int { return a - b },
	"seq": func(n int) []int {
		out := make([]int, n)
		for i := range out {
			out[i] = i + 1
		}
		return out
	},
	// Sem funções que transformam texto em HTML/CSS/JS "confiável" (html,
	// attr, css, json): bastaria um {{html .Observacoes}} para abrir XSS.
	"jsonAttr": func(v any) string {
		b, _ := json.Marshal(v)
		return string(b)
	},
	"pctOf": func(a, b float64) string {
		if b == 0 {
			return ""
		}
		return domain.FmtPct(a / b * 100)
	},
	"width": func(a, b float64) template.CSS {
		if b <= 0 {
			return "width:0%"
		}
		return template.CSS(fmt.Sprintf("width:%.2f%%", math.Max(0, math.Min(100, a/b*100))))
	},
	"nl2br": func(s string) template.HTML {
		return template.HTML(strings.ReplaceAll(template.HTMLEscapeString(strings.TrimSpace(s)), "\n", "<br>"))
	},
	"contains": func(list []string, v string) bool {
		for _, x := range list {
			if x == v {
				return true
			}
		}
		return false
	},
	"dict": func(kv ...any) map[string]any {
		m := map[string]any{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[fmt.Sprint(kv[i])] = kv[i+1]
		}
		return m
	},
	"icon":  iconSVG,
	"strs":  func(a ...string) []string { return a },
	"lower": strings.ToLower,
	"split": strings.Split,
	"granLabel": func(g string) string {
		switch g {
		case "d":
			return "Diário"
		case "s":
			return "Semanal"
		case "m":
			return "Mensal"
		}
		return "S. embarque"
	},
}

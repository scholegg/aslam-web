// Package web é a interface HTTP: páginas renderizadas no servidor e
// fragmentos para o htmx. As regras de negócio ficam em domain/ops; aqui
// só entra montagem de tela, sessão e segurança.
package web

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"aslam/internal/clientes"
	"aslam/internal/danfe"
	"aslam/internal/rastreio"
	"aslam/internal/store"
)

// Config são as opções do servidor.
type Config struct {
	Addr          string
	CookieSecure  bool
	SessionTTL    time.Duration
	Dev           bool   // relê templates do disco a cada requisição
	WebDir        string // usado em Dev
	MaxUploadMB   int64
	TrustedProxy  bool   // aceita o IP informado pelo proxy (Caddy, Nginx, Fly.io)
	IPHeader      string // cabeçalho com o IP do cliente posto pelo proxy (Fly-Client-IP no Fly.io)
	BackupDir     string
	PublicBaseURL string
}

// Server junta dependências e rotas.
type Server struct {
	cfg     Config
	st      *store.Store
	views   *views
	hub     *Hub
	pdf     *danfe.Extractor
	uploads *uploadCache
	limiter *loginLimiter
	static  fs.FS
	assetV  string
	log     *log.Logger
	modulos []Modulo
	cli     *clientes.Banco        // Administração → Clientes (clientes.db)
	ras     *rastreio.Banco        // km percorrido das AEs (rastreio.db)
	ot      rastreio.FonteSituacao // OpenTech, para o Relatório de Km (nil: sem credenciais)

	backupMu     sync.Mutex      // uma cópia do banco por vez
	danfeMu      sync.Mutex      // um lote de DANFEs por vez
	rotasArquivo map[string]bool // rotas que recebem arquivo (multipart)
	sse          contSSE         // conexões de tempo real abertas (Aslam e módulos)
}

// New monta o servidor. webFS contém templates/ e static/.
func New(cfg Config, st *store.Store, webFS fs.FS, logger *log.Logger) (*Server, error) {
	if cfg.SessionTTL == 0 {
		cfg.SessionTTL = 12 * time.Hour
	}
	if cfg.MaxUploadMB == 0 {
		cfg.MaxUploadMB = 50
	}
	staticFS, err := fs.Sub(webFS, "static")
	if err != nil {
		return nil, err
	}
	s := &Server{
		cfg:     cfg,
		st:      st,
		hub:     NewHub(),
		pdf:     danfe.NewExtractor(),
		uploads: newUploadCache(30 * time.Minute),
		limiter: newLoginLimiter(),
		rotasArquivo: map[string]bool{
			"/importar/csv": true, "/importar/danfe": true, "/admin/migracao": true, "/admin/clientes/importar": true,
		},
		static: staticFS,
		assetV: assetVersion(staticFS),
		log:    logger,
	}
	s.views, err = newViews(webFS, cfg.Dev, cfg.WebDir)
	if err != nil {
		return nil, err
	}
	st.Subscribe(s.hub.Publish)
	return s, nil
}

// Close libera recursos (PDFium).
func (s *Server) Close() { s.pdf.Close() }

// Handler devolve o roteador com os middlewares.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.Handle("GET /static/", http.StripPrefix("/static/", s.staticHandler()))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })

	mux.HandleFunc("GET /entrar", s.handleLoginPage)
	mux.HandleFunc("POST /entrar", s.handleLogin)
	mux.HandleFunc("GET /primeiro-acesso", s.handlePrimeiroAcessoPage)
	mux.HandleFunc("POST /primeiro-acesso", s.handlePrimeiroAcesso)
	mux.HandleFunc("POST /sair", s.logado(s.handleLogout))
	mux.HandleFunc("GET /senha", s.authAllowPwd(s.handlePasswordPage))
	mux.HandleFunc("POST /senha", s.authAllowPwd(s.handlePassword))

	// Painel
	const (
		ver    = store.Visualizacao
		editar = store.Edicao
		total  = store.AcessoTotal
	)
	mux.HandleFunc("GET /{$}", s.tela("painel", ver, s.handlePainel))
	mux.HandleFunc("GET /painel/conteudo", s.tela("painel", ver, s.handlePainelConteudo))
	mux.HandleFunc("GET /painel/alertas", s.tela("painel", ver, s.handleAlertas))
	mux.HandleFunc("GET /competencias", s.tela("painel", ver, s.handleMeses))
	mux.HandleFunc("GET /eventos", s.logado(s.handleEventos))
	mux.HandleFunc("POST /apresentacoes", s.logado(s.handleApresentacoes))

	// Painéis de edição
	mux.HandleFunc("GET /viagens/{id}/datas", s.tela("painel", ver, s.handleDatas))
	mux.HandleFunc("POST /viagens/{id}/datas", s.tela("painel", editar, s.handleDatasSalvar))
	mux.HandleFunc("GET /viagens/{id}/info", s.tela("painel", ver, s.handleInfo))
	mux.HandleFunc("POST /viagens/{id}/info", s.tela("painel", editar, s.handleInfoSalvar))
	mux.HandleFunc("GET /viagens/{id}/devolucao", s.tela("painel", ver, s.handleDevolucao))
	mux.HandleFunc("POST /viagens/{id}/devolucao", s.tela("painel", editar, s.handleDevolucaoSalvar))
	mux.HandleFunc("GET /viagens/{id}/descarga", s.tela("painel", ver, s.handleDescarga))
	mux.HandleFunc("POST /viagens/{id}/descarga", s.tela("painel", editar, s.handleDescargaSalvar))
	mux.HandleFunc("GET /viagens/{id}/calculadora", s.tela("painel", ver, s.handleCalc))
	mux.HandleFunc("POST /viagens/{id}/calculadora", s.tela("painel", editar, s.handleCalcSalvar))

	// Importações e exportação
	mux.HandleFunc("POST /importar/csv", s.tela("painel", total, s.handleCSVUpload))
	mux.HandleFunc("POST /importar/csv/confirmar", s.tela("painel", total, s.handleCSVConfirm))
	mux.HandleFunc("POST /importar/csv/cancelar", s.tela("painel", total, s.handleCSVCancel))
	mux.HandleFunc("POST /importar/danfe", s.tela("painel", total, s.handleDanfe))
	mux.HandleFunc("GET /exportar", s.tela("admin_dados", ver, s.handleExport)) // botão em Administração → Dados completos

	// Relatórios
	mux.HandleFunc("GET /relatorios", s.tela("relatorios", ver, s.handleRelatorios))

	// Mapa de Entregas (administrador e perfis de visualização)
	mux.HandleFunc("GET /mapa", s.tela("mapa", ver, s.handleMapa))
	mux.HandleFunc("POST /mapa/relatorio-km", s.tela("mapa_relatorio", ver, s.handleRelatorioKm)) // POST: grava o relatório (com CSRF)
	mux.HandleFunc("GET /mapa/admin", s.tela("admin_usuarios", total, s.handleMapaAdmin))         // só os administradores do sistema
	mux.HandleFunc("POST /mapa/admin", s.tela("admin_usuarios", total, s.handleMapaAdminSalvar))

	// Administração
	mux.HandleFunc("GET /admin/{$}", s.logado(s.handleAdminRaiz))
	mux.HandleFunc("GET /admin/usuarios", s.tela("admin_usuarios", ver, s.handleUsuarios))
	mux.HandleFunc("POST /admin/usuarios", s.tela("admin_usuarios", total, s.handleUsuarioCriar))
	mux.HandleFunc("POST /admin/usuarios/{id}", s.tela("admin_usuarios", total, s.handleUsuarioAlterar))
	mux.HandleFunc("POST /admin/usuarios/{id}/senha", s.tela("admin_usuarios", total, s.handleUsuarioSenha))
	mux.HandleFunc("POST /admin/usuarios/{id}/excluir", s.tela("admin_usuarios", total, s.handleUsuarioExcluir))
	mux.HandleFunc("GET /admin/parametros", s.tela("admin_parametros", ver, s.handleParametros))
	mux.HandleFunc("POST /admin/parametros", s.tela("admin_parametros", total, s.handleParametroCriar))
	mux.HandleFunc("POST /admin/parametros/{id}/remover", s.tela("admin_parametros", total, s.handleParametroRemover))
	mux.HandleFunc("GET /admin/acessos", s.tela("admin_acessos", ver, s.handleAcessos))
	mux.HandleFunc("GET /admin/auditoria", s.tela("admin_auditoria", ver, s.handleAuditoria))
	mux.HandleFunc("GET /admin/dados", s.tela("admin_dados", ver, s.handleDados))
	mux.HandleFunc("POST /admin/dados/gravar", s.tela("admin_dados", editar, s.handleDadosGravar))
	mux.HandleFunc("GET /admin/fiscais", s.tela("admin_fiscais", ver, s.handleFiscais))
	mux.HandleFunc("POST /admin/fiscais/gravar", s.tela("admin_fiscais", editar, s.handleFiscaisGravar))
	mux.HandleFunc("GET /admin/clientes", s.tela("admin_clientes", ver, s.handleClientes))
	mux.HandleFunc("GET /admin/clientes/tabela", s.tela("admin_clientes", ver, s.handleClientesTabela))
	mux.HandleFunc("POST /admin/clientes/importar", s.tela("admin_clientes", total, s.handleClientesImportar))
	mux.HandleFunc("GET /admin/clientes/editar", s.tela("admin_clientes", total, s.handleClientesEditar))
	mux.HandleFunc("GET /admin/clientes/pedidos", s.tela("admin_clientes", total, s.handleClientesPedidos))
	mux.HandleFunc("POST /admin/clientes/gravar", s.tela("admin_clientes", total, s.handleClientesGravar))
	mux.HandleFunc("GET /admin/migracao", s.tela("admin_migracao", ver, s.handleMigracao))
	mux.HandleFunc("POST /admin/migracao", s.tela("admin_migracao", total, s.handleMigracaoEnviar))
	mux.HandleFunc("POST /admin/backup", s.tela("admin_backup", total, s.handleBackup)) // POST: com CSRF, nenhum site de fora dispara a cópia

	// Módulos (WMS): rotas próprias, atrás dos mesmos middlewares.
	for _, m := range s.modulos {
		m.Rotas(mux, &Host{s})
	}

	return s.recoverer(s.securityHeaders(s.originCheck(gzipMiddleware(mux))))
}

// ─────────────────────────────────────────────────────────────
//  MIDDLEWARES
// ─────────────────────────────────────────────────────────────

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				if rec == http.ErrAbortHandler {
					panic(rec)
				}
				code := errorCode()
				s.log.Printf("PANIC [%s] %s %s: %v\n%s", code, r.Method, r.URL.Path, rec, debug.Stack())
				http.Error(w, "Erro interno (código "+code+").", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// CSP estrita: só scripts do próprio host, sem eval e sem script inline.
// style-src 'unsafe-inline' cobre os atributos style dos gráficos (larguras
// de barra, posições de ponto), que são calculados no servidor.
const csp = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; " +
	"font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		if s.cfg.CookieSecure {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

// originCheck recusa POST vindo de outra origem (defesa extra ao CSRF; é a
// única defesa do login e do primeiro acesso, que não têm sessão). Confere
// o Sec-Fetch-Site e também o Origin, para navegadores sem o primeiro.
func (s *Server) originCheck(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if sfs := r.Header.Get("Sec-Fetch-Site"); sfs != "" && sfs != "same-origin" && sfs != "none" {
				http.Error(w, "Origem não permitida.", http.StatusForbidden)
				return
			}
			if o := r.Header.Get("Origin"); o != "" && o != "null" {
				if u, err := url.Parse(o); err != nil || !strings.EqualFold(u.Host, r.Host) {
					http.Error(w, "Origem não permitida.", http.StatusForbidden)
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

type gzipWriter struct {
	http.ResponseWriter
	gz          *gzip.Writer
	wroteHeader bool
	skip        bool
}

var gzPool = sync.Pool{New: func() any { w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed); return w }}

func (g *gzipWriter) WriteHeader(code int) {
	if g.wroteHeader {
		return
	}
	g.wroteHeader = true
	h := g.Header()
	ct := h.Get("Content-Type")
	if h.Get("Content-Encoding") != "" || code == http.StatusNoContent || code == http.StatusNotModified ||
		strings.HasPrefix(ct, "text/event-stream") || strings.Contains(ct, "spreadsheetml") || strings.HasPrefix(ct, "font/") ||
		strings.HasPrefix(ct, "application/octet-stream") {
		g.skip = true
	} else {
		h.Set("Content-Encoding", "gzip")
		h.Add("Vary", "Accept-Encoding")
		h.Del("Content-Length")
	}
	g.ResponseWriter.WriteHeader(code)
}

func (g *gzipWriter) Write(b []byte) (int, error) {
	if !g.wroteHeader {
		if g.Header().Get("Content-Type") == "" {
			g.Header().Set("Content-Type", http.DetectContentType(b))
		}
		g.WriteHeader(http.StatusOK)
	}
	if g.skip {
		return g.ResponseWriter.Write(b)
	}
	if g.gz == nil {
		g.gz = gzPool.Get().(*gzip.Writer)
		g.gz.Reset(g.ResponseWriter)
	}
	return g.gz.Write(b)
}

func (g *gzipWriter) Flush() {
	if g.gz != nil {
		g.gz.Flush()
	}
	if f, ok := g.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (g *gzipWriter) close() {
	if g.gz != nil {
		g.gz.Close()
		gzPool.Put(g.gz)
	}
}

func gzipMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") || strings.HasSuffix(r.URL.Path, "/eventos") {
			next.ServeHTTP(w, r)
			return
		}
		gw := &gzipWriter{ResponseWriter: w}
		defer gw.close()
		next.ServeHTTP(gw, r)
	})
}

// ─────────────────────────────────────────────────────────────
//  UPLOADS PENDENTES (CSV entre a prévia e a confirmação)
// ─────────────────────────────────────────────────────────────

type upload struct {
	userID  int64
	name    string
	data    []byte
	expires time.Time
}

type uploadCache struct {
	mu  sync.Mutex
	ttl time.Duration
	m   map[string]*upload
}

func newUploadCache(ttl time.Duration) *uploadCache {
	return &uploadCache{ttl: ttl, m: map[string]*upload{}}
}

// maxUploadsPendentes: soma dos CSVs guardados entre a prévia e a
// confirmação (todos os usuários). Acima disso, a prévia nova é recusada.
const maxUploadsPendentes = 150 << 20

func (c *uploadCache) put(userID int64, name string, data []byte) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	total := 0
	for k, u := range c.m {
		if now.After(u.expires) || u.userID == userID {
			delete(c.m, k) // uma importação pendente por usuário, como no C#
			continue
		}
		total += len(u.data)
	}
	if total+len(data) > maxUploadsPendentes {
		return "", &userMsg{"Há importações demais aguardando confirmação no servidor. Tente de novo em alguns minutos."}
	}
	tok := randomID(18)
	c.m[tok] = &upload{userID: userID, name: name, data: data, expires: now.Add(c.ttl)}
	return tok, nil
}

func (c *uploadCache) take(userID int64, tok string) (*upload, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	u, ok := c.m[tok]
	if ok && time.Now().After(u.expires) {
		delete(c.m, tok) // vencido: sai já, não espera a próxima prévia
		return nil, false
	}
	if !ok || u.userID != userID {
		return nil, false
	}
	delete(c.m, tok)
	return u, true
}

func (c *uploadCache) drop(userID int64, tok string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if u, ok := c.m[tok]; ok && u.userID == userID {
		delete(c.m, tok)
	}
}

// ListenAndServe sobe o servidor e encerra com graça quando ctx termina.
func (s *Server) ListenAndServe(ctx context.Context) error {
	srv := &http.Server{
		Addr:              s.cfg.Addr,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       10 * time.Minute, // uploads grandes de DANFE
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    1 << 20,
	}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()
	s.log.Printf("Aslam ouvindo em %s", s.cfg.Addr)
	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		s.hub.CloseAll()
		shut, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return srv.Shutdown(shut)
	}
}

func (s *Server) logf(format string, a ...any) { s.log.Printf(format, a...) }

var _ = fmt.Sprintf

package web

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"aslam/internal/domain"
	"aslam/internal/store"
)

const sessionCookie = "aslam_sessao"

// cookieSessao: em HTTPS o cookie leva o prefixo __Host-, que o navegador só
// aceita com Secure, Path=/ e sem Domain. Assim um subdomínio vizinho (outro
// site em *.suaempresa.com.br) não consegue plantar ou sobrepor a sessão.
func (s *Server) cookieSessao() string {
	if s.cfg.CookieSecure {
		return "__Host-" + sessionCookie
	}
	return sessionCookie
}

type ctxKey int

const (
	keySession ctxKey = iota
	keyToken
)

func randomID(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func sessionOf(r *http.Request) *store.Session {
	s, _ := r.Context().Value(keySession).(*store.Session)
	return s
}

func userOf(r *http.Request) *store.User {
	if s := sessionOf(r); s != nil {
		return s.User
	}
	return nil
}

// actorOf: autor das alterações, com o ID da aba do navegador.
func actorOf(r *http.Request) store.Actor {
	a := userOf(r).Actor()
	a.ClientID = clientID(r)
	return a
}

// clientID: o ID da aba (gerado pelo app.js) só passa se tiver a forma
// esperada. Ele volta a todas as abas no tempo real: sem o filtro, um valor
// de megabytes seria copiado para cada conexão aberta.
func clientID(r *http.Request) string { return AbaValida(r.Header.Get("X-Client-Id")) }

// AbaValida devolve o ID de aba se ele tiver a forma esperada (até 64
// letras, dígitos, "-", "_" ou "."), ou vazio.
func AbaValida(v string) string {
	if len(v) == 0 || len(v) > 64 {
		return ""
	}
	for _, c := range v {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
			return ""
		}
	}
	return v
}

func isHX(r *http.Request) bool { return r.Header.Get("HX-Request") == "true" }

func (s *Server) loadSession(r *http.Request) (*store.Session, string) {
	c, err := r.Cookie(s.cookieSessao())
	if err != nil || c.Value == "" {
		return nil, ""
	}
	sess, err := s.st.SessionByToken(r.Context(), c.Value)
	if err != nil {
		return nil, ""
	}
	return sess, c.Value
}

func (s *Server) redirectLogin(w http.ResponseWriter, r *http.Request) {
	dest := "/entrar"
	if r.Method == http.MethodGet && !isHX(r) && r.URL.Path != "/" {
		dest += "?volta=" + url.QueryEscape(r.URL.RequestURI())
	}
	if isHX(r) {
		w.Header().Set("HX-Redirect", dest)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	http.Redirect(w, r, dest, http.StatusSeeOther)
}

func (s *Server) checkCSRF(r *http.Request, sess *store.Session) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	tok := r.Header.Get("X-CSRF-Token")
	if tok == "" {
		// Upload multipart sem htmx: o token vem na URL, para não ler o corpo
		// inteiro antes do limite de tamanho do handler.
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
			tok = r.URL.Query().Get("csrf")
		} else {
			tok = r.PostFormValue("csrf")
		}
	}
	return tok != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(sess.CSRF)) == 1
}

// maxFormulario: corpo de um POST de formulário (sem arquivo).
const maxFormulario = 1 << 20

// acesso: o que a rota exige — um nível numa tela (store.Telas), ou só
// estar logado (tela vazia).
type acesso struct {
	tela  string
	nivel int
}

var acessoLogado = acesso{}

func (a acesso) permite(u *store.User) bool { return a.tela == "" || u.Pode(a.tela, a.nivel) }

func (a acesso) recusa() string {
	t, _ := store.TelaPorKey(a.tela)
	if a.nivel <= store.Visualizacao {
		return "Seu usuário não tem acesso a " + t.Nome + ". Peça a liberação ao administrador."
	}
	return "Seu usuário não tem " + strings.ToLower(store.NomeNivel(a.nivel)) + " em " + t.Nome + ". Peça a liberação ao administrador."
}

func (s *Server) authWith(next http.HandlerFunc, a acesso, allowPwdChange bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess, tok := s.loadSession(r)
		if sess == nil {
			s.redirectLogin(w, r)
			return
		}
		// Formulário comum tem poucos KB: o teto vale antes de ler o corpo
		// (a conferência do CSRF já o lê). Arquivo (multipart) só nas rotas
		// de upload, que têm limite próprio; nas outras, um campo de texto
		// enviado como multipart passaria de 40 MB.
		if ct := r.Header.Get("Content-Type"); strings.HasPrefix(ct, "application/x-www-form-urlencoded") {
			r.Body = http.MaxBytesReader(w, r.Body, maxFormulario)
		} else if strings.HasPrefix(ct, "multipart/") && !s.rotasArquivo[r.URL.Path] {
			s.fail(w, r, &userMsg{"Envio de arquivo não aceito aqui."}, http.StatusUnsupportedMediaType)
			return
		}
		if !s.checkCSRF(r, sess) {
			s.fail(w, r, &userMsg{"Sessão expirada ou formulário inválido. Recarregue a página."}, http.StatusForbidden)
			return
		}
		if sess.User.TrocarSenha && !allowPwdChange {
			if isHX(r) {
				w.Header().Set("HX-Redirect", "/senha")
				return
			}
			http.Redirect(w, r, "/senha", http.StatusSeeOther)
			return
		}
		if !a.permite(sess.User) {
			// Página sem acesso (o "/" depois do login, por exemplo): segue
			// para a primeira tela liberada.
			if ini := sess.User.Inicio(); ini != "" && ini != r.URL.Path && r.Method == http.MethodGet && !isHX(r) {
				http.Redirect(w, r, ini, http.StatusSeeOther)
				return
			}
			msg := a.recusa()
			if sess.User.Inicio() == "" {
				msg = "Nenhuma tela está liberada para o seu usuário. Peça a liberação ao administrador."
			}
			s.fail(w, r, &userMsg{msg}, http.StatusForbidden)
			return
		}
		ctx := context.WithValue(r.Context(), keySession, sess)
		ctx = context.WithValue(ctx, keyToken, tok)
		r2 := r.WithContext(ctx)
		next(w, r2)
		// Upload acima de 32 MB vai para arquivos temporários. O servidor só
		// apaga os da requisição original, e o handler leu numa cópia: sem
		// isto, cada envio grande ficava no disco até reiniciar.
		if r2.MultipartForm != nil {
			r2.MultipartForm.RemoveAll()
		}
	}
}

// tela: exige o nível na tela (store.Telas).
func (s *Server) tela(t string, nivel int, next http.HandlerFunc) http.HandlerFunc {
	if _, ok := store.TelaPorKey(t); !ok {
		panic("tela desconhecida: " + t)
	}
	return s.authWith(next, acesso{tela: t, nivel: nivel}, false)
}
func (s *Server) logado(next http.HandlerFunc) http.HandlerFunc {
	return s.authWith(next, acessoLogado, false)
}
func (s *Server) authAllowPwd(next http.HandlerFunc) http.HandlerFunc {
	return s.authWith(next, acessoLogado, true)
}

// ─────────────────────────────────────────────────────────────
//  LIMITE DE TENTATIVAS DE LOGIN
// ─────────────────────────────────────────────────────────────

type loginLimiter struct {
	mu    sync.Mutex
	m     map[string][]time.Time
	limpo time.Time // última varredura das chaves vencidas
}

func newLoginLimiter() *loginLimiter { return &loginLimiter{m: map[string][]time.Time{}} }

const (
	loginWindow     = 15 * time.Minute
	loginMaxFails   = 5  // por login + IP (o mesmo número do bloqueio do usuário no banco)
	loginMaxFailsIP = 40 // por IP (vários usuários atrás do mesmo NAT)
)

func (l *loginLimiter) blocked(key string, max int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	cut := time.Now().Add(-loginWindow)
	keep := l.m[key][:0]
	for _, t := range l.m[key] {
		if t.After(cut) {
			keep = append(keep, t)
		}
	}
	if len(keep) == 0 {
		delete(l.m, key)
		return false
	}
	l.m[key] = keep
	return len(keep) >= max
}

func (l *loginLimiter) fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	l.m[key] = append(l.m[key], now)
	// Logins inventados aos milhares fariam o mapa crescer sem fim: de
	// minuto em minuto saem as chaves sem falha recente.
	if now.Sub(l.limpo) > time.Minute {
		l.limpo = now
		cut := now.Add(-loginWindow)
		for k, ts := range l.m {
			if len(ts) == 0 || !ts[len(ts)-1].After(cut) {
				delete(l.m, k)
			}
		}
	}
}

// liberarLogin apaga as falhas do login em todos os IPs (login + IP e o
// cadastro com o código de convite): quando o gestor libera o login, gera
// um código ou redefine a senha, o limite da memória não segura o usuário
// depois do bloqueio do banco já desfeito.
func (l *loginLimiter) liberarLogin(login string) {
	suf := "|" + strings.ToLower(truncar(strings.TrimSpace(login), 100))
	l.mu.Lock()
	for k := range l.m {
		if strings.HasSuffix(k, suf) {
			delete(l.m, k)
		}
	}
	l.mu.Unlock()
}

func (l *loginLimiter) reset(key string) {
	l.mu.Lock()
	delete(l.m, key)
	l.mu.Unlock()
}

func (s *Server) clientIP(r *http.Request) string {
	if s.cfg.TrustedProxy {
		if s.cfg.IPHeader != "" {
			if ip := strings.TrimSpace(r.Header.Get(s.cfg.IPHeader)); ip != "" {
				return ip
			}
		}
		// Só o último item foi posto pelo proxy; os anteriores vêm do
		// cliente e serviriam para driblar o limite de tentativas de login.
		if xf := r.Header.Get("X-Forwarded-For"); xf != "" {
			parts := strings.Split(xf, ",")
			return strings.TrimSpace(parts[len(parts)-1])
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// ─────────────────────────────────────────────────────────────
//  HANDLERS
// ─────────────────────────────────────────────────────────────

type loginPage struct {
	Erro   string
	Login  string
	Volta  string
	Aviso  string
	SemUso bool
}

// safeReturn aceita só um caminho deste site para voltar depois do login.
// O navegador apaga TAB e quebra de linha da URL: "/\t/evil.example" viraria
// "//evil.example" (outro site); por isso qualquer caractere de controle,
// barra invertida ou URL com esquema/host é recusada.
func safeReturn(v string) string {
	if v == "" || !strings.HasPrefix(v, "/") || strings.HasPrefix(v, "//") || strings.ContainsAny(v, "\\") ||
		strings.ContainsFunc(v, unicode.IsControl) {
		return "/"
	}
	u, err := url.Parse(v)
	if err != nil || u.Scheme != "" || u.Host != "" || u.Opaque != "" || !strings.HasPrefix(u.Path, "/") || strings.HasPrefix(u.Path, "//") {
		return "/"
	}
	return u.RequestURI()
}

func (s *Server) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	if sess, _ := s.loadSession(r); sess != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	p := loginPage{Volta: safeReturn(r.URL.Query().Get("volta"))}
	if n, _ := s.st.CountUsers(r.Context()); n == 0 {
		p.SemUso = true
	}
	s.page(w, r, "login", "Entrar", p)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	login := strings.TrimSpace(r.FormValue("login"))
	senha := r.FormValue("senha")
	volta := safeReturn(r.FormValue("volta"))
	p := loginPage{Login: login, Volta: volta}

	key := s.clientIP(r) + "|" + strings.ToLower(truncar(login, 100))
	if s.limiter.blocked(key, loginMaxFails) || s.limiter.blocked(s.clientIP(r)+"|*", loginMaxFailsIP) {
		p.Erro = "Muitas tentativas. Aguarde 15 minutos e tente de novo."
		s.pageStatus(w, r, http.StatusTooManyRequests, "login", "Entrar", p)
		return
	}
	u, err := s.st.Entrar(r.Context(), login, senha, s.clientIP(r))
	var bloq *store.LoginBloqueado
	if errors.As(err, &bloq) {
		// Senhas erradas demais para o usuário (de qualquer IP): bloqueio
		// gravado no banco, que o gestor de usuários pode liberar antes.
		s.limiter.fail(key)
		s.limiter.fail(s.clientIP(r) + "|*")
		p.Erro = "Muitas senhas erradas para este usuário: o login está bloqueado até as " + bloq.Ate.In(domain.Loc).Format("15:04") +
			". Aguarde ou peça ao administrador para liberar."
		s.pageStatus(w, r, http.StatusTooManyRequests, "login", "Entrar", p)
		return
	}
	if errors.Is(err, store.ErrCredenciais) {
		s.limiter.fail(key)
		s.limiter.fail(s.clientIP(r) + "|*")
		p.Erro = store.ErrCredenciais.Error()
		s.pageStatus(w, r, http.StatusUnauthorized, "login", "Entrar", p)
		return
	}
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	s.limiter.reset(key)
	s.startSession(w, r, u, volta)
}

// startSession abre a sessão, grava o cookie e segue para a página pedida
// (ou para a troca de senha obrigatória).
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, u *store.User, volta string) {
	tok, err := s.st.CreateSession(r.Context(), u, s.cfg.SessionTTL, s.clientIP(r), r.UserAgent())
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: s.cookieSessao(), Value: tok, Path: "/", HttpOnly: true, Secure: s.cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode, MaxAge: int(s.cfg.SessionTTL.Seconds()),
	})
	if s.cfg.CookieSecure {
		// Apaga o cookie sem prefixo das versões anteriores.
		http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	}
	if u.TrocarSenha {
		volta = "/senha"
	}
	http.Redirect(w, r, volta, http.StatusSeeOther)
}

// ── Cadastro da senha com o código de convite ──
//
// Primeiro acesso ou senha esquecida: o usuário digita o login, o código de
// convite que o gestor de usuários gerou para ele e a senha nova (duas
// vezes). Antes de 01/12/2026, bastava o login de um usuário sem senha (e a
// tela mostrava o nome dele). Nada aqui diz se o login existe.

type primeiroAcessoPage struct {
	Login, Codigo, Volta, Erro string
}

func (s *Server) handlePrimeiroAcessoPage(w http.ResponseWriter, r *http.Request) {
	if sess, _ := s.loadSession(r); sess != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.page(w, r, "primeiro_acesso", "Cadastrar senha", primeiroAcessoPage{Volta: safeReturn(r.URL.Query().Get("volta"))})
}

func (s *Server) handlePrimeiroAcesso(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	login := strings.TrimSpace(r.FormValue("login"))
	codigo := truncar(strings.TrimSpace(r.FormValue("codigo")), 40)
	senha, conf := r.FormValue("senha"), r.FormValue("confirmacao")
	p := primeiroAcessoPage{Login: login, Codigo: codigo, Volta: safeReturn(r.FormValue("volta"))}
	responder := func(status int, msg string) {
		p.Erro = msg
		s.pageStatus(w, r, status, "primeiro_acesso", "Cadastrar senha", p)
	}
	ipKey := s.clientIP(r) + "|*"
	key := "convite|" + s.clientIP(r) + "|" + strings.ToLower(truncar(login, 100))
	if s.limiter.blocked(key, loginMaxFails) || s.limiter.blocked(ipKey, loginMaxFailsIP) {
		responder(http.StatusTooManyRequests, "Muitas tentativas. Aguarde 15 minutos e tente de novo.")
		return
	}
	switch {
	case login == "" || codigo == "":
		responder(http.StatusUnprocessableEntity, "Informe o usuário e o código de convite.")
		return
	case senha != conf:
		responder(http.StatusUnprocessableEntity, "As senhas não conferem.")
		return
	case store.ValidatePassword(senha) != nil:
		responder(http.StatusUnprocessableEntity, frase(store.ValidatePassword(senha).Error())+".")
		return
	}
	u, err := s.st.UsarConvite(r.Context(), login, codigo, senha)
	if errors.Is(err, store.ErrConvite) {
		s.limiter.fail(key)
		s.limiter.fail(ipKey)
		p.Codigo = ""
		responder(http.StatusUnauthorized, frase(err.Error())+". Confira o que foi digitado ou peça um código novo ao administrador.")
		return
	}
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	s.limiter.liberarLogin(login) // a senha nova vale já, também neste IP
	s.startSession(w, r, u, p.Volta)
}

// truncar corta s em até n bytes sem partir um caractere.
func truncar(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// frase: primeira letra maiúscula (as mensagens do store vêm minúsculas).
func frase(s string) string {
	if s == "" {
		return s
	}
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[n:]
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if tok, _ := r.Context().Value(keyToken).(string); tok != "" {
		_ = s.st.DeleteSession(r.Context(), tok)
	}
	http.SetCookie(w, &http.Cookie{Name: s.cookieSessao(), Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: s.cfg.CookieSecure, SameSite: http.SameSiteLaxMode})
	if isHX(r) {
		w.Header().Set("HX-Redirect", "/entrar")
		return
	}
	http.Redirect(w, r, "/entrar", http.StatusSeeOther)
}

type senhaPage struct {
	Obrigatoria bool
	Erro, Ok    string
}

func (s *Server) handlePasswordPage(w http.ResponseWriter, r *http.Request) {
	s.page(w, r, "senha", "Trocar senha", senhaPage{Obrigatoria: userOf(r).TrocarSenha})
}

func (s *Server) handlePassword(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	p := senhaPage{Obrigatoria: u.TrocarSenha}
	atual, nova, conf := r.FormValue("atual"), r.FormValue("nova"), r.FormValue("confirmacao")
	// Quem pegar uma sessão aberta não pode testar senhas aqui à vontade.
	key := "senha|" + strconv.FormatInt(u.ID, 10)
	if s.limiter.blocked(key, loginMaxFails) {
		p.Erro = "Muitas tentativas. Aguarde 15 minutos e tente de novo."
		s.pageStatus(w, r, http.StatusTooManyRequests, "senha", "Trocar senha", p)
		return
	}
	if _, err := s.st.Authenticate(r.Context(), u.Login, atual); err != nil {
		s.limiter.fail(key)
		p.Erro = "A senha atual não confere."
	} else if nova != conf {
		p.Erro = "A confirmação não é igual à nova senha."
	} else if nova == atual {
		p.Erro = "A nova senha precisa ser diferente da atual."
	} else {
		tok, _ := r.Context().Value(keyToken).(string)
		if err := s.st.SetPassword(r.Context(), actorOf(r), u.ID, nova, false, tok); err != nil {
			p.Erro = s.textoErro(r, err)
		} else {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
	}
	s.pageStatus(w, r, http.StatusUnprocessableEntity, "senha", "Trocar senha", p)
}

// userMsg: erro com mensagem já escrita para o operador.
type userMsg struct{ msg string }

func (e *userMsg) Error() string { return e.msg }

var errNotFound = errors.New("não encontrado")

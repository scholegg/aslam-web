package web

import (
	"bufio"
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aslam/internal/store"
	webassets "aslam/web"
)

// ambiente: servidor de verdade num banco temporário, com um usuário de
// cada perfil e uma sessão aberta para cada um.
type ambiente struct {
	t   *testing.T
	st  *store.Store
	srv *Server
	h   http.Handler
	cfg Config
}

type sessaoTeste struct {
	u    *store.User
	tok  string
	csrf string
}

func novoAmbiente(t *testing.T, cfg Config) *ambiente {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if cfg.Addr == "" {
		cfg.Addr = ":0"
	}
	srv, err := New(cfg, st, webassets.FS, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	return &ambiente{t: t, st: st, srv: srv, h: srv.Handler(), cfg: cfg}
}

func (a *ambiente) usuario(login, senha, perfil string) sessaoTeste {
	a.t.Helper()
	ctx := context.Background()
	u, err := a.st.CreateUser(ctx, store.Actor{Nome: "t"}, login, login, senha, perfil, false)
	if err != nil {
		a.t.Fatal(err)
	}
	tok, err := a.st.CreateSession(ctx, u, time.Hour, "", "")
	if err != nil {
		a.t.Fatal(err)
	}
	sess, err := a.st.SessionByToken(ctx, tok)
	if err != nil {
		a.t.Fatal(err)
	}
	return sessaoTeste{u: u, tok: tok, csrf: sess.CSRF}
}

func (a *ambiente) req(s *sessaoTeste, method, path, form string, hdr map[string]string) *httptest.ResponseRecorder {
	var body io.Reader
	if form != "" {
		body = strings.NewReader(form)
	}
	req := httptest.NewRequest(method, path, body)
	if form != "" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if s != nil {
		req.AddCookie(&http.Cookie{Name: a.srv.cookieSessao(), Value: s.tok})
		req.Header.Set("X-CSRF-Token", s.csrf)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	return rec
}

// Em HTTPS a sessão vai num cookie __Host- (Secure, Path=/, sem Domain), e o
// nome antigo, sem prefixo, deixa de abrir sessão.
func TestCookieSessaoHostPrefix(t *testing.T) {
	a := novoAmbiente(t, Config{CookieSecure: true})
	adm := a.usuario("admin", "senha-de-teste-1", store.PerfilAdmin)

	rec := a.req(nil, "POST", "/entrar", "login=admin&senha=senha-de-teste-1", nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("login: %d", rec.Code)
	}
	var nova *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == "__Host-aslam_sessao" && c.Value != "" {
			nova = c
		}
	}
	if nova == nil || !nova.Secure || !nova.HttpOnly || nova.Path != "/" || nova.Domain != "" || nova.SameSite != http.SameSiteLaxMode {
		t.Fatalf("cookie de sessão: %+v (Set-Cookie %q)", nova, rec.Header().Values("Set-Cookie"))
	}

	req := httptest.NewRequest("GET", "/admin/usuarios", nil)
	req.AddCookie(&http.Cookie{Name: "aslam_sessao", Value: adm.tok})
	rr := httptest.NewRecorder()
	a.h.ServeHTTP(rr, req)
	if rr.Code != http.StatusSeeOther || !strings.HasPrefix(rr.Header().Get("Location"), "/entrar") {
		t.Errorf("cookie sem prefixo em HTTPS: %d %q", rr.Code, rr.Header().Get("Location"))
	}
	if rec := a.req(&adm, "GET", "/admin/usuarios", "", nil); rec.Code != http.StatusOK {
		t.Errorf("cookie __Host-: %d", rec.Code)
	}
}

// POST de outra origem é recusado antes de qualquer coisa, inclusive no
// login (que não tem token CSRF).
func TestOrigemRecusada(t *testing.T) {
	a := novoAmbiente(t, Config{})
	a.usuario("admin", "senha-de-teste-1", store.PerfilAdmin)
	casos := []struct {
		nome string
		hdr  map[string]string
		quer int
	}{
		{"Sec-Fetch-Site cross-site", map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		{"Sec-Fetch-Site same-site (subdomínio)", map[string]string{"Sec-Fetch-Site": "same-site"}, http.StatusForbidden},
		{"Origin de outro site", map[string]string{"Origin": "https://evil.example"}, http.StatusForbidden},
		{"Origin com o host como sufixo", map[string]string{"Origin": "https://example.com.evil.example"}, http.StatusForbidden},
		{"Origin inválido", map[string]string{"Origin": "%zz"}, http.StatusForbidden},
		{"mesma origem", map[string]string{"Origin": "http://example.com", "Sec-Fetch-Site": "same-origin"}, http.StatusSeeOther},
		{"sem cabeçalhos (curl, testes)", nil, http.StatusSeeOther},
	}
	for _, c := range casos {
		rec := a.req(nil, "POST", "/entrar", "login=admin&senha=senha-de-teste-1", c.hdr)
		if rec.Code != c.quer {
			t.Errorf("%s: %d, quer %d", c.nome, rec.Code, c.quer)
		}
	}
}

// O limitador de tentativas descarta as chaves sem falha recente: logins
// inventados em massa não fazem a memória crescer sem fim.
func TestLimitadorVarreChavesVencidas(t *testing.T) {
	l := newLoginLimiter()
	velho := time.Now().Add(-2 * loginWindow)
	for i := 0; i < 1000; i++ {
		l.m[strings.Repeat("x", i)] = []time.Time{velho}
	}
	l.fail("agora")
	if len(l.m) != 1 {
		t.Errorf("chaves vencidas ficaram: %d", len(l.m))
	}
	// Consultar uma chave sem falhas não cria entrada.
	if l.blocked("ninguem", 1) || len(l.m) != 1 {
		t.Errorf("blocked criou chave vazia: %d", len(l.m))
	}
}

// A troca de senha confere a senha atual com o mesmo limite do login.
func TestTrocaSenhaLimitada(t *testing.T) {
	a := novoAmbiente(t, Config{})
	op := a.usuario("op", "senha-de-teste-1", store.PerfilOperador)
	for i := 0; i < loginMaxFails; i++ {
		if rec := a.req(&op, "POST", "/senha", "atual=errada-123&nova=senha-nova-123&confirmacao=senha-nova-123", nil); rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("tentativa %d: %d", i+1, rec.Code)
		}
	}
	rec := a.req(&op, "POST", "/senha", "atual=senha-de-teste-1&nova=senha-nova-123&confirmacao=senha-nova-123", nil)
	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("depois de %d erros, a senha certa ainda passou: %d", loginMaxFails, rec.Code)
	}
}

// A conexão de tempo real cai quando a sessão é encerrada.
func TestEventosEncerramComASessao(t *testing.T) {
	velho := intervaloPing
	intervaloPing = 50 * time.Millisecond
	defer func() { intervaloPing = velho }()

	a := novoAmbiente(t, Config{})
	op := a.usuario("op", "senha-de-teste-1", store.PerfilOperador)
	ts := httptest.NewServer(a.h)
	defer ts.Close()

	req, _ := http.NewRequest("GET", ts.URL+"/eventos", nil)
	req.AddCookie(&http.Cookie{Name: a.srv.cookieSessao(), Value: op.tok})
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("eventos: %d", resp.StatusCode)
	}
	fim := make(chan error, 1)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
		}
		fim <- sc.Err()
	}()
	if err := a.st.DeleteSession(context.Background(), op.tok); err != nil {
		t.Fatal(err)
	}
	select {
	case <-fim:
	case <-time.After(3 * time.Second):
		t.Fatal("a conexão de tempo real continuou aberta depois do fim da sessão")
	}
}

// /static/ serve arquivos, sem listar as pastas.
func TestEstaticosSemListagem(t *testing.T) {
	a := novoAmbiente(t, Config{})
	for _, p := range []string{"/static/", "/static/js/", "/static/js"} {
		rec := a.req(nil, "GET", p, "", nil)
		if rec.Code == http.StatusOK || strings.Contains(rec.Body.String(), "app.js") {
			t.Errorf("GET %s: %d, listou a pasta", p, rec.Code)
		}
	}
	if rec := a.req(nil, "GET", "/static/js/app.js", "", nil); rec.Code != http.StatusOK {
		t.Errorf("arquivo estático: %d", rec.Code)
	}
}

func TestTruncar(t *testing.T) {
	if got := truncar("ação", 2); got != "a" {
		t.Errorf("truncar partiu o ç: %q", got)
	}
	if got := truncar("abc", 10); got != "abc" {
		t.Errorf("truncar curto: %q", got)
	}
}

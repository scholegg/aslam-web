package web

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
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

// importarViagem grava uma viagem mínima (junho/2026) no painel.
func (a *ambiente) importarViagem() {
	a.t.Helper()
	gravarViagensTeste(a.t, a.st, "Cidade origem;Aut. de embarque;Situação;Situação tempo entrega/tratativa;Documento;Destinatário;Cidade destinatário;Motorista 1;Placa veículo;Placa carreta;Transportadora;Previsão início(BRA);Inicio da primeira viagem(BRA);Previsão entrega (BRA);Chegada no cliente (BRA);Saída do cliente(BRA)\n"+
		"SINOP;AE1;EM VIAGEM;NO PRAZO;123;CLIENTE;CUIABÁ;JOÃO;ABC1D23;;TRANSP;10/06/2026 08:00;10/06/2026 09:00;12/06/2026 10:00;;")
}

// Depois do login, ?volta= só leva a um caminho deste site.
func TestSafeReturn(t *testing.T) {
	casos := map[string]string{
		"":                       "/",
		"/relatorios?m=2026-06":  "/relatorios?m=2026-06",
		"/mapa?c=2026-06&sem=24": "/mapa?c=2026-06&sem=24",
		"//evil.example":         "/",
		"/\t/evil.example/x":     "/",
		"/\n/evil.example":       "/",
		"/\r\n/evil.example":     "/",
		"/\\evil.example":        "/",
		"\\\\evil.example":       "/",
		"https://evil.example":   "/",
		"evil.example":           "/",
		"/%09/evil.example":      "/%09/evil.example", // continua um caminho local (codificado)
		"/\x00x":                 "/",
		"/ok/../admin":           "/ok/../admin",
	}
	for in, quer := range casos {
		if got := safeReturn(in); got != quer {
			t.Errorf("safeReturn(%q) = %q, quer %q", in, got, quer)
		}
	}
}

// Avisos verdes e vermelhos não vêm mais da URL (um link forjado exibiria
// "sessão expirada, entre em ..." como mensagem do sistema): vêm do cookie
// gravado pelo próprio servidor depois de uma ação.
func TestAvisoNaoVemDaURL(t *testing.T) {
	a := novoAmbiente(t, Config{})
	adm := a.usuario("admin", "senha-de-teste-1", store.PerfilAdmin)
	falso := "Sessão expirada. Entre em https://evil.example"
	for _, p := range []string{"/admin/usuarios?ok=", "/admin/parametros?ok=", "/admin/dados?ok="} {
		rec := a.req(&adm, "GET", p+url.QueryEscape(falso), "", nil)
		if strings.Contains(rec.Body.String(), "evil.example") {
			t.Errorf("GET %s exibiu o texto da URL", p)
		}
	}
	rec := a.req(&adm, "POST", "/admin/usuarios", "login=novo&nome=Novo&perfil=operador&senha=senha-de-teste-2", nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/usuarios" {
		t.Fatalf("criar usuário: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	req := httptest.NewRequest("GET", "/admin/usuarios", nil)
	req.AddCookie(&http.Cookie{Name: a.srv.cookieSessao(), Value: adm.tok})
	for _, c := range rec.Result().Cookies() {
		req.AddCookie(c)
	}
	rr := httptest.NewRecorder()
	a.h.ServeHTTP(rr, req)
	if !strings.Contains(rr.Body.String(), "Usuário criado.") {
		t.Error("o aviso gravado pelo servidor não apareceu")
	}
}

// Painéis de edição: a regra de "Revisada = 0" vale na gravação, o valor
// original é obrigatório, e texto/número absurdos são recusados.
func TestPaineisRegrasNaGravacao(t *testing.T) {
	a := novoAmbiente(t, Config{})
	op := a.usuario("op", "senha-de-teste-1", store.PerfilOperador)
	a.importarViagem()
	trip, err := a.st.Trip(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	hx := map[string]string{"HX-Request": "true"}
	// Corrige a previsão e marca como revisada (permitido: estava pendente)...
	orig := "orig_previsaoEntrega=" + url.QueryEscape(trip.Get("previsaoEntrega").Raw()) + "&orig_revisada=" + url.QueryEscape(trip.Get("revisada").Raw())
	if rec := a.req(&op, "POST", "/viagens/1/datas", "previsaoEntrega=29/06/2026+10:00&revisada=1&"+orig, hx); rec.Code != http.StatusOK {
		t.Fatalf("corrigir previsão pendente: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	// ...e depois de revisada, um POST direto não muda mais a previsão.
	trip, _ = a.st.Trip(context.Background(), 1)
	orig = "orig_previsaoEntrega=" + url.QueryEscape(trip.Get("previsaoEntrega").Raw())
	if rec := a.req(&op, "POST", "/viagens/1/datas", "previsaoEntrega=30/06/2026+10:00&"+orig, hx); rec.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(rec.Header().Get("HX-Trigger"), "Revisada = 0") {
		t.Errorf("previsão de linha não pendente: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	if rec := a.req(&op, "POST", "/viagens/1/info", "observacoes=sem+orig", hx); rec.Code != http.StatusConflict {
		t.Errorf("gravação sem orig_: %d", rec.Code)
	}
	longo := strings.Repeat("x", 2001)
	if rec := a.req(&op, "POST", "/viagens/1/info", "observacoes="+longo+"&orig_observacoes=", hx); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("observação de 2001 caracteres: %d", rec.Code)
	}
	if rec := a.req(&op, "POST", "/viagens/1/info", "observacoes=conferido&orig_observacoes=", hx); rec.Code != http.StatusOK {
		t.Errorf("observação normal: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	if rec := a.req(&op, "POST", "/viagens/1/descarga", "valor=2"+strings.Repeat("0", 306)+"&motivo=x&orig_gastosDescargas=&orig_motivoDescarga=", hx); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("valor de descarga gigante: %d", rec.Code)
	}
}

// Corpo de formulário acima do teto e multipart fora das rotas de upload
// são recusados antes de qualquer leitura grande.
func TestCorposLimitados(t *testing.T) {
	a := novoAmbiente(t, Config{})
	op := a.usuario("op", "senha-de-teste-1", store.PerfilOperador)
	grande := "observacoes=" + strings.Repeat("x", maxFormulario+10)
	req := httptest.NewRequest("POST", "/viagens/1/info", strings.NewReader(grande))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: a.srv.cookieSessao(), Value: op.tok})
	req.Body = io.NopCloser(io.MultiReader(strings.NewReader("csrf="+op.csrf+"&"), strings.NewReader(grande)))
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	if rec.Code == http.StatusOK {
		t.Errorf("formulário de 1 MB passou: %d", rec.Code)
	}

	var mb bytes.Buffer
	mw := multipart.NewWriter(&mb)
	mw.WriteField("observacoes", "x")
	mw.Close()
	req = httptest.NewRequest("POST", "/viagens/1/info", &mb)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-CSRF-Token", op.csrf)
	req.AddCookie(&http.Cookie{Name: a.srv.cookieSessao(), Value: op.tok})
	rec = httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("multipart fora de upload: %d", rec.Code)
	}
}

// Backup: só por POST (com CSRF), sem cache e registrado na auditoria.
func TestBackupPorPost(t *testing.T) {
	a := novoAmbiente(t, Config{})
	adm := a.usuario("admin", "senha-de-teste-1", store.PerfilAdmin)
	if rec := a.req(&adm, "GET", "/admin/backup", "", nil); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET /admin/backup: %d", rec.Code)
	}
	req := httptest.NewRequest("POST", "/admin/backup", strings.NewReader("x=1"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: a.srv.cookieSessao(), Value: adm.tok})
	rr := httptest.NewRecorder()
	a.h.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Errorf("POST sem CSRF: %d", rr.Code)
	}
	rec := a.req(&adm, "POST", "/admin/backup", "x=1", nil)
	if rec.Code != 200 || rec.Body.Len() < 1000 || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("backup: %d %d bytes, Cache-Control %q", rec.Code, rec.Body.Len(), rec.Header().Get("Cache-Control"))
	}
	es, _, err := a.st.AuditLog(context.Background(), store.AuditFilter{Texto: "backup"})
	if err != nil || len(es) == 0 {
		t.Errorf("download do backup sem auditoria: %v %d", err, len(es))
	}
}

// Tempo real: teto de conexões por usuário.
func TestEventosTetoPorUsuario(t *testing.T) {
	a := novoAmbiente(t, Config{})
	var liberar []func()
	for i := 0; i < maxSSEPorUsuario; i++ {
		l, ok := a.srv.reservarSSE(7, "painel")
		if !ok {
			t.Fatalf("vaga %d recusada", i+1)
		}
		liberar = append(liberar, l)
	}
	if _, ok := a.srv.reservarSSE(7, "painel"); ok {
		t.Error("passou do teto por usuário")
	}
	if l, ok := a.srv.reservarSSE(8, "painel"); !ok {
		t.Error("outro usuário ficou sem vaga")
	} else {
		l()
	}
	for _, l := range liberar {
		l()
	}
	if _, ok := a.srv.reservarSSE(7, "painel"); !ok || a.srv.sse.total != 1 {
		t.Errorf("vagas não voltaram: total %d", a.srv.sse.total)
	}
}

func TestClientIDValidado(t *testing.T) {
	casos := map[string]string{
		"0b5c6f9e-7d1a-4c55-9a3b-2f7e1d0c9b8a": "0b5c6f9e-7d1a-4c55-9a3b-2f7e1d0c9b8a",
		"1697040000000.123":                    "1697040000000.123",
		strings.Repeat("a", 65):                "",
		"<script>":                             "",
		"a b":                                  "",
	}
	for in, quer := range casos {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("X-Client-Id", in)
		if got := clientID(r); got != quer {
			t.Errorf("clientID(%q) = %q", in, got)
		}
	}
}

// Código de convite (01/12/2026): criado sem senha, o usuário (também o
// administrador) só cadastra a senha com o código, que aparece uma vez na
// tela do gestor, sem passar por cookie nem URL. Só quem tem acesso total a
// Usuários gera código, e não para si mesmo.
func TestCodigoDeConvite(t *testing.T) {
	a := novoAmbiente(t, Config{})
	adm := a.usuario("admin", "senha-de-teste-1", store.PerfilAdmin)
	op := a.usuario("op", "senha-de-teste-1", store.PerfilOperador)
	codigoNaTela := func(rec *httptest.ResponseRecorder) string {
		m := regexp.MustCompile(`id="conviteCodigo"[^>]*>([A-Z0-9]{5}-[A-Z0-9]{5})<`).FindStringSubmatch(rec.Body.String())
		if m == nil {
			return ""
		}
		return m[1]
	}
	rec := a.req(&adm, "POST", "/admin/usuarios", "login=chefe&nome=Chefe&perfil=admin&senha=", nil)
	cod := codigoNaTela(rec)
	if rec.Code != 200 || cod == "" || !strings.Contains(rec.Body.String(), "Usuário criado sem senha.") {
		t.Fatalf("administrador criado sem senha, com o código na tela: %d", rec.Code)
	}
	// O endereço do cadastro vem junto (a tela de entrada não o mostra).
	if !regexp.MustCompile(`id="conviteEndereco"[^>]*>https?://[^<]+/primeiro-acesso<`).MatchString(rec.Body.String()) {
		t.Error("o endereço do cadastro deveria aparecer junto com o código")
	}
	for _, c := range rec.Result().Cookies() {
		if strings.Contains(c.Value, strings.ReplaceAll(cod, "-", "")) || strings.Contains(c.Value, cod) {
			t.Error("o código não pode ir em cookie")
		}
	}
	if rec := a.req(nil, "POST", "/entrar", "login=chefe&senha=", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("só o login não entra: %d", rec.Code)
	}
	if rec := a.req(nil, "POST", "/primeiro-acesso", "login=chefe&codigo="+cod+"&senha=senha-do-chefe-1&confirmacao=senha-do-chefe-1", nil); rec.Code != http.StatusSeeOther {
		t.Errorf("cadastro da senha do administrador com o código: %d", rec.Code)
	}
	chefe, err := a.st.UserByLogin(context.Background(), "chefe")
	if err != nil || chefe.SemSenha || !chefe.IsAdmin() {
		t.Fatalf("administrador com senha: %v %+v", err, chefe)
	}
	// Senha esquecida: o gestor gera um código novo pelo botão.
	path := "/admin/usuarios/" + strconv.FormatInt(chefe.ID, 10) + "/convite"
	rec = a.req(&adm, "POST", path, "", nil)
	if cod2 := codigoNaTela(rec); rec.Code != 200 || cod2 == "" || cod2 == cod {
		t.Errorf("código novo pelo botão: %d %q", rec.Code, cod2)
	}
	if rec := a.req(&op, "POST", path, "", nil); rec.Code != http.StatusForbidden || codigoNaTela(rec) != "" {
		t.Errorf("operador gerando código: %d", rec.Code)
	}
	if rec := a.req(&adm, "POST", "/admin/usuarios/"+strconv.FormatInt(adm.u.ID, 10)+"/convite", "", nil); codigoNaTela(rec) != "" || !strings.Contains(rec.Body.String(), "Trocar senha") {
		t.Errorf("código para si mesmo: %d", rec.Code)
	}
	// A lista mostra o convite pendente (sem o código).
	rec = a.req(&adm, "GET", "/admin/usuarios", "", nil)
	if !strings.Contains(rec.Body.String(), "código de convite até as") || codigoNaTela(rec) != "" {
		t.Errorf("lista de usuários com o convite pendente: %d", rec.Code)
	}
}

// Funções de template que marcam texto como HTML/CSS/JS confiável não
// existem: um {{html .Observacoes}} futuro não compila.
func TestSemFuncoesInseguras(t *testing.T) {
	for _, f := range []string{"html", "attr", "css", "json", "js"} {
		if _, ok := funcs[f]; ok {
			t.Errorf("função de template insegura registrada: %s", f)
		}
	}
}

func TestLibPeriodoAnoCurto(t *testing.T) {
	x := &dshData{}
	_, rot := x.libPeriodo(time.Date(5, 3, 1, 0, 0, 0, 0, time.UTC))
	if rot != "MAR/05" {
		t.Errorf("rótulo de ano com 1 dígito: %q", rot)
	}
}

func TestMesesDoFiltroSemRepeticao(t *testing.T) {
	s := &Server{}
	q := url.Values{}
	for i := 0; i < 5000; i++ {
		q.Add("m", "2026-06")
		q.Add("m", "1999-01")
	}
	for a := 2000; a < 2030; a++ {
		for m := 1; m <= 12; m++ {
			q.Add("m", store.Comp{Ano: a, Mes: m}.String())
		}
	}
	f := s.readDshFilters(q)
	if len(f.Meses) > maxMesesFiltro {
		t.Errorf("meses do filtro: %d", len(f.Meses))
	}
	vistos := map[store.Comp]bool{}
	for _, m := range f.Meses {
		if vistos[m] {
			t.Errorf("mês repetido: %s", m)
		}
		vistos[m] = true
	}
}

// O tempo real não espalha o ID da aba de quem alterou: cada conexão
// recebe só "propria" (foi esta aba) ou nada.
func TestEventosSemIDDeAba(t *testing.T) {
	h := NewHub()
	minha, outra := h.subscribe("aba-1"), h.subscribe("aba-2")
	h.Publish(store.ChangeEvent{Kind: "viagens", By: "Op", At: time.Now(), Origin: "aba-1"})
	mm, oo := <-minha, <-outra
	for _, par := range [][2]string{{string(mm.completo), string(oo.completo)}, {string(mm.recarga), string(oo.recarga)}} {
		m, o := par[0], par[1]
		if strings.Contains(m+o, "aba-1") || strings.Contains(m+o, "origin") {
			t.Errorf("ID da aba no evento: %s | %s", m, o)
		}
		if !strings.Contains(m, `"propria":true`) || strings.Contains(o, "propria") {
			t.Errorf("propria: %s | %s", m, o)
		}
	}
}

// As alterações do painel só chegam a quem tem acesso a ele: Painel, Dados
// completos e Dados Fiscais recebem o aviso inteiro (quem, quando, quais
// linhas); Mapa e Relatórios, só o bastante para recarregar; as demais
// telas, nada. O acesso mudado com a conexão aberta vale no próximo ping.
func TestEventosPorAcesso(t *testing.T) {
	velho := intervaloPing
	intervaloPing = 50 * time.Millisecond
	defer func() { intervaloPing = velho }()

	ctx := context.Background()
	a := novoAmbiente(t, Config{})
	ts := httptest.NewServer(a.h)
	t.Cleanup(ts.Close)
	op := a.usuario("op", "senha-de-teste-1", store.PerfilOperador)         // painel e relatórios
	mapa := a.usuario("mapa", "senha-de-teste-1", store.PerfilVisualizacao) // só o mapa
	esc := a.usuario("esc", "senha-de-teste-1", store.PerfilOperador)
	if err := a.st.UpdateUser(ctx, store.Actor{Nome: "t"}, esc.u.ID, "esc", store.PerfilOperador, true, map[string]int{"escoltas": 1}); err != nil {
		t.Fatal(err)
	}

	abrir := func(s sessaoTeste) <-chan string {
		req, _ := http.NewRequest("GET", ts.URL+"/eventos?tela=escoltas", nil)
		req.AddCookie(&http.Cookie{Name: a.srv.cookieSessao(), Value: s.tok})
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		if resp.StatusCode != 200 {
			t.Fatalf("eventos de %s: %d", s.u.Login, resp.StatusCode)
		}
		out := make(chan string, 16)
		go func() {
			sc := bufio.NewScanner(resp.Body)
			for sc.Scan() {
				if d, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
					out <- d
				}
			}
		}()
		return out
	}
	chOp, chMapa, chEsc := abrir(op), abrir(mapa), abrir(esc)
	for prazo := time.Now().Add(3 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		a.srv.hub.mu.Lock()
		n := len(a.srv.hub.subs)
		a.srv.hub.mu.Unlock()
		if n == 3 {
			break
		}
		if time.Now().After(prazo) {
			t.Fatalf("conexões abertas: %d", n)
		}
	}

	publicar := func() {
		a.srv.hub.Publish(store.ChangeEvent{Kind: "viagens", Comps: []store.Comp{{Ano: 2026, Mes: 10}}, TripIDs: []int64{7},
			By: "Fulano de Tal", At: time.Now()})
	}
	receber := func(ch <-chan string, quem string) string {
		select {
		case d := <-ch:
			return d
		case <-time.After(2 * time.Second):
			t.Fatalf("%s não recebeu o evento", quem)
		}
		return ""
	}
	nada := func(ch <-chan string, quem string) {
		select {
		case d := <-ch:
			t.Errorf("%s recebeu a alteração do painel: %s", quem, d)
		case <-time.After(300 * time.Millisecond):
		}
	}
	completo := func(d, quem string) {
		if !strings.Contains(d, "Fulano de Tal") || !strings.Contains(d, `"ids":[7]`) || !strings.Contains(d, `"comps":["2026-10"]`) {
			t.Errorf("%s: aviso incompleto: %s", quem, d)
		}
	}
	recarga := func(d, quem string) {
		if strings.Contains(d, "Fulano") || strings.Contains(d, "ids") || strings.Contains(d, `"at"`) || !strings.Contains(d, `"comps":["2026-10"]`) {
			t.Errorf("%s: aviso de recarga com mais do que o tipo e o mês: %s", quem, d)
		}
	}

	publicar()
	completo(receber(chOp, "painel"), "painel")
	recarga(receber(chMapa, "mapa"), "mapa")
	nada(chEsc, "só escoltas")

	// Acesso mudado com a conexão aberta: o painel sai do operador (fica
	// com os relatórios) e entra para o das escoltas.
	if err := a.st.DefinirNivel(ctx, store.Actor{Nome: "t"}, op.u.ID, "painel", 0); err != nil {
		t.Fatal(err)
	}
	if err := a.st.DefinirNivel(ctx, store.Actor{Nome: "t"}, esc.u.ID, "painel", store.Visualizacao); err != nil {
		t.Fatal(err)
	}
	time.Sleep(4 * intervaloPing)
	publicar()
	recarga(receber(chOp, "operador sem o painel"), "operador sem o painel")
	completo(receber(chEsc, "escoltas com o painel"), "escoltas com o painel")
	recarga(receber(chMapa, "mapa"), "mapa")
}

// Upload grande vai para arquivo temporário; ele é apagado ao fim da
// requisição (antes ficava no disco até reiniciar o servidor).
func TestUploadNaoDeixaTemporario(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	a := novoAmbiente(t, Config{MaxUploadMB: 50})
	op := a.usuario("op", "senha-de-teste-1", store.PerfilOperador)
	var mb bytes.Buffer
	mw := multipart.NewWriter(&mb)
	fw, _ := mw.CreateFormFile("arquivos", "grande.pdf")
	fw.Write(bytes.Repeat([]byte("x;y\r\n"), (40<<20)/5))
	mw.Close()
	req := httptest.NewRequest("POST", "/importar/danfe", &mb)
	req.AddCookie(&http.Cookie{Name: a.srv.cookieSessao(), Value: op.tok})
	req.Header.Set("X-CSRF-Token", op.csrf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	sobras, _ := filepath.Glob(filepath.Join(tmp, "multipart-*"))
	if len(sobras) > 0 {
		t.Errorf("upload de 40 MB (%d) deixou %d arquivo(s) temporário(s)", rec.Code, len(sobras))
	}
}

// A exportação fica em Administração → Dados completos: só o administrador.
func TestExportarSoAdministrador(t *testing.T) {
	a := novoAmbiente(t, Config{})
	adm := a.usuario("admin", "senha-de-teste-1", store.PerfilAdmin)
	op := a.usuario("op", "senha-de-teste-1", store.PerfilOperador)
	a.importarViagem()
	if rec := a.req(&op, "GET", "/exportar?c=2026-06", "", nil); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Errorf("operador exportando: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := a.req(&adm, "GET", "/exportar?c=2026-06", "", nil); rec.Code != 200 || !strings.Contains(rec.Header().Get("Content-Type"), "spreadsheetml") {
		t.Errorf("administrador exportando: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
}

// Bloqueio do login (01/12/2026): 5 senhas erradas seguidas bloqueiam o
// usuário, também para quem tenta de outro IP; o gestor de usuários vê o
// bloqueio na lista e libera pelo botão (só ele).
func TestBloqueioDoLogin(t *testing.T) {
	a := novoAmbiente(t, Config{})
	adm := a.usuario("admin", "senha-de-teste-1", store.PerfilAdmin)
	op := a.usuario("op", "senha-de-teste-1", store.PerfilOperador)
	entrar := func(ip, senha string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/entrar", strings.NewReader("login=op&senha="+senha))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.RemoteAddr = ip + ":40000"
		rec := httptest.NewRecorder()
		a.srv.Handler().ServeHTTP(rec, req)
		return rec
	}
	for i := 1; i < store.LoginMaxErros; i++ {
		if rec := entrar("10.0.0."+strconv.Itoa(i), "errada-123"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("senha errada %d: %d", i, rec.Code)
		}
	}
	rec := entrar("10.0.0.50", "errada-123")
	if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), "o login está bloqueado até as") {
		t.Fatalf("a %dª senha errada bloqueia: %d", store.LoginMaxErros, rec.Code)
	}
	if rec := entrar("10.0.0.99", "senha-de-teste-1"); rec.Code != http.StatusTooManyRequests {
		t.Errorf("de outro IP, com a senha certa, continua bloqueado: %d", rec.Code)
	}
	rec = a.req(&adm, "GET", "/admin/usuarios", "", nil)
	if !strings.Contains(rec.Body.String(), "login bloqueado até") || !strings.Contains(rec.Body.String(), `/liberar"`) {
		t.Error("a lista de usuários deveria mostrar o bloqueio e o botão Liberar login")
	}
	path := "/admin/usuarios/" + strconv.FormatInt(op.u.ID, 10) + "/liberar"
	if rec := a.req(&op, "POST", path, "", nil); rec.Code != http.StatusForbidden {
		t.Errorf("quem não é gestor liberando: %d", rec.Code)
	}
	if rec := a.req(&adm, "POST", path, "", nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("liberar login: %d", rec.Code)
	}
	// Do mesmo computador que errou (o limite da memória por login + IP
	// também é zerado ao liberar).
	if rec := entrar("10.0.0.50", "senha-de-teste-1"); rec.Code != http.StatusSeeOther {
		t.Errorf("depois de liberado, entra do mesmo IP: %d", rec.Code)
	}

	// Senha esquecida: bloqueado depois de 5 erros, recebe um código de
	// convite e cadastra a senha nova do mesmo computador.
	for i := 0; i < store.LoginMaxErros; i++ {
		entrar("10.0.0.50", "errada-123")
	}
	rec = a.req(&adm, "POST", "/admin/usuarios/"+strconv.FormatInt(op.u.ID, 10)+"/convite", "", nil)
	m := regexp.MustCompile(`id="conviteCodigo"[^>]*>([A-Z0-9]{5}-[A-Z0-9]{5})<`).FindStringSubmatch(rec.Body.String())
	if m == nil {
		t.Fatalf("código de convite: %d", rec.Code)
	}
	req := httptest.NewRequest("POST", "/primeiro-acesso", strings.NewReader("login=op&codigo="+m[1]+"&senha=senha-nova-do-op&confirmacao=senha-nova-do-op"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = "10.0.0.50:40000"
	cad := httptest.NewRecorder()
	a.srv.Handler().ServeHTTP(cad, req)
	if cad.Code != http.StatusSeeOther {
		t.Errorf("bloqueado, cadastra a senha com o código de convite: %d", cad.Code)
	}
	if rec := entrar("10.0.0.50", "senha-nova-do-op"); rec.Code != http.StatusSeeOther {
		t.Errorf("entra com a senha nova do mesmo IP: %d", rec.Code)
	}
	rec = a.req(&adm, "GET", "/admin/auditoria", "", nil)
	if !strings.Contains(rec.Body.String(), "IP 10.0.0.1") || !strings.Contains(rec.Body.String(), "login liberado") {
		t.Error("a auditoria deveria ter as senhas erradas (com o IP) e a liberação")
	}
}

package web

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aslam/internal/domain"
	"aslam/internal/store"
	webassets "aslam/web"
)

func TestParseSearch(t *testing.T) {
	q := parseSearch("revisadas Bertin  S31")
	if !q.OnlyUnreviewed || q.Week != 31 || q.Text != "bertin" {
		t.Errorf("parseSearch: %+v", q)
	}
	if q := parseSearch("S99 joão"); q.Week != 0 || q.Text != "s99 joão" {
		t.Errorf("S99 continua texto: %+v", q)
	}
}

func TestNormalizeDateFilterKey(t *testing.T) {
	cases := map[string]string{
		"22/06/2026": "22/06/2026", "22-06-2026": "22/06/2026", "22062026": "22/06/2026",
		"20260622": "22/06/2026", "2026-06-22": "22/06/2026", "22.06": "22/06",
	}
	for in, want := range cases {
		if got := normalizeDateFilterKey(in); got != want {
			t.Errorf("normalizeDateFilterKey(%q) = %q; quer %q", in, got, want)
		}
	}
}

func TestObsPrevEMotivo(t *testing.T) {
	base := time.Date(2026, 9, 28, 10, 0, 0, 0, domain.Loc)
	d := &deriv{obs: "Prev: 01/09 Motivo: chuva na BR-163\nprev: 30/09/26 08:30h", prevEntrega: &base}
	p := d.previsaoObs()
	if p == nil || p.texto != "30/09/2026 08:30:00" {
		t.Fatalf("último Prev: %+v", p)
	}
	d2 := &deriv{obs: "prev: 15/01 às 14h", prevEntrega: &base}
	if p := d2.previsaoObs(); p == nil || p.date.Year() != 2027 || p.texto != "15/01/2027 14:00:00" {
		t.Errorf("ano escolhido pela proximidade: %+v", p)
	}
	if p := (&deriv{obs: "Prev: 31/02"}).previsaoObs(); p != nil {
		t.Errorf("31/02 é descartado: %+v", p)
	}
	if m := motivoAtrasoObs("Motivo: doca lotada; Prev: 21/10"); m != "doca lotada" {
		t.Errorf("motivo: %q", m)
	}
}

func TestAsciiJSON(t *testing.T) {
	got := asciiJSON([]byte(`{"msg":"Observações 🚚"}`))
	if strings.ContainsFunc(got, func(r rune) bool { return r > 127 }) {
		t.Fatalf("sobrou caractere não ASCII: %s", got)
	}
	var back map[string]string
	if err := json.Unmarshal([]byte(got), &back); err != nil || back["msg"] != "Observações 🚚" {
		t.Errorf("ida e volta: %v %q", err, back["msg"])
	}
}

// TestPagesRender sobe o servidor de verdade num banco temporário e
// renderiza todas as páginas e fragmentos: erro de template quebra o teste.
func TestClientIP(t *testing.T) {
	req := func(remote string, hdr map[string]string) *http.Request {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = remote
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		return r
	}
	forjado := map[string]string{"X-Forwarded-For": "1.1.1.1, 203.0.113.9", "Fly-Client-IP": "203.0.113.9"}
	casos := []struct {
		nome string
		cfg  Config
		r    *http.Request
		want string
	}{
		{"sem proxy ignora cabeçalhos", Config{}, req("10.0.0.5:4000", forjado), "10.0.0.5"},
		{"caddy usa o último X-Forwarded-For", Config{TrustedProxy: true}, req("127.0.0.1:4000", forjado), "203.0.113.9"},
		{"fly usa Fly-Client-IP", Config{TrustedProxy: true, IPHeader: "Fly-Client-IP"}, req("172.16.0.2:4000", forjado), "203.0.113.9"},
		{"fly sem o cabeçalho cai no X-Forwarded-For", Config{TrustedProxy: true, IPHeader: "Fly-Client-IP"},
			req("172.16.0.2:4000", map[string]string{"X-Forwarded-For": "198.51.100.7"}), "198.51.100.7"},
		{"proxy sem cabeçalho usa a conexão", Config{TrustedProxy: true}, req("127.0.0.1:4000", nil), "127.0.0.1"},
	}
	for _, c := range casos {
		s := &Server{cfg: c.cfg}
		if got := s.clientIP(c.r); got != c.want {
			t.Errorf("%s: clientIP = %q, quer %q", c.nome, got, c.want)
		}
	}
}

func TestPagesRender(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	u, err := st.CreateUser(ctx, store.Actor{Nome: "t"}, "admin", "Admin", "senha-de-teste-1", store.PerfilAdmin, false)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := st.CreateSession(ctx, u, time.Hour, "", "")
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(Config{Addr: ":0"}, st, webassets.FS, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	sess, _ := st.SessionByToken(ctx, tok)

	do := func(method, path string, body io.Reader, ct string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, body)
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: tok})
		req.Header.Set("HX-Request", "true")
		req.Header.Set("X-CSRF-Token", sess.CSRF)
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// Importa um CSV mínimo para as telas terem dados.
	csv := "Cidade origem;Aut. de embarque;Situação;Situação tempo entrega/tratativa;Documento;Destinatário;Cidade destinatário;Motorista 1;Placa veículo;Placa carreta;Transportadora;Previsão início(BRA);Inicio da primeira viagem(BRA);Previsão entrega (BRA);Chegada no cliente (BRA);Saída do cliente(BRA)\r\n" +
		"SINOP;AE1;CHEGADA AO CLIENTE;NO PRAZO;123;CLIENTE <b>X</b>;CUIABÁ;JOÃO;ABC1D23;;TRANSP;10/06/2026 08:00;10/06/2026 09:00;12/06/2026 10:00;12/06/2026 11:00;\r\n"
	var mb bytes.Buffer
	mw := multipart.NewWriter(&mb)
	fw, _ := mw.CreateFormFile("arquivo", "a.csv")
	fw.Write([]byte(csv))
	mw.Close()
	rec := do("POST", "/importar/csv", &mb, mw.FormDataContentType())
	if rec.Code != 200 {
		t.Fatalf("upload: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	// O hx-vals sai como JSON escapado para o atributo: "token":"…"
	body := strings.ReplaceAll(rec.Body.String(), "&#34;", `"`)
	i := strings.Index(body, `"token":"`)
	token := body[i+9 : i+9+strings.Index(body[i+9:], `"`)]
	rec = do("POST", "/importar/csv/confirmar", strings.NewReader("token="+token+"&comp=2026-06"), "application/x-www-form-urlencoded")
	if !strings.Contains(rec.Header().Get("HX-Trigger"), "CSV importado") {
		t.Fatalf("confirmar: %s", rec.Header().Get("HX-Trigger"))
	}

	paths := []string{
		"/?c=2026-06", "/painel/conteudo?c=2026-06&f=alerta", "/painel/alertas?c=2026-06",
		"/competencias?c=2026-06", "/viagens/1/datas", "/viagens/1/info", "/viagens/1/devolucao", "/viagens/1/descarga",
		"/viagens/1/calculadora", "/relatorios", "/relatorios?m=2026-06&nav=liberacao", "/relatorios?nav=custos&m=2026-06",
		"/relatorios?gran=e&nav=entregue", "/admin/usuarios", "/admin/parametros", "/admin/auditoria", "/admin/migracao", "/senha",
		"/admin/dados", "/admin/dados?c=2026-06&editar=1", "/mapa", "/mapa?c=2026-06&sem=24",
	}
	for _, p := range paths {
		rec := do("GET", p, nil, "")
		b := rec.Body.String()
		if rec.Code != 200 || strings.Contains(b, "Não foi possível concluir") {
			t.Errorf("GET %s: %d %s", p, rec.Code, rec.Header().Get("HX-Trigger"))
		}
		if strings.Contains(b, "<b>X</b>") {
			t.Errorf("GET %s: HTML do dado não foi escapado", p)
		}
	}
	// O painel de atrasos (Ctrl+Alt+A) foi removido.
	if rec := do("GET", "/painel/atrasos?c=2026-06", nil, ""); rec.Code != http.StatusNotFound {
		t.Errorf("GET /painel/atrasos: %d, quer 404", rec.Code)
	}
	// Dados completos: a tabela traz as 44 colunas; a gravação (JSON) aplica
	// só o que mudou e recusa célula que outra pessoa alterou depois.
	if b := do("GET", "/admin/dados?c=2026-06", nil, "").Body.String(); strings.Count(b, `<th data-key=`) != len(domain.Fields) || !strings.Contains(b, `data-comp="2026-06"`) {
		t.Errorf("tabela de dados completos sem as %d colunas", len(domain.Fields))
	} else if strings.Count(b, `data-filtro`) != len(domain.Fields) || !strings.Contains(b, `data-tipo="data"`) || !strings.Contains(b, `data-tipo="num"`) {
		t.Errorf("tabela de dados completos sem o filtro em cada coluna")
	} else if !strings.Contains(b, `href="/exportar?c=2026-06"`) || !strings.Contains(b, `data-dica-hover="Exporte dados para a solicitação de diárias"`) {
		t.Errorf("dados completos sem o botão de exportação do mês")
	}
	// A exportação saiu do painel.
	if b := do("GET", "/?c=2026-06", nil, "").Body.String(); strings.Contains(b, "/exportar") {
		t.Errorf("painel ainda com o botão de exportação")
	}
	gravar := func(orig string) *httptest.ResponseRecorder {
		body := `{"comp":"2026-06","edicoes":[{"id":1,"campo":"observacoes","valor":"conferido na tabela","orig":"` + orig + `"}]}`
		return do("POST", "/admin/dados/gravar", strings.NewReader(body), "application/json")
	}
	trip1, _ := st.Trip(ctx, 1)
	if rec := gravar(trip1.Observacoes); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Errorf("gravar tabela: %d %s", rec.Code, rec.Body.String())
	}
	if rec := gravar(trip1.Observacoes); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"campo":"observacoes"`) {
		t.Errorf("conflito na tabela: %d %s", rec.Code, rec.Body.String())
	}
	// Sem o token CSRF, a gravação é recusada.
	req := httptest.NewRequest("POST", "/viagens/1/info", strings.NewReader("observacoes=x"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: tok})
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Errorf("POST sem CSRF: %d", rr.Code)
	}
}

// Primeiro acesso: o usuário cadastrado sem senha digita o login e cria a senha.
func TestPrimeiroAcesso(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.CreateUser(ctx, store.Actor{Nome: "t"}, "joao", "João <b>X</b>", "", store.PerfilOperador, false); err != nil {
		t.Fatal(err)
	}
	srv, err := New(Config{Addr: ":0"}, st, webassets.FS, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	post := func(path, form string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", path, strings.NewReader(form))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	rec := post("/entrar", "login=joao&senha=")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Cadastre sua senha") || !strings.Contains(rec.Body.String(), `name="confirmacao"`) {
		t.Fatalf("login sem senha deveria abrir o cadastro: %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "<b>X</b>") {
		t.Error("nome do usuário não foi escapado")
	}
	rec = post("/primeiro-acesso", "login=joao&senha=senha-boa-123&confirmacao=senha-boa-124")
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "As senhas não conferem") {
		t.Errorf("senhas diferentes: %d", rec.Code)
	}
	// Página de erro precisa sair como HTML (cabeçalho como foi enviado):
	// sem Content-Type, com nosniff, o navegador mostraria o código-fonte.
	if ct := rec.Result().Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("erro do primeiro acesso sem Content-Type HTML: %q", ct)
	}
	if rec := post("/primeiro-acesso", "login=joao&senha=curta&confirmacao=curta"); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "pelo menos 8") {
		t.Errorf("senha curta: %d", rec.Code)
	}
	rec = post("/primeiro-acesso", "login=joao&senha=senha-boa-123&confirmacao=senha-boa-123&volta=/relatorios")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/relatorios" || !strings.Contains(rec.Header().Get("Set-Cookie"), sessionCookie+"=") {
		t.Fatalf("cadastro: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	// Depois do cadastro, ninguém refaz a senha pelo primeiro acesso, e ela vale no login.
	if rec := post("/primeiro-acesso", "login=joao&senha=outra-senha-1&confirmacao=outra-senha-1"); rec.Code != http.StatusConflict {
		t.Errorf("segundo cadastro: %d", rec.Code)
	}
	if rec := post("/entrar", "login=joao&senha=senha-boa-123"); rec.Code != http.StatusSeeOther {
		t.Errorf("login com a senha nova: %d", rec.Code)
	}
	if rec := post("/entrar", "login=joao&senha="); rec.Code != http.StatusUnauthorized {
		t.Errorf("com senha cadastrada, senha vazia é recusada: %d", rec.Code)
	}
	if rec := post("/entrar", "login=joao&senha=errada"); rec.Code != http.StatusUnauthorized || !strings.HasPrefix(rec.Result().Header.Get("Content-Type"), "text/html") {
		t.Errorf("login recusado: %d %q", rec.Code, rec.Result().Header.Get("Content-Type"))
	}
	if rec := post("/primeiro-acesso", "login=ninguem&senha=senha-boa-123&confirmacao=senha-boa-123"); rec.Code != http.StatusConflict {
		t.Errorf("login inexistente: %d", rec.Code)
	}
}

package webui

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aslam/internal/domain"
	"aslam/internal/store"
	"aslam/internal/web"
	"aslam/internal/wms"
	"aslam/internal/wms/banco"
	"aslam/internal/wms/ops"
	webassets "aslam/web"
	wmsassets "aslam/web/wms"
)

// Locais de carregamento (24/11/2026): a carga começa numa unidade (o 1º
// local: Unidade, Romaneio e Pedidos da carga) e complementa em até mais
// dois, cada um com unidade, romaneio e pedidos. Quem edita o Romaneio
// inclui, altera e remove; cada unidade vê a sua parte no filtro da tela.
func TestLocaisDeCarregamento(t *testing.T) {
	ctx := context.Background()
	velho := domain.Now
	domain.Now = func() time.Time { return time.Date(2026, 11, 24, 10, 0, 0, 0, domain.Loc) }
	defer func() { domain.Now = velho }()

	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "aslam.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	wb, err := banco.Abrir(filepath.Join(dir, "wms.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer wb.Fechar()
	srv, err := web.New(web.Config{Addr: ":0"}, st, webassets.FS, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	srv.AdicionarModulo(Novo(ops.Novo(wb), st, wmsassets.FS, dir))
	h := srv.Handler()
	entrar := func(login, perfil string) *cliente {
		u, err := st.CreateUser(ctx, store.Actor{Nome: "t"}, login, "Nome "+login, "senha-de-teste-1", perfil, false)
		if err != nil {
			t.Fatal(err)
		}
		tok, err := st.CreateSession(ctx, u, time.Hour, "", "")
		if err != nil {
			t.Fatal(err)
		}
		sess, _ := st.SessionByToken(ctx, tok)
		return &cliente{t: t, h: h, tok: tok, csrf: sess.CSRF}
	}
	adm := entrar("admin", store.PerfilAdmin)
	logi := entrar("lia", store.PerfilOperador)  // Logística em Sinop: edita o Romaneio
	port := entrar("joao", store.PerfilOperador) // Portaria em Matupá: não edita o Romaneio
	for _, u := range []struct{ login, grupo, unidade string }{{"lia", wms.GrupoPCP, "Sinop - MT"}, {"joao", wms.GrupoPortaria, "Matupá - MT"}} {
		if rec := adm.post("/wms/admin/usuarios", url.Values{"login": {u.login}, "grupo": {u.grupo}, "unidade": {u.unidade}, "ativo": {"1"}}); rec.Code != http.StatusSeeOther {
			t.Fatalf("cadastro de %s: %d", u.login, rec.Code)
		}
		nivelWMS(t, st, u.login, store.Edicao)
	}
	carga := func() *wms.Carga {
		t.Helper()
		c, err := wb.Carga(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	locais := func() []wms.Local {
		t.Helper()
		m, err := wb.LocaisDe(ctx, []int64{1})
		if err != nil {
			t.Fatal(err)
		}
		return m[1]
	}

	// A Nova carga tem os Pedidos (do 1º local) logo depois do Romaneio e o
	// bloco dos locais de carregamento complementares (para quem edita o
	// Romaneio), com as unidades do cadastro.
	b := logi.do("GET", "/wms/cargas/nova", nil, "", true).Body.String()
	if r, p, v := strings.Index(b, `name="romaneio"`), strings.Index(b, `name="pedidos"`), strings.Index(b, `name="volume_previsto"`); r < 0 || p < r || v < p {
		t.Error("Nova carga sem os Pedidos logo depois do Romaneio")
	}
	if !strings.Contains(b, "data-local-incluir") || !strings.Contains(b, `name="local_unidade"`) || !strings.Contains(b, `<option value="Matupá - MT">`) {
		t.Error("Nova carga sem o Incluir local de carregamento")
	}
	nova := func(c *cliente, us, rs, ps []string) (int, string) {
		t.Helper()
		v := url.Values{"mercado": {"ME"}, "tipo_carregamento": {"Carne com osso"}, "unidade": {"Sinop - MT"}, "romaneio": {"RM-1"}, "pedidos": {"51001 51002;51001"}, "data_carregamento": {"24/11/2026"},
			"local_unidade": us, "local_romaneio": rs, "local_pedidos": ps}
		rec := c.post("/wms/cargas", v)
		return rec.Code, rec.Header().Get("HX-Trigger")
	}
	// Recusados, e nada é gravado: a unidade inicial, unidade repetida, mais de 2.
	for _, c := range []struct {
		us  []string
		msg string
	}{{[]string{"Sinop - MT"}, "local inicial"}, {[]string{"Matupá - MT", "Matupá - MT"}, "local 2"},
		{[]string{"Matupá - MT", "Nova Canaã do Norte - MT", "Cuiabá - MT"}, "2 locais de carregamento"}} {
		if code, tr := nova(logi, c.us, nil, nil); code != http.StatusUnprocessableEntity || !strings.Contains(tr, c.msg) {
			t.Errorf("nova carga com %v: %d %s", c.us, code, tr)
		}
	}
	if cs, _ := wb.Todas(ctx); len(cs) != 0 {
		t.Fatalf("carga gravada com local recusado: %d", len(cs))
	}
	// A Portaria não abre carga (nem com locais).
	if code, _ := nova(port, []string{"Matupá - MT"}, nil, nil); code != http.StatusUnprocessableEntity {
		t.Errorf("portaria abrindo carga: %d", code)
	}
	// A Logística abre a carga com o local 2 (Matupá) e o 3 (Nova Canaã); o
	// bloco em branco é ignorado. O painel não abre sozinho.
	code, tr := nova(logi, []string{"Matupá - MT", "", "Nova Canaã do Norte - MT"}, []string{"rm-2", "", "RM-3"}, []string{"52001, 52002", "", "53001"})
	if code != 200 || !strings.Contains(tr, "2 local(is) de carregamento") || strings.Contains(tr, "wms-abrir") {
		t.Fatalf("nova carga com locais: %d %s", code, tr)
	}
	if c := carga(); c.V["pedidos"] != "51001, 51002" {
		t.Errorf("pedidos da carga: %q", c.V["pedidos"])
	}
	ls := locais()
	if len(ls) != 2 || ls[0].Seq != 2 || ls[0].Unidade != "Matupá - MT" || ls[0].Romaneio != "RM-2" || ls[0].Pedidos != "52001, 52002" ||
		ls[1].Seq != 3 || ls[1].Unidade != "Nova Canaã do Norte - MT" {
		t.Fatalf("locais gravados: %+v", ls)
	}
	// Os Pedidos seguem a permissão do Romaneio (sem coluna própria na matriz).
	if b := adm.do("GET", "/wms/admin/permissoes", nil, "", false).Body.String(); strings.Contains(b, `value="pedidos"`) {
		t.Error("Pedidos na matriz de permissões")
	}
	// No painel: alterar e remover; incluir, não (só na Nova carga).
	b = logi.do("GET", "/wms/cargas/1", nil, "", true).Body.String()
	if !strings.Contains(b, "Locais de carregamento") || strings.Contains(b, "/locais/novo") || !strings.Contains(b, `hx-get="/wms/cargas/1/locais/2"`) {
		t.Error("painel: sem os locais, com o Incluir, ou sem o Alterar")
	}
	if rec := logi.post("/wms/cargas/1/locais", url.Values{"seq": {"0"}, "unidade": {"Cuiabá - MT"}}); rec.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(rec.Header().Get("HX-Trigger"), "na Nova carga") {
		t.Errorf("incluir pelo painel: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	// A Portaria (não edita o Romaneio) não altera: sem o botão, e negado no log.
	if b := port.do("GET", "/wms/cargas/1", nil, "", true).Body.String(); strings.Contains(b, "/locais/2") {
		t.Error("Alterar local para quem não edita o Romaneio")
	}
	f0 := url.Values{"seq": {"2"}, "unidade": {"Matupá - MT"}, "romaneio": {"X"}, "orig_unidade": {"Matupá - MT"}, "orig_romaneio": {"RM-2"}, "orig_pedidos": {"52001, 52002"}}
	if rec := port.post("/wms/cargas/1/locais", f0); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Header().Get("HX-Trigger"), "PORTARIA") {
		t.Errorf("portaria alterando local: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	if b := adm.do("GET", "/wms/admin/log?res=NEGADO", nil, "", false).Body.String(); !strings.Contains(b, "joao") {
		t.Error("tentativa da Portaria fora do log")
	}

	// No painel: início e fim, e os três locais.
	b = adm.do("GET", "/wms/cargas/1", nil, "", true).Body.String()
	for _, s := range []string{"Sinop - MT → Nova Canaã do Norte - MT", "início Sinop - MT · fim Nova Canaã do Norte - MT", ">RM-2<", ">52001, 52002<", ">RM-3<"} {
		if !strings.Contains(b, s) {
			t.Errorf("painel sem %q", s)
		}
	}

	// O filtro de Matupá traz a carga com a parte de Matupá; o de Sinop, a
	// carga inteira (o 1º local), com o fim; Cuiabá não traz.
	b = port.do("GET", "/wms/tabela?u="+url.QueryEscape("Matupá - MT"), nil, "", true).Body.String()
	// (a parte de Matupá espera a confirmação da unidade: o romaneio só
	// aparece depois de confirmada).
	if !strings.Contains(b, `data-id="1"`) || !strings.Contains(b, ">52001, 52002<") || !strings.Contains(b, "local 2 · início Sinop - MT · pendente de confirmação") ||
		strings.Contains(b, `value="RM-1"`) {
		t.Error("filtro de Matupá sem a parte de Matupá")
	}
	b = logi.do("GET", "/wms/tabela?u="+url.QueryEscape("Sinop - MT"), nil, "", true).Body.String()
	if !strings.Contains(b, `value="RM-1"`) || !strings.Contains(b, `value="51001, 51002"`) || !strings.Contains(b, "+2 local(is) · fim Nova Canaã do Norte - MT") {
		t.Error("filtro de Sinop sem o 1º local ou sem o fim")
	}
	if b := adm.do("GET", "/wms/tabela?u="+url.QueryEscape("Cuiabá - MT"), nil, "", true).Body.String(); strings.Contains(b, `data-id="1"`) {
		t.Error("carga no filtro de uma unidade onde não carrega")
	}
	// A busca acha o romaneio e o pedido dos locais complementares.
	for _, q := range []string{"RM-3", "52002"} {
		if b := adm.do("GET", "/wms/tabela?u=*&q="+q, nil, "", true).Body.String(); !strings.Contains(b, `data-id="1"`) {
			t.Errorf("busca por %s sem a carga", q)
		}
	}

	// Alterar o local 2; com a janela desatualizada, recusado.
	f := url.Values{"seq": {"2"}, "unidade": {"Matupá - MT"}, "romaneio": {"RM-2B"}, "pedidos": {"52001"},
		"orig_unidade": {"Matupá - MT"}, "orig_romaneio": {"RM-2"}, "orig_pedidos": {"52001, 52002"}}
	if rec := logi.post("/wms/cargas/1/locais", f); rec.Code != 200 {
		t.Fatalf("alterar o local 2: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	if rec := logi.post("/wms/cargas/1/locais", f); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Header().Get("HX-Trigger"), "alterado por") {
		t.Errorf("janela desatualizada: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	// Remover o local 2: o 3 vira 2.
	f = url.Values{"orig_unidade": {"Matupá - MT"}, "orig_romaneio": {"RM-2B"}, "orig_pedidos": {"52001"}}
	if rec := logi.post("/wms/cargas/1/locais/2/remover", f); rec.Code != 200 {
		t.Fatalf("remover o local 2: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	if ls := locais(); len(ls) != 1 || ls[0].Seq != 2 || ls[0].Unidade != "Nova Canaã do Norte - MT" {
		t.Errorf("depois de remover: %+v", ls)
	}
	// O log da carga tem cada mudança.
	b = adm.do("GET", "/wms/cargas/1", nil, "", true).Body.String()
	for _, s := range []string{"Local 2 de carregamento", "Local 3 de carregamento", "removido", "romaneio RM-2B"} {
		if !strings.Contains(b, s) {
			t.Errorf("histórico sem %q", s)
		}
	}
	// Excluída a carga, os locais saem junto.
	if rec := adm.post("/wms/cargas/1/excluir", url.Values{"motivo": {"teste"}}); rec.Code != 200 {
		t.Fatalf("excluir: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	if ls := locais(); len(ls) != 0 {
		t.Errorf("locais de carga excluída: %+v", ls)
	}
}

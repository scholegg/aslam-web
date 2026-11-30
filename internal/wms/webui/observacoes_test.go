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

// Observações por filial (26/11/2026): a Nova carga traz a da unidade
// inicial e a de cada local; cada observação nova é um comentário à parte
// (quem e quando), nunca sobrescrito. A linha mostra a mais recente e o
// balão (ⓘ) com todas; no filtro da unidade de um local, só as dela. A da
// unidade inicial segue a permissão do campo Observações; a dos locais, a
// de quem edita o Romaneio.
func TestObservacoesPorFilial(t *testing.T) {
	ctx := context.Background()
	velho := domain.Now
	domain.Now = func() time.Time { return time.Date(2026, 11, 26, 10, 0, 0, 0, domain.Loc) }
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
		tok, _ := st.CreateSession(ctx, u, time.Hour, "", "")
		sess, _ := st.SessionByToken(ctx, tok)
		return &cliente{t: t, h: h, tok: tok, csrf: sess.CSRF}
	}
	adm := entrar("admin", store.PerfilAdmin)
	logi := entrar("lia", store.PerfilOperador)
	port := entrar("joao", store.PerfilOperador)
	mara := entrar("mara", store.PerfilOperador)
	for _, u := range []struct{ login, grupo, unidade string }{{"lia", wms.GrupoPCP, "Sinop - MT"}, {"joao", wms.GrupoPortaria, "Sinop - MT"},
		{"mara", wms.GrupoPCP, "Matupá - MT"}} {
		if rec := adm.post("/wms/admin/usuarios", url.Values{"login": {u.login}, "grupo": {u.grupo}, "unidade": {u.unidade}, "ativo": {"1"}}); rec.Code != http.StatusSeeOther {
			t.Fatalf("cadastro %s: %d", u.login, rec.Code)
		}
		nivelWMS(t, st, u.login, store.Edicao)
	}
	obsDe := func() []wms.Observacao {
		m, err := wb.ObservacoesDe(ctx, []int64{1})
		if err != nil {
			t.Fatal(err)
		}
		return m[1]
	}

	// Nova carga: a da unidade inicial (o campo Observações) e a de cada local.
	b := logi.do("GET", "/wms/cargas/nova", nil, "", true).Body.String()
	// A dos locais vem na confirmação da unidade (desde 29/11/2026); o
	// servidor aceita a que vier na Nova carga.
	if !strings.Contains(b, "Observações do Embarque") || strings.Contains(b, `name="local_obs"`) {
		t.Fatal("Nova carga: Observações do Embarque, sem as dos locais")
	}
	// MI/ME: obrigatório, com a opção em branco (sem texto) até a escolha.
	if !strings.Contains(b, `<select name="mercado" class="edit-input" required>
                    <option value=""></option>`) || strings.Contains(b, "escolha MI") {
		t.Error("MI/ME da Nova carga sem a opção em branco")
	}
	if rec := logi.post("/wms/cargas", url.Values{"mercado": {"MI"}, "tipo_carregamento": {"Carne com osso"}, "unidade": {"Sinop - MT"}, "romaneio": {"RM-1"}, "data_carregamento": {"26/11/2026"},
		"observacoes": {"Sinop: doca 3"}, "local_unidade": {"Matupá - MT", "Nova Canaã do Norte - MT"}}); rec.Code != 200 {
		t.Fatalf("nova carga: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	if os := obsDe(); len(os) != 1 || os[0].Unidade != "Sinop - MT" || os[0].Texto != "Sinop: doca 3" || os[0].Nome != "Nome lia" {
		t.Fatalf("observação da Nova carga: %+v", os)
	}
	if c, _ := wb.Carga(ctx, 1); c.V["observacoes"] != "" {
		t.Errorf("observação gravada no campo da carga: %q", c.V["observacoes"])
	}
	// Cada unidade escreve só as suas: Sinop não escreve a de Matupá, nem na
	// Nova carga; observação longa demais: nada é gravado.
	if rec := logi.post("/wms/cargas", url.Values{"mercado": {"MI"}, "tipo_carregamento": {"Carne com osso"}, "unidade": {"Sinop - MT"}, "romaneio": {"RM-8"}, "data_carregamento": {"26/11/2026"},
		"local_unidade": {"Matupá - MT"}, "local_obs": {"de Sinop"}}); rec.Code == 200 || !strings.Contains(rec.Header().Get("HX-Trigger"), "Cada unidade escreve s") {
		t.Errorf("Sinop escreveu a de Matupá na Nova carga: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	if rec := adm.post("/wms/cargas", url.Values{"mercado": {"MI"}, "tipo_carregamento": {"Carne com osso"}, "unidade": {"Sinop - MT"}, "romaneio": {"RM-9"}, "data_carregamento": {"26/11/2026"},
		"local_unidade": {"Matupá - MT"}, "local_obs": {strings.Repeat("x", 501)}}); rec.Code == 200 ||
		!strings.Contains(rec.Header().Get("HX-Trigger"), "Local 2 de carregamento") {
		t.Errorf("observação longa: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	// Matupá escreve a sua ao confirmar; o administrador, a de Nova Canaã.
	if rec := mara.post("/wms/cargas/1/locais/2/confirmar", url.Values{"romaneio": {"RM-2"}, "obs": {"Matupá: palete misto"}, "orig_unidade": {"Matupá - MT"}}); rec.Code != 200 {
		t.Fatalf("confirmar Matupá: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	if rec := adm.post("/wms/cargas/1/observacoes", url.Values{"unidade": {"Nova Canaã do Norte - MT"}, "texto": {"Canaã: lacre 778"}}); rec.Code != 200 {
		t.Fatalf("administrador na de Nova Canaã: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	if os := obsDe(); len(os) != 3 || os[1].Unidade != "Matupá - MT" || os[2].Unidade != "Nova Canaã do Norte - MT" {
		t.Fatalf("observações por unidade: %+v", os)
	}

	// Cada unidade vê só as suas, também em Todas e no painel (e no histórico).
	tem := func(b string, textos ...string) []bool {
		var r []bool
		for _, x := range textos {
			r = append(r, strings.Contains(b, x))
		}
		return r
	}
	for _, c := range []struct {
		quem       string
		cli        *cliente
		caminho    string
		sinop      bool
		matupa     bool
		canaa      bool
		formulario string
	}{
		{"Sinop em Todas", logi, "/wms/tabela?u=*", true, false, false, `name="unidade" value="Sinop - MT"`},
		{"Sinop na sua unidade", logi, "/wms/tabela", true, false, false, `name="unidade" value="Sinop - MT"`},
		{"Sinop no painel", logi, "/wms/cargas/1", true, false, false, `name="unidade" value="Sinop - MT"`},
		{"Matupá na sua unidade", mara, "/wms/tabela", false, true, false, `name="unidade" value="Matupá - MT"`},
		{"Matupá em Todas", mara, "/wms/tabela?u=*", false, true, false, `name="unidade" value="Matupá - MT"`},
		{"Matupá no painel", mara, "/wms/cargas/1", false, true, false, `name="unidade" value="Matupá - MT"`},
		{"administrador em Todas", adm, "/wms/tabela?u=*", true, true, true, `name="unidade" value="Sinop - MT"`},
	} {
		b := c.cli.do("GET", c.caminho, nil, "", true).Body.String()
		got := tem(b, "Sinop: doca 3", "Matupá: palete misto", "Canaã: lacre 778")
		if got[0] != c.sinop || got[1] != c.matupa || got[2] != c.canaa || !strings.Contains(b, c.formulario) {
			t.Errorf("%s: vê Sinop/Matupá/Canaã = %v, queria %v %v %v (formulário %v)", c.quem, got, c.sinop, c.matupa, c.canaa, strings.Contains(b, c.formulario))
		}
	}
	if b := logi.do("GET", "/wms/cargas/1", nil, "", true).Body.String(); strings.Count(b, `class="wms-obs-filial"`) != 1 || strings.Count(b, `class="wms-obs-form"`) != 1 {
		t.Error("painel de Sinop com filiais de outras unidades")
	}
	if b := adm.do("GET", "/wms/tabela?u=*", nil, "", true).Body.String(); !strings.Contains(b, "Sinop - MT · início") || !strings.Contains(b, "Matupá - MT · local 2") ||
		!strings.Contains(b, "Nova Canaã do Norte - MT · local 3") || !strings.Contains(b, "<b>3</b>") {
		t.Error("balão do administrador sem as filiais")
	}

	// Comentários novos: somam, não sobrescrevem; cada um vai ao log.
	domain.Now = func() time.Time { return time.Date(2026, 11, 26, 10, 30, 0, 0, domain.Loc) }
	rec := logi.post("/wms/cargas/1/observacoes", url.Values{"unidade": {"Sinop - MT"}, "texto": {"  Motorista   chega às 14h "}, "origem": {"linha"}})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `<span class="wms-obs-ult">Motorista chega às 14h</span>`) || !strings.Contains(rec.Body.String(), "<b>2</b>") {
		t.Fatalf("nova observação na linha: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	if os := obsDe(); len(os) != 4 || os[0].Texto != "Sinop: doca 3" || os[3].Texto != "Motorista chega às 14h" {
		t.Errorf("observações acumuladas: %+v", os)
	}
	if l, _ := wb.Log(ctx, banco.FiltroLog{CargaID: 1, Limite: 1}); len(l) == 0 || l[0].Campo != "Observações · Sinop - MT" || l[0].Novo != "Motorista chega às 14h" {
		t.Errorf("log da observação: %+v", l)
	}
	// Na unidade de outro: recusada e no log; vazia, de unidade que não
	// carrega na carga, ou pelo campo: recusadas.
	for _, c := range []struct {
		cli     *cliente
		unidade string
	}{{logi, "Matupá - MT"}, {mara, "Sinop - MT"}} {
		rec := c.cli.post("/wms/cargas/1/observacoes", url.Values{"unidade": {c.unidade}, "texto": {"de outra unidade"}})
		if rec.Code == 200 || !strings.Contains(rec.Header().Get("HX-Trigger"), "Cada unidade escreve s") {
			t.Errorf("escreveu na de %s: %d %s", c.unidade, rec.Code, rec.Header().Get("HX-Trigger"))
		}
	}
	if l, _ := wb.Log(ctx, banco.FiltroLog{CargaID: 1, Limite: 1}); len(l) == 0 || l[0].Resultado != banco.ResNegado {
		t.Errorf("tentativa na unidade de outro fora do log: %+v", l)
	}
	for _, v := range []url.Values{{"texto": {"   "}}, {"unidade": {"Cuiabá - MT"}, "texto": {"x"}}} {
		if rec := logi.post("/wms/cargas/1/observacoes", v); rec.Code == 200 {
			t.Errorf("observação aceita: %v", v)
		}
	}
	if rec := adm.post("/wms/cargas/1/campo", url.Values{"campo": {"observacoes"}, "valor": {"x"}, "orig": {""}}); rec.Code == 200 ||
		!strings.Contains(rec.Header().Get("HX-Trigger"), "n\\u00e3o se alteram") {
		t.Errorf("observação sobrescrita pelo campo: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	// A Portaria de Sinop lê as de Sinop, sem gravar.
	if rec := port.post("/wms/cargas/1/observacoes", url.Values{"unidade": {"Sinop - MT"}, "texto": {"x"}}); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("portaria gravou observação: %d", rec.Code)
	}
	if len(obsDe()) != 4 {
		t.Error("observação gravada sem permissão")
	}
	if b := port.do("GET", "/wms/cargas/1", nil, "", true).Body.String(); strings.Contains(b, `class="wms-obs-form"`) || !strings.Contains(b, "Sinop: doca 3") ||
		strings.Contains(b, "Canaã: lacre 778") || !strings.Contains(b, "26/11/2026 10:30") {
		t.Error("painel da portaria: lê as de Sinop, sem gravar e sem as de outras unidades")
	}
}

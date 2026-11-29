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
	for login, grupo := range map[string]string{"lia": wms.GrupoLogistica, "joao": wms.GrupoPortaria} {
		if rec := adm.post("/wms/admin/usuarios", url.Values{"login": {login}, "grupo": {grupo}, "unidade": {"Sinop - MT"}, "ativo": {"1"}}); rec.Code != http.StatusSeeOther {
			t.Fatalf("cadastro %s: %d", login, rec.Code)
		}
		nivelWMS(t, st, login, store.Edicao)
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
	if rec := logi.post("/wms/cargas", url.Values{"mercado": {"MI"}, "unidade": {"Sinop - MT"}, "romaneio": {"RM-1"}, "data_carregamento": {"26/11/2026"},
		"observacoes":   {"Sinop: doca 3"},
		"local_unidade": {"Matupá - MT", "Nova Canaã do Norte - MT"}, "local_romaneio": {"RM-2", "RM-3"}, "local_pedidos": {"", ""},
		"local_obs": {"Matupá: palete misto", ""}}); rec.Code != 200 {
		t.Fatalf("nova carga: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	os := obsDe()
	if len(os) != 2 || os[0].Unidade != "Sinop - MT" || os[0].Texto != "Sinop: doca 3" || os[0].Nome != "Nome lia" ||
		os[1].Unidade != "Matupá - MT" || os[1].Texto != "Matupá: palete misto" {
		t.Fatalf("observações da Nova carga: %+v", os)
	}
	if c, _ := wb.Carga(ctx, 1); c.V["observacoes"] != "" {
		t.Errorf("observação gravada no campo da carga: %q", c.V["observacoes"])
	}
	// Observação longa demais num local: nada é gravado.
	if rec := logi.post("/wms/cargas", url.Values{"mercado": {"MI"}, "unidade": {"Sinop - MT"}, "romaneio": {"RM-9"}, "data_carregamento": {"26/11/2026"},
		"local_unidade": {"Matupá - MT"}, "local_obs": {strings.Repeat("x", 501)}}); rec.Code == 200 ||
		!strings.Contains(rec.Header().Get("HX-Trigger"), "Local 2 de carregamento") {
		t.Errorf("observação longa: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}

	// Na linha (todas as unidades): a mais recente, o ⓘ com as 2 e o balão
	// com as filiais; a nova grava na unidade inicial.
	b = logi.do("GET", "/wms/tabela?u=*", nil, "", true).Body.String()
	if !strings.Contains(b, `<span class="wms-obs-ult">Matupá: palete misto</span>`) || !strings.Contains(b, `data-obs-tip`) || !strings.Contains(b, "<b>2</b>") ||
		!strings.Contains(b, "Sinop - MT · início") || !strings.Contains(b, "Matupá - MT · local 2") || !strings.Contains(b, "Nova Canaã do Norte - MT · local 3") ||
		!strings.Contains(b, `name="unidade" value="Sinop - MT"`) || !strings.Contains(b, "Nome lia · 26/11 10:00") {
		t.Fatalf("linha com as observações:\n%s", b)
	}
	// No filtro de Matupá (um local), só as de Matupá; a nova grava em Matupá.
	b = logi.do("GET", "/wms/tabela?u="+url.QueryEscape("Matupá - MT"), nil, "", true).Body.String()
	if !strings.Contains(b, `name="unidade" value="Matupá - MT"`) || strings.Contains(b, "Sinop: doca 3") || !strings.Contains(b, "Matupá: palete misto") {
		t.Errorf("linha no filtro de Matupá:\n%s", b)
	}

	// Comentários novos: somam, não sobrescrevem; cada um vai ao log.
	domain.Now = func() time.Time { return time.Date(2026, 11, 26, 10, 30, 0, 0, domain.Loc) }
	rec := logi.post("/wms/cargas/1/observacoes", url.Values{"unidade": {"Sinop - MT"}, "texto": {"  Motorista   chega às 14h "}, "origem": {"linha"}})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `<span class="wms-obs-ult">Motorista chega às 14h</span>`) || !strings.Contains(rec.Body.String(), "<b>3</b>") {
		t.Fatalf("nova observação na linha: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	rec = logi.post("/wms/cargas/1/observacoes", url.Values{"unidade": {"Nova Canaã do Norte - MT"}, "texto": {"Canaã: lacre 778"}})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Canaã: lacre 778") || !strings.Contains(rec.Body.String(), "wms-obs-form") {
		t.Fatalf("nova observação no painel: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	if os := obsDe(); len(os) != 4 || os[0].Texto != "Sinop: doca 3" || os[2].Texto != "Motorista chega às 14h" || os[3].Unidade != "Nova Canaã do Norte - MT" {
		t.Errorf("observações acumuladas: %+v", os)
	}
	if l, _ := wb.Log(ctx, banco.FiltroLog{CargaID: 1, Limite: 3}); len(l) == 0 || l[0].Campo != "Observações · Nova Canaã do Norte - MT" || l[0].Novo != "Canaã: lacre 778" {
		t.Errorf("log da observação: %+v", l)
	}
	// Vazia, de unidade que não carrega na carga, ou pelo campo: recusadas.
	for _, v := range []url.Values{{"texto": {"   "}}, {"unidade": {"Cuiabá - MT"}, "texto": {"x"}}} {
		if rec := logi.post("/wms/cargas/1/observacoes", v); rec.Code == 200 {
			t.Errorf("observação aceita: %v", v)
		}
	}
	if rec := adm.post("/wms/cargas/1/campo", url.Values{"campo": {"observacoes"}, "valor": {"x"}, "orig": {""}}); rec.Code == 200 ||
		!strings.Contains(rec.Header().Get("HX-Trigger"), "n\\u00e3o se alteram") {
		t.Errorf("observação sobrescrita pelo campo: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	// A Portaria não escreve (nem a da unidade inicial, nem a dos locais).
	if rec := port.post("/wms/cargas/1/observacoes", url.Values{"unidade": {"Matupá - MT"}, "texto": {"x"}}); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("portaria gravou observação: %d", rec.Code)
	}
	if l, _ := wb.Log(ctx, banco.FiltroLog{CargaID: 1, Limite: 1}); len(l) == 0 || l[0].Resultado != banco.ResNegado {
		t.Errorf("tentativa da portaria fora do log: %+v", l)
	}
	if len(obsDe()) != 4 {
		t.Error("observação gravada sem permissão")
	}
	// O painel da carga: as filiais, cada uma com as suas e a nova.
	b = logi.do("GET", "/wms/cargas/1", nil, "", true).Body.String()
	if strings.Count(b, `class="wms-obs-filial"`) != 3 || strings.Count(b, `class="wms-obs-form"`) != 3 || !strings.Contains(b, "26/11/2026 10:30") {
		t.Error("painel da carga sem as observações por filial")
	}
	if b := port.do("GET", "/wms/cargas/1", nil, "", true).Body.String(); strings.Contains(b, `class="wms-obs-form"`) || !strings.Contains(b, "Canaã: lacre 778") {
		t.Error("painel da portaria: lê as observações, sem gravar")
	}
}

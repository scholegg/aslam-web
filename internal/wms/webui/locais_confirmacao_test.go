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

// Confirmação dos locais (29/11/2026): quem abre a carga só indica as
// unidades adicionais; a parte de cada uma fica pendente na tela daquela
// unidade, com o card "Pendentes de confirmação" (só para quem inclui e
// altera as cargas), até os usuários dela que editam o Romaneio
// preencherem romaneio, pedidos, pesos e observação e confirmarem.
func TestConfirmacaoDosLocais(t *testing.T) {
	ctx := context.Background()
	velho := domain.Now
	domain.Now = func() time.Time { return time.Date(2026, 11, 29, 10, 0, 0, 0, domain.Loc) }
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
	sinop := entrar("lia", store.PerfilOperador)
	matupa := entrar("mara", store.PerfilOperador)
	portMat := entrar("joao", store.PerfilOperador)
	for _, u := range []struct{ login, grupo, unidade string }{{"lia", wms.GrupoPCP, "Sinop - MT"}, {"mara", wms.GrupoPCP, "Matupá - MT"},
		{"joao", wms.GrupoPortaria, "Matupá - MT"}} {
		if rec := adm.post("/wms/admin/usuarios", url.Values{"login": {u.login}, "grupo": {u.grupo}, "unidade": {u.unidade}, "ativo": {"1"}}); rec.Code != http.StatusSeeOther {
			t.Fatalf("cadastro %s: %d", u.login, rec.Code)
		}
		nivelWMS(t, st, u.login, store.Edicao)
	}
	locais := func() []wms.Local {
		m, err := wb.LocaisDe(ctx, []int64{1})
		if err != nil {
			t.Fatal(err)
		}
		return m[1]
	}

	// A Nova carga só indica a unidade adicional.
	b := sinop.do("GET", "/wms/cargas/nova", nil, "", true).Body.String()
	if !strings.Contains(b, `name="local_unidade"`) || strings.Contains(b, `name="local_romaneio"`) || strings.Contains(b, `name="local_pedidos"`) ||
		!strings.Contains(b, "a unidade preenche e confirma") {
		t.Fatal("Nova carga: só a unidade dos locais")
	}
	if rec := sinop.post("/wms/cargas", url.Values{"mercado": {"MI"}, "tipo_carregamento": {"Carne com osso"}, "unidade": {"Sinop - MT"}, "romaneio": {"RM-1"}, "data_carregamento": {"29/11/2026"},
		"local_unidade": {"Matupá - MT"}}); rec.Code != 200 {
		t.Fatalf("nova carga: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	if ls := locais(); len(ls) != 1 || !ls[0].Pendente() || ls[0].Romaneio != "" {
		t.Fatalf("local pendente: %+v", ls)
	}

	// Matupá (Logística): o card com 1 pendente e a linha com o Confirmar.
	b = matupa.do("GET", "/wms", nil, "", false).Body.String()
	if !strings.Contains(b, `data-foco="pend" data-pend-n="1"`) || !strings.Contains(b, "parte de Matupá - MT a confirmar") ||
		!strings.Contains(b, `hx-get="/wms/cargas/1/locais/2/confirmar"`) || !strings.Contains(b, "wms-pend") {
		t.Fatalf("tela de Matupá sem a pendência:\n%s", b)
	}
	// O foco "pend" filtra só as cargas pendentes.
	if b := matupa.do("GET", "/wms/tabela?f=pend", nil, "", true).Body.String(); !strings.Contains(b, `data-id="1"`) {
		t.Error("foco pend sem a carga pendente")
	}
	// Sinop: o card com 0 (a pendência é de Matupá) e a marca na linha; não confirma.
	b = sinop.do("GET", "/wms", nil, "", false).Body.String()
	if !strings.Contains(b, `data-pend-n="0"`) || !strings.Contains(b, "1 pendente(s)") || strings.Contains(b, "/locais/2/confirmar") {
		t.Errorf("tela de Sinop:\n%s", b)
	}
	if b := sinop.do("GET", "/wms/tabela?f=pend", nil, "", true).Body.String(); strings.Contains(b, `data-id="1"`) {
		t.Error("foco pend de Sinop com a pendência de Matupá")
	}
	// A Portaria de Matupá não inclui nem altera cargas: sem card e sem Confirmar.
	if b := portMat.do("GET", "/wms", nil, "", false).Body.String(); strings.Contains(b, "data-pend-n") || strings.Contains(b, "/confirmar") {
		t.Error("portaria com o card ou o Confirmar")
	}
	// O administrador vê todas as pendências.
	if b := adm.do("GET", "/wms?u=*", nil, "", false).Body.String(); !strings.Contains(b, `data-pend-n="1"`) {
		t.Error("card do administrador")
	}

	// Quem não é de Matupá não confirma (e fica no log).
	confirmar := url.Values{"romaneio": {"RM-2"}, "pedidos": {"52001 52002"}, "peso_pedido": {"8.000"}, "peso_maximo": {"9.500"}, "obs": {"Matupá: doca 2"},
		"orig_unidade": {"Matupá - MT"}}
	if rec := sinop.post("/wms/cargas/1/locais/2/confirmar", confirmar); rec.Code == 200 || !strings.Contains(rec.Header().Get("HX-Trigger"), "confirmada pelos usu") {
		t.Errorf("Sinop confirmou a parte de Matupá: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	if l, _ := wb.Log(ctx, banco.FiltroLog{CargaID: 1, Limite: 1}); len(l) == 0 || l[0].Resultado != banco.ResNegado {
		t.Errorf("tentativa negada fora do log: %+v", l)
	}
	if rec := portMat.post("/wms/cargas/1/locais/2/confirmar", confirmar); rec.Code == 200 {
		t.Error("portaria confirmou")
	}

	// Matupá abre a janela e confirma.
	if b := matupa.do("GET", "/wms/cargas/1/locais/2/confirmar", nil, "", true).Body.String(); !strings.Contains(b, "Confirmar Matupá - MT · carga 1") ||
		!strings.Contains(b, `name="peso_pedido"`) || !strings.Contains(b, `name="obs"`) {
		t.Fatalf("janela de confirmação:\n%s", b)
	}
	rec := matupa.post("/wms/cargas/1/locais/2/confirmar", confirmar)
	if rec.Code != 200 || !strings.Contains(rec.Header().Get("HX-Trigger"), "Parte de Matup\\u00e1 - MT confirmada na carga 1") ||
		!strings.Contains(rec.Header().Get("HX-Trigger"), `"wms-carga":1`) {
		t.Fatalf("confirmar: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	ls := locais()
	if ls[0].Pendente() || ls[0].ConfirmadoPor != "Nome mara" || ls[0].Romaneio != "RM-2" || ls[0].Pedidos != "52001, 52002" ||
		ls[0].PesoPedido != "8000" || ls[0].PesoMaximo != "9500" {
		t.Errorf("local confirmado: %+v", ls[0])
	}
	if obs, _ := wb.ObservacoesDe(ctx, []int64{1}); len(obs[1]) != 1 || obs[1][0].Unidade != "Matupá - MT" || obs[1][0].Texto != "Matupá: doca 2" {
		t.Errorf("observação da confirmação: %+v", obs[1])
	}
	if l, _ := wb.Log(ctx, banco.FiltroLog{CargaID: 1, Limite: 1}); len(l) == 0 || l[0].Anterior != "pendente de confirmação" || !strings.Contains(l[0].Novo, "confirmado") {
		t.Errorf("log da confirmação: %+v", l)
	}
	// Depois de confirmada: o card zera, a linha mostra o romaneio, e não confirma de novo.
	b = matupa.do("GET", "/wms", nil, "", false).Body.String()
	if !strings.Contains(b, `data-pend-n="0"`) || !strings.Contains(b, ">RM-2<") || strings.Contains(b, "/locais/2/confirmar") {
		t.Error("tela de Matupá depois da confirmação")
	}
	if rec := matupa.post("/wms/cargas/1/locais/2/confirmar", confirmar); rec.Code == 200 {
		t.Error("confirmou duas vezes")
	}
	// O painel mostra quem confirmou.
	if b := sinop.do("GET", "/wms/cargas/1", nil, "", true).Body.String(); !strings.Contains(b, "confirmado · Nome mara") {
		t.Error("painel sem a confirmação")
	}

	// Alterar o local na mesma unidade mantém a confirmação; trocar a
	// unidade volta a pendência (a nova unidade confirma).
	alt := url.Values{"seq": {"2"}, "unidade": {"Matupá - MT"}, "romaneio": {"RM-2B"}, "pedidos": {"52001, 52002"}, "peso_pedido": {"8.000"}, "peso_maximo": {"9.500"},
		"orig_unidade": {"Matupá - MT"}, "orig_romaneio": {"RM-2"}, "orig_pedidos": {"52001, 52002"}, "orig_peso_pedido": {"8000"}, "orig_peso_maximo": {"9500"}}
	if rec := sinop.post("/wms/cargas/1/locais", alt); rec.Code != 200 || locais()[0].Pendente() {
		t.Errorf("alterar na mesma unidade: %d %+v", rec.Code, locais()[0])
	}
	alt.Set("unidade", "Nova Canaã do Norte - MT")
	alt.Set("orig_romaneio", "RM-2B")
	if rec := sinop.post("/wms/cargas/1/locais", alt); rec.Code != 200 || !locais()[0].Pendente() {
		t.Errorf("trocar a unidade: %d %+v", rec.Code, locais()[0])
	}
}

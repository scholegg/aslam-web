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

// Pesos dos locais de carregamento (26/11/2026): cada local tem o seu Peso
// Pedido e o seu Peso Máximo (na Nova carga e na janela do local, por quem
// altera os locais); os da carga são os da unidade inicial. A linha mostra,
// em Todas, os da unidade inicial e o total da carga; no filtro da unidade
// de um local, os dele. O painel tem os de cada local e o total.
func TestPesosDosLocais(t *testing.T) {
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
	port := entrar("joao", store.PerfilOperador)
	if rec := adm.post("/wms/admin/usuarios", url.Values{"login": {"joao"}, "grupo": {wms.GrupoPortaria}, "unidade": {"Sinop - MT"}, "ativo": {"1"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("cadastro: %d", rec.Code)
	}
	nivelWMS(t, st, "joao", store.Edicao)
	locais := func() []wms.Local {
		m, err := wb.LocaisDe(ctx, []int64{1})
		if err != nil {
			t.Fatal(err)
		}
		return m[1]
	}

	// Desde 29/11/2026 a Nova carga só indica a unidade dos locais: os pesos
	// vêm na confirmação da unidade (o servidor aceita os que vierem).
	if b := adm.do("GET", "/wms/cargas/nova", nil, "", true).Body.String(); strings.Contains(b, `name="local_peso_pedido"`) {
		t.Fatal("Nova carga com os pesos dos locais")
	}
	base := url.Values{"mercado": {"MI"}, "tipo_carregamento": {"Carne com osso"}, "unidade": {"Sinop - MT"}, "romaneio": {"RM-1"}, "data_carregamento": {"26/11/2026"},
		"volume_previsto": {"20.000"}, "peso_maximo": {"22.000"},
		"local_unidade": {"Matupá - MT", "Nova Canaã do Norte - MT"}, "local_romaneio": {"RM-2", "RM-3"}, "local_pedidos": {"", ""}, "local_obs": {"", ""}}
	// Peso inválido num local: nada é gravado.
	v := url.Values{}
	for k, x := range base {
		v[k] = x
	}
	v["local_peso_pedido"], v["local_peso_maximo"] = []string{"oito mil", ""}, []string{"", ""}
	if rec := adm.post("/wms/cargas", v); rec.Code == 200 || !strings.Contains(rec.Header().Get("HX-Trigger"), "Local 2 de carregamento: Peso Pedido") {
		t.Fatalf("peso inválido: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	v["local_peso_pedido"], v["local_peso_maximo"] = []string{"8.000", "4.500,5"}, []string{"9.000", ""}
	if rec := adm.post("/wms/cargas", v); rec.Code != 200 {
		t.Fatalf("nova carga: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	ls := locais()
	if len(ls) != 2 || ls[0].PesoPedido != "8000" || ls[0].PesoMaximo != "9000" || ls[1].PesoPedido != "4500.5" || ls[1].PesoMaximo != "" {
		t.Fatalf("pesos dos locais: %+v", ls)
	}
	if c, _ := wb.Carga(ctx, 1); c.V["volume_previsto"] != "20000" || wms.PesoTotal(c, ls, wms.CampoPesoPedido) != "32500.5" || wms.PesoTotal(c, ls, wms.CampoPesoMaximo) != "31000" {
		t.Errorf("totais: %v", c.V)
	}

	// Todas: os da unidade inicial (editáveis) e o total da carga.
	b := adm.do("GET", "/wms/tabela?u=*", nil, "", true).Body.String()
	if !strings.Contains(b, `value="20.000"`) || !strings.Contains(b, ">total 32.500,5</span>") || !strings.Contains(b, ">total 31.000</span>") {
		t.Errorf("linha em Todas sem o total:\n%s", b)
	}
	// No filtro de Matupá (local 2), os pesos dele, sem o total.
	b = adm.do("GET", "/wms/tabela?u="+url.QueryEscape("Matupá - MT"), nil, "", true).Body.String()
	if !strings.Contains(b, `title="Peso pedido do local 2">8.000</span>`) || !strings.Contains(b, `title="Peso máximo do local 2">9.000</span>`) || strings.Contains(b, "total 32.500,5") {
		t.Errorf("linha no filtro de Matupá:\n%s", b)
	}
	// O painel: os pesos de cada local e o total.
	b = adm.do("GET", "/wms/cargas/1", nil, "", true).Body.String()
	if !strings.Contains(b, "Peso pedido (kg)</th>") || !strings.Contains(b, "4.500,5") || !strings.Contains(b, "Total da carga") || !strings.Contains(b, "32.500,5") {
		t.Error("painel sem os pesos dos locais")
	}

	// A janela do local altera os pesos (com o valor que a janela viu).
	b = adm.do("GET", "/wms/cargas/1/locais/3", nil, "", true).Body.String()
	if !strings.Contains(b, `name="peso_pedido" class="edit-input" value="4.500,5"`) || !strings.Contains(b, `name="orig_peso_pedido" value="4500.5"`) {
		t.Fatalf("janela do local sem os pesos:\n%s", b)
	}
	local3 := url.Values{"seq": {"3"}, "unidade": {"Nova Canaã do Norte - MT"}, "romaneio": {"RM-3"}, "peso_pedido": {"5.000"}, "peso_maximo": {"6.000"},
		"orig_unidade": {"Nova Canaã do Norte - MT"}, "orig_romaneio": {"RM-3"}, "orig_peso_pedido": {"4500.5"}, "orig_peso_maximo": {""}}
	if rec := adm.post("/wms/cargas/1/locais", local3); rec.Code != 200 {
		t.Fatalf("alterar os pesos do local: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	if ls := locais(); ls[1].PesoPedido != "5000" || ls[1].PesoMaximo != "6000" {
		t.Errorf("pesos alterados: %+v", ls[1])
	}
	if l, _ := wb.Log(ctx, banco.FiltroLog{CargaID: 1, Limite: 1}); len(l) == 0 || !strings.Contains(l[0].Anterior, "peso pedido 4.500,5 kg") || !strings.Contains(l[0].Novo, "peso máximo 6.000 kg") {
		t.Errorf("log dos pesos: %+v", l)
	}
	// Janela desatualizada (o peso mudou depois que abriu): recusada.
	if rec := adm.post("/wms/cargas/1/locais", local3); rec.Code == 200 {
		t.Error("conflito nos pesos do local não apontado")
	}
	// Quem não altera os locais (a Portaria) não altera os pesos deles.
	local3.Set("orig_peso_pedido", "5000")
	local3.Set("orig_peso_maximo", "6000")
	local3.Set("peso_pedido", "1")
	if rec := port.post("/wms/cargas/1/locais", local3); rec.Code == 200 || locais()[1].PesoPedido != "5000" {
		t.Errorf("portaria alterou o peso do local: %d", rec.Code)
	}
}

package web

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"aslam/internal/domain"
	"aslam/internal/store"
)

// Período do mapa, sem escolha de mês nem de semana: as viagens do mês
// atual e as do mês anterior ainda não entregues.
func TestMapaPeriodo(t *testing.T) {
	velho := domain.Now
	domain.Now = func() time.Time { return time.Date(2026, 7, 5, 10, 0, 0, 0, domain.Loc) }
	t.Cleanup(func() { domain.Now = velho })
	ctx := context.Background()
	a := novoAmbiente(t, Config{})
	docs := []struct {
		mes      int
		ae, sit  string
		uf       string
		entregue bool
	}{
		{6, "J1", "EM VIAGEM", "SP", false},        // junho, aberta: entra
		{6, "J2", "ENTREGUE/COLETADO", "PR", true}, // junho, entregue: fora
		{7, "L1", "EM VIAGEM", "MG", false},        // julho: entra
		{7, "L2", "ENTREGUE/COLETADO", "GO", true}, // julho, entregue: entra
	}
	if err := a.st.Write(ctx, store.Actor{Nome: "t"}, func(tx *store.Tx) error {
		for i, d := range docs {
			if err := tx.EnsureComp(store.Comp{Ano: 2026, Mes: d.mes}); err != nil {
				return err
			}
			if err := tx.InsertTrip(&domain.Trip{Ano: 2026, Mes: d.mes, Ordem: int64(i + 1), CidadeOrigem: "SINOP", AutEmbarque: d.ae, Situacao: d.sit,
				SituacaoTempoEntregaTratativa: "NO PRAZO", Documento: strconv.Itoa(100 + i), Destinatario: "CLIENTE", EstadoDestinatario: d.uf}, "teste"); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	v, err := a.srv.buildMapa(ctx, url.Values{"c": {"2026-06"}, "sem": {"23"}}) // o endereço antigo não muda o período
	if err != nil {
		t.Fatal(err)
	}
	var aes []string
	for _, mv := range v.Viagens {
		aes = append(aes, mv.AE)
	}
	if strings.Join(aes, ",") != "J1,L1,L2" && strings.Join(aes, ",") != "L1,L2,J1" {
		t.Errorf("viagens do mapa: %v", aes)
	}
	if v.Total != 3 || v.Comps != "2026-06 2026-07" || v.Escopo != "Julho e abertas de junho" {
		t.Errorf("período: total %d, competências %q, escopo %q", v.Total, v.Comps, v.Escopo)
	}
}

// Administração do mapa: quem tem acesso total ao mapa marca o que cada
// usuário (ativo, com acesso ao mapa) vê; sem marcar, nada além do mapa.
func TestMapaAdmin(t *testing.T) {
	noFimDeJunho(t)
	ctx := context.Background()
	a := novoAmbiente(t, Config{})
	adm := a.usuario("adm", "senha-de-teste-1", store.PerfilAdmin)
	vis := a.usuario("vis", "senha-de-teste-1", store.PerfilVisualizacao)
	oper := a.usuario("oper", "senha-de-teste-1", store.PerfilOperador)
	inativo := a.usuario("inativo", "senha-de-teste-1", store.PerfilVisualizacao)
	if err := a.st.UpdateUser(ctx, store.Actor{Nome: "t"}, inativo.u.ID, "inativo", store.PerfilVisualizacao, false, map[string]int{"mapa": 1}); err != nil {
		t.Fatal(err)
	}

	// Sem configurar: só o mapa (sem busca, MI/ME, km nem relatório); o
	// filtro de mercado no endereço não vale.
	b := a.req(&vis, "GET", "/mapa?mi=0", "", nil).Body.String()
	if !strings.Contains(b, `id="mapa"`) || strings.Contains(b, `id="mpaBusca"`) || strings.Contains(b, "data-mpa-mercado") || !strings.Contains(b, `data-mi="1"`) ||
		strings.Contains(b, "data-mpa-relatorio-km") || strings.Contains(b, `href="/mapa/admin"`) {
		t.Error("usuário não configurado vê itens do mapa")
	}
	if rec := a.req(&vis, "POST", "/mapa/relatorio-km", "", nil); rec.Code == 200 {
		t.Error("Relatório de Km sem o item")
	}
	if rec := a.req(&vis, "GET", "/mapa/admin", "", nil); rec.Code == 200 {
		t.Error("administração do mapa aberta para quem só vê o mapa")
	}

	// O painel: só os ativos com acesso ao mapa.
	b = a.req(&adm, "GET", "/mapa/admin", "", nil).Body.String()
	if !strings.Contains(b, "O que cada usuário vê no mapa") || !strings.Contains(b, ">vis<") || !strings.Contains(b, ">adm<") ||
		strings.Contains(b, ">oper<") || strings.Contains(b, ">inativo<") || !strings.Contains(b, `name="i_`+strconv.FormatInt(vis.u.ID, 10)+`" value="mapa_busca"`) {
		t.Errorf("painel do mapa: %s", b)
	}
	if mb := a.req(&adm, "GET", "/mapa", "", nil).Body.String(); !strings.Contains(mb, `href="/mapa/admin"`) {
		t.Error("mapa sem o botão da administração para quem tem acesso total")
	}

	// Gravar: busca e MI/ME para vis; item estranho e usuário fora da lista
	// (operador) não passam; quem não é administrador do mapa não grava.
	vid, oid := strconv.FormatInt(vis.u.ID, 10), strconv.FormatInt(oper.u.ID, 10)
	form := url.Values{"csrf": {adm.csrf}, "u": {vid, oid, strconv.FormatInt(adm.u.ID, 10)},
		"i_" + vid: {"mapa_busca", "mapa_mercado", "mapa"}, "i_" + oid: {"mapa_km"}}
	if rec := a.req(&vis, "POST", "/mapa/admin", form.Encode(), nil); rec.Code == 303 && rec.Header().Get("Location") == "/mapa/admin" {
		t.Error("quem só vê o mapa gravou a administração")
	}
	if rec := a.req(&adm, "POST", "/mapa/admin", form.Encode(), nil); rec.Code != 303 || rec.Header().Get("Location") != "/mapa/admin" {
		t.Fatalf("gravar: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	v, _ := a.st.UserByID(ctx, vis.u.ID)
	o, _ := a.st.UserByID(ctx, oper.u.ID)
	ad, _ := a.st.UserByID(ctx, adm.u.ID)
	if !v.Pode("mapa_busca", 1) || !v.Pode("mapa_mercado", 1) || v.Pode("mapa_km", 1) || v.Nivel("mapa") != 1 || o.Pode("mapa_km", 1) || ad.Pode("mapa_busca", 1) {
		t.Errorf("gravado: vis %v, oper %v, adm %v", v.Acessos, o.Acessos, ad.Acessos)
	}
	b = a.req(&vis, "GET", "/mapa?mi=0", "", nil).Body.String()
	if !strings.Contains(b, `id="mpaBusca"`) || !strings.Contains(b, `data-mpa-mercado="me" checked`) || !strings.Contains(b, `data-mi="0"`) || strings.Contains(b, "data-mpa-relatorio-km") {
		t.Error("depois de marcar, o usuário não vê a busca e o MI/ME")
	}
}

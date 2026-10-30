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

// Administração do mapa: só os administradores do sistema (acesso total a
// Usuários) marcam o que cada usuário (ativo, com acesso ao mapa) vê; sem
// marcar, nada além do mapa.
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
	// Vê Usuários, mas não é administrador do sistema (sem acesso total).
	consulta := a.usuario("consulta", "senha-de-teste-1", store.PerfilVisualizacao)
	if err := a.st.UpdateUser(ctx, store.Actor{Nome: "t"}, consulta.u.ID, "consulta", store.PerfilVisualizacao, true, map[string]int{"mapa": 1, "admin_usuarios": 1}); err != nil {
		t.Fatal(err)
	}
	if mustTela(t, "mapa").NivelValido(store.AcessoTotal) {
		t.Error("a tela do mapa ainda tem Acesso total")
	}

	// Sem configurar: só o mapa (sem busca, MI/ME, km nem relatório); o
	// filtro de mercado no endereço não vale.
	b := a.req(&vis, "GET", "/mapa?mi=0", "", nil).Body.String()
	if !strings.Contains(b, `id="mapa"`) || strings.Contains(b, `id="mpaBusca"`) || strings.Contains(b, "data-mpa-mercado") || !strings.Contains(b, `data-mi="1"`) ||
		strings.Contains(b, "data-mpa-relatorio-km") || strings.Contains(b, `href="/mapa/admin"`) {
		t.Error("usuário não configurado vê itens do mapa")
	}
	// Sem item nenhum, a barra de cima some; o mapa tem a tela cheia e não
	// tem mais o Atualizado nem o botão de recarregar.
	if strings.Contains(b, `class="mpa-sel"`) || !strings.Contains(b, "data-mpa-tela-cheia") || strings.Contains(b, "Atualizado às") || strings.Contains(b, "data-mpa-recarregar") {
		t.Error("barra de cima, tela cheia ou Atualizado do mapa")
	}
	if rec := a.req(&vis, "POST", "/mapa/relatorio-km", "", nil); rec.Code == 200 {
		t.Error("Relatório de Km sem o item")
	}
	for _, s := range []sessaoTeste{vis, consulta} {
		if rec := a.req(&s, "GET", "/mapa/admin", "", nil); rec.Code == 200 {
			t.Errorf("administração do mapa aberta para %s (não é administrador do sistema)", s.u.Login)
		}
		if b := a.req(&s, "GET", "/mapa", "", nil).Body.String(); strings.Contains(b, `href="/mapa/admin"`) {
			t.Errorf("engrenagem da administração do mapa para %s", s.u.Login)
		}
	}

	// O painel: só os ativos com acesso ao mapa.
	b = a.req(&adm, "GET", "/mapa/admin", "", nil).Body.String()
	if !strings.Contains(b, "O que cada usuário vê no mapa") || !strings.Contains(b, ">vis<") || !strings.Contains(b, ">adm<") ||
		strings.Contains(b, ">oper<") || strings.Contains(b, ">inativo<") || !strings.Contains(b, `name="i_`+strconv.FormatInt(vis.u.ID, 10)+`" value="mapa_busca"`) {
		t.Errorf("painel do mapa: %s", b)
	}
	if mb := a.req(&adm, "GET", "/mapa", "", nil).Body.String(); !strings.Contains(mb, `href="/mapa/admin"`) {
		t.Error("mapa sem o botão da administração para o administrador do sistema")
	}

	// Gravar: busca e MI/ME para vis; item estranho e usuário fora da lista
	// (operador) não passam; quem não é administrador do sistema não grava.
	vid, oid := strconv.FormatInt(vis.u.ID, 10), strconv.FormatInt(oper.u.ID, 10)
	form := url.Values{"csrf": {adm.csrf}, "u": {vid, oid, strconv.FormatInt(adm.u.ID, 10)},
		"i_" + vid: {"mapa_busca", "mapa_mi", "mapa_me", "mapa"}, "i_" + oid: {"mapa_km"}}
	if rec := a.req(&vis, "POST", "/mapa/admin", form.Encode(), nil); rec.Code == 303 && rec.Header().Get("Location") == "/mapa/admin" {
		t.Error("quem só vê o mapa gravou a administração")
	}
	if rec := a.req(&adm, "POST", "/mapa/admin", form.Encode(), nil); rec.Code != 303 || rec.Header().Get("Location") != "/mapa/admin" {
		t.Fatalf("gravar: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	v, _ := a.st.UserByID(ctx, vis.u.ID)
	o, _ := a.st.UserByID(ctx, oper.u.ID)
	ad, _ := a.st.UserByID(ctx, adm.u.ID)
	if !v.Pode("mapa_busca", 1) || !v.Pode("mapa_mi", 1) || !v.Pode("mapa_me", 1) || v.Pode("mapa_km", 1) || v.Nivel("mapa") != 1 || o.Pode("mapa_km", 1) || ad.Pode("mapa_busca", 1) {
		t.Errorf("gravado: vis %v, oper %v, adm %v", v.Acessos, o.Acessos, ad.Acessos)
	}
	b = a.req(&vis, "GET", "/mapa?mi=0", "", nil).Body.String()
	if !strings.Contains(b, `id="mpaBusca"`) || !strings.Contains(b, `data-mpa-mercado="me" checked`) || !strings.Contains(b, `data-mi="0"`) || strings.Contains(b, "data-mpa-relatorio-km") {
		t.Error("depois de marcar, o usuário não vê a busca e o MI/ME")
	}
}

func mustTela(t *testing.T, k string) store.Tela {
	t.Helper()
	tl, ok := store.TelaPorKey(k)
	if !ok {
		t.Fatalf("tela %s", k)
	}
	return tl
}

// MI e ME separados: cada item libera só a sua caixinha; o mercado da
// caixinha que o usuário não tem fica sempre no mapa.
func TestMapaCaixinhaMI(t *testing.T) {
	noFimDeJunho(t)
	a := novoAmbiente(t, Config{})
	vis := a.usuario("vis", "senha-de-teste-1", store.PerfilVisualizacao)
	a.itensMapa(vis, "mapa_mi")
	b := a.req(&vis, "GET", "/mapa", "", nil).Body.String()
	if !strings.Contains(b, `data-mpa-mercado="mi" checked`) || strings.Contains(b, `data-mpa-mercado="me"`) || !strings.Contains(b, `class="mpa-merc"`) {
		t.Error("só a caixinha MI deveria aparecer")
	}
	// Desmarcar MI tira o mercado interno; o ME do endereço não vale.
	if b := a.req(&vis, "GET", "/mapa?mi=0", "", nil).Body.String(); !strings.Contains(b, `data-mi="0"`) || !strings.Contains(b, `data-me="1"`) {
		t.Error("MI desmarcado não vale para quem tem a caixinha")
	}
	if b := a.req(&vis, "GET", "/mapa?me=0", "", nil).Body.String(); !strings.Contains(b, `data-me="1"`) {
		t.Error("ME desmarcado no endereço valeu sem a caixinha ME")
	}
	// O painel tem as duas colunas.
	adm := a.usuario("adm", "senha-de-teste-1", store.PerfilAdmin)
	if b := a.req(&adm, "GET", "/mapa/admin", "", nil).Body.String(); !strings.Contains(b, `value="mapa_mi" checked`) || !strings.Contains(b, `value="mapa_me"`) ||
		!strings.Contains(b, ">MI</th>") || !strings.Contains(b, ">ME</th>") || strings.Contains(b, ">MI e ME</th>") {
		t.Error("painel sem as colunas MI e ME separadas")
	}
}

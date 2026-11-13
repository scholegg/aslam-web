package web

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"aslam/internal/domain"
	"aslam/internal/opentech"
	"aslam/internal/rastreio"
	"aslam/internal/store"
)

// O caminhão só sai do mapa com a viagem concluída na OpenTech: a viagem com
// todas as notas em ENTREGUE/COLETADO continua com o caminhão (verde, na
// última posição lida, com o km no balão) enquanto a AE está na lista das em
// andamento da última consulta. Fora da lista, ou gravada como concluída, o
// caminhão sai. Antes da primeira consulta com a lista, a entregue sai, como
// antes.
func TestMapaCaminhaoAteConcluida(t *testing.T) {
	noFimDeJunho(t)
	ctx := context.Background()
	a := novoAmbiente(t, Config{})
	rb, err := rastreio.Abrir(filepath.Join(t.TempDir(), "rastreio.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer rb.Fechar()
	a.srv.UsarRastreio(rb)
	c := store.Comp{Ano: 2026, Mes: 6}
	ini := time.Date(2026, 6, 25, 8, 0, 0, 0, domain.Loc)
	notas := []struct{ ae, sit string }{
		{"37000001", "ENTREGUE/COLETADO"}, // entregue, em andamento na OpenTech
		{"37000001", "ENTREGUE/COLETADO"},
		{"37000002", "ENTREGUE/COLETADO"}, // entregue, fora das em andamento
		{"37000003", "ENTREGUE/COLETADO"}, // entregue, gravada como concluída
		{"37000004", "EM VIAGEM"},
	}
	if err := a.st.Write(ctx, store.Actor{Nome: "t"}, func(tx *store.Tx) error {
		if err := tx.EnsureComp(c); err != nil {
			return err
		}
		for i, n := range notas {
			uf := "SP"
			if i == 1 {
				uf = "RJ"
			}
			tr := &domain.Trip{Ano: 2026, Mes: 6, Ordem: int64(i + 1), CidadeOrigem: "CUIABA", AutEmbarque: n.ae, Situacao: n.sit,
				SituacaoTempoEntregaTratativa: "NO PRAZO", Documento: "DOC" + n.ae[7:] + string(rune('A'+i)), Destinatario: "CLIENTE",
				EstadoDestinatario: uf, Motorista: "JOAO", PlacaVeiculo: "ABC1D23", InicioViagem: &ini}
			if err := tx.InsertTrip(tr, "teste"); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	u := a.usuario("ver", "senha-de-teste-1", store.PerfilOperador)
	if err := a.st.UpdateUser(ctx, store.Actor{Nome: "t"}, u.u.ID, "Ver", store.PerfilOperador, true, map[string]int{"painel": 1, "mapa": 1}); err != nil {
		t.Fatal(err)
	}
	a.itensMapa(u, "mapa_mi", "mapa_me", "mapa_km_percorrido")
	caminhoes := func() (string, []string) {
		t.Helper()
		b := a.req(&u, "GET", "/mapa", "", nil).Body.String()
		var aes []string
		for _, p := range strings.Split(b, `class="mpa-truck `)[1:] {
			i := strings.Index(p, `aria-label="AE `)
			aes = append(aes, p[i+len(`aria-label="AE `):i+len(`aria-label="AE `)+8])
		}
		return b, aes
	}
	// Sem a lista das em andamento: a entregue sai, como antes.
	if _, aes := caminhoes(); strings.Join(aes, ",") != "37000004" {
		t.Errorf("sem a lista das em andamento: %v", aes)
	}

	agora := domain.Now()
	id, err := rb.IniciarConsulta(ctx, agora)
	if err != nil {
		t.Fatal(err)
	}
	if err := rb.GravarAndamento(ctx, id, map[string]bool{"37000001": true, "37000003": true, "37000004": true}); err != nil {
		t.Fatal(err)
	}
	if err := rb.GravarSituacao(ctx, "37000003", rastreio.Situacao{Codigo: opentech.AEEncerrada, Descricao: "CONCLUÍDA", Em: agora}); err != nil {
		t.Fatal(err)
	}
	// A leitura da entregue em andamento: a posição (Campinas/SP) e o km.
	lat, lng, km := -22.9, -47.06, 1830.0
	if _, err := rb.Gravar(ctx, id, rastreio.Leitura{AE: "37000001", Placa: "ABC1D23", LidaEm: agora, KmPercorrido: &km,
		UltimaEm: &agora, UltimaLat: &lat, UltimaLng: &lng, Referencia: "POSTO X - CAMPINAS/SP À UMA DISTÂNCIA DE 1 KM"},
		rastreio.Viagem{AE: "37000001", Placa: "ABC1D23"}); err != nil {
		t.Fatal(err)
	}
	b, aes := caminhoes()
	if strings.Join(aes, ",") != "37000001,37000004" {
		t.Fatalf("caminhões com a entregue em andamento: %v", aes)
	}
	x, y := projetar(lat, lng)
	if !strings.Contains(b, `class="mpa-truck tone-pos" style="left:`+pctDe(x, brMapW)+`;top:`+pctDe(y, brMapH)+`;`) ||
		!strings.Contains(b, `data-st="entregue" data-sub="" data-ufs="SP RJ" data-busca`) || !strings.Contains(b, `data-cam="RJ" aria-label="AE 37000001: Entregues"`) {
		t.Error("o caminhão da entregue não está na última posição, em verde, com o estado da última entrega")
	}
	dica := b[strings.Index(b, `<template id="mpa-v-`):]
	dica = dica[strings.Index(dica, "AE 37000001"):]
	dica = dica[:strings.Index(dica, "</template>")]
	for _, s := range []string{"Notas entregues: a viagem ainda não foi concluída na OpenTech", "Cidade de referência: <b>CAMPINAS/SP</b>", "Km percorrido <b>1.830,0 km</b>"} {
		if !strings.Contains(dica, s) {
			t.Errorf("balão da entregue em andamento sem %q", s)
		}
	}
	if strings.Count(b, `<template id="mpa-v-`) != 2 || strings.Contains(b, "AEs paradas") && strings.Contains(b, `data-ae="37000001"`) {
		t.Error("balões só das viagens com caminhão, e a entregue fora das AEs paradas")
	}
	// Os cards não mudam: as três entregues contam em Entregues.
	v, err := a.srv.buildMapa(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range v.Kpis {
		if k.ID == "entregue" && k.N != 3 {
			t.Errorf("card Entregues: %d", k.N)
		}
	}
	// O mapa da viagem (Ctrl+Alt+Q) abre para a entregue em andamento; para a
	// concluída, o aviso.
	trips, _ := a.st.Trips(ctx, c)
	rota := func(i int) string { return "/viagens/" + strconv.FormatInt(trips[i].ID, 10) + "/mapa" }
	hx := map[string]string{"HX-Request": "true"}
	if rec := a.req(&u, "GET", rota(0), "", hx); rec.Code != 200 || strings.Count(rec.Body.String(), `class="mpa-truck `) != 1 {
		t.Errorf("mapa da viagem entregue em andamento: %d", rec.Code)
	}
	if rec := a.req(&u, "GET", rota(3), "", hx); rec.Code != 404 {
		t.Errorf("mapa da viagem concluída: %d", rec.Code)
	}

	// A viagem é concluída na OpenTech (sai da lista das em andamento): o
	// caminhão sai do mapa.
	id2, err := rb.IniciarConsulta(ctx, agora.Add(40*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := rb.GravarAndamento(ctx, id2, map[string]bool{"37000004": true}); err != nil {
		t.Fatal(err)
	}
	if _, aes := caminhoes(); strings.Join(aes, ",") != "37000004" {
		t.Errorf("depois de concluída na OpenTech: %v", aes)
	}
}

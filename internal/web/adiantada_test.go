package web

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"aslam/internal/domain"
	"aslam/internal/store"
)

// Dados completos: o botão Adiantada→No prazo aparece com a edição (quem
// edita a tela) e troca na tela; a gravação é a das células editadas à mão
// (editar_tabela), que a sincronização com a OpenTech não sobrescreve.
func TestDadosAdiantadaNoPrazo(t *testing.T) {
	a := novoAmbiente(t, Config{})
	ctx := context.Background()
	jun := store.Comp{Ano: 2026, Mes: 6}
	ad := &domain.Trip{Ano: 2026, Mes: 6, Ordem: 1, AutEmbarque: "AE1", Documento: "123", SituacaoTempoEntregaTratativa: "ADIANTADA"}
	if err := a.st.Write(ctx, store.Actor{Nome: "t"}, func(tx *store.Tx) error {
		if err := tx.EnsureComp(jun); err != nil {
			return err
		}
		return tx.InsertTrip(ad, "teste")
	}); err != nil {
		t.Fatal(err)
	}
	adm := a.usuario("admin", "senha-de-teste-1", store.PerfilAdmin)
	b := a.req(&adm, "GET", "/admin/dados?c=2026-06", "", nil).Body.String()
	i, j := strings.Index(b, `class="dados-so-edicao contents"`), strings.Index(b, `data-acao="adiantada"`)
	if i < 0 || j < i || !strings.Contains(b, "Adiantada→No prazo") {
		t.Fatalf("botão Adiantada→No prazo fora da edição (%d, %d)", i, j)
	}
	// Só visualização em Dados completos: sem o botão.
	vis := a.usuario("vis", "senha-de-teste-1", store.PerfilOperador)
	if err := a.st.UpdateUser(ctx, store.Actor{Nome: "t"}, vis.u.ID, "Vis", store.PerfilOperador, true, map[string]int{"admin_dados": 1}); err != nil {
		t.Fatal(err)
	}
	if b := a.req(&vis, "GET", "/admin/dados?c=2026-06", "", nil).Body.String(); strings.Contains(b, `data-acao="adiantada"`) {
		t.Error("botão para quem só visualiza Dados completos")
	}
	// O que o botão deixa pendente, gravado: NO PRAZO, como edição à mão.
	rr := a.reqJSON(&adm, "/admin/dados/gravar", strings.NewReader(`{"comp":"2026-06","edicoes":[{"id":`+strconv.FormatInt(ad.ID, 10)+
		`,"campo":"situacaoTempoEntregaTratativa","valor":"NO PRAZO","orig":"ADIANTADA"}]}`))
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), `"ok":true`) {
		t.Fatalf("gravar: %d %s", rr.Code, rr.Body.String())
	}
	if got, _ := a.st.Trip(ctx, ad.ID); got.SituacaoTempoEntregaTratativa != "NO PRAZO" {
		t.Errorf("situação tempo: %q", got.SituacaoTempoEntregaTratativa)
	}
	m, err := a.st.EdicoesManuais(ctx)
	if err != nil || !m.Campos[ad.ID]["situacaoTempoEntregaTratativa"] {
		t.Errorf("a troca não conta como edição à mão: %v %+v", err, m.Campos[ad.ID])
	}
}

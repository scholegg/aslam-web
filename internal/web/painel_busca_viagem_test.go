package web

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"aslam/internal/domain"
	"aslam/internal/store"
)

// Busca pela viagem da linha (Ctrl+Alt+V ou dois cliques): cada linha do
// painel leva o número da viagem (AE) em data-ae, que o app.js põe na busca;
// a busca por ele traz só as notas daquela viagem.
func TestPainelBuscaPelaViagemDaLinha(t *testing.T) {
	ctx := context.Background()
	a := novoAmbiente(t, Config{})
	c := store.Comp{Ano: 2026, Mes: 6}
	nota := func(ordem int64, ae, doc string) *domain.Trip {
		return &domain.Trip{Ano: 2026, Mes: 6, Ordem: ordem, AutEmbarque: ae, Documento: doc, Destinatario: "CLIENTE " + doc, Situacao: "EM VIAGEM"}
	}
	notas := []*domain.Trip{
		nota(1, "37000001", "DOCA1"),
		nota(2, "37000002", "DOCB1"),
		nota(3, "37000001", "DOCA2"),
		nota(4, "", "DOCSEMAE"),
	}
	if err := a.st.Write(ctx, store.Actor{Nome: "carga"}, func(tx *store.Tx) error {
		if err := tx.EnsureComp(c); err != nil {
			return err
		}
		for _, n := range notas {
			if err := tx.InsertTrip(n, "teste"); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	adm := a.usuario("admin", "senha-de-teste-1", store.PerfilAdmin)
	hx := map[string]string{"HX-Request": "true"}

	rec := a.req(&adm, "GET", "/painel/conteudo?c=2026-06", "", hx)
	if rec.Code != 200 {
		t.Fatalf("GET painel: %d", rec.Code)
	}
	b := rec.Body.String()
	for _, n := range notas {
		tr := `<tr data-id="` + strconv.FormatInt(n.ID, 10) + `" data-ae="` + n.AutEmbarque + `"`
		if !strings.Contains(b, tr) {
			t.Errorf("linha %s sem o número da viagem: falta %s", n.Documento, tr)
		}
	}

	rec = a.req(&adm, "GET", "/painel/conteudo?c=2026-06&q=37000001", "", hx)
	b = rec.Body.String()
	for _, d := range []string{"DOCA1", "DOCA2"} {
		if !strings.Contains(b, ">"+d+"<") {
			t.Errorf("busca pela AE 37000001 sem a nota %s", d)
		}
	}
	for _, d := range []string{"DOCB1", "DOCSEMAE"} {
		if strings.Contains(b, ">"+d+"<") {
			t.Errorf("busca pela AE 37000001 trouxe a nota %s, de outra viagem", d)
		}
	}
}

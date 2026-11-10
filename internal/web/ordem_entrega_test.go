package web

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"aslam/internal/domain"
	"aslam/internal/store"
)

// No painel, as entregas de cada viagem (AE) aparecem juntas e em ordem de
// Previsão de Entrega, na busca pela AE e na lista inteira; a viagem fica no
// lugar da sua primeira linha. A ordem gravada no banco não muda.
func TestPainelOrdemDeEntrega(t *testing.T) {
	ctx := context.Background()
	a := novoAmbiente(t, Config{})
	c := store.Comp{Ano: 2026, Mes: 6}
	dia := func(d, h int) *time.Time {
		v := time.Date(2026, 6, d, h, 0, 0, 0, domain.Loc)
		return &v
	}
	ini := dia(10, 8)
	nota := func(ordem int64, ae, doc string, prev *time.Time) *domain.Trip {
		return &domain.Trip{Ano: 2026, Mes: 6, Ordem: ordem, AutEmbarque: ae, Documento: doc, Destinatario: "CLIENTE " + doc,
			Situacao: "EM VIAGEM", PrevisaoInicio: ini, PrevisaoEntrega: prev}
	}
	// Na ordem do banco: a AE1 com as entregas fora de ordem, a AE2 no meio
	// e uma nota da AE1 que entrou depois (a sincronia grava no fim do mês).
	notas := []*domain.Trip{
		nota(1, "37000001", "DOCA3", dia(14, 10)),
		nota(2, "37000001", "DOCASEM", nil),
		nota(3, "37000001", "DOCA1", dia(12, 10)),
		nota(4, "37000002", "DOCB1", dia(11, 9)),
		nota(5, "37000001", "DOCA2", dia(12, 15)),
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
	ordem := func(rota string, docs ...string) {
		t.Helper()
		rec := a.req(&adm, "GET", rota, "", map[string]string{"HX-Request": "true"})
		b := rec.Body.String()
		if rec.Code != 200 {
			t.Fatalf("GET %s: %d", rota, rec.Code)
		}
		ant := -1
		for _, d := range docs {
			i := strings.Index(b, ">"+d+"<")
			if i < 0 {
				t.Fatalf("GET %s: sem a linha %s", rota, d)
			}
			if i < ant {
				t.Fatalf("GET %s: a linha %s fora da ordem %v", rota, d, docs)
			}
			ant = i
		}
	}
	ordem("/painel/conteudo?c=2026-06&q=37000001", "DOCA1", "DOCA2", "DOCA3", "DOCASEM")
	ordem("/painel/conteudo?c=2026-06", "DOCA1", "DOCA2", "DOCA3", "DOCASEM", "DOCB1")

	trips, err := a.st.Trips(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	var banco []string
	for _, tr := range trips {
		banco = append(banco, tr.Documento)
	}
	if strings.Join(banco, ",") != "DOCA3,DOCASEM,DOCA1,DOCB1,DOCA2" {
		t.Errorf("ordem do banco mudou: %v", banco)
	}
}

// No balão da viagem no Mapa de Entregas (e no mapa da linha, Ctrl+Alt+Q),
// as entregas também seguem a Previsão de Entrega, a sem previsão por último.
func TestMapaOrdemDeEntrega(t *testing.T) {
	noFimDeJunho(t)
	ctx := context.Background()
	a := novoAmbiente(t, Config{})
	c := store.Comp{Ano: 2026, Mes: 6}
	dia := func(d, h int) *time.Time {
		v := time.Date(2026, 6, d, h, 0, 0, 0, domain.Loc)
		return &v
	}
	nota := func(ordem int64, doc string, prev *time.Time) *domain.Trip {
		return &domain.Trip{Ano: 2026, Mes: 6, Ordem: ordem, CidadeOrigem: "SINOP", AutEmbarque: "37000001", Documento: doc,
			Destinatario: "CLIENTE " + doc, EstadoDestinatario: "RJ", Situacao: "EM VIAGEM", SituacaoTempoEntregaTratativa: "NO PRAZO",
			Motorista: "JOAO", PrevisaoEntrega: prev}
	}
	notas := []*domain.Trip{
		nota(1, "DOCA3", dia(29, 10)),
		nota(2, "DOCASEM", nil),
		nota(3, "DOCA1", dia(27, 10)),
		nota(4, "DOCA2", dia(27, 15)),
	}
	if err := a.st.Write(ctx, store.Actor{Nome: "t"}, func(tx *store.Tx) error {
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
	u := a.usuario("ver", "senha-de-teste-1", store.PerfilOperador)
	if err := a.st.UpdateUser(ctx, store.Actor{Nome: "t"}, u.u.ID, "Ver", store.PerfilOperador, true, map[string]int{"painel": 1, "mapa": 1}); err != nil {
		t.Fatal(err)
	}
	a.itensMapa(u, "mapa_mi", "mapa_me")
	hx := map[string]string{"HX-Request": "true"}
	for _, rota := range []string{"/mapa", "/viagens/" + strconv.FormatInt(notas[0].ID, 10) + "/mapa"} {
		rec := a.req(&u, "GET", rota, "", hx)
		b := rec.Body.String()
		if rec.Code != 200 {
			t.Fatalf("GET %s: %d", rota, rec.Code)
		}
		ant := -1
		for _, d := range []string{"DOCA1", "DOCA2", "DOCA3", "DOCASEM"} {
			i := strings.Index(b, ">"+d+"</td>")
			if i < 0 || i < ant {
				t.Fatalf("GET %s: a entrega %s fora da ordem do balão (%d, anterior %d)", rota, d, i, ant)
			}
			ant = i
		}
	}
}

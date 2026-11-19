package web

import (
	"context"
	"strings"
	"testing"
	"time"

	"aslam/internal/domain"
	"aslam/internal/store"
)

// O card Em atraso do painel traz, das viagens em atraso, só os documentos
// com ATRASADA na Situação tempo; o número do card continua contando as
// viagens. Os outros cards (Devoluções, Em viagem) trazem a viagem inteira.
func TestPainelEmAtrasoSoAtrasada(t *testing.T) {
	ctx := context.Background()
	a := novoAmbiente(t, Config{})
	c := store.Comp{Ano: 2026, Mes: 6}
	ini := time.Date(2026, 6, 10, 8, 0, 0, 0, domain.Loc)
	um := 1
	notas := []*domain.Trip{
		// AE1 em atraso (1º documento EM VIAGEM + ATRASADA): duas atrasadas.
		{AutEmbarque: "37000001", Documento: "ATRA1", Situacao: "EM VIAGEM", SituacaoTempoEntregaTratativa: "ATRASADA"},
		{AutEmbarque: "37000001", Documento: "PRAZO1", Situacao: "EM VIAGEM", SituacaoTempoEntregaTratativa: "NO PRAZO"},
		{AutEmbarque: "37000001", Documento: "ATRA2", Situacao: "EM VIAGEM", SituacaoTempoEntregaTratativa: "ATRASADA"},
		{AutEmbarque: "37000001", Documento: "SEMTEMPO", Situacao: "EM VIAGEM"},
		// AE2 em viagem, com uma nota atrasada que não é a 1ª: fora do card.
		{AutEmbarque: "37000002", Documento: "VIAG1", Situacao: "EM VIAGEM", SituacaoTempoEntregaTratativa: "NO PRAZO"},
		{AutEmbarque: "37000002", Documento: "VIAG2", Situacao: "EM VIAGEM", SituacaoTempoEntregaTratativa: "ATRASADA"},
		// AE3 com devolução em aberto numa das notas.
		{AutEmbarque: "37000003", Documento: "DEV1", Situacao: "EM VIAGEM", SituacaoTempoEntregaTratativa: "NO PRAZO", CasoDevolucao: &um},
		{AutEmbarque: "37000003", Documento: "DEV2", Situacao: "EM VIAGEM", SituacaoTempoEntregaTratativa: "NO PRAZO"},
	}
	if err := a.st.Write(ctx, store.Actor{Nome: "carga"}, func(tx *store.Tx) error {
		if err := tx.EnsureComp(c); err != nil {
			return err
		}
		for i, n := range notas {
			n.Ano, n.Mes, n.Ordem, n.Destinatario, n.PrevisaoInicio = 2026, 6, int64(i+1), "CLIENTE "+n.Documento, &ini
			if err := tx.InsertTrip(n, "teste"); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	adm := a.usuario("admin", "senha-de-teste-1", store.PerfilAdmin)
	linhas := func(filtro string) (string, []string) {
		t.Helper()
		rec := a.req(&adm, "GET", "/painel/conteudo?c=2026-06&f="+filtro, "", map[string]string{"HX-Request": "true"})
		if rec.Code != 200 {
			t.Fatalf("f=%s: %d", filtro, rec.Code)
		}
		b := rec.Body.String()
		var docs []string
		for _, n := range notas {
			if strings.Contains(b, ">"+n.Documento+"<") {
				docs = append(docs, n.Documento)
			}
		}
		return b, docs
	}
	b, docs := linhas("em-atraso")
	if strings.Join(docs, ",") != "ATRA1,ATRA2" {
		t.Errorf("card Em atraso: %v", docs)
	}
	// O número do card conta as viagens: uma em atraso.
	i := strings.Index(b, `id="statEmAtraso"`)
	if i < 0 {
		t.Fatal("sem o card Em atraso")
	}
	if card := b[i:]; !strings.Contains(card[:min(len(card), 900)], ">1<") {
		t.Errorf("número do card Em atraso: %s", card[:min(len(card), 900)])
	}
	if _, docs := linhas("devolucao"); strings.Join(docs, ",") != "DEV1,DEV2" {
		t.Errorf("card Devoluções (a viagem inteira): %v", docs)
	}
	if _, docs := linhas("em-viagem"); strings.Join(docs, ",") != "VIAG1,VIAG2,DEV1,DEV2" {
		t.Errorf("card Em viagem (a viagem inteira): %v", docs)
	}
	if _, docs := linhas("all"); len(docs) != len(notas) {
		t.Errorf("sem filtro: %v", docs)
	}
}

// A viagem vai para o card Em atraso pelo 1º documento da ordem do painel
// (Previsão de Entrega): como na AE 38026766, a nota ATRASADA que entrou por
// último, com a previsão mais cedo, leva a viagem ao card (antes, valia a
// 1ª nota de entrada, no prazo, e a viagem ficava em Em viagem).
func TestPainelEmAtrasoPelaPrevisao(t *testing.T) {
	ctx := context.Background()
	a := novoAmbiente(t, Config{})
	c := store.Comp{Ano: 2026, Mes: 11}
	ini := time.Date(2026, 11, 15, 8, 0, 0, 0, domain.Loc)
	prev := func(dia, h int) *time.Time { v := time.Date(2026, 11, dia, h, 0, 0, 0, domain.Loc); return &v }
	notas := []*domain.Trip{
		{AutEmbarque: "38026766", Documento: "203666", SituacaoTempoEntregaTratativa: "NO PRAZO", PrevisaoEntrega: prev(20, 21)},
		{AutEmbarque: "38026766", Documento: "203667", SituacaoTempoEntregaTratativa: "NO PRAZO", PrevisaoEntrega: prev(24, 21)},
		{AutEmbarque: "38026766", Documento: "92055", SituacaoTempoEntregaTratativa: "ATRASADA", PrevisaoEntrega: prev(19, 8)},
		{AutEmbarque: "38026766", Documento: "92056", SituacaoTempoEntregaTratativa: "NO PRAZO", PrevisaoEntrega: prev(20, 8)},
	}
	if err := a.st.Write(ctx, store.Actor{Nome: "carga"}, func(tx *store.Tx) error {
		if err := tx.EnsureComp(c); err != nil {
			return err
		}
		for i, n := range notas {
			n.Ano, n.Mes, n.Ordem, n.Situacao, n.Destinatario, n.PrevisaoInicio = 2026, 11, int64(i+1), "EM VIAGEM", "CLIENTE "+n.Documento, &ini
			if err := tx.InsertTrip(n, "teste"); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	adm := a.usuario("admin", "senha-de-teste-1", store.PerfilAdmin)
	pagina := func(filtro string) string {
		t.Helper()
		rec := a.req(&adm, "GET", "/painel/conteudo?c=2026-11&f="+filtro, "", map[string]string{"HX-Request": "true"})
		if rec.Code != 200 {
			t.Fatalf("f=%s: %d", filtro, rec.Code)
		}
		return rec.Body.String()
	}
	b := pagina("em-atraso")
	if !strings.Contains(b, ">92055<") || strings.Contains(b, ">203666<") {
		t.Error("card Em atraso sem a nota 92055, ou com as notas no prazo")
	}
	i := strings.Index(b, `id="statEmAtraso"`)
	if i < 0 {
		t.Fatal("sem o card Em atraso")
	}
	if card := b[i:]; !strings.Contains(card[:min(len(card), 900)], ">1<") {
		t.Errorf("número do card Em atraso: %s", card[:min(len(card), 900)])
	}
	if strings.Contains(pagina("em-viagem"), ">92055<") {
		t.Error("a viagem continuou no card Em viagem")
	}
}

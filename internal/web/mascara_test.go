package web

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"testing"

	"aslam/internal/domain"
	"aslam/internal/store"
)

// Dados completos: só Previsão de Entrega, Chegada no Cliente e Saída do
// Cliente levam a máscara de data e hora no cabeçalho (o editor lê dali);
// Previsão de Início e Início da Viagem aparecem sem edição.
func TestDadosMascaraDataHora(t *testing.T) {
	a := novoAmbiente(t, Config{})
	ctx := context.Background()
	adm := a.usuario("admin", "senha-de-teste-1", store.PerfilAdmin)
	if err := a.st.Write(ctx, store.Actor{Nome: "t"}, func(tx *store.Tx) error {
		if err := tx.EnsureComp(store.Comp{Ano: 2026, Mes: 6}); err != nil {
			return err
		}
		return tx.InsertTrip(&domain.Trip{Ano: 2026, Mes: 6, Ordem: 1, AutEmbarque: "AE1", Documento: "123"}, "teste")
	}); err != nil {
		t.Fatal(err)
	}
	rec := a.req(&adm, "GET", "/admin/dados?c=2026-06&editar=1", "", nil)
	if rec.Code != 200 {
		t.Fatalf("Dados completos: %d", rec.Code)
	}
	var com []string
	for _, m := range regexp.MustCompile(`<th data-key="(\w+)"[^>]*data-mascara="datahora"`).FindAllStringSubmatch(rec.Body.String(), -1) {
		com = append(com, m[1])
	}
	sort.Strings(com)
	if got := strings.Join(com, ","); got != "chegadaCliente,previsaoEntrega,saidaCliente" {
		t.Errorf("colunas com máscara: %q", got)
	}
	// Previsão de Início e Início da Viagem: só leitura (cabeçalho e célula).
	var ro []string
	for _, m := range regexp.MustCompile(`<th data-key="(\w+)"[^>]*class="ro" data-ro`).FindAllStringSubmatch(rec.Body.String(), -1) {
		ro = append(ro, m[1])
	}
	if got := strings.Join(ro, ","); got != "previsaoInicio,inicioViagem" || strings.Count(rec.Body.String(), `<td class="ro">`) != 2 {
		t.Errorf("colunas só leitura: %q, células: %d", got, strings.Count(rec.Body.String(), `<td class="ro">`))
	}
}

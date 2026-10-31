package web

import (
	"context"
	"strings"
	"testing"

	"aslam/internal/domain"
	"aslam/internal/ops"
	"aslam/internal/store"
)

// colunasTeste: os cabeçalhos do antigo CSV do rastreamento (os testes
// descrevem as viagens assim) e o campo do painel de cada um.
var colunasTeste = map[string]string{
	"Cidade origem": "cidadeOrigem", "Aut. de embarque": "autEmbarque", "Situação": "situacao",
	"Situação tempo entrega/tratativa": "situacaoTempoEntregaTratativa", "Documento": "documento", "Destinatário": "destinatario",
	"Cidade destinatário": "cidadeDestinatario", "Estado destinatário": "estadoDestinatario", "UF": "estadoDestinatario",
	"Motorista 1": "motorista", "Placa veículo": "placaVeiculo", "Placa carreta": "placaCarreta", "Transportadora": "transportadora",
	"Previsão início(BRA)": "previsaoInicio", "Inicio da primeira viagem(BRA)": "inicioViagem", "Previsão entrega (BRA)": "previsaoEntrega",
	"Chegada no cliente (BRA)": "chegadaCliente", "Saída do cliente(BRA)": "saidaCliente",
}

// gravarViagensTeste grava as linhas (cabeçalho + linhas separadas por ";",
// como o antigo CSV) pelas regras do painel (ops.ImportarNotas, as da
// sincronização com a OpenTech), cada uma no mês da Previsão de início.
func gravarViagensTeste(t *testing.T, st *store.Store, texto string) {
	t.Helper()
	linhas := strings.Split(strings.ReplaceAll(strings.TrimSpace(texto), "\r", ""), "\n")
	cab := strings.Split(linhas[0], ";")
	porMes := map[store.Comp][]ops.Nota{}
	for _, l := range linhas[1:] {
		cs := strings.Split(l, ";")
		n := ops.Nota{}
		for i, h := range cab {
			if k, ok := colunasTeste[h]; ok && i < len(cs) {
				n[k] = cs[i]
			}
		}
		d, ok := domain.ParseDateToken(n["previsaoInicio"])
		if !ok {
			t.Fatalf("linha sem previsão de início: %q", l)
		}
		porMes[store.CompOf(d)] = append(porMes[store.CompOf(d)], n)
	}
	for c, ns := range porMes {
		if _, err := ops.ImportarNotas(context.Background(), st, store.Actor{Nome: "t"}, c, ns, "teste", "teste"); err != nil {
			t.Fatal(err)
		}
	}
}

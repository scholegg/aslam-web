package ops

import (
	"context"
	"strings"
	"testing"
	"time"

	"aslam/internal/danfe"
	"aslam/internal/domain"
	"aslam/internal/store"
)

// Faturamento do WMS: a descarga de cada nota é o peso bruto em toneladas ×
// o R$/t do cliente; a linha do painel recebe a soma das notas dela; a nota
// de cliente sem R$/t espera o cadastro; a que não está no painel espera
// por ele (até 7 dias); a remessa entra pela venda que ela entrega.
func TestFaturamentoDescarga(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	actor := store.Actor{Nome: "faturamento"}
	jun := store.Comp{Ano: 2026, Mes: 6}
	const clienteA, clienteB, recebe, comprou = "01060735000416", "11222333000181", "22333444000181", "11444777000161"
	linha := func(ordem int64, doc string, gastos *float64) {
		t.Helper()
		if err := s.Write(ctx, actor, func(tx *store.Tx) error {
			if err := tx.EnsureComp(jun); err != nil {
				return err
			}
			return tx.InsertTrip(&domain.Trip{Ano: 2026, Mes: 6, Ordem: ordem, CidadeOrigem: "SINOP", Documento: doc, GastosDescargas: gastos}, "teste")
		}); err != nil {
			t.Fatal(err)
		}
	}
	linha(1, "90792-90793", nil)
	linha(2, "90794", domain.FloatPtr(99)) // valor digitado antes
	linha(4, "90853", nil)                 // a linha cita só a venda
	hora := time.Date(2026, 6, 10, 9, 0, 0, 0, domain.Loc)
	nota := func(num, cfop, dest string, peso float64) *danfe.Record {
		return &danfe.Record{Arquivo: num + ".pdf", NumeroNf: num, Chave: strings.Repeat("5", 30) + strings.Repeat("0", 14-len(num)) + num,
			Unidade: "Sinop", PesoBruto: domain.FloatPtr(peso), Protocolo: &hora, NroPedido: "P" + num, Cfop: cfop, DestCNPJ: dest, Placas: map[string]bool{}}
	}
	remessa := nota("90854", "6923", recebe, 1720.356)
	remessa.RefVenda = "90853"
	venda := nota("90853", "6118", comprou, 1720.356)
	venda.RefRemessa = "90854"
	tons := map[string]*float64{clienteA: domain.FloatPtr(40), recebe: domain.FloatPtr(10)}

	f, err := ImportarFaturamento(ctx, s, actor, []*danfe.Record{
		nota("90792", "6101", clienteA, 12113.79), nota("90793", "6101", clienteA, 5258.08), nota("90794", "6101", clienteB, 10114.59),
		nota("90795", "6101", clienteA, 1000), nota("90796", "7101", "", 500), venda, remessa, nota("90792", "6101", clienteA, 12113.79),
	}, tons, "AE77", 77)
	if err != nil {
		t.Fatal(err)
	}
	valor := func(n NotaFaturamento) string {
		if n.Valor == nil {
			return "-"
		}
		return domain.FormatNumberBR(*n.Valor, 2)
	}
	var got []string
	for _, n := range f.Notas {
		x := n.Numero + "=" + valor(n)
		if n.SemTon {
			x += " sem R$/t"
		}
		if n.Fora != "" {
			x += " (" + n.Fora + ")"
		}
		if !n.NoPainel {
			x += " fora do painel"
		}
		got = append(got, x)
	}
	want := "90792=484,55 | 90793=210,32 | 90794=- sem R$/t | 90795=40,00 fora do painel | 90796=- (exportação) fora do painel | " +
		"90853=- (venda com remessa: o cliente vem na nota de remessa) | 90854=17,20"
	if strings.Join(got, " | ") != want {
		t.Fatalf("tabela:\n%s\nquer:\n%s", strings.Join(got, " | "), want)
	}
	// O peso total é o das notas com descarga (sem a do cliente B, ainda
	// sem R$/t, a exportação e a venda com remessa).
	if f.TotalValor != 752.07 || f.TotalPeso != 20092.226 || len(f.SemTon) != 1 || f.SemTon[0] != clienteB || strings.Join(f.ForaDoPainel, ",") != "90795,90796" {
		t.Errorf("totais: %v %v %v %v", f.TotalValor, f.TotalPeso, f.SemTon, f.ForaDoPainel)
	}

	gastos := func() map[string]string {
		t.Helper()
		trips, err := s.Trips(ctx, jun)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, tr := range trips {
			v := "-"
			if tr.GastosDescargas != nil {
				v = domain.FormatNumberBR(*tr.GastosDescargas, 2)
			}
			out[tr.Documento] = v
		}
		return out
	}
	// A linha das duas notas soma as duas; a do cliente sem R$/t fica com o
	// valor de antes; a da venda recebe a descarga da remessa.
	if g := gastos(); g["90792-90793"] != "694,87" || g["90794"] != "99,00" || g["90853"] != "17,20" {
		t.Errorf("Valor Descarga das linhas: %v", g)
	}
	trips, _ := s.Trips(ctx, jun)
	if a := trips[0]; a.Peso == nil || *a.Peso != 17371.87 || a.Pedido != "P90792-P90793" {
		t.Errorf("autorização/peso/pedido da linha: %v %q", a.Peso, a.Pedido)
	}

	// O resultado da carga espera o R$/t do cliente B.
	if fc, err := FaturamentoDaCarga(ctx, s, 77); err != nil || fc == nil || !fc.Esperando() || len(fc.Notas) != 7 {
		t.Fatalf("resultado da carga antes do cadastro: %+v %v", fc, err)
	}
	// O R$/t do cliente B é cadastrado: a nota dele recebe a descarga e a
	// linha passa a ser a soma das notas (o valor digitado sai).
	if n, err := PreencherDescarga(ctx, s, store.Actor{Nome: "admin"}, map[string]*float64{clienteB: domain.FloatPtr(30)}); err != nil || n != 1 {
		t.Fatalf("preencher: %d %v", n, err)
	}
	if g := gastos(); g["90794"] != "303,44" {
		t.Errorf("depois do R$/t: %v", g)
	}
	if fc, _ := FaturamentoDaCarga(ctx, s, 77); fc.Esperando() || fc.TotalValor != 1055.51 || fc.TotalPeso != 30206.816 {
		t.Errorf("resultado da carga depois do cadastro: esperando=%v total=%v peso=%v", fc.Esperando(), fc.TotalValor, fc.TotalPeso)
	}
	if fc, _ := FaturamentoDaCarga(ctx, s, 999); fc != nil {
		t.Error("carga sem notas devia vir vazia")
	}

	// A 90795 aparece no painel (o CSV chegou): a nova tentativa grava a
	// DANFE e a descarga nela.
	linha(3, "90795", nil)
	tonFn := func(ctx context.Context, cnpjs []string) (map[string]*float64, error) { return tons, nil }
	if err := ReaplicarFaturamento(ctx, s, tonFn); err != nil {
		t.Fatal(err)
	}
	if g := gastos(); g["90795"] != "40,00" {
		t.Errorf("nota que chegou depois: %v", g)
	}
	if n, _ := s.ContarForaDoPainel(ctx); n != 1 {
		t.Errorf("à espera depois da nova tentativa: %d", n)
	}

	// Passados os 7 dias, a que nunca apareceu (90796) é descartada.
	agora := domain.Now
	domain.Now = func() time.Time { return agora().Add(store.EsperaDescarga + time.Hour) }
	defer func() { domain.Now = agora }()
	if err := ReaplicarFaturamento(ctx, s, tonFn); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.ContarForaDoPainel(ctx); n != 0 {
		t.Errorf("à espera depois de 7 dias: %d", n)
	}
	if _, err := ImportarFaturamento(ctx, s, actor, nil, tons, "AE77", 77); err == nil {
		t.Error("sem notas: devia recusar")
	}
}

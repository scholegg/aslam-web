package ops

import (
	"context"
	"fmt"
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
// por ele (até 7 dias); a venda à ordem (6118) não é registrada, e a
// remessa (6923) entra pela venda que ela entrega.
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
	// Como na DANFE real: só a venda cita a remessa.
	remessa := nota("90854", "6923", recebe, 1720.356)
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
	want := "90792=484,55 | 90793=210,32 | 90794=- sem R$/t | 90795=40,00 fora do painel | 90796=- (exportação) fora do painel | 90854=17,20"
	if strings.Join(got, " | ") != want || strings.Join(f.VendasAOrdem, ",") != "90853" {
		t.Fatalf("tabela:\n%s\nquer:\n%s\nvendas à ordem: %v", strings.Join(got, " | "), want, f.VendasAOrdem)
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
	// A linha que cita só a venda à ordem recebe o peso e o pedido da
	// remessa; a venda não fica registrada no Faturamento.
	if v := trips[2]; v.Documento != "90853" || v.Peso == nil || *v.Peso != 1720.356 || v.Pedido != "P90854" {
		t.Errorf("linha da venda à ordem: %q peso %v pedido %q", v.Documento, domain.FormatNumberBR(*v.Peso, 3), v.Pedido)
	}

	// O resultado da carga espera o R$/t do cliente B.
	if fc, err := FaturamentoDaCarga(ctx, s, 77); err != nil || fc == nil || !fc.Esperando() || len(fc.Notas) != 6 {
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
	// Só a venda à ordem: nada é registrado, e o Faturamento é recusado.
	if _, err := ImportarFaturamento(ctx, s, actor, []*danfe.Record{nota("90900", "6118", comprou, 900)}, tons, "AE77", 77); err == nil ||
		!strings.Contains(err.Error(), "NF 90900: venda à ordem (CFOP 6118)") {
		t.Errorf("só a venda à ordem: %v", err)
	}
	// O Faturamento da carga refeito: o resultado é só o da nova importação.
	if _, err := ImportarFaturamento(ctx, s, actor, []*danfe.Record{nota("90901", "6101", clienteA, 1000)}, tons, "AE77", 77); err != nil {
		t.Fatal(err)
	}
	if fc, _ := FaturamentoDaCarga(ctx, s, 77); fc == nil || len(fc.Notas) != 1 || fc.Notas[0].Numero != "90901" {
		t.Errorf("Faturamento refeito: %+v", fc)
	}
}

// Importar DANFE da tela principal: a mesma regra do Faturamento do WMS,
// sem a tabela CALCULO DESCARGA. A descarga de cada nota gravada no painel
// vai para o banco da descarga e o Valor Descarga da linha passa a ser a
// soma das notas dela; a nota sem linha não entra; a venda à ordem não é
// registrada (a remessa entra pela venda); a de cliente sem R$/t recebe o
// valor no cadastro; a nota que o Faturamento já tem fica com a carga e com
// o valor dela; importar de novo não duplica.
func TestImportarDanfeDescarga(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	actor := store.Actor{Nome: "painel"}
	jun := store.Comp{Ano: 2026, Mes: 6}
	const clienteA, clienteB, clienteC, recebe, comprou = "01060735000416", "11222333000181", "33444555000181", "22333444000181", "11444777000161"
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
	hora := time.Date(2026, 6, 10, 9, 0, 0, 0, domain.Loc)
	nota := func(num, cfop, dest string, peso float64) *danfe.Record {
		return &danfe.Record{Arquivo: num + ".pdf", NumeroNf: num, Chave: strings.Repeat("5", 30) + strings.Repeat("0", 14-len(num)) + num,
			Unidade: "Sinop", PesoBruto: domain.FloatPtr(peso), Protocolo: &hora, NroPedido: "P" + num, Cfop: cfop, DestCNPJ: dest, Placas: map[string]bool{}}
	}
	// A 90797 já veio no Faturamento da carga 88, antes de a linha existir:
	// espera o painel, com o valor do R$/t do cliente C de então.
	if _, err := ImportarFaturamento(ctx, s, store.Actor{Nome: "faturamento"}, []*danfe.Record{nota("90797", "6101", clienteC, 1000)},
		map[string]*float64{clienteC: domain.FloatPtr(20)}, "AE88", 88); err != nil {
		t.Fatal(err)
	}
	linha(1, "90792-90793", nil)
	linha(2, "90794", domain.FloatPtr(99)) // valor digitado antes
	linha(3, "90796", nil)                 // exportação: sem descarga
	linha(4, "90853", nil)                 // a linha cita só a venda
	linha(5, "90797", nil)
	remessa := nota("90854", "6923", recebe, 1720.356)
	venda := nota("90853", "6118", comprou, 1720.356)
	venda.RefRemessa = "90854"
	lidas := func() *DanfeResult {
		res := novoResultado(8)
		res.Notas = []*danfe.Record{nota("90792", "6101", clienteA, 12113.79), nota("90793", "6101", clienteA, 5258.08),
			nota("90794", "6101", clienteB, 10114.59), nota("90795", "6101", clienteA, 1000), nota("90796", "7101", "", 500),
			venda, remessa, nota("90797", "6101", clienteC, 1000)}
		return res
	}
	// O cadastro agora: o cliente B sem R$/t, e o C também (o valor da
	// 90797 que o Faturamento calculou fica).
	var pedidos []string
	tonFn := func(_ context.Context, cnpjs []string) (map[string]*float64, error) {
		pedidos = cnpjs
		return map[string]*float64{clienteA: domain.FloatPtr(40), recebe: domain.FloatPtr(10)}, nil
	}
	res, err := gravarDanfes(ctx, s, actor, lidas(), tonFn)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(pedidos, ",") != strings.Join([]string{clienteA, clienteB, recebe, clienteC}, ",") {
		t.Errorf("R$/t pedido de %v", pedidos)
	}
	// Gravadas: 90792, 90793, 90794, 90796 (sem valor), 90854 (pela venda) e
	// 90797. A 90795 está sem linha; a venda à ordem não é registrada.
	if res.DescargaNotas != 6 || res.DescargaValor != 732.07 || strings.Join(res.DescargaSemTon, ",") != clienteB ||
		strings.Join(res.DocumentosSemLinha, ",") != "90795" {
		t.Fatalf("resultado: %d nota(s), R$ %v, sem R$/t %v, sem linha %v", res.DescargaNotas, res.DescargaValor, res.DescargaSemTon, res.DocumentosSemLinha)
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
	quer := map[string]string{"90792-90793": "694,87", "90794": "99,00", "90796": "-", "90853": "17,20", "90797": "20,00"}
	if g := gastos(); fmt.Sprint(g) != fmt.Sprint(quer) {
		t.Errorf("Valor Descarga das linhas:\n%v\nquer:\n%v", g, quer)
	}
	if err := s.Write(ctx, actor, func(tx *store.Tx) error {
		ds, err := tx.DescargasDasNotas([]string{"90792", "90795", "90853", "90854"})
		if err != nil {
			return err
		}
		var got []string
		for _, d := range ds {
			got = append(got, fmt.Sprintf("%s/%s/%v", d.Numero, d.NumeroVenda, d.NoPainel))
		}
		if strings.Join(got, " ") != "90792//true 90854/90853/true" {
			t.Errorf("banco da descarga: %v", got)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// A 90797 continua no resultado da carga 88, agora no painel, com o valor.
	if fc, _ := FaturamentoDaCarga(ctx, s, 88); fc == nil || len(fc.Notas) != 1 || !fc.Notas[0].NoPainel || fc.TotalValor != 20 {
		t.Errorf("carga 88: %+v", fc)
	}
	if n, _ := s.ContarForaDoPainel(ctx); n != 0 {
		t.Errorf("à espera do painel: %d", n)
	}
	// O pedido de cadastro do R$/t lista o cliente B (nota 90794).
	sem, _ := s.DescargasSemTon(ctx)
	if len(sem) != 1 || sem[0].CNPJ != clienteB || sem[0].Numero != "90794" {
		t.Errorf("à espera do R$/t: %+v", sem)
	}

	// Importar de novo não duplica nem muda os valores.
	if res, err = gravarDanfes(ctx, s, actor, lidas(), tonFn); err != nil || res.DescargaNotas != 6 || res.DescargaValor != 732.07 {
		t.Fatalf("de novo: %+v %v", res, err)
	}
	if g := gastos(); fmt.Sprint(g) != fmt.Sprint(quer) {
		t.Errorf("de novo, Valor Descarga: %v", g)
	}

	// O R$/t do cliente B é cadastrado: a nota dele recebe a descarga e a
	// linha passa a ser a soma (o valor digitado sai), como no Faturamento.
	if n, err := PreencherDescarga(ctx, s, store.Actor{Nome: "admin"}, map[string]*float64{clienteB: domain.FloatPtr(30)}); err != nil || n != 1 {
		t.Fatalf("preencher: %d %v", n, err)
	}
	if g := gastos(); g["90794"] != "303,44" {
		t.Errorf("depois do R$/t: %v", g)
	}

	// Sem o R$/t dos clientes (ton nil), a importação não toca na descarga.
	linha(6, "90900", nil)
	semTon := novoResultado(1)
	semTon.Notas = []*danfe.Record{nota("90900", "6101", clienteA, 1000)}
	if res, err := gravarDanfes(ctx, s, actor, semTon, nil); err != nil || res.DescargaNotas != 0 || gastos()["90900"] != "-" {
		t.Errorf("sem ton: %+v %v %v", res, err, gastos()["90900"])
	}
}

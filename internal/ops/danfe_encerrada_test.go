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

// As unidades numeram as notas cada uma por si, e o mesmo nº volta meses
// depois. A linha de uma viagem encerrada bem antes da autorização da nota
// não a recebe, nem sendo a única que cita o nº: o par venda/remessa vai
// para a linha da remessa (a venda não é citada nela), e o que uma
// importação anterior gravou por engano na viagem antiga é desfeito.
func TestDanfeViagemEncerrada(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	actor := store.Actor{Nome: "teste"}
	em := func(mes time.Month, dia, h int) *time.Time {
		v := time.Date(2026, mes, dia, h, 0, 0, 0, domain.Loc)
		return &v
	}
	julho := &domain.Trip{Ano: 2026, Mes: 7, Ordem: 1, CidadeOrigem: "NOVA CANAA DO NORTE", Documento: "91132 A  91134", PlacaVeiculo: "MML2I91",
		PrevisaoInicio: em(7, 30, 11), SaidaCliente: em(8, 3, 12)}
	outubro := &domain.Trip{Ano: 2026, Mes: 10, Ordem: 1, CidadeOrigem: "SINOP", Documento: "203194 91134", PlacaVeiculo: "RRW8C14",
		PrevisaoInicio: em(10, 29, 20), SaidaCliente: em(11, 2, 9)}
	refeita := &domain.Trip{Ano: 2026, Mes: 10, Ordem: 2, CidadeOrigem: "SINOP", Documento: "95000", PlacaVeiculo: "AAA1B23",
		PrevisaoInicio: em(10, 20, 8), SaidaCliente: em(10, 24, 9)}
	aut := em(10, 29, 10)
	if err := s.Write(ctx, actor, func(tx *store.Tx) error {
		for _, c := range []store.Comp{{Ano: 2026, Mes: 7}, {Ano: 2026, Mes: 10}} {
			if err := tx.EnsureComp(c); err != nil {
				return err
			}
		}
		for _, tr := range []*domain.Trip{julho, outubro, refeita} {
			if err := tx.InsertTrip(tr, "teste"); err != nil {
				return err
			}
		}
		// O engano de antes: a venda 91133 gravada na viagem de julho.
		ns, err := tx.NotasDaViagem(julho.ID)
		if err != nil {
			return err
		}
		errada := ns[1]
		errada.Unidade, errada.Peso, errada.Autorizacao = "Sinop", domain.FloatPtr(9328.603), aut
		if err := tx.AlterarNota(ns[1], errada, "importar_danfe"); err != nil {
			return err
		}
		a := julho.Clone()
		a.Pedido = "511642"
		_, err = tx.UpdateTrip(julho, a, "importar_danfe")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	nota := func(num, cfop string, peso float64, prot *time.Time, pedido, placa string) *danfe.Record {
		return &danfe.Record{Arquivo: num + ".pdf", NumeroNf: num, Chave: strings.Repeat("5", 30) + strings.Repeat("0", 14-len(num)) + num,
			Unidade: "Sinop", Cfop: cfop, PesoBruto: domain.FloatPtr(peso), Protocolo: prot, NroPedido: pedido, Placas: map[string]bool{placa: true}}
	}
	importar := func(notas ...*danfe.Record) *DanfeResult {
		t.Helper()
		res := novoResultado(1)
		if err := s.Write(ctx, actor, func(tx *store.Tx) error {
			_, err := aplicarNoPainel(tx, notas, res)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return res
	}
	par := func() []*danfe.Record {
		venda := nota("91133", "6118", 9328.603, aut, "511642", "RRW8C14")
		venda.RefRemessa = "91134"
		return []*danfe.Record{venda, nota("91134", "6923", 9328.603, aut, "511642", "RRW8C14")}
	}

	res := importar(par()...)
	if len(res.NotasAmbiguas) != 0 || len(res.DocumentosSemLinha) != 0 || res.LinhasAtualizadas != 1 ||
		len(res.ParesColapsados) != 1 || len(res.Desfeitas) != 1 || !strings.Contains(res.Desfeitas[0], "91133 (JULHO/2026") {
		t.Fatalf("par na linha da remessa: %+v", res)
	}
	if msg, _ := res.Message(); !strings.Contains(msg, "Gravação indevida desfeita") || strings.Contains(msg, "Não gravadas") {
		t.Errorf("aviso: %s", msg)
	}
	ns, _ := s.NotasDe(ctx, []int64{julho.ID, outubro.ID})
	if n := ns[outubro.ID][1]; n.Numero != "91134" || n.Peso == nil || *n.Peso != 9328.603 || n.Unidade != "Sinop" || n.Autorizacao == nil {
		t.Errorf("remessa na viagem de outubro: %+v", n)
	}
	for _, n := range ns[julho.ID] {
		if n.Peso != nil || n.Autorizacao != nil || n.Unidade != "" {
			t.Errorf("viagem de julho ficou com dados da nota %s: %+v", n.Numero, n)
		}
	}
	tj, _ := s.Trip(ctx, julho.ID)
	to, _ := s.Trip(ctx, outubro.ID)
	if tj.Pedido != "" || to.Pedido != "511642" {
		t.Errorf("pedidos: julho %q, outubro %q", tj.Pedido, to.Pedido)
	}
	// Reimportar: nada muda, nada a desfazer.
	if r := importar(par()...); r.LinhasAtualizadas != 0 || len(r.Desfeitas) != 0 || len(r.NotasAmbiguas) != 0 {
		t.Errorf("reimportação: %+v", r)
	}

	// Nota cuja única linha é a da viagem encerrada: não é gravada, com o motivo.
	r := importar(nota("91132", "6102", 100, aut, "P9", "RRW8C14"))
	if len(r.NotasAmbiguas) != 1 || r.NotasAmbiguas[0].Tipo != "viagem-encerrada" || r.LinhasAtualizadas != 0 || len(r.DocumentosSemLinha) != 0 {
		t.Fatalf("só a viagem encerrada: %+v", r)
	}
	if msg, alerta := r.Message(); !alerta || !strings.Contains(msg, "terminou antes da autorização da nota: NF 91132") {
		t.Errorf("aviso da encerrada: %s", msg)
	}
	if ns, _ := s.NotasDe(ctx, []int64{julho.ID}); ns[julho.ID][0].Peso != nil {
		t.Errorf("a nota 91132 foi gravada na viagem encerrada: %+v", ns[julho.ID][0])
	}

	// Dentro da folga (nota refeita poucos dias depois da saída): grava.
	if r := importar(nota("95000", "6102", 50, em(10, 28, 9), "P7", "AAA1B23")); r.LinhasAtualizadas != 1 || len(r.NotasAmbiguas) != 0 {
		t.Errorf("nota refeita dentro da folga: %+v", r)
	}
}

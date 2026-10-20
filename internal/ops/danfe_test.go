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

// DANFE grava nota a nota no banco fiscal: peso, autorização, chave e
// unidade de cada NF; a linha mostra a soma; NF repetida entre unidades se
// resolve pela unidade emitente; reemissão não soma duas vezes.
func TestDanfePorNota(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	actor := store.Actor{Nome: "teste"}
	jun := store.Comp{Ano: 2026, Mes: 6}
	linhas := []struct{ origem, doc string }{
		{"SINOP", "100-101"},
		{"SINOP", "200"},
		{"MATUPA", "200"},
		{"SINOP", "300 E 301"},
	}
	if err := s.Write(ctx, actor, func(tx *store.Tx) error {
		if err := tx.EnsureComp(jun); err != nil {
			return err
		}
		for i, l := range linhas {
			if err := tx.InsertTrip(&domain.Trip{Ano: 2026, Mes: 6, Ordem: int64(i + 1), CidadeOrigem: l.origem, Documento: l.doc}, "teste"); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	hora := func(h int) *time.Time {
		v := time.Date(2026, 6, 10, h, 0, 0, 0, domain.Loc)
		return &v
	}
	nota := func(num, unidade string, peso float64, h int, pedido string) *danfe.Record {
		return &danfe.Record{Arquivo: num + ".pdf", NumeroNf: num, Chave: strings.Repeat("5", 30) + strings.Repeat("0", 14-len(num)) + num,
			Unidade: unidade, PesoBruto: domain.FloatPtr(peso), Protocolo: hora(h), NroPedido: pedido, Placas: map[string]bool{}}
	}
	importar := func(notas ...*danfe.Record) *DanfeResult {
		t.Helper()
		res := &DanfeResult{}
		if err := s.Write(ctx, actor, func(tx *store.Tx) error {
			all, err := tx.AllTripsForUpdate()
			if err != nil {
				return err
			}
			var ls []*danfeLinha
			for _, tr := range all {
				ls = append(ls, &danfeLinha{trip: tr, comp: store.Comp{Ano: tr.Ano, Mes: tr.Mes}, docs: danfe.ParseDocumentoCell(tr.Documento)})
			}
			res.LinhasAtualizadas, err = aplicarDanfe(tx, notas, ls, res)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return res
	}

	// Só a 100 no lote: peso parcial na linha.
	importar(nota("100", "Sinop", 1000, 8, "P1"))
	trips, _ := s.Trips(ctx, jun)
	if a := trips[0]; a.Peso == nil || *a.Peso != 1000 || !a.PesoParcial() || a.Pedido != "P1" {
		t.Fatalf("parcial: %v %d/%d %q", a.Peso, a.NotasComPeso, a.NotasTotal, a.Pedido)
	}
	// Lote completo: cada nota com o seu; a linha soma e fica com a autorização mais recente.
	res := importar(nota("100", "Sinop", 1000, 8, "P1"), nota("101", "Sinop", 500.5, 9, "P2"),
		nota("200", "Matupá", 70, 10, "P3"), nota("300", "Sinop", 40, 11, "P4"), nota("301", "Sinop", 40, 12, "P4"))
	trips, _ = s.Trips(ctx, jun)
	a, sinop200, matupa200, reem := trips[0], trips[1], trips[2], trips[3]
	if *a.Peso != 1500.5 || a.PesoParcial() || a.DataHoraNfe == nil || a.DataHoraNfe.Hour() != 9 || a.Pedido != "P1-P2" {
		t.Errorf("linha completa: %v %v %q", *a.Peso, a.DataHoraNfe, a.Pedido)
	}
	if sinop200.Peso != nil || matupa200.Peso == nil || *matupa200.Peso != 70 {
		t.Errorf("NF 200 devia ir para a linha de Matupá: sinop %v matupá %v (ambíguas %+v)", sinop200.Peso, matupa200.Peso, res.NotasAmbiguas)
	}
	if reem.Peso == nil || *reem.Peso != 40 || reem.PesoParcial() {
		t.Errorf("reemissão somou duas vezes: %v", reem.Peso)
	}
	ns, _ := s.NotasDe(ctx, []int64{a.ID, matupa200.ID, reem.ID})
	if n := ns[a.ID][1]; n.Numero != "101" || n.Unidade != "Sinop" || len(n.Chave) != 44 || n.Peso == nil || *n.Peso != 500.5 {
		t.Errorf("nota 101: %+v", n)
	}
	if ns[matupa200.ID][0].Unidade != "Matupá" || ns[reem.ID][1].Peso == nil || *ns[reem.ID][1].Peso != 0 {
		t.Errorf("unidade/reemissão: %+v %+v", ns[matupa200.ID][0], ns[reem.ID][1])
	}
	// Reimportar dá o mesmo (nada muda).
	if r := importar(nota("100", "Sinop", 1000, 8, "P1"), nota("101", "Sinop", 500.5, 9, "P2")); r.LinhasAtualizadas != 0 {
		t.Errorf("reimportação mexeu em %d linha(s)", r.LinhasAtualizadas)
	}
	log, _, _ := s.AuditLog(ctx, store.AuditFilter{ViagemID: a.ID})
	porNota := false
	for _, e := range log {
		porNota = porNota || (e.Acao == "importar_danfe" && e.Campo == "peso" && e.Detalhe == "nota 101")
	}
	if !porNota {
		t.Error("auditoria por nota")
	}
}

func TestExtractUnidade(t *testing.T) {
	casos := map[string]string{
		"FRIALTO ALIMENTOS AV DAS FIGUEIRAS 100 SINOP - MT CEP 78550 DESTINATARIO/REMETENTE CLIENTE X MATUPA MT": "Sinop",
		"EMITENTE RUA A MATUPA/MT DANFE DESTINATARIO / REMETENTE CLIENTE SINOP":                                  "Matupá",
		"VALE GRANDE ROD MT 320 NOVA CANAA DO NORTE-MT DESTINATARIO/REMETENTE":                                   "Nova Canaã do Norte",
		"EMITENTE QUALQUER CUIABA - MT DESTINATARIO/REMETENTE SINOP - MT":                                        "",
	}
	for txt, quer := range casos {
		if got := danfe.ExtractUnidade(txt); got != quer {
			t.Errorf("ExtractUnidade(%q) = %q; quer %q", txt, got, quer)
		}
	}
}

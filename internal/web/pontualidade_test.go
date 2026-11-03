package web

import (
	"strings"
	"testing"

	"aslam/internal/domain"
)

// Pontualidade % e Entregues no prazo contam da mesma forma, por viagem:
// as viagens com todas as notas entregues, pela Situação tempo da 1ª nota.
// Nota a nota (como era), estas notas dariam 4 de 5 = 80%.
func TestPontualidadePorViagem(t *testing.T) {
	nota := func(id int64, ae, sit, tempo string) *domain.Trip {
		return &domain.Trip{ID: id, Ano: 2026, Mes: 10, Ordem: id, AutEmbarque: ae, Documento: ae + "-" + string(rune('0'+id)), Situacao: sit,
			SituacaoTempoEntregaTratativa: tempo, Destinatario: "CLIENTE"}
	}
	recs := []*domain.Trip{
		// 1ª nota ATRASADA, as outras no prazo: a viagem é atrasada.
		nota(1, "AE1", "ENTREGUE/COLETADO", "ATRASADA"),
		nota(2, "AE1", "ENTREGUE/COLETADO", "NO PRAZO"),
		nota(3, "AE1", "ENTREGUE/COLETADO", "ADIANTADA"),
		// Entregue no prazo.
		nota(4, "AE2", "ENTREGUE/COLETADO", "NO PRAZO"),
		// Uma nota ainda pendente: a viagem fica fora da conta.
		nota(5, "AE3", "ENTREGUE/COLETADO", "NO PRAZO"),
		nota(6, "AE3", "EM VIAGEM", "NO PRAZO"),
		// 1ª nota sem Situação tempo: fora da conta.
		nota(7, "AE4", "ENTREGUE/COLETADO", ""),
	}
	rc := domain.Ctx{}
	x := &dshData{D: map[*domain.Trip]*deriv{}, Ctx: rc}
	m := x.computeMetrics(recs, domain.BuildAeIndex(recs, rc))
	if m.noPrazo == nil || m.pctViagensNoPrazo == nil || *m.noPrazo != 50 || *m.pctViagensNoPrazo != 50 {
		t.Fatalf("pontualidade %v, entregues no prazo %v", m.noPrazo, m.pctViagensNoPrazo)
	}
	if m.viagensEntreguesBase != 2 || m.aesNoPrazo != 1 || m.aesAtrasadas != 1 {
		t.Errorf("base %d, no prazo %d, atrasadas %d", m.viagensEntreguesBase, m.aesNoPrazo, m.aesAtrasadas)
	}
	// Nos cards: o mesmo percentual e a base em viagens.
	var pont, ent string
	for _, c := range kpiDefs {
		switch c.lbl {
		case "Pontualidade %":
			pont = c.fmt(c.get(m)) + " " + c.extra(m)
		case "Entregues no prazo":
			ent = c.extra(m)
		}
	}
	if !strings.Contains(pont, pct(50)) || !strings.Contains(pont, "2 viagens entregues") || !strings.Contains(ent, pct(50)) {
		t.Errorf("cards: pontualidade %q, entregues no prazo %q", pont, ent)
	}
	// Sem viagem entregue classificada: sem percentual nos dois.
	vazio := []*domain.Trip{nota(8, "AE9", "EM VIAGEM", "NO PRAZO")}
	if m := x.computeMetrics(vazio, domain.BuildAeIndex(vazio, rc)); m.noPrazo != nil || m.pctViagensNoPrazo != nil {
		t.Errorf("sem entregues: %v %v", m.noPrazo, m.pctViagensNoPrazo)
	}
}

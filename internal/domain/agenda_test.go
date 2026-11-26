package domain

import (
	"testing"
	"time"
)

// O backup diário saía em dobro: o timer acordava a 01:59:59,99 e a conta
// da próxima, feita do relógio, caía de novo às 02:00 do mesmo dia. Contada
// da hora marcada, a próxima é a do dia seguinte.
func TestProximoDiario(t *testing.T) {
	d := func(dia, h, m, s, ns int) time.Time { return time.Date(2026, 11, dia, h, m, s, ns, Loc) }
	casos := []struct {
		depois, quer time.Time
	}{
		{d(26, 1, 0, 0, 0), d(26, 2, 0, 0, 0)},                        // antes da hora: hoje
		{d(26, 1, 59, 59, 990_000_000), d(26, 2, 0, 0, 0)},            // acordou um pouco antes
		{d(26, 2, 0, 0, 0), d(27, 2, 0, 0, 0)},                        // na hora marcada: amanhã
		{d(26, 2, 0, 0, 1), d(27, 2, 0, 0, 0)},                        // depois: amanhã
		{d(30, 23, 0, 0, 0), time.Date(2026, 12, 1, 2, 0, 0, 0, Loc)}, // vira o mês
	}
	for _, c := range casos {
		if got := ProximoDiario(c.depois, 2, 0); !got.Equal(c.quer) {
			t.Errorf("ProximoDiario(%s) = %s, queria %s", c.depois, got, c.quer)
		}
	}
	// A sequência de execuções a partir da hora marcada: uma por dia.
	prox := ProximoDiario(d(26, 1, 0, 0, 0), 2, 5)
	for i := 0; i < 3; i++ {
		if want := d(26+i, 2, 5, 0, 0); !prox.Equal(want) {
			t.Fatalf("execução %d: %s, queria %s", i+1, prox, want)
		}
		prox = ProximoDiario(prox, 2, 5)
	}
}

package domain

import (
	"context"
	"time"
)

// ProximoDiario: a próxima hora:minuto (horário local) estritamente depois
// de depois.
func ProximoDiario(depois time.Time, hora, minuto int) time.Time {
	d := depois.In(Loc)
	p := time.Date(d.Year(), d.Month(), d.Day(), hora, minuto, 0, 0, Loc)
	if !p.After(d) {
		p = p.AddDate(0, 0, 1)
	}
	return p
}

// AgendarDiario roda fn uma vez por dia, na hora:minuto local, até ctx
// acabar. A vez seguinte conta da hora marcada, não do relógio na volta do
// timer: ele pode acordar uns milissegundos antes (01:59:59,99) e, contando
// do relógio, a mesma noite tinha uma 2ª execução às 02:00:00 (o backup
// diário saía em dobro e os "7 mais recentes" cobriam só 3 dias e meio).
func AgendarDiario(ctx context.Context, hora, minuto int, fn func()) {
	go func() {
		prox := ProximoDiario(Now(), hora, minuto)
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Until(prox)):
			}
			fn()
			prox = ProximoDiario(prox, hora, minuto)
			// A máquina parada ou um fn demorado passaram da próxima: segue
			// a partir de agora, sem rodar as que ficaram para trás.
			if agora := Now(); !prox.After(agora) {
				prox = ProximoDiario(agora, hora, minuto)
			}
		}
	}()
}

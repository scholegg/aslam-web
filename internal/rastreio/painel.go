package rastreio

import (
	"context"
	"strings"
	"time"

	"aslam/internal/domain"
	"aslam/internal/store"
)

// AEsDoPainel: as viagens da competência atual e da anterior, com a placa
// do cavalo e o início, para a consulta à OpenTech.
func AEsDoPainel(st *store.Store) func(context.Context) ([]AE, error) {
	return func(ctx context.Context) ([]AE, error) {
		cur := store.CompOf(domain.Now())
		trips, err := st.TripsOf(ctx, []store.Comp{cur.Prev(), cur})
		if err != nil {
			return nil, err
		}
		idx := domain.BuildAeIndex(trips, domain.NewCtx(st.Params))
		var out []AE
		for _, k := range idx.Order {
			g := idx.Groups[k]
			ae := domain.AeKey(g.Trips[0].AutEmbarque)
			if ae == "" {
				continue
			}
			a := AE{Numero: ae, Entregue: g.Status == domain.StEntregue}
			for _, t := range g.Trips {
				if a.Placa == "" {
					a.Placa = strings.TrimSpace(t.PlacaVeiculo)
				}
				if ini := inicioViagem(t); ini != nil && (a.Inicio.IsZero() || ini.Before(a.Inicio)) {
					a.Inicio = *ini
				}
			}
			out = append(out, a)
		}
		return out, nil
	}
}

// inicioViagem: o início registrado, ou a previsão, ou a emissão da NF.
func inicioViagem(t *domain.Trip) *time.Time {
	for _, v := range []*time.Time{t.InicioViagem, t.DataHoraInicio, t.PrevisaoInicio, t.DataHoraNfe} {
		if v != nil && !v.IsZero() {
			return v
		}
	}
	return nil
}

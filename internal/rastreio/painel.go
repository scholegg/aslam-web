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

// ViagensDoPainel: as AEs da competência atual e da anterior, na ordem do
// painel, com as colunas do Relatório de Km (placas, motorista,
// transportadora e o próximo destinatário: a 1ª nota não entregue; com
// todas entregues, a última).
func ViagensDoPainel(st *store.Store) func(context.Context) ([]ViagemPainel, error) {
	return func(ctx context.Context) ([]ViagemPainel, error) {
		cur := store.CompOf(domain.Now())
		trips, err := st.TripsOf(ctx, []store.Comp{cur.Prev(), cur})
		if err != nil {
			return nil, err
		}
		idx := domain.BuildAeIndex(trips, domain.NewCtx(st.Params))
		var out []ViagemPainel
		for _, k := range idx.Order {
			g := idx.Groups[k]
			p := g.Trips[0]
			ae := domain.AeKey(p.AutEmbarque)
			if ae == "" {
				continue
			}
			prox := g.Trips[len(g.Trips)-1]
			for _, t := range g.Trips {
				if !domain.IsDelivered(t) {
					prox = t
					break
				}
			}
			v := ViagemPainel{AE: strings.TrimSpace(p.AutEmbarque), Placa: p.PlacaVeiculo, Carreta: p.PlacaCarreta, Motorista: p.Motorista,
				Transportadora: p.Transportadora, Destinatario: destino(prox), Previsao: domain.FmtDate(prox.PrevisaoEntrega)}
			out = append(out, v)
		}
		return out, nil
	}
}

// destino: "CLIENTE - CIDADE/UF".
func destino(t *domain.Trip) string {
	local := strings.TrimSpace(t.CidadeDestinatario)
	if uf := strings.TrimSpace(t.EstadoDestinatario); uf != "" {
		if local != "" {
			local += "/"
		}
		local += uf
	}
	cli := strings.TrimSpace(t.Destinatario)
	switch {
	case cli == "":
		return local
	case local == "":
		return cli
	}
	return cli + " - " + local
}

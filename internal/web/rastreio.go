package web

import (
	"context"

	"aslam/internal/domain"
	"aslam/internal/rastreio"
)

// ─────────────────────────────────────────────────────────────
//  RASTREIO (rastreio.db): o km percorrido de cada AE, lido da OpenTech a
//  cada consulta (rastreio.Coletor). O Mapa de Entregas mostra o km a quem
//  tem o acesso "Km percorrido no trajeto".
// ─────────────────────────────────────────────────────────────

// UsarRastreio liga o banco do rastreio (km no Mapa de Entregas).
func (s *Server) UsarRastreio(b *rastreio.Banco) { s.ras = b }

// mapaKm: o km percorrido no card do caminhão.
type mapaKm struct {
	OpenTech, Calculado string // "1.234,5 km" (vazio: sem valor)
	Em                  string // horário da leitura ("29/10 14:20")
	Sem                 bool   // AE ainda sem leitura
}

// mapaParada: AE cuja Última posição (OpenTech) ficou com o mesmo horário
// entre as duas últimas consultas.
type mapaParada struct {
	AE, Desde string // Desde: horário da posição ("29/10 14:20")
}

// preencherKm põe a última leitura de cada viagem aberta nos cards e lista
// as AEs com a Última posição sem mudança de horário.
func (s *Server) preencherKm(ctx context.Context, v *mapaView) error {
	var aes []string
	porAE := map[string][]*mapaViagem{}
	for _, mv := range v.Viagens {
		ae := domain.AeKey(mv.AE)
		if mv.St.ID == "entregue" || ae == "" {
			continue
		}
		if porAE[ae] == nil {
			aes = append(aes, ae)
		}
		porAE[ae] = append(porAE[ae], mv)
	}
	ls, err := s.ras.UltimasLeituras(ctx, aes)
	if err != nil {
		return err
	}
	for _, ae := range aes {
		if l := ls[ae]; l.UltimaParada {
			v.Paradas = append(v.Paradas, mapaParada{AE: porAE[ae][0].AE, Desde: domain.FmtDate(l.UltimaEm)})
		}
	}
	for ae, mvs := range porAE {
		km := &mapaKm{Sem: true}
		if l, ok := ls[ae]; ok {
			km = &mapaKm{Calculado: fmtKm(&l.KmCalculado), OpenTech: fmtKm(l.KmOpenTech), Em: domain.FmtDate(&l.LidaEm)}
		}
		for _, mv := range mvs {
			mv.Km = km
		}
	}
	return nil
}

func fmtKm(v *float64) string {
	if v == nil {
		return ""
	}
	return domain.FormatNumberBR(*v, 1) + " km"
}

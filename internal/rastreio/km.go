package rastreio

import (
	"math"
	"time"

	"aslam/internal/opentech"
)

// raioTerra, em km (raio médio).
const raioTerra = 6371.0088

// Haversine: distância em km entre dois pontos (graus), pelo grande círculo.
func Haversine(lat1, lng1, lat2, lng2 float64) float64 {
	rad := math.Pi / 180
	dLat, dLng := (lat2-lat1)*rad, (lng2-lng1)*rad
	a := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dLng/2)*math.Sin(dLng/2)
	return 2 * raioTerra * math.Asin(math.Min(1, math.Sqrt(a)))
}

// Filtros do cálculo: o GPS oscila com o caminhão parado e às vezes manda
// um ponto fora do lugar.
const (
	minTrechoKm = 0.05 // trecho menor que 50 m é oscilação: não soma nem avança o ponto
	maxKmH      = 150  // salto mais rápido que isso é ponto errado: descartado
)

// Ponto: a última posição aceita no cálculo.
type Ponto struct {
	Lat, Lng float64
	Em       time.Time
}

func (a *Ponto) possivel(b *Ponto) bool {
	return Haversine(a.Lat, a.Lng, b.Lat, b.Lng)/b.Em.Sub(a.Em).Hours() <= maxKmH
}

// Somar percorre as posições (em ordem cronológica) a partir do último
// ponto aceito e devolve o km somado, o novo último ponto e quantos pontos
// entraram. Pontos repetidos, anteriores ao último, oscilações curtas e
// saltos impossíveis ficam de fora. Dois pontos seguidos coerentes entre si
// e longe do último aceito mostram que o errado era ele: o cálculo
// recomeça deles, sem somar o salto.
func Somar(ult *Ponto, ps []opentech.Posicao) (km float64, novo *Ponto, aceitos int) {
	novo = ult
	var suspeito *Ponto
	for _, pos := range ps {
		p := &Ponto{pos.Lat, pos.Lng, pos.Em}
		if novo == nil {
			novo = p
			aceitos++
			continue
		}
		if !p.Em.After(novo.Em) {
			continue
		}
		d := Haversine(novo.Lat, novo.Lng, p.Lat, p.Lng)
		if d < minTrechoKm {
			continue
		}
		if !novo.possivel(p) {
			if suspeito != nil && p.Em.After(suspeito.Em) && suspeito.possivel(p) {
				km += Haversine(suspeito.Lat, suspeito.Lng, p.Lat, p.Lng)
				novo, suspeito = p, nil
				aceitos += 2
				continue
			}
			suspeito = p
			continue
		}
		km += d
		novo, suspeito = p, nil
		aceitos++
	}
	return km, novo, aceitos
}

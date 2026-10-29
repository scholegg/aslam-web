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

// Ponto: a última posição usada no cálculo.
type Ponto struct {
	Lat, Lng float64
	Em       time.Time
}

// Somar percorre as posições (em ordem cronológica) a partir do último
// ponto usado e devolve o km somado (a distância entre cada posição e a
// anterior), o novo último ponto e quantos pontos entraram. Só fica de fora
// a posição com horário igual ou anterior ao último ponto (já contada).
func Somar(ult *Ponto, ps []opentech.Posicao) (km float64, novo *Ponto, aceitos int) {
	novo = ult
	for _, pos := range ps {
		p := &Ponto{pos.Lat, pos.Lng, pos.Em}
		if novo != nil {
			if !p.Em.After(novo.Em) {
				continue
			}
			km += Haversine(novo.Lat, novo.Lng, p.Lat, p.Lng)
		}
		novo = p
		aceitos++
	}
	return km, novo, aceitos
}

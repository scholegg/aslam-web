// Package municipios: os municípios do Brasil com latitude e longitude
// (municipios.csv: nome;UF;latitude;longitude, da base pública
// kelvins/municipios-brasileiros, licença MIT em
// LICENCA-municipios-brasileiros.txt). Serve ao Mapa de Entregas: a cidade
// onde o caminhão está (a mais próxima da posição da OpenTech) e a posição
// da cidade de origem.
package municipios

import (
	_ "embed"
	"math"
	"strconv"
	"strings"
	"sync"

	"aslam/internal/domain"
)

//go:embed municipios.csv
var dados string

// Municipio: um município e o seu ponto (sede).
type Municipio struct {
	Nome, UF string
	Lat, Lng float64
}

// String: "RIBEIRÃO PRETO/SP".
func (m Municipio) String() string { return strings.ToUpper(m.Nome) + "/" + m.UF }

type base struct {
	todos   []Municipio
	porNome map[string][]int // nome sem acento, em maiúsculas → índices
}

var carregar = sync.OnceValue(func() base {
	b := base{porNome: map[string][]int{}}
	for _, l := range strings.Split(strings.TrimSpace(dados), "\n") {
		c := strings.Split(l, ";")
		if len(c) != 4 {
			continue
		}
		lat, err1 := strconv.ParseFloat(c[2], 64)
		lng, err2 := strconv.ParseFloat(c[3], 64)
		if err1 != nil || err2 != nil {
			continue
		}
		b.todos = append(b.todos, Municipio{Nome: c[0], UF: c[1], Lat: lat, Lng: lng})
		k := chave(c[0])
		b.porNome[k] = append(b.porNome[k], len(b.todos)-1)
	}
	return b
})

func chave(nome string) string {
	return strings.Join(strings.Fields(domain.NormalizeStatus(nome)), " ")
}

// Quantos: o tamanho da base.
func Quantos() int { return len(carregar().todos) }

// MaisProximo: o município cuja sede fica mais perto do ponto e a distância
// até ela, em km.
func MaisProximo(lat, lng float64) (Municipio, float64) {
	b := carregar()
	melhor, dist := -1, math.Inf(1)
	cosLat := math.Cos(lat * math.Pi / 180)
	for i, m := range b.todos {
		// Comparação pela distância plana (rápida); a final, pelo grande círculo.
		dx, dy := (m.Lng-lng)*cosLat, m.Lat-lat
		if d := dx*dx + dy*dy; d < dist {
			melhor, dist = i, d
		}
	}
	if melhor < 0 {
		return Municipio{}, 0
	}
	m := b.todos[melhor]
	return m, haversine(lat, lng, m.Lat, m.Lng)
}

// PorNome: o município com esse nome (sem diferença de acento e
// maiúsculas). Nome que existe em mais de um estado: só com a UF
// preferida entre eles; senão, nenhum.
func PorNome(nome, ufPreferida string) (Municipio, bool) {
	b := carregar()
	is := b.porNome[chave(nome)]
	switch {
	case len(is) == 1:
		return b.todos[is[0]], true
	case len(is) > 1:
		for _, i := range is {
			if b.todos[i].UF == strings.ToUpper(ufPreferida) {
				return b.todos[i], true
			}
		}
	}
	return Municipio{}, false
}

func haversine(lat1, lng1, lat2, lng2 float64) float64 {
	rad := math.Pi / 180
	dLat, dLng := (lat2-lat1)*rad, (lng2-lng1)*rad
	a := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dLng/2)*math.Sin(dLng/2)
	return 2 * 6371.0088 * math.Asin(math.Min(1, math.Sqrt(a)))
}

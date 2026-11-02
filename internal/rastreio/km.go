package rastreio

import (
	"strings"
	"time"

	"aslam/internal/opentech"
)

// Ponto: a última posição da trilha já lida.
type Ponto struct {
	Lat, Lng float64
	Em       time.Time
}

// Avancar percorre as posições (em ordem cronológica) a partir do último
// ponto lido e devolve o novo último ponto e quantas posições novas
// entraram. Fica de fora a posição com horário igual ou anterior ao último
// ponto (já lida).
func Avancar(ult *Ponto, ps []opentech.Posicao) (novo *Ponto, aceitos int) {
	novo = ult
	for _, pos := range ps {
		if novo != nil && !pos.Em.After(novo.Em) {
			continue
		}
		novo = &Ponto{pos.Lat, pos.Lng, pos.Em}
		aceitos++
	}
	return novo, aceitos
}

// ProximaEntrega: o km restante de cada AE até a próxima entrega, a nota
// ainda com distância a percorrer de previsão de entrega mais cedo (sem
// previsão, depois das que têm; empate, a mais perto). Sem nenhuma nota com
// distância, zero.
// LocaisOpenTech: o texto da posição de cada AE (REFERENCIAPOSICAO), o do
// documento com a posição mais recente (os documentos da AE costumam vir
// com o mesmo).
func LocaisOpenTech(rs []opentech.Restante) map[string]Local {
	out := map[string]Local{}
	for _, r := range rs {
		if r.AE == "" || strings.TrimSpace(r.Referencia) == "" {
			continue
		}
		if l, ok := out[r.AE]; ok && (r.PosicaoEm == nil || (l.Em != nil && !r.PosicaoEm.After(*l.Em))) {
			continue
		}
		out[r.AE] = Local{Referencia: r.Referencia, Em: r.PosicaoEm}
	}
	return out
}

func ProximaEntrega(rs []opentech.Restante) map[string]float64 {
	melhor := map[string]opentech.Restante{}
	antes := func(a, b opentech.Restante) bool {
		if (a.Km > 0) != (b.Km > 0) {
			return a.Km > 0
		}
		switch {
		case a.Prevista != nil && b.Prevista == nil:
			return true
		case a.Prevista == nil && b.Prevista != nil:
			return false
		case a.Prevista != nil && !a.Prevista.Equal(*b.Prevista):
			return a.Prevista.Before(*b.Prevista)
		}
		return a.Km < b.Km
	}
	for _, r := range rs {
		if m, ok := melhor[r.AE]; !ok || antes(r, m) {
			melhor[r.AE] = r
		}
	}
	out := make(map[string]float64, len(melhor))
	for ae, r := range melhor {
		out[ae] = max(r.Km, 0)
	}
	return out
}

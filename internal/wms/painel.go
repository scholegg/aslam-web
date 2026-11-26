package wms

import (
	"math"
	"time"
)

// ContagemStatus: uma linha do quadro "Status do veículo" do PAINEL.
type ContagemStatus struct {
	StatusInfo
	Qtde int
}

// StatusEmAndamento: os cards de status do painel. A carga que já saiu fica
// no card 12 até ser concluída (a conclusão automática está suspensa desde
// 26/11/2026, à espera da regra do início da viagem). Os cards 05, 06, 09 e 10 dependem dos
// carimbos escondidos (expensao-wms) e ficam fora; o 11 nunca foi card.
var StatusEmAndamento = []int{2, 3, 4, 7, 8, 12}

// EmAndamento: a carga ainda está na tela do WMS (não foi concluída).
func (c *Carga) EmAndamento() bool { return !c.Concluida() }

// Indicadores do painel, sempre sobre o que está na tela: as cargas em
// andamento (sem Saída), de qualquer data.
type Indicadores struct {
	PorStatus []ContagemStatus // 02 a 10
	Total     int              // cargas em andamento

	PermMedia   float64 // tempo médio no pátio até agora (chegada → agora), 2 casas
	PermMaior   float64 // maior tempo no pátio até agora
	NoPatio     int     // chegou e ainda não saiu
	AcimaMeta   int     // no pátio há mais tempo que a meta de permanência
	EmDocumento int     // status 08, 09 e 10 (documentação / aguardando liberação SIF)
}

// Calcular monta os indicadores das cargas em andamento. Cargas com Saída
// que vierem na lista são ignoradas.
func Calcular(cargas []*Carga, m Metas, agora time.Time) Indicadores {
	var ind Indicadores
	cont := map[int]int{}
	var soma float64
	for _, c := range cargas {
		if !c.EmAndamento() {
			continue
		}
		ind.Total++
		st := c.Status()
		cont[st.Codigo]++
		if st.Codigo >= 8 && st.Codigo <= 10 {
			ind.EmDocumento++
		}
		if h, ok := c.PermanenciaAteAgora(agora); ok {
			ind.NoPatio++
			soma += h
			if h > ind.PermMaior {
				ind.PermMaior = h
			}
			if m.Permanencia > 0 && h > m.Permanencia {
				ind.AcimaMeta++
			}
		}
	}
	if ind.NoPatio > 0 {
		ind.PermMedia = math.Round(soma/float64(ind.NoPatio)*100) / 100
	}
	for _, cod := range StatusEmAndamento {
		ind.PorStatus = append(ind.PorStatus, ContagemStatus{StatusInfo: InfoStatus(cod), Qtde: cont[cod]})
	}
	return ind
}

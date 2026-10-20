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

// Indicadores: a aba PAINEL.
type Indicadores struct {
	PorStatus []ContagemStatus
	Total     int // TOTAL DE CARGAS NO PERÍODO

	PermMedia   float64 // permanência média (chegada → saída), 2 casas
	PermMaior   float64 // maior permanência registrada
	ComPerm     int     // cargas com permanência calculada
	AcimaMeta   int     // permanência acima da meta (só cargas que já saíram)
	NoPatio     int     // chegou e não saiu, de qualquer data
	PatioAcima  int     // no pátio e já acima da meta de permanência
	EmDocumento int     // status 08, 09 e 10 (documentação / aguardando liberação SIF)

	EmbarqueAcima     int
	DocumentacaoAcima int
}

// Calcular monta os indicadores. periodo são as cargas do filtro (data e
// unidade); patio são as cargas ainda no pátio, de qualquer data (o
// "agora" não depende do período escolhido).
func Calcular(periodo, patio []*Carga, m Metas, agora time.Time) Indicadores {
	ind := Indicadores{Total: len(periodo)}
	cont := map[int]int{}
	var soma float64
	for _, c := range periodo {
		st := c.Status()
		cont[st.Codigo]++
		if st.Codigo >= 8 && st.Codigo <= 10 {
			ind.EmDocumento++
		}
		if h, ok := c.Permanencia(); ok {
			soma += h
			ind.ComPerm++
			if h > ind.PermMaior {
				ind.PermMaior = h
			}
			if m.Permanencia > 0 && h > m.Permanencia {
				ind.AcimaMeta++
			}
		}
		e := c.Avaliar(m, agora)
		if e.Embarque {
			ind.EmbarqueAcima++
		}
		if e.Documentacao {
			ind.DocumentacaoAcima++
		}
	}
	if ind.ComPerm > 0 {
		ind.PermMedia = math.Round(soma/float64(ind.ComPerm)*100) / 100
	}
	for _, s := range StatusLista {
		ind.PorStatus = append(ind.PorStatus, ContagemStatus{StatusInfo: s, Qtde: cont[s.Codigo]})
	}
	for _, c := range patio {
		if !c.NoPatio() {
			continue
		}
		ind.NoPatio++
		if c.Avaliar(m, agora).PermanenciaParcial {
			ind.PatioAcima++
		}
	}
	return ind
}

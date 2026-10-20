package wms

import (
	"fmt"
	"math"
	"time"
)

// Status do veículo (coluna W). Os códigos 02..12 são os da aba _LISTAS;
// não existe 01.
type Status struct {
	Codigo int
	Docs   int // 09: quantos dos 4 documentos sanitários já foram apontados
}

// StatusInfo: código, descrição e tom de cor (formatação condicional da W).
type StatusInfo struct {
	Codigo    int
	Descricao string
	Tom       string // pos, pos2, blue, warn, muted ou neutro
}

// StatusLista: os 11 status, na ordem do PAINEL.
var StatusLista = []StatusInfo{
	{2, "Aguardando chegada", "muted"},
	{3, "Aguardando peso de entrada", "neutro"},
	{4, "Aguardando embarque", "neutro"},
	{5, "Em embarque", "blue"},
	{6, "Aguardando peso de saída", "neutro"},
	{7, "Aguardando faturamento", "neutro"},
	{8, "Aguardando documentação", "warn"},
	{9, "Documentação em andamento", "warn"},
	{10, "Aguardando liberação", "warn"},
	{11, "Liberado para viagem", "pos2"},
	{12, "Saiu da unidade", "pos"},
}

// InfoStatus devolve a descrição do código (zero se inexistente).
func InfoStatus(codigo int) StatusInfo {
	for _, s := range StatusLista {
		if s.Codigo == codigo {
			return s
		}
	}
	return StatusInfo{}
}

// Cod: "02", "09"...
func (s Status) Cod() string { return fmt.Sprintf("%02d", s.Codigo) }

// Rotulo: o texto da coluna W, idêntico ao da fórmula da planilha
// ("09 - Documentação em andamento (2/4)").
func (s Status) Rotulo() string {
	r := s.Cod() + " - " + InfoStatus(s.Codigo).Descricao
	if s.Codigo == 9 {
		r += fmt.Sprintf(" (%d/4)", s.Docs)
	}
	return r
}

// Descricao sem o código.
func (s Status) Descricao() string {
	d := InfoStatus(s.Codigo).Descricao
	if s.Codigo == 9 {
		d += fmt.Sprintf(" (%d/4)", s.Docs)
	}
	return d
}

// Tom: cor do status na tela.
func (s Status) Tom() string { return InfoStatus(s.Codigo).Tom }

// Status calcula a coluna W com a MESMA precedência da fórmula da planilha:
// vale o último marco preenchido, olhando de trás para frente
// (Saída → Liberação → documentação → Faturamento → ... → Chegada).
func (c *Carga) Status() Status {
	docs := 0
	for _, k := range Documentacao {
		if !c.Vazio(k) {
			docs++
		}
	}
	switch {
	case !c.Vazio("h_saida"):
		return Status{Codigo: 12}
	case !c.Vazio("h_liberacao_viagem"):
		return Status{Codigo: 11}
	case docs == 4:
		return Status{Codigo: 10}
	case docs > 0:
		return Status{Codigo: 9, Docs: docs}
	case !c.Vazio("h_faturamento"):
		return Status{Codigo: 8}
	case !c.Vazio("h_peso_saida"):
		return Status{Codigo: 7}
	case !c.Vazio("h_fim_embarque"):
		return Status{Codigo: 6}
	case !c.Vazio("h_inicio_embarque"):
		return Status{Codigo: 5}
	case !c.Vazio("h_peso_entrada"):
		return Status{Codigo: 4}
	case !c.Vazio("h_chegada"):
		return Status{Codigo: 3}
	}
	return Status{Codigo: 2}
}

// horasEntre: horas de a até b, com 2 casas (ROUND(...;2) da planilha).
// Falso se faltar um dos dois ou se b vier antes de a.
func horasEntre(a, b *time.Time) (float64, bool) {
	if a == nil || b == nil || b.Before(*a) {
		return 0, false
	}
	return math.Round(b.Sub(*a).Hours()*100) / 100, true
}

// Permanencia (coluna AA): horas da Chegada até a Saída. A planilha usava
// MOD(V-K;1)*24 porque guardava só a hora; aqui cada carimbo tem data, e
// uma carga que vira a meia-noite (ou fica mais de 24 h) conta certo.
func (c *Carga) Permanencia() (float64, bool) {
	return horasEntre(c.Hora("h_chegada"), c.Hora("h_saida"))
}

// PermanenciaAteAgora: para veículo no pátio, as horas desde a chegada.
func (c *Carga) PermanenciaAteAgora(agora time.Time) (float64, bool) {
	if !c.NoPatio() {
		return 0, false
	}
	return horasEntre(c.Hora("h_chegada"), &agora)
}

// TempoEmbarque: do início ao fim do embarque (meta embarque).
func (c *Carga) TempoEmbarque() (float64, bool) {
	return horasEntre(c.Hora("h_inicio_embarque"), c.Hora("h_fim_embarque"))
}

// TempoDocumentacao: do faturamento à liberação para viagem (meta documentação).
func (c *Carga) TempoDocumentacao() (float64, bool) {
	return horasEntre(c.Hora("h_faturamento"), c.Hora("h_liberacao_viagem"))
}

// Metas (_CONFIG), em horas.
type Metas struct {
	Permanencia  float64
	Embarque     float64
	Documentacao float64
}

// Estouros: quais metas a carga ultrapassou. A permanência conta também
// para o veículo ainda no pátio (tempo até agora), para o alerta aparecer
// antes da saída.
type Estouros struct {
	Permanencia, PermanenciaParcial, Embarque, Documentacao bool
}

// Avaliar compara a carga com as metas.
func (c *Carga) Avaliar(m Metas, agora time.Time) Estouros {
	var e Estouros
	if h, ok := c.Permanencia(); ok && m.Permanencia > 0 && h > m.Permanencia {
		e.Permanencia = true
	} else if h, ok := c.PermanenciaAteAgora(agora); ok && m.Permanencia > 0 && h > m.Permanencia {
		e.PermanenciaParcial = true
	}
	if h, ok := c.TempoEmbarque(); ok && m.Embarque > 0 && h > m.Embarque {
		e.Embarque = true
	}
	if h, ok := c.TempoDocumentacao(); ok && m.Documentacao > 0 && h > m.Documentacao {
		e.Documentacao = true
	}
	return e
}

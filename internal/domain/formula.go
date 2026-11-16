package domain

import (
	"sort"
	"strings"
	"sync"
	"time"
)

// Parâmetros de negócio com vigência. Antes eram constantes escritas na
// fórmula do Excel (800/24 e +2 dias) e no JS (48h).
const (
	ParamDiariaValor   = "diaria_valor"   // R$ por dia de diária
	ParamFranquiaHoras = "franquia_horas" // horas livres após a chegada
	ParamAlertaHoras   = "alerta_horas"   // horas no cliente para o alerta
)

// ParamDefaults são os valores do sistema antigo.
var ParamDefaults = map[string]float64{
	ParamDiariaValor:   800,
	ParamFranquiaHoras: 48,
	ParamAlertaHoras:   48,
}

// ParamInfo descreve um parâmetro para a tela de administração.
var ParamInfo = []struct {
	Key, Label, Unit, Help string
}{
	{ParamDiariaValor, "Valor da diária", "R$/dia", "Valor Autorizado = horas além da franquia × (valor ÷ 24)."},
	{ParamFranquiaHoras, "Franquia de permanência", "horas", "Data/Hora Início = Chegada no Cliente + franquia."},
	{ParamAlertaHoras, "Alerta de permanência", "horas", "Documento em CHEGADA AO CLIENTE, sem saída, há este tempo ou mais."},
}

// ParamVersion é um valor com data de início de vigência.
type ParamVersion struct {
	Key   string
	Valor float64
	Desde time.Time // início do dia, horário local
}

// Params guarda as vigências em memória (poucas linhas, lidas a cada cálculo).
type Params struct {
	mu   sync.RWMutex
	byKy map[string][]ParamVersion // ordenado por Desde crescente
}

// NewParams monta o conjunto a partir das versões gravadas.
func NewParams(versions []ParamVersion) *Params {
	p := &Params{}
	p.Replace(versions)
	return p
}

// Replace troca todas as vigências (após uma alteração do admin).
func (p *Params) Replace(versions []ParamVersion) {
	m := map[string][]ParamVersion{}
	for _, v := range versions {
		m[v.Key] = append(m[v.Key], v)
	}
	for k := range m {
		sort.Slice(m[k], func(i, j int) bool { return m[k][i].Desde.Before(m[k][j].Desde) })
	}
	p.mu.Lock()
	p.byKy = m
	p.mu.Unlock()
}

// At devolve o valor vigente na data informada. Sem vigência anterior à
// data, vale a mais antiga; sem nenhuma, o padrão do sistema antigo.
func (p *Params) At(key string, t time.Time) float64 {
	p.mu.RLock()
	defer p.mu.RUnlock()
	vs := p.byKy[key]
	if len(vs) == 0 {
		return ParamDefaults[key]
	}
	val := vs[0].Valor
	for _, v := range vs {
		if v.Desde.After(t) {
			break
		}
		val = v.Valor
	}
	return val
}

// Current: valor vigente agora.
func (p *Params) Current(key string) float64 { return p.At(key, Now()) }

// AlertHours: horas do alerta, vigente agora (o alerta é operacional).
func (p *Params) AlertHours() float64 { return p.Current(ParamAlertaHoras) }

// ComputeFormulas calcula as três colunas que eram fórmula no Excel:
//
//	Data/Hora Início = Chegada no Cliente + franquia
//	Horas na Diária  = (Saída − Data/Hora Início) × 24, nunca negativa
//	Valor Autorizado = "Sem diárias" se Situação tempo = ATRASADA ou horas ≤ 0;
//	                   senão horas × (diária ÷ 24)
//
// Os ajustes da linha (Ctrl+Alt+H) valem no lugar dos parâmetros gerais: o
// Início Diária (dias) no lugar da franquia, o Valor Hora Diária no lugar de
// diária ÷ 24 e as Horas Diária (manual) no lugar das horas calculadas.
//
// A vigência dos parâmetros é a da data de Chegada no Cliente: a viagem é
// calculada pelo valor da época, e um reajuste não muda o passado.
//
// Diferença deliberada do Excel: sem Chegada, o Excel somava 2 a uma célula
// vazia e mostrava 01/01/1900; aqui Data/Hora Início fica vazia e as horas
// ficam em zero ("Sem diárias").
func ComputeFormulas(t *Trip, p *Params) {
	t.DataHoraInicio = nil
	t.HorasNaDiaria = nil
	t.ValorAutorizado = nil
	t.SemDiarias = false

	horas := 0.0
	ref := Now()
	if t.ChegadaCliente != nil {
		ref = *t.ChegadaCliente
		dhi := t.ChegadaCliente.Add(time.Duration(FranquiaHoras(t, p) * float64(time.Hour)))
		t.DataHoraInicio = &dhi
		if t.SaidaCliente != nil {
			h := t.SaidaCliente.Sub(dhi).Hours()
			if h > 0 {
				horas = h
			}
		}
	}
	// Horas digitadas à mão (Ctrl+Alt+H): valem no lugar da conta.
	if t.DiariaHoras != nil && *t.DiariaHoras >= 0 {
		horas = *t.DiariaHoras
	}
	t.HorasNaDiaria = FloatPtr(horas)

	if atrasadaSemDiaria(t) || horas <= 0 {
		t.SemDiarias = true
		return
	}
	t.ValorAutorizado = FloatPtr(horas * valorHoraDiaria(t, p, ref))
}

// FranquiaHoras: as horas da chegada até a diária começar a correr: o
// ajuste da linha (em dias), ou a franquia vigente na chegada.
func FranquiaHoras(t *Trip, p *Params) float64 {
	if t.DiariaInicioDias != nil && *t.DiariaInicioDias >= 0 {
		return *t.DiariaInicioDias * 24
	}
	ref := Now()
	if t.ChegadaCliente != nil {
		ref = *t.ChegadaCliente
	}
	return p.At(ParamFranquiaHoras, ref)
}

// ValorHoraDiaria: o valor de cada hora de diária da linha: o ajuste dela,
// ou a diária vigente na chegada ÷ 24.
func ValorHoraDiaria(t *Trip, p *Params) float64 {
	ref := Now()
	if t.ChegadaCliente != nil {
		ref = *t.ChegadaCliente
	}
	return valorHoraDiaria(t, p, ref)
}

func valorHoraDiaria(t *Trip, p *Params, ref time.Time) float64 {
	if t.DiariaValorHora != nil && *t.DiariaValorHora > 0 {
		return *t.DiariaValorHora
	}
	return p.At(ParamDiariaValor, ref) / 24
}

// atrasadaSemDiaria: viagem ATRASADA não gera diária.
func atrasadaSemDiaria(t *Trip) bool {
	return strings.EqualFold(strings.TrimSpace(t.SituacaoTempoEntregaTratativa), "ATRASADA")
}

// DiariaCorrendo é o Valor Autorizado de um documento ainda no cliente,
// contado até o relógio em vez da Saída: mesma franquia, mesmo valor e mesma
// vigência (a da Chegada) de ComputeFormulas. inicio é quando a diária começa
// a correr e porHora o valor de cada hora; o valor até now é
// max(0, now − inicio) × porHora. ok=false quando o documento não gera diária:
// sem Chegada, já saiu ou ATRASADA.
func DiariaCorrendo(t *Trip, p *Params) (inicio time.Time, porHora float64, ok bool) {
	if t == nil || t.ChegadaCliente == nil || t.SaidaCliente != nil || atrasadaSemDiaria(t) {
		return time.Time{}, 0, false
	}
	ref := *t.ChegadaCliente
	inicio = ref.Add(time.Duration(FranquiaHoras(t, p) * float64(time.Hour)))
	return inicio, valorHoraDiaria(t, p, ref), true
}

// ValorDiaria: o valor de DiariaCorrendo no instante now.
func ValorDiaria(inicio time.Time, porHora float64, now time.Time) float64 {
	h := now.Sub(inicio).Hours()
	if h <= 0 {
		return 0
	}
	return h * porHora
}

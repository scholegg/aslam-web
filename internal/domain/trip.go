package domain

import (
	"fmt"
	"reflect"
	"strconv"
	"time"
)

// Trip é uma linha da antiga aba mensal: um documento de uma viagem (AE).
type Trip struct {
	ID    int64
	Ano   int
	Mes   int
	Ordem int64 // posição na competência; substitui o número da linha do Excel

	CidadeOrigem                  string     `f:"cidadeOrigem"`
	AutEmbarque                   string     `f:"autEmbarque"`
	Situacao                      string     `f:"situacao"`
	SituacaoTempoEntregaTratativa string     `f:"situacaoTempoEntregaTratativa"`
	Documento                     string     `f:"documento"`
	Destinatario                  string     `f:"destinatario"`
	CidadeDestinatario            string     `f:"cidadeDestinatario"`
	EstadoDestinatario            string     `f:"estadoDestinatario"`
	Motorista                     string     `f:"motorista"`
	PlacaVeiculo                  string     `f:"placaVeiculo"`
	PlacaCarreta                  string     `f:"placaCarreta"`
	Transportadora                string     `f:"transportadora"`
	DataPedido                    *time.Time `f:"dataPedido"`
	DataHoraNfe                   *time.Time `f:"dataHoraNfe"`
	PrevisaoInicio                *time.Time `f:"previsaoInicio"`
	InicioViagem                  *time.Time `f:"inicioViagem"`
	PrevisaoEntrega               *time.Time `f:"previsaoEntrega"`
	ChegadaCliente                *time.Time `f:"chegadaCliente"`
	SaidaCliente                  *time.Time `f:"saidaCliente"`
	CteDiarias                    string     `f:"cteDiarias"`
	GastosDescargas               *float64   `f:"gastosDescargas"`
	ValorDifDescarga              *float64   `f:"valorDifDescarga"`
	Peso                          *float64   `f:"peso"`
	ObsValorDescarga              string     `f:"obsValorDescarga"`
	MotivoDescarga                string     `f:"motivoDescarga"`
	Local                         string     `f:"local"`
	AreaResponsavel               string     `f:"areaResponsavel"`
	Motivo                        string     `f:"motivo"`
	Comercial                     string     `f:"comercial"`
	Pedido                        string     `f:"pedido"`
	TemDiarias                    string     `f:"temDiarias"`
	TemDescarga                   string     `f:"temDescarga"`
	MesCompetencia                string     `f:"mesCompetencia"`
	Observacoes                   string     `f:"observacoes"`
	CasoDevolucao                 *int       `f:"casoDevolucao"`
	ObsDevolucao                  string     `f:"obsDevolucao"`
	ValorFreteDevolucao           *float64   `f:"valorFreteDevolucao"`
	CteFreteDevolucao             string     `f:"cteFreteDevolucao"`
	SemanaEmbarque                *int       `f:"semanaEmbarque"`
	SemanaEntrega                 *int       `f:"semanaEntrega"`
	Revisada                      *int       `f:"revisada"`

	// Ajustes da diária só desta linha (nil: o parâmetro geral).
	DiariaInicioDias *float64 `f:"diariaInicioDias"` // dias da chegada até a diária correr
	DiariaValorHora  *float64 `f:"diariaValorHora"`  // R$ por hora de diária
	DiariaHoras      *float64 `f:"diariaHoras"`      // horas na diária digitadas à mão

	// Fórmulas (ComputeFormulas). Não vão ao banco.
	DataHoraInicio  *time.Time `f:"dataHoraInicio"`
	HorasNaDiaria   *float64   `f:"horasNaDiaria"`
	ValorAutorizado *float64   `f:"valorAutorizado"`
	SemDiarias      bool       // Valor Autorizado = "Sem diárias"

	// Notas da linha no banco fiscal: quantas são e quantas já têm peso
	// (o peso da linha é a soma das que têm: parcial quando faltam).
	NotasTotal, NotasComPeso int

	// SearchText: índice da busca do painel (preenchido na carga).
	SearchText string

	Versao        int64
	CriadoEm      time.Time
	AtualizadoEm  time.Time
	AtualizadoPor string
}

// SemDiariasText é o texto que a fórmula do Excel gravava na célula.
const SemDiariasText = "Sem diárias"

// Value é o conteúdo de uma célula, com o tipo da coluna.
type Value struct {
	Kind Kind
	S    string     // texto (KText) ou texto especial ("Sem diárias")
	T    *time.Time // KDate/KDateTime
	N    *float64   // KNumber
	I    *int       // KInt
}

// IsEmpty: célula vazia.
func (v Value) IsEmpty() bool {
	switch v.Kind {
	case KDate, KDateTime:
		return v.T == nil
	case KNumber:
		return v.N == nil && IsBlank(v.S)
	case KInt:
		return v.I == nil
	}
	return IsBlank(v.S)
}

// Raw: representação estável para auditoria e comparação.
func (v Value) Raw() string {
	switch v.Kind {
	case KDate:
		if v.T == nil {
			return ""
		}
		return v.T.Format("2006-01-02")
	case KDateTime:
		if v.T == nil {
			return ""
		}
		return v.T.Format("2006-01-02T15:04:05")
	case KNumber:
		if v.N == nil {
			return v.S
		}
		return strconv.FormatFloat(*v.N, 'f', -1, 64)
	case KInt:
		if v.I == nil {
			return ""
		}
		return strconv.Itoa(*v.I)
	}
	return v.S
}

var tripFieldIndex = func() map[string]int {
	t := reflect.TypeOf(Trip{})
	m := map[string]int{}
	for i := 0; i < t.NumField(); i++ {
		if tag := t.Field(i).Tag.Get("f"); tag != "" {
			m[tag] = i
		}
	}
	for _, f := range Fields {
		if _, ok := m[f.Key]; !ok {
			panic("domain: campo sem correspondência em Trip: " + f.Key)
		}
	}
	return m
}()

// Get lê um campo pela chave.
func (t *Trip) Get(key string) Value {
	f := FieldByKey(key)
	if f == nil {
		return Value{}
	}
	rv := reflect.ValueOf(t).Elem().Field(tripFieldIndex[key])
	v := Value{Kind: f.Kind}
	switch f.Kind {
	case KText:
		v.S = rv.String()
	case KDate, KDateTime:
		if !rv.IsNil() {
			tt := *(rv.Interface().(*time.Time))
			v.T = &tt
		}
	case KNumber:
		if !rv.IsNil() {
			n := *(rv.Interface().(*float64))
			v.N = &n
		}
		if key == "valorAutorizado" && t.SemDiarias {
			v.S = SemDiariasText
		}
	case KInt:
		if !rv.IsNil() {
			n := *(rv.Interface().(*int))
			v.I = &n
		}
	}
	return v
}

// Set grava um campo pela chave. O tipo de v precisa ser o da coluna.
func (t *Trip) Set(key string, v Value) error {
	f := FieldByKey(key)
	if f == nil {
		return fmt.Errorf("campo desconhecido: %s", key)
	}
	rv := reflect.ValueOf(t).Elem().Field(tripFieldIndex[key])
	switch f.Kind {
	case KText:
		rv.SetString(v.S)
	case KDate, KDateTime:
		if v.T == nil {
			rv.Set(reflect.Zero(rv.Type()))
		} else {
			tt := *v.T
			rv.Set(reflect.ValueOf(&tt))
		}
	case KNumber:
		if v.N == nil {
			rv.Set(reflect.Zero(rv.Type()))
		} else {
			n := *v.N
			rv.Set(reflect.ValueOf(&n))
		}
	case KInt:
		if v.I == nil {
			rv.Set(reflect.Zero(rv.Type()))
		} else {
			n := *v.I
			rv.Set(reflect.ValueOf(&n))
		}
	}
	return nil
}

// Clone devolve uma cópia profunda (ponteiros incluídos).
func (t *Trip) Clone() *Trip {
	c := *t
	for _, f := range Fields {
		_ = c.Set(f.Key, t.Get(f.Key))
	}
	return &c
}

// IsBlankRow replica IsBusinessRowBlank, ignorando as fórmulas (que no
// Excel só existiam porque a linha tinha dado).
func (t *Trip) IsBlankRow() bool {
	for _, k := range BlankCheckKeys {
		if FieldByKey(k).Formula {
			continue
		}
		if !t.Get(k).IsEmpty() {
			return false
		}
	}
	return true
}

// IsHeaderEcho: linha que repete os rótulos (isHeaderRecord do records.js).
func (t *Trip) IsHeaderEcho() bool {
	return NormalizeStatus(t.Documento) == "DOCUMENTO" && NormalizeStatus(t.CidadeOrigem) == "CIDADE ORIGEM"
}

// Ptr helpers.
func FloatPtr(v float64) *float64 { return &v }
func IntPtr(v int) *int           { return &v }
func TimePtr(v time.Time) *time.Time {
	return &v
}

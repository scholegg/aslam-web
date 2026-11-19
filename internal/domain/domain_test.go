package domain

import (
	"strings"
	"testing"
	"time"
)

func d(s string) *time.Time {
	t, ok := ParseDBTime(s)
	if !ok {
		panic("data inválida no teste: " + s)
	}
	return &t
}

func TestParseDecimalInput(t *testing.T) {
	cases := map[string]float64{
		"1.234,56":   1234.56,
		"1234.56":    1234.56,
		"R$ 1.500":   1500, // B01: milhar pt-BR
		"27.500":     27500,
		"27.500,750": 27500.75,
		"150,00":     150,
		"1,5":        1.5,
		"0.5":        0.5,
	}
	for in, want := range cases {
		got, ok := ParseDecimalInput(in)
		if !ok || got != want {
			t.Errorf("ParseDecimalInput(%q) = %v,%v; quer %v", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "abc", "-", "1,234,5"} {
		if _, ok := ParseDecimalInput(in); ok {
			t.Errorf("ParseDecimalInput(%q) deveria falhar", in)
		}
	}
}

func TestNormalizeCurrencyInput(t *testing.T) {
	if _, st := NormalizeCurrencyInput(""); st != CurrencyEmpty {
		t.Error("vazio")
	}
	if _, st := NormalizeCurrencyInput("x"); st != CurrencyInvalid {
		t.Error("inválido")
	}
	if _, st := NormalizeCurrencyInput("-5"); st != CurrencyInvalid {
		t.Error("negativo")
	}
	if v, st := NormalizeCurrencyInput("1.100,50"); st != CurrencyOK || v != 1100.5 {
		t.Errorf("1.100,50 -> %v %v", v, st)
	}
	// Perto de 1e306 o arredondamento estourava para +Inf, que ia ao banco.
	if v, st := NormalizeCurrencyInput("2" + strings.Repeat("0", 306)); st != CurrencyInvalid {
		t.Errorf("valor gigante aceito: %v", v)
	}
	if _, st := NormalizeCurrencyInput("1.000.000.001"); st != CurrencyInvalid {
		t.Error("acima de R$ 1 bilhão aceito")
	}
}

func TestParseNumberCS(t *testing.T) {
	cases := map[string]float64{"R$ 1.234,56": 1234.56, "27.500": 27500, "12.391,429": 12391.429, "800": 800, "5-": -5}
	for in, want := range cases {
		got, ok := ParseNumberCS(in)
		if !ok || got != want {
			t.Errorf("ParseNumberCS(%q) = %v,%v; quer %v", in, got, ok, want)
		}
	}
}

func TestParseDates(t *testing.T) {
	ok := map[string]string{
		"22/06/2026 10:05":        "2026-06-22T10:05:00",
		"22/06/2026 10:05:07":     "2026-06-22T10:05:07",
		"2/6/2026":                "2026-06-02T00:00:00",
		"2026-06-22T10:05:07":     "2026-06-22T10:05:07",
		"2026-06-22 8:05":         "2026-06-22T08:05:00",
		"22/06/2026  10:05":       "2026-06-22T10:05:00",
		"46195.4208333333":        "2026-06-22T10:06:00",
		"2026-06-22T13:05:07Z":    "2026-06-22T10:05:07",
		"22/06/2026 10:05:07.123": "2026-06-22T10:05:07",
	}
	for in, want := range ok {
		got, valid := ParseDateToken(in)
		if !valid || got.Format(DBTimeLayout) != want {
			t.Errorf("ParseDateToken(%q) = %v,%v; quer %v", in, got.Format(DBTimeLayout), valid, want)
		}
	}
	for _, in := range []string{"31/02/2026", "22/06/26", "abc", "22/06/2026 25:00"} {
		if _, valid := ParseDateToken(in); valid {
			t.Errorf("ParseDateToken(%q) deveria falhar", in)
		}
	}
	if got, valid := ParseDateLoose("2026-06-22T14:30"); !valid || got.Format(DBTimeLayout) != "2026-06-22T14:30:00" {
		t.Errorf("datetime-local: %v %v", got, valid)
	}
}

func TestExcelSerialRoundTrip(t *testing.T) {
	tt := time.Date(2026, 6, 22, 14, 0, 0, 0, Loc)
	if got := FromExcelSerial(ToExcelSerial(tt)); !got.Equal(tt) {
		t.Errorf("ida e volta: %v", got)
	}
}

func TestFormat(t *testing.T) {
	if got := FmtCurrency(1100.5); got != "R$ 1.100,50" {
		t.Errorf("moeda: %q", got)
	}
	if got := FmtPesoKg(FloatPtr(27500)); got != "27.500,000Kg" {
		t.Errorf("peso: %q", got)
	}
	if got := FormatNumberBR(0.125, 2); got != "0,13" {
		t.Errorf("arredondamento: %q", got)
	}
	if got := FmtElapsed(FloatPtr(53.9)); got != "2d 5h" {
		t.Errorf("elapsed: %q", got)
	}
	if got := FmtHM(FloatPtr(3.42)); got != "3h25" {
		t.Errorf("hm: %q", got)
	}
}

func TestAliasNegationAndWholeWord(t *testing.T) {
	cases := []struct {
		situacao string
		want     bool
	}{
		{"ENTREGUE", true},
		{"Entregue", true},
		{"NÃO ENTREGUE", false},
		{"REENTREGUE", false},
		{"COLETADA", true},
		{"EM ENTREGA/COLETA", false}, // descarga vence entregue
	}
	for _, c := range cases {
		tr := &Trip{Situacao: c.situacao}
		if got := IsDelivered(tr); got != c.want {
			t.Errorf("IsDelivered(%q) = %v", c.situacao, got)
		}
	}
	if !IsPossibleLate(&Trip{SituacaoTempoEntregaTratativa: "Possível atraso"}) {
		t.Error("possível atraso com acento")
	}
}

func TestIsoWeek(t *testing.T) {
	cases := map[string]int{"2026-01-01": 1, "2027-01-01": 53, "2026-09-16": 38, "2024-12-30": 1}
	for in, want := range cases {
		if got := *IsoWeek(d(in)); got != want {
			t.Errorf("IsoWeek(%s) = %d; quer %d", in, got, want)
		}
	}
}

func TestApplySemanaByAe(t *testing.T) {
	a := &Trip{ID: 1, AutEmbarque: "AE1", PrevisaoInicio: d("2026-06-24T10:00:00")}
	b := &Trip{ID: 2, AutEmbarque: "ae1 ", PrevisaoInicio: d("2026-06-15T10:00:00")}
	c := &Trip{ID: 3, PrevisaoInicio: d("2026-06-30T10:00:00")}
	e := &Trip{ID: 4, SemanaEmbarque: IntPtr(7)} // sem data: preserva
	ApplySemanaByAe([]*Trip{a, b, c, e}, "previsaoInicio", "semanaEmbarque")
	if *a.SemanaEmbarque != 25 || *b.SemanaEmbarque != 25 {
		t.Errorf("AE herda a menor data: %d %d", *a.SemanaEmbarque, *b.SemanaEmbarque)
	}
	if *c.SemanaEmbarque != 27 || *e.SemanaEmbarque != 7 {
		t.Errorf("sem AE / sem data: %d %d", *c.SemanaEmbarque, *e.SemanaEmbarque)
	}
}

func TestFormulas(t *testing.T) {
	p := NewParams(nil)
	tr := &Trip{ChegadaCliente: d("2026-06-01T08:00:00"), SaidaCliente: d("2026-06-03T20:00:00")}
	ComputeFormulas(tr, p)
	if tr.DataHoraInicio.Format(DBTimeLayout) != "2026-06-03T08:00:00" || *tr.HorasNaDiaria != 12 || *tr.ValorAutorizado != 400 {
		t.Errorf("fórmulas: %v %v %v", tr.DataHoraInicio, *tr.HorasNaDiaria, tr.ValorAutorizado)
	}
	tr.SituacaoTempoEntregaTratativa = "ATRASADA"
	ComputeFormulas(tr, p)
	if !tr.SemDiarias || tr.ValorAutorizado != nil {
		t.Error("ATRASADA não autoriza diária")
	}
	vazio := &Trip{}
	ComputeFormulas(vazio, p)
	if !vazio.SemDiarias || vazio.DataHoraInicio != nil {
		t.Error("sem chegada: sem diárias e sem Data/Hora Início")
	}

	// Vigência: reajuste em julho não muda junho.
	p2 := NewParams([]ParamVersion{
		{Key: ParamDiariaValor, Valor: 800, Desde: *d("2000-01-01")},
		{Key: ParamDiariaValor, Valor: 960, Desde: *d("2026-07-01")},
	})
	jun := &Trip{ChegadaCliente: d("2026-06-01T08:00:00"), SaidaCliente: d("2026-06-03T20:00:00")}
	jul := &Trip{ChegadaCliente: d("2026-07-01T08:00:00"), SaidaCliente: d("2026-07-03T20:00:00")}
	ComputeFormulas(jun, p2)
	ComputeFormulas(jul, p2)
	if *jun.ValorAutorizado != 400 || *jul.ValorAutorizado != 480 {
		t.Errorf("vigência: %v %v", *jun.ValorAutorizado, *jul.ValorAutorizado)
	}

	// Diária correndo: a mesma conta, com o relógio no lugar da Saída.
	parado := &Trip{ChegadaCliente: d("2026-07-01T08:00:00")}
	ini, porHora, ok := DiariaCorrendo(parado, p2)
	if !ok || ini.Format(DBTimeLayout) != "2026-07-03T08:00:00" || porHora != 40 {
		t.Fatalf("diária correndo: %v %v %v", ini, porHora, ok)
	}
	if v := ValorDiaria(ini, porHora, *d("2026-07-03T20:00:00")); v != 480 {
		t.Errorf("12h além da franquia: %v", v)
	}
	if v := ValorDiaria(ini, porHora, *d("2026-07-02T08:00:00")); v != 0 {
		t.Errorf("dentro da franquia: %v", v)
	}
	parado.SituacaoTempoEntregaTratativa = " atrasada "
	if _, _, ok := DiariaCorrendo(parado, p2); ok {
		t.Error("ATRASADA não gera diária correndo")
	}
	if _, _, ok := DiariaCorrendo(jul, p2); ok {
		t.Error("com Saída, a diária já não corre")
	}
}

func TestAeStatus(t *testing.T) {
	now := *d("2026-06-10T12:00:00")
	c := Ctx{Now: now, AlertHours: 48}
	mk := func(id int64, ae, sit, tempo string) *Trip {
		return &Trip{ID: id, AutEmbarque: ae, Situacao: sit, SituacaoTempoEntregaTratativa: tempo}
	}
	alerta := mk(5, "B", "Chegada ao cliente", "")
	alerta.ChegadaCliente = d("2026-06-08T11:00:00")

	trips := []*Trip{
		mk(1, "A", "EM VIAGEM", "ATRASADA"), mk(2, "A", "ENTREGUE", ""), // 1º doc decide: em atraso
		mk(4, "B", "ENTREGUE", ""), alerta, // alerta 48h
		mk(6, "C", "EM VIAGEM", ""), mk(7, "C", "EM VIAGEM", ""), // em viagem
		mk(8, "D", "ENTREGUE", ""), mk(9, "D", "COLETADA", ""), // entregue
		mk(10, "", "EM VIAGEM", "POSSÍVEL ATRASO"),                // sem AE: própria viagem
		mk(11, "E", "ENTREGUE", ""), mk(12, "E", "EM VIAGEM", ""), // mistura
	}
	trips[1].CasoDevolucao = IntPtr(2)
	idx := BuildAeIndex(trips, c)
	tot := CountAeByStatus(trips, idx)
	want := Totals{Entregue: 1, EmViagem: 1, AguardandoDescarga: 1, EmAtraso: 1, PossivelAtraso: 1, Devolucoes: 1, Alerts: 1}
	if tot != want {
		t.Errorf("totais = %+v; quer %+v", tot, want)
	}
	if idx.Size() != 6 {
		t.Errorf("AEs = %d", idx.Size())
	}
	if !MatchesFilter(trips[1], "em-atraso", idx) || !MatchesFilter(trips[0], "devolucao", idx) {
		t.Error("filtro por AE leva a viagem inteira")
	}
	if IsAlert(alerta, Ctx{Now: *d("2026-06-10T10:00:00"), AlertHours: 48}) {
		t.Error("47h não é alerta")
	}
}

func TestDocumentKey(t *testing.T) {
	if NormalizeDocumentKey(" \"88607  88608\" ") != "88607 88608" {
		t.Error("aspas e espaços")
	}
	if NormalizeDocumentKey("00123") == NormalizeDocumentKey("123") {
		t.Error("zeros à esquerda são distintos")
	}
	if MonthFromName("junho 2026") != 6 || MonthFromName("Março") != 3 || MonthFromName("Cálculos Descarga") != 0 {
		t.Error("nome de mês")
	}
}

// CNPJ: dígitos verificadores (os das unidades e de clientes do relatório
// do ERP), formatação e os inválidos.
func TestCNPJ(t *testing.T) {
	for _, s := range []string{"06.088.741/0005-86", "06088741000403", "06.088.741/0008-29", "01.060.735/0004-16", "28.744.298/0001-63",
		"59.296.275/0004-00", "07.520.949/0001-61"} {
		if !CNPJValido(SoDigitos(s)) {
			t.Errorf("%s deveria ser válido", s)
		}
	}
	for _, s := range []string{"06.088.741/0005-87", "11111111111111", "00000000000000", "0608874100058", "060887410005860", "011.517.642-05"} {
		if CNPJValido(SoDigitos(s)) {
			t.Errorf("%s deveria ser inválido", s)
		}
	}
	if FmtCNPJ("06088741000586") != "06.088.741/0005-86" || FmtCNPJ("123") != "123" {
		t.Error("FmtCNPJ")
	}
}

// Os ajustes da diária da linha (Ctrl+Alt+H) valem no lugar dos parâmetros
// gerais: o início em dias no lugar da franquia, o valor da hora no lugar da
// diária ÷ 24 e as horas digitadas no lugar da conta; os outros documentos
// não mudam, e ATRASADA continua sem diária.
func TestFormulasAjustesDaLinha(t *testing.T) {
	p := NewParams(nil)
	nova := func() *Trip {
		return &Trip{ChegadaCliente: d("2026-06-01T08:00:00"), SaidaCliente: d("2026-06-03T20:00:00")}
	}
	// Início da diária em 1 dia: 36 horas, no valor geral (800 ÷ 24).
	tr := nova()
	tr.DiariaInicioDias = FloatPtr(1)
	ComputeFormulas(tr, p)
	if tr.DataHoraInicio.Format(DBTimeLayout) != "2026-06-02T08:00:00" || *tr.HorasNaDiaria != 36 || *tr.ValorAutorizado != 1200 {
		t.Errorf("início em 1 dia: %v %v %v", tr.DataHoraInicio, *tr.HorasNaDiaria, *tr.ValorAutorizado)
	}
	// Valor da hora 62,5: 12 horas × 62,5.
	tr = nova()
	tr.DiariaValorHora = FloatPtr(62.5)
	ComputeFormulas(tr, p)
	if *tr.HorasNaDiaria != 12 || *tr.ValorAutorizado != 750 || ValorHoraDiaria(tr, p) != 62.5 {
		t.Errorf("valor da hora: %v %v", *tr.HorasNaDiaria, *tr.ValorAutorizado)
	}
	// Horas digitadas: valem no lugar da conta, com o início em 1 dia e a
	// hora a 62,5; a Data/Hora Início segue o ajuste dos dias.
	tr = nova()
	tr.DiariaInicioDias, tr.DiariaValorHora, tr.DiariaHoras = FloatPtr(1), FloatPtr(62.5), FloatPtr(10)
	ComputeFormulas(tr, p)
	if *tr.HorasNaDiaria != 10 || *tr.ValorAutorizado != 625 || tr.DataHoraInicio.Format(DBTimeLayout) != "2026-06-02T08:00:00" {
		t.Errorf("horas digitadas: %v %v %v", *tr.HorasNaDiaria, *tr.ValorAutorizado, tr.DataHoraInicio)
	}
	// As horas digitadas não dependem da saída (o sistema não as recalcula).
	tr.SaidaCliente = nil
	ComputeFormulas(tr, p)
	if *tr.HorasNaDiaria != 10 || *tr.ValorAutorizado != 625 {
		t.Errorf("horas digitadas sem a saída: %v %v", *tr.HorasNaDiaria, tr.ValorAutorizado)
	}
	// Zero hora digitada: sem diárias.
	tr.DiariaHoras = FloatPtr(0)
	ComputeFormulas(tr, p)
	if !tr.SemDiarias || tr.ValorAutorizado != nil || *tr.HorasNaDiaria != 0 {
		t.Errorf("zero hora digitada: %+v", tr.ValorAutorizado)
	}
	// ATRASADA continua sem diária, mesmo com as horas digitadas.
	tr = nova()
	tr.DiariaHoras, tr.SituacaoTempoEntregaTratativa = FloatPtr(10), "ATRASADA"
	ComputeFormulas(tr, p)
	if !tr.SemDiarias || tr.ValorAutorizado != nil || *tr.HorasNaDiaria != 10 {
		t.Error("ATRASADA com horas digitadas autorizou diária")
	}
	// Sem ajuste, o cálculo de sempre.
	tr = nova()
	ComputeFormulas(tr, p)
	if *tr.HorasNaDiaria != 12 || *tr.ValorAutorizado != 400 || FranquiaHoras(tr, p) != 48 {
		t.Errorf("sem ajuste: %v %v", *tr.HorasNaDiaria, *tr.ValorAutorizado)
	}
	// A diária correndo (Mapa de Entregas) usa o início e a hora da linha.
	tr = &Trip{ChegadaCliente: d("2026-06-01T08:00:00"), DiariaInicioDias: FloatPtr(1), DiariaValorHora: FloatPtr(62.5)}
	if ini, porHora, ok := DiariaCorrendo(tr, p); !ok || ini.Format(DBTimeLayout) != "2026-06-02T08:00:00" || porHora != 62.5 {
		t.Errorf("diária correndo: %v %v %v", ini, porHora, ok)
	}
	// Os ajustes são colunas gravadas, editáveis pela janela.
	for _, k := range []string{"diariaInicioDias", "diariaValorHora", "diariaHoras"} {
		if f := FieldByKey(k); f == nil || f.Formula || f.DB == "" || f.Kind != KNumber || !PanelEditable[k] {
			t.Errorf("coluna %s: %+v", k, f)
		}
	}
}

// O 1º documento da viagem, para Em atraso e Possível atraso, é o da ordem
// do painel (Previsão de Entrega), não o da ordem de entrada das notas: na
// AE 38026766 a nota ATRASADA entrou por último, com a previsão mais cedo.
func TestStatusPeloPrimeiroDocumentoDaPrevisao(t *testing.T) {
	c := Ctx{Now: *d("2026-11-19T12:00:00"), AlertHours: 48}
	nota := func(id int64, tempo, prev string) *Trip {
		tr := &Trip{ID: id, Ordem: id, AutEmbarque: "38026766", Situacao: "EM VIAGEM", SituacaoTempoEntregaTratativa: tempo}
		if prev != "" {
			tr.PrevisaoEntrega = d(prev)
		}
		return tr
	}
	// Na ordem de entrada: a 1ª no prazo; a ATRASADA, com a menor previsão, é a 5ª.
	docs := []*Trip{
		nota(1, "NO PRAZO", "2026-11-20T21:02:00"),
		nota(2, "NO PRAZO", "2026-11-24T21:02:00"),
		nota(3, "NO PRAZO", "2026-11-26T21:02:00"),
		nota(4, "NO PRAZO", "2026-11-26T21:02:00"),
		nota(5, "ATRASADA", "2026-11-19T08:00:00"),
		nota(6, "NO PRAZO", "2026-11-20T08:00:00"),
	}
	if p := PrimeiroDocumento(docs); p.ID != 5 {
		t.Errorf("1º documento: %d, queria a 5 (menor previsão)", p.ID)
	}
	if s := AeTripStatus(docs, c); s != StEmAtraso {
		t.Errorf("status da AE: %q, queria em-atraso", s)
	}
	// Possível atraso também segue a previsão.
	docs[4].SituacaoTempoEntregaTratativa = "POSSIVEL ATRASO"
	if s := AeTripStatus(docs, c); s != StPossivelAtraso {
		t.Errorf("status com o possível atraso: %q", s)
	}
	// Sem previsão vai para o fim; na mesma previsão, vale a ordem de entrada.
	sem := []*Trip{nota(1, "ATRASADA", ""), nota(2, "NO PRAZO", "2026-11-21T08:00:00"), nota(3, "ATRASADA", "2026-11-21T08:00:00")}
	if p := PrimeiroDocumento(sem); p.ID != 2 {
		t.Errorf("1º documento com nota sem previsão: %d, queria a 2", p.ID)
	}
	if s := AeTripStatus(sem, c); s != StEmViagem {
		t.Errorf("a ATRASADA sem previsão não decide: %q", s)
	}
	if PrimeiroDocumento(nil) != nil {
		t.Error("viagem sem documentos")
	}
}

package domain

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Loc é o fuso de referência (America/Sao_Paulo). Todas as datas da
// planilha são horário local de Brasília, sem fuso gravado.
var Loc = func() *time.Location {
	l, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		return time.FixedZone("BRT", -3*3600)
	}
	return l
}()

// SetLocation troca o fuso de referência (config).
func SetLocation(l *time.Location) {
	if l != nil {
		Loc = l
	}
}

// Now é o relógio do domínio, substituível em testes.
var Now = func() time.Time { return time.Now().In(Loc) }

// DBTimeLayout é o formato das datas no banco: local, sem fuso, ordenável.
const DBTimeLayout = "2006-01-02T15:04:05"

// ParseDBTime lê uma data gravada no banco.
func ParseDBTime(s string) (time.Time, bool) {
	if s == "" {
		return time.Time{}, false
	}
	layout := DBTimeLayout
	if len(s) == 10 {
		layout = "2006-01-02"
	}
	t, err := time.ParseInLocation(layout, s, Loc)
	return t, err == nil
}

// ─────────────────────────────────────────────────────────────
//  NÚMEROS
// ─────────────────────────────────────────────────────────────

var thousandsOnlyRe = regexp.MustCompile(`^-?[1-9]\d{0,2}(\.\d{3})+$`)
var nonNumericRe = regexp.MustCompile(`[^\d,.\-]`)

// ParseDecimalInput replica parseDecimalInput do formatters.js:
// "1.234,56", "1234.56", "R$ 1.500" e "27.500" (milhar pt-BR, B01).
func ParseDecimalInput(value string) (float64, bool) {
	raw := nonNumericRe.ReplaceAllString(strings.TrimSpace(value), "")
	if raw == "" {
		return 0, false
	}
	lastComma := strings.LastIndex(raw, ",")
	lastDot := strings.LastIndex(raw, ".")

	switch {
	case lastComma >= 0 && lastDot >= 0:
		if lastComma > lastDot {
			raw = strings.Replace(strings.ReplaceAll(raw, ".", ""), ",", ".", 1)
		} else {
			raw = strings.ReplaceAll(raw, ",", "")
		}
	case lastComma >= 0:
		raw = strings.Replace(strings.ReplaceAll(raw, ".", ""), ",", ".", 1)
	case thousandsOnlyRe.MatchString(raw):
		raw = strings.ReplaceAll(raw, ".", "")
	}
	n, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsInf(n, 0) || math.IsNaN(n) {
		return 0, false
	}
	return n, true
}

// CurrencyInput é o resultado de NormalizeCurrencyInput.
type CurrencyInput int

const (
	CurrencyEmpty   CurrencyInput = iota // campo vazio
	CurrencyInvalid                      // texto que não é número, ou negativo
	CurrencyOK
)

// NormalizeCurrencyInput replica normalizeCurrencyInput: "" vazio, inválido
// (null no JS) ou o valor com 2 casas.
func NormalizeCurrencyInput(value string) (float64, CurrencyInput) {
	n, ok := ParseDecimalInput(value)
	if !ok {
		if strings.TrimSpace(value) == "" {
			return 0, CurrencyEmpty
		}
		return 0, CurrencyInvalid
	}
	// Teto de negócio: acima disso é digitação errada (e, perto de 1e306,
	// o arredondamento estoura para +Inf, que iria parar no banco).
	if n < 0 || n > MaxMoeda {
		return 0, CurrencyInvalid
	}
	return math.Round(n*100) / 100, CurrencyOK
}

// MaxMoeda: maior valor em reais aceito numa digitação (R$ 1 bilhão).
const MaxMoeda = 1e9

// ParseNumberCS replica TryParseDoubleToken/NormalizeNumberText do C#,
// usado para números vindos do CSV e da planilha.
func ParseNumberCS(value string) (float64, bool) {
	raw := strings.TrimSpace(value)
	if raw == "" {
		return 0, false
	}
	raw = strings.NewReplacer("R$", "", "r$", "", "R", "", "r", "", "$", "", " ", "").Replace(raw)
	var b strings.Builder
	for _, c := range raw {
		if c >= '0' && c <= '9' || c == ',' || c == '.' || c == '-' {
			b.WriteRune(c)
		}
	}
	raw = b.String()
	if raw == "" {
		return 0, false
	}
	lastComma := strings.LastIndex(raw, ",")
	lastDot := strings.LastIndex(raw, ".")
	if lastComma < 0 && lastDot >= 0 && thousandsOnlyRe.MatchString(raw) {
		raw = strings.ReplaceAll(raw, ".", "")
		lastDot = -1
	}
	switch {
	case lastComma >= 0 && lastDot >= 0:
		if lastComma > lastDot {
			raw = strings.ReplaceAll(strings.ReplaceAll(raw, ".", ""), ",", ".")
		} else {
			raw = strings.ReplaceAll(raw, ",", "")
		}
	case lastComma >= 0:
		raw = strings.ReplaceAll(strings.ReplaceAll(raw, ".", ""), ",", ".")
	}
	n, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		// NumberStyles.Any aceita o sinal no fim: "5-" = -5.
		if strings.HasSuffix(raw, "-") && strings.Count(raw, "-") == 1 {
			if m, err2 := strconv.ParseFloat(strings.TrimSuffix(raw, "-"), 64); err2 == nil {
				return -m, true
			}
		}
		return 0, false
	}
	if math.IsInf(n, 0) || math.IsNaN(n) {
		return 0, false
	}
	return n, true
}

// ─────────────────────────────────────────────────────────────
//  DATAS
// ─────────────────────────────────────────────────────────────

// FromExcelSerial converte o número serial do Excel (OLE Automation) em
// data local, arredondando ao segundo.
func FromExcelSerial(serial float64) time.Time {
	ms := int64(math.Round(serial * 86400000))
	secs := int64(math.Round(float64(ms) / 1000))
	u := time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC).Add(time.Duration(secs) * time.Second)
	return time.Date(u.Year(), u.Month(), u.Day(), u.Hour(), u.Minute(), u.Second(), 0, Loc)
}

// ToExcelSerial é o inverso de FromExcelSerial.
func ToExcelSerial(t time.Time) float64 {
	u := time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.UTC)
	return u.Sub(time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)).Seconds() / 86400
}

var (
	brDateRe  = regexp.MustCompile(`^(\d{1,2})/(\d{1,2})/(\d{4})(?: (\d{1,2}):(\d{2})(?::(\d{2})(?:\.(\d{3}))?)?)?$`)
	isoDateRe = regexp.MustCompile(`^(\d{4})-(\d{2})-(\d{2})(?:([ T])(\d{1,2}):(\d{2})(?::(\d{2})(?:\.(\d{3}))?)?(Z|[+-]\d{2}:?\d{2})?)?$`)
	spacesRe  = regexp.MustCompile(`\s+`)
)

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// buildValidDate recusa datas que "rolariam" (31/02 -> 03/03), como o
// buildValidDate do JS e o TryParseExact do C#.
func buildValidDate(y, mo, d, h, mi, s int) (time.Time, bool) {
	if mo < 1 || mo > 12 || d < 1 || d > 31 || h > 23 || mi > 59 || s > 59 {
		return time.Time{}, false
	}
	t := time.Date(y, time.Month(mo), d, h, mi, s, 0, Loc)
	if t.Year() != y || int(t.Month()) != mo || t.Day() != d {
		return time.Time{}, false
	}
	return t, true
}

// ParseDateString replica TryParseDateString do C# (lista de formatos
// dd/MM/yyyy[ H:mm[:ss[.fff]]] e yyyy-MM-dd[ T]H:mm[:ss[.fff]][K]).
func ParseDateString(raw string) (time.Time, bool) {
	v := strings.TrimSpace(spacesRe.ReplaceAllString(raw, " "))
	if v == "" {
		return time.Time{}, false
	}
	if m := brDateRe.FindStringSubmatch(v); m != nil {
		h, mi, s := 0, 0, 0
		if m[4] != "" {
			h, mi = atoi(m[4]), atoi(m[5])
			if m[6] != "" {
				s = atoi(m[6])
			}
		}
		return buildValidDate(atoi(m[3]), atoi(m[2]), atoi(m[1]), h, mi, s)
	}
	if m := isoDateRe.FindStringSubmatch(v); m != nil {
		h, mi, s := 0, 0, 0
		if m[5] != "" {
			h, mi = atoi(m[5]), atoi(m[6])
			if m[7] != "" {
				s = atoi(m[7])
			}
		}
		t, ok := buildValidDate(atoi(m[1]), atoi(m[2]), atoi(m[3]), h, mi, s)
		if !ok {
			return t, false
		}
		if tz := m[9]; tz != "" {
			// Com fuso explícito (K), converte para o horário local.
			var off time.Duration
			if tz != "Z" {
				tzc := strings.ReplaceAll(tz[1:], ":", "")
				off = time.Duration(atoi(tzc[:2]))*time.Hour + time.Duration(atoi(tzc[2:]))*time.Minute
				if tz[0] == '-' {
					off = -off
				}
			}
			u := time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.UTC).Add(-off)
			t = u.In(Loc)
		}
		return t, true
	}
	return time.Time{}, false
}

// ParseDateToken replica TryParseDateToken do C#: serial do Excel entre
// 20000 e 90000, ou texto num dos formatos aceitos.
func ParseDateToken(raw string) (time.Time, bool) {
	if strings.TrimSpace(raw) == "" {
		return time.Time{}, false
	}
	if serial, ok := ParseNumberCS(raw); ok && serial > 20000 && serial < 90000 {
		return FromExcelSerial(serial), true
	}
	return ParseDateString(raw)
}

var excelSerialTextRe = regexp.MustCompile(`^\d{4,5}([,.]\d+)?$`)

// ParseDateLoose replica parseDateLoose do formatters.js (entrada do
// operador, inclusive o valor de <input type="datetime-local">).
func ParseDateLoose(raw string) (time.Time, bool) {
	r := strings.TrimSpace(raw)
	if r == "" {
		return time.Time{}, false
	}
	if excelSerialTextRe.MatchString(r) {
		if n, err := strconv.ParseFloat(strings.Replace(r, ",", ".", 1), 64); err == nil && n >= 20000 && n <= 90000 {
			return FromExcelSerial(n), true
		}
		return time.Time{}, false
	}
	if len(r) >= 10 && isoPrefix(r) {
		parts := strings.SplitN(strings.Replace(r, " ", "T", 1), "T", 2)
		dp := strings.Split(parts[0], "-")
		h, mi, s := 0, 0, 0
		if len(parts) == 2 {
			tp := strings.Split(parts[1], ":")
			h = atoi(tp[0])
			if len(tp) > 1 {
				mi = atoi(tp[1])
			}
			if len(tp) > 2 {
				s = atoi(strings.SplitN(tp[2], ".", 2)[0])
			}
		}
		return buildValidDate(atoi(dp[0]), atoi(dp[1]), atoi(dp[2]), h, mi, s)
	}
	return ParseDateString(r)
}

func isoPrefix(s string) bool {
	for i, c := range s[:10] {
		if i == 4 || i == 7 {
			if c != '-' {
				return false
			}
		} else if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

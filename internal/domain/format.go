package domain

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// Formatação pt-BR, espelho de formatters.js. Os textos que o operador vê
// precisam sair idênticos aos do painel antigo.

const nbsp = " "

func pad2(n int) string {
	if n < 10 && n >= 0 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

// FmtDate: "dd/mm hh:mm" (coluna Prev. Entrega da tabela).
func FmtDate(t *time.Time) string {
	if t == nil {
		return ""
	}
	return pad2(t.Day()) + "/" + pad2(int(t.Month())) + " " + pad2(t.Hour()) + ":" + pad2(t.Minute())
}

// FmtDateFull: "dd/mm/yyyy hh:mm:ss".
func FmtDateFull(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format("02/01/2006 15:04:05")
}

// FmtDateOnly: "dd/mm/yyyy".
func FmtDateOnly(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format("02/01/2006")
}

// FmtDateHM: "dd/mm/yyyy hh:mm" (dashboard).
func FmtDateHM(t time.Time) string { return t.Format("02/01/2006 15:04") }

// ToLocalIsoMinute: valor de <input type="datetime-local">.
func ToLocalIsoMinute(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format("2006-01-02T15:04")
}

// FormatNumberBR formata com separador de milhar "." e decimal ",".
// Arredonda metade para longe do zero, como Intl.NumberFormat.
func FormatNumberBR(v float64, decimals int) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "—"
	}
	neg := v < 0
	scale := math.Pow(10, float64(decimals))
	r := math.Round(math.Abs(v) * scale)
	if r == 0 {
		neg = false
	}
	s := strconv.FormatFloat(r, 'f', 0, 64)
	intPart, frac := s, ""
	if decimals > 0 {
		for len(s) <= decimals {
			s = "0" + s
		}
		intPart, frac = s[:len(s)-decimals], s[len(s)-decimals:]
	}
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	for i, c := range intPart {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(c)
	}
	if decimals > 0 {
		b.WriteByte(',')
		b.WriteString(frac)
	}
	return b.String()
}

// FmtInt: inteiro com milhar ("1.234").
func FmtInt(v float64) string { return FormatNumberBR(math.Round(v), 0) }

// FmtCurrency: "R$ 1.234,56" (com espaço não separável, como o Intl).
func FmtCurrency(v float64) string {
	if v < 0 && math.Round(math.Abs(v)*100) != 0 {
		return "-R$" + nbsp + FormatNumberBR(-v, 2)
	}
	return "R$" + nbsp + FormatNumberBR(v, 2)
}

// FmtCurrencyPtr: "" quando vazio.
func FmtCurrencyPtr(v *float64) string {
	if v == nil {
		return ""
	}
	return FmtCurrency(*v)
}

// FmtPeso: 3 casas, como a coluna Peso.
func FmtPeso(v float64) string { return FormatNumberBR(v, 3) }

// FmtPesoKg: "27.500,000Kg".
func FmtPesoKg(v *float64) string {
	if v == nil {
		return ""
	}
	return FmtPeso(*v) + "Kg"
}

// FmtNumber2: duas casas.
func FmtNumber2(v float64) string { return FormatNumberBR(v, 2) }

// FmtHours: horas com 2 casas, "—" sem valor.
func FmtHours(h *float64) string {
	if h == nil {
		return "—"
	}
	return FormatNumberBR(*h, 2)
}

// FmtElapsed: "2d 5h" ou "17h".
func FmtElapsed(hours *float64) string {
	if hours == nil {
		return "—"
	}
	h := math.Floor(*hours)
	d := math.Floor(h / 24)
	rest := math.Mod(h, 24)
	if d > 0 {
		return fmt.Sprintf("%dd %dh", int(d), int(rest))
	}
	return fmt.Sprintf("%dh", int(h))
}

// FmtHM: 3,42 h -> "3h25" (liberação de veículos).
func FmtHM(h *float64) string {
	if h == nil || math.IsNaN(*h) || math.IsInf(*h, 0) {
		return "—"
	}
	total := int(math.Round(*h * 60))
	return fmt.Sprintf("%dh%02d", total/60, total%60)
}

// FmtPct: "12,5%".
func FmtPct(v float64) string { return FormatNumberBR(v, 1) + "%" }

// FmtAmountInput: "1.100,50" para dentro de um campo de texto.
func FmtAmountInput(v *float64) string {
	if v == nil {
		return ""
	}
	return FormatNumberBR(*v, 2)
}

// CalcRsPorTonelada: Valor / (Peso kg / 1000). nil sem peso positivo.
func CalcRsPorTonelada(valor, pesoKg *float64) *float64 {
	if valor == nil || pesoKg == nil || !(*pesoKg > 0) {
		return nil
	}
	r := *valor / (*pesoKg / 1000)
	if math.IsNaN(r) || math.IsInf(r, 0) {
		return nil
	}
	return &r
}

// FmtRsTon: "R$ 12,34/t" ou "—".
func FmtRsTon(v *float64) string {
	if v == nil {
		return "—"
	}
	return FmtCurrency(*v) + "/t"
}

// OrDash devolve "—" para texto vazio.
func OrDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

// CidadeUF: "Cidade - UF".
func CidadeUF(t *Trip) string {
	parts := []string{}
	for _, p := range []string{t.CidadeDestinatario, t.EstadoDestinatario} {
		if strings.TrimSpace(p) != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, " - ")
}

// BuildSearchText replica buildRecordSearchIndex: os campos pesquisáveis,
// em minúsculas, num texto só (a busca é "contém", sem tirar acento).
func BuildSearchText(t *Trip) string {
	prevRaw := ""
	if t.PrevisaoEntrega != nil {
		prevRaw = t.PrevisaoEntrega.Format(DBTimeLayout)
	}
	parts := []string{
		t.Documento, t.Destinatario, t.Motorista, t.Transportadora, t.CidadeOrigem,
		t.CidadeDestinatario, t.AutEmbarque, t.PlacaVeiculo, t.PlacaCarreta,
		prevRaw, FmtDate(t.PrevisaoEntrega), FmtDateFull(t.PrevisaoEntrega),
		t.Situacao, t.SituacaoTempoEntregaTratativa, t.Local, t.AreaResponsavel, t.Observacoes,
	}
	return strings.ToLower(strings.Join(parts, " "))
}

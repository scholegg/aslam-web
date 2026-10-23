package averbacao

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"aslam/internal/domain"
)

// Unidade: uma unidade (frigorífico) e o código da empresa dela no ERP.
type Unidade struct {
	Key, Nome string
	Empresa   int
}

// Unidades na ordem da tela (a mesma da planilha).
var Unidades = []Unidade{
	{"sinop", "Sinop", 2},
	{"matupa", "Matupá", 3},
	{"nova_canaa", "Nova Canaã", 6},
}

// UnidadePorKey devolve a unidade (ok=false se não existe).
func UnidadePorKey(k string) (Unidade, bool) {
	for _, u := range Unidades {
		if u.Key == k {
			return u, true
		}
	}
	return Unidade{}, false
}

func unidadeDaEmpresa(emp int) (Unidade, bool) {
	for _, u := range Unidades {
		if u.Empresa == emp {
			return u, true
		}
	}
	return Unidade{}, false
}

// unidadePeloNome: "SINOP", "MATUPÁ ", "NOVA CANAÃ" (planilha de controle).
func unidadePeloNome(s string) (Unidade, bool) {
	k := chave(s)
	switch {
	case strings.Contains(k, "SINOP"):
		return Unidades[0], true
	case strings.Contains(k, "MATUP"):
		return Unidades[1], true
	case strings.Contains(k, "CANAA"):
		return Unidades[2], true
	}
	return Unidade{}, false
}

// Regra do faturamento a averbar: as NF-e transmitidas das unidades com
// itens destas categorias e destino fora de MT (exportação entra).
var Categorias = []int{65, 67, 517, 520, 650, 651, 660}

// UFForaDaAverbacao: o destino que não entra (a origem das unidades).
const UFForaDaAverbacao = "MT"

// SituacaoQueEntra: a situação da NF-e no relatório.
const SituacaoQueEntra = "Transmitida"

func categoriaEntra(c int) bool {
	for _, x := range Categorias {
		if x == c {
			return true
		}
	}
	return false
}

// CategoriasTexto: "65, 67, 517, 520, 650, 651 e 660".
func CategoriasTexto() string {
	cs := append([]int(nil), Categorias...)
	sort.Ints(cs)
	var s []string
	for _, c := range cs {
		s = append(s, strconv.Itoa(c))
	}
	if len(s) < 2 {
		return strings.Join(s, "")
	}
	return strings.Join(s[:len(s)-1], ", ") + " e " + s[len(s)-1]
}

// Status do dia de uma unidade.
type Status string

const (
	SemMovimento Status = "sem_movimento" // sem faturamento e sem averbado lançado
	Pendente     Status = "pendente"      // tem faturamento, falta o averbado
	Averbado     Status = "averbado"      // averbado = faturamento
	Justificado  Status = "justificado"   // diferença com ocorrência que a explica
	Divergente   Status = "divergente"    // diferença sem ocorrência
)

// StatusCards: os status com indicador, na ordem da tela.
var StatusCards = []Status{Averbado, Justificado, Divergente, Pendente}

// Nome do status nas telas.
func (s Status) Nome() string {
	switch s {
	case SemMovimento:
		return "Sem movimento"
	case Pendente:
		return "Pendente"
	case Averbado:
		return "Averbado"
	case Justificado:
		return "Com ocorrência"
	case Divergente:
		return "Divergente"
	}
	return string(s)
}

// Tom: a cor do status (classes tone-* do Aslam).
func (s Status) Tom() string {
	switch s {
	case Averbado:
		return "pos"
	case Justificado:
		return "warn"
	case Divergente:
		return "crit"
	case Pendente:
		return "info"
	}
	return "muted"
}

// Valido: o status existe.
func (s Status) Valido() bool {
	switch s {
	case SemMovimento, Pendente, Averbado, Justificado, Divergente:
		return true
	}
	return false
}

// StatusDoDia: averbado nil = não lançado.
func StatusDoDia(faturamento float64, averbado *float64, ocorrencias int) Status {
	switch {
	case averbado == nil && centavos(faturamento) == 0:
		return SemMovimento
	case averbado == nil:
		return Pendente
	case centavos(*averbado-faturamento) == 0:
		return Averbado
	case ocorrencias > 0:
		return Justificado
	}
	return Divergente
}

// centavos: o valor arredondado em centavos (somas de float).
func centavos(v float64) int64 { return int64(math.Round(v * 100)) }

func arred(v float64) float64 { return float64(centavos(v)) / 100 }

// limpar: sem tabulações e espaços repetidos.
func limpar(s string) string { return strings.Join(strings.Fields(s), " ") }

// chave: maiúsculas e sem acento (comparações).
func chave(s string) string {
	return strings.ToUpper(strings.NewReplacer("á", "a", "à", "a", "â", "a", "ã", "a", "Á", "A", "À", "A", "Â", "A", "Ã", "A",
		"é", "e", "ê", "e", "É", "E", "Ê", "E", "í", "i", "Í", "I", "ó", "o", "ô", "o", "õ", "o", "Ó", "O", "Ô", "O", "Õ", "O",
		"ú", "u", "Ú", "U", "ç", "c", "Ç", "C").Replace(limpar(s)))
}

// lerDinheiro: "1.234,56", "1234.56", "R$ 1.234,56"; vazio = nil.
func lerDinheiro(rotulo, s string) (*float64, error) {
	s = limpar(s)
	if s == "" {
		return nil, nil
	}
	v, st := domain.NormalizeCurrencyInput(s)
	if st != domain.CurrencyOK || v < 0 || v > 1e12 {
		return nil, erro("%s: digite um valor em reais (ex.: 1.234.567,89).", rotulo)
	}
	v = arred(v)
	return &v, nil
}

// lerData: dd/mm/aaaa, dd/mm/aa ou aaaa-mm-dd.
func lerData(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, f := range []string{"02/01/2006", "2/1/2006", "02/01/06", "2/1/06", "2006-01-02"} {
		if t, err := time.ParseInLocation(f, s, domain.Loc); err == nil && t.Year() >= 2000 && t.Year() <= 2100 {
			return t, true
		}
	}
	return time.Time{}, false
}

// FmtValor: "1.234,56" (vazio para nil).
func FmtValor(v *float64) string {
	if v == nil {
		return ""
	}
	return domain.FormatNumberBR(*v, 2)
}

// FmtData: "dd/mm/aaaa" a partir de "aaaa-mm-dd".
func FmtData(iso string) string {
	t, err := time.ParseInLocation("2006-01-02", iso, domain.Loc)
	if err != nil {
		return iso
	}
	return t.Format("02/01/2006")
}

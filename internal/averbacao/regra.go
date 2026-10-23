// Package averbacao é a conferência da averbação: o faturamento de cada
// unidade por dia (notas fiscais de saída do relatório do ERP) comparado
// com o averbado no seguro de transporte (o relatório do ATM, nota a nota,
// ou o total do dia digitado). Tudo em memória: os arquivos são lidos,
// conferidos e esquecidos; nada vai para banco.
package averbacao

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"aslam/internal/domain"
)

// Erro: mensagem pronta para a tela.
type Erro struct{ Msg string }

func (e *Erro) Error() string { return e.Msg }

func erro(format string, a ...any) error { return &Erro{fmt.Sprintf(format, a...)} }

// Unidade: uma unidade (frigorífico), o código da empresa dela no ERP e o
// CNPJ (o emissor das notas no relatório do ATM).
type Unidade struct {
	Key, Nome string
	Empresa   int
	CNPJ      string
}

// Unidades na ordem da tela (a mesma da planilha).
var Unidades = []Unidade{
	{"sinop", "Sinop", 2, "06088741000586"},
	{"matupa", "Matupá", 3, "06088741000403"},
	{"nova_canaa", "Nova Canaã", 6, "06088741000829"},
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

// unidadeDoCNPJ: "006088741000586 ", "06.088.741/0005-86".
func unidadeDoCNPJ(s string) (Unidade, bool) {
	d := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
	if len(d) > 14 {
		d = d[len(d)-14:]
	}
	for _, u := range Unidades {
		if u.CNPJ == d {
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

// Regra do faturamento a averbar (verificável): as NF-e transmitidas das
// unidades, nos itens destas categorias, com destino fora de MT (a
// exportação entra); nas de CategoriasTambemMT, o destino MT entra quando
// o destinatário é a DestinatarioMT.
var Categorias = []int{65, 67, 90, 91, 205, 326, 327, 336, 340, 344, 350, 356, 357, 363, 376, 377, 396, 397, 399, 469, 508, 517, 520, 521,
	544, 558, 562, 566, 622, 639, 650, 651, 656, 657, 658, 660}

// CategoriasTambemMT: as categorias que entram também com destino MT, para
// a DestinatarioMT.
var CategoriasTambemMT = []int{205, 327, 357, 376, 622}

// DestinatarioMT: a razão social das notas para MT que entram.
const DestinatarioMT = "VALE GRANDE INDUSTRIA E COMERCIO DE ALIMENTOS S/A"

// soLetras: maiúsculas sem acento, pontuação nem espaço ("S/A" = "S.A").
func soLetras(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, chave(s))
}

var destinatarioMT = soLetras(DestinatarioMT)

// UFForaDaAverbacao: o destino que não entra (a origem das unidades).
const UFForaDaAverbacao = "MT"

// SituacaoQueEntra: a situação da NF-e no relatório.
const SituacaoQueEntra = "Transmitida"

func contem(cs []int, c int) bool {
	for _, x := range cs {
		if x == c {
			return true
		}
	}
	return false
}

func categoriaEntra(c int) bool { return contem(Categorias, c) }

// entraNaRegra: o item entra no faturamento a averbar (categoria, destino
// e, para MT, o destinatário).
func entraNaRegra(categoria int, uf, destinatario string) bool {
	if !categoriaEntra(categoria) {
		return false
	}
	if uf != UFForaDaAverbacao {
		return true
	}
	return contem(CategoriasTambemMT, categoria) && soLetras(destinatario) == destinatarioMT
}

// CategoriasTexto: "65, 67, 90, …, 658 e 660".
func CategoriasTexto() string { return listaTexto(Categorias) }

// listaTexto: "205, 327, 376 e 622".
func listaTexto(lista []int) string {
	cs := append([]int(nil), lista...)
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

// RegraTexto: a regra por extenso (tela e PDF).
func RegraTexto() string {
	var es []string
	for _, u := range Unidades {
		es = append(es, fmt.Sprintf("%d (%s)", u.Empresa, u.Nome))
	}
	return fmt.Sprintf("NF-e transmitidas das empresas %s, itens das categorias %s, com destino fora de %s (exportação entra; nas categorias %s, o destino %s entra quando o destinatário é a %s), pela data de emissão.",
		strings.Join(es[:len(es)-1], ", ")+" e "+es[len(es)-1], CategoriasTexto(), UFForaDaAverbacao, listaTexto(CategoriasTambemMT), UFForaDaAverbacao, DestinatarioMT)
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

// LerDinheiro: "1.234,56", "1234.56", "R$ 1.234,56"; vazio = nil.
func LerDinheiro(rotulo, s string) (*float64, error) {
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

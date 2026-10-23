package averbacao

import (
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"

	"aslam/internal/domain"
)

// Nota: uma NF de saída de uma unidade, com o valor que entra na regra
// (verificável) e o que fica fora dela (outra categoria ou destino MT).
type Nota struct {
	Unidade      string  `json:"u"`
	Data         string  `json:"d"` // emissão, aaaa-mm-dd
	Serie        string  `json:"s,omitempty"`
	Numero       string  `json:"n"`
	Destinatario string  `json:"r,omitempty"`
	UF           string  `json:"uf,omitempty"`
	Categoria    int     `json:"c,omitempty"` // a do maior item fora da regra (ou a do maior item)
	Operacao     string  `json:"o,omitempty"`
	Verificavel  float64 `json:"v,omitempty"`
	Fora         float64 `json:"f,omitempty"`
}

// MotivoFora: por que a nota (ou parte dela) não entra na regra.
func (n Nota) MotivoFora() string {
	if n.UF == UFForaDaAverbacao && categoriaEntra(n.Categoria) {
		return fmt.Sprintf("Categoria %d com destino %s", n.Categoria, UFForaDaAverbacao)
	}
	if n.Operacao != "" {
		return fmt.Sprintf("Categoria %d · %s", n.Categoria, n.Operacao)
	}
	return fmt.Sprintf("Categoria %d", n.Categoria)
}

// Arquivo: o que foi lido do relatório (vai e volta assinado na tela, para
// recalcular sem guardar nada).
type Arquivo struct {
	Nome         string      `json:"a"`
	Notas        []Nota      `json:"ns"`
	Linhas       int         `json:"l"`            // linhas de notas das unidades
	NotasEmDobro int         `json:"dd,omitempty"` // coladas mais de uma vez (contadas uma vez)
	Canceladas   int         `json:"cc,omitempty"` // não transmitidas: fora da conferência
	Ignoradas    map[int]int `json:"ig,omitempty"` // linhas de outras empresas, por código
	De           string      `json:"de"`
	Ate          string      `json:"ate"`
	// O averbado de cada dia, da aba de controle (só para começar a tela).
	Averbados map[string]float64 `json:"-"`
}

// ChaveDia: "sinop|2026-10-09".
func ChaveDia(unidade, data string) string { return unidade + "|" + data }

// item: uma linha do relatório (um produto da nota).
type item struct {
	categoria                          int
	operacao, cfop, produto, descricao string
	quantidade                         string
	valor                              float64
}

func (it item) assinatura() string {
	return strings.Join([]string{strconv.Itoa(it.categoria), it.cfop, it.produto, it.descricao, it.quantidade,
		strconv.FormatFloat(it.valor, 'f', -1, 64)}, "\x1f")
}

// nota lida, com os itens.
type notaLida struct {
	Nota
	situacao string
	itens    []item
}

// colunas pelo nome do cabeçalho (maiúsculas, sem acento).
type colunas map[string]int

func lerCabecalho(l []string, exigidos ...string) (colunas, bool) {
	c := colunas{}
	for j, v := range l {
		k := chave(v)
		if _, tem := c[k]; !tem && k != "" {
			c[k] = j
		}
	}
	for _, e := range exigidos {
		if _, ok := c[e]; !ok {
			return nil, false
		}
	}
	return c, true
}

func (c colunas) cel(l []string, nome string) string {
	j, ok := c[nome]
	if !ok || j >= len(l) {
		return ""
	}
	return limpar(l[j])
}

// Ler lê o relatório de notas fiscais de saída do ERP (o da aba DADOS:
// Código Empresa, Série, Documento, Data Emissão, Chave de Acesso,
// Categoria, Situação NFe, UF, Valor Total...) e, se houver, o averbado de
// cada dia da aba de controle (PLANILHA INFORMAÇÃO). A nota colada mais de
// uma vez no arquivo conta uma vez; outras empresas ficam de fora.
func Ler(r io.Reader, nome string) (*Arquivo, error) {
	f, err := excelize.OpenReader(r)
	if err != nil {
		return nil, erro("Não foi possível abrir o arquivo: envie o relatório .xlsx.")
	}
	defer f.Close()
	a := &Arquivo{Nome: nome, Ignoradas: map[int]int{}, Averbados: map[string]float64{}}
	notas := map[string]*notaLida{}
	var ordem []string
	achou := false
	for _, aba := range f.GetSheetList() {
		rows, err := f.Rows(aba)
		if err != nil {
			return nil, fmt.Errorf("aba %s: %w", aba, err)
		}
		var cab colunas
		tipo := ""
		for i := 0; rows.Next(); i++ {
			l, err := rows.Columns(excelize.Options{RawCellValue: true})
			if err != nil {
				rows.Close()
				return nil, fmt.Errorf("aba %s: %w", aba, err)
			}
			if tipo == "" {
				if i >= 12 {
					break
				}
				if c, ok := lerCabecalho(l, "CODIGO EMPRESA", "DOCUMENTO", "DATA EMISSAO", "CATEGORIA", "UF", "VALOR TOTAL"); ok {
					cab, tipo, achou = c, "notas", true
				} else if c, ok := lerCabecalho(l, "UNIDADE", "DATA", "AVERBADO TOTAL DO DIA"); ok {
					cab, tipo = c, "controle"
				}
				continue
			}
			if tipo == "notas" {
				lerLinhaNota(cab, l, a, notas, &ordem)
			} else {
				lerLinhaControle(cab, l, a)
			}
		}
		rows.Close()
	}
	if !achou {
		return nil, erro("O arquivo não tem o relatório de notas (cabeçalho com Código Empresa, Documento, Data Emissão, Categoria, UF e Valor Total).")
	}
	for _, k := range ordem {
		n := notas[k]
		if tirarDobras(n) > 1 {
			a.NotasEmDobro++
		}
		if n.situacao != SituacaoQueEntra {
			a.Canceladas++
			continue
		}
		somar(n)
		a.Notas = append(a.Notas, n.Nota)
		if a.De == "" || n.Data < a.De {
			a.De = n.Data
		}
		if n.Data > a.Ate {
			a.Ate = n.Data
		}
	}
	if len(a.Notas) == 0 {
		return nil, erro("O relatório não tem notas transmitidas das unidades (empresas %d, %d e %d).", Unidades[0].Empresa, Unidades[1].Empresa, Unidades[2].Empresa)
	}
	sort.SliceStable(a.Notas, func(i, j int) bool {
		x, y := a.Notas[i], a.Notas[j]
		if x.Data != y.Data {
			return x.Data < y.Data
		}
		if x.Unidade != y.Unidade {
			return x.Unidade < y.Unidade
		}
		return numeroMenor(x.Numero, y.Numero)
	})
	return a, nil
}

func numeroMenor(a, b string) bool {
	x, e1 := strconv.Atoi(a)
	y, e2 := strconv.Atoi(b)
	if e1 == nil && e2 == nil {
		return x < y
	}
	return a < b
}

// somar: o valor que entra na regra e o que fica fora; a categoria e a
// operação que aparecem são as do maior item fora (ou do maior item).
func somar(n *notaLida) {
	var maior, maiorFora *item
	for i := range n.itens {
		it := &n.itens[i]
		if categoriaEntra(it.categoria) && n.UF != UFForaDaAverbacao {
			n.Verificavel += it.valor
		} else {
			n.Fora += it.valor
			if maiorFora == nil || it.valor > maiorFora.valor {
				maiorFora = it
			}
		}
		if maior == nil || it.valor > maior.valor {
			maior = it
		}
	}
	n.Verificavel, n.Fora = arred(n.Verificavel), arred(n.Fora)
	if maiorFora != nil {
		maior = maiorFora
	}
	if maior != nil {
		n.Categoria, n.Operacao = maior.categoria, maior.operacao
	}
}

func lerLinhaNota(c colunas, l []string, a *Arquivo, notas map[string]*notaLida, ordem *[]string) {
	empTxt := c.cel(l, "CODIGO EMPRESA")
	if empTxt == "" {
		return // linha vazia ou de totais
	}
	emp, ok := inteiro(empTxt)
	if !ok {
		return
	}
	u, ok := unidadeDaEmpresa(int(emp))
	if !ok {
		a.Ignoradas[int(emp)]++
		return
	}
	data := dataCelula(c.cel(l, "DATA EMISSAO"))
	if data == "" {
		return
	}
	a.Linhas++
	serie, num := textoNumero(c.cel(l, "SERIE")), textoNumero(c.cel(l, "DOCUMENTO"))
	k := strings.ReplaceAll(c.cel(l, "CHAVE DE ACESSO"), " ", "")
	if len(k) < 20 {
		k = fmt.Sprintf("%d-%s-%s", emp, serie, num)
	}
	n := notas[k]
	if n == nil {
		n = &notaLida{Nota: Nota{Unidade: u.Key, Data: data, Serie: serie, Numero: num, Destinatario: c.cel(l, "RAZAO SOCIAL"),
			UF: strings.ToUpper(c.cel(l, "UF"))}, situacao: c.cel(l, "SITUACAO NFE")}
		notas[k] = n
		*ordem = append(*ordem, k)
	}
	if strings.TrimSpace(n.Numero) == "" {
		n.Numero = num
	}
	it := item{operacao: c.cel(l, "OPERACAO"), cfop: textoNumero(c.cel(l, "CFOP")), produto: textoNumero(c.cel(l, "PRODUTO")),
		descricao: c.cel(l, "DESCRICAO"), quantidade: c.cel(l, "QUANTIDADE")}
	if cat, ok := inteiro(c.cel(l, "CATEGORIA")); ok {
		it.categoria = int(cat)
	}
	it.valor, _ = numero(c.cel(l, "VALOR TOTAL"))
	n.itens = append(n.itens, it)
}

// tirarDobras: com todos os itens repetidos k vezes (a nota colada k vezes),
// deixa uma cópia; devolve k. Itens iguais de verdade continuam.
func tirarDobras(n *notaLida) int {
	cont := map[string]int{}
	for _, it := range n.itens {
		cont[it.assinatura()]++
	}
	g := 0
	for _, q := range cont {
		g = mdc(g, q)
	}
	if g <= 1 {
		return 1
	}
	vistos := map[string]int{}
	var itens []item
	for _, it := range n.itens {
		s := it.assinatura()
		if vistos[s] < cont[s]/g {
			itens = append(itens, it)
		}
		vistos[s]++
	}
	n.itens = itens
	return g
}

func mdc(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

// lerLinhaControle: o averbado do dia da unidade, da aba de controle.
func lerLinhaControle(c colunas, l []string, a *Arquivo) {
	u, ok := unidadePeloNome(c.cel(l, "UNIDADE"))
	if !ok {
		return
	}
	data := dataCelula(c.cel(l, "DATA"))
	if data == "" {
		return
	}
	if v, ok := numero(c.cel(l, "AVERBADO TOTAL DO DIA")); ok && v >= 0 {
		a.Averbados[ChaveDia(u.Key, data)] = arred(v)
	}
}

// numero: o valor bruto da célula (ponto decimal) ou texto "1.234,56".
func numero(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
		return f, true
	}
	if v, st := domain.NormalizeCurrencyInput(s); st == domain.CurrencyOK {
		return v, true
	}
	return 0, false
}

func inteiro(s string) (int64, bool) {
	f, ok := numero(s)
	if !ok || f != math.Trunc(f) || f < 0 || f > 1e15 {
		return 0, false
	}
	return int64(f), true
}

// textoNumero: "90180" (e não "90180.0") para número; o texto como está.
func textoNumero(s string) string {
	if n, ok := inteiro(s); ok && !strings.ContainsAny(s, "-/") {
		return strconv.FormatInt(n, 10)
	}
	return s
}

// dataCelula: serial do Excel (bruto) ou texto dd/mm/aaaa; "aaaa-mm-dd".
func dataCelula(s string) string {
	if s == "" {
		return ""
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		if f < 30000 || f > 80000 { // fora de 1982..2119: não é data
			return ""
		}
		t := domain.FromExcelSerial(f)
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, domain.Loc).Format("2006-01-02")
	}
	if len(s) > 10 {
		s = s[:10]
	}
	if t, ok := lerData(s); ok {
		return t.Format("2006-01-02")
	}
	return ""
}

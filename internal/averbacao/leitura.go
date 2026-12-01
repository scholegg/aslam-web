package averbacao

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"

	"aslam/internal/domain"
	"aslam/internal/xls"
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
	Situacao     string  `json:"st,omitempty"` // só nas não transmitidas
}

// Chave da nota (unidade, série e número), a mesma da averbação no ATM.
func (n Nota) Chave() string { return chaveNota(n.Unidade, n.Serie, n.Numero) }

// Valor: o valor da nota (o que entra na regra e o que fica fora).
func (n Nota) Valor() float64 { return arred(n.Verificavel + n.Fora) }

// MotivoFora: por que a nota (ou parte dela) não entra na regra.
func (n Nota) MotivoFora() string {
	if categoriaEntra(n.Categoria) && !entraNaRegra(n.Categoria, n.UF, n.Destinatario) {
		if contem(CategoriasTambemMT, n.Categoria) {
			return fmt.Sprintf("Categoria %d com destino %s (outro destinatário)", n.Categoria, UFForaDaAverbacao)
		}
		return fmt.Sprintf("Categoria %d com destino %s", n.Categoria, UFForaDaAverbacao)
	}
	if n.Operacao != "" {
		return fmt.Sprintf("Categoria %d · %s", n.Categoria, n.Operacao)
	}
	return fmt.Sprintf("Categoria %d", n.Categoria)
}

// Arquivo: o que foi lido dos relatórios (vai e volta assinado na tela, para
// recalcular sem guardar nada).
type Arquivo struct {
	Nome         string      `json:"a"` // o(s) relatório(s) de notas do ERP
	Notas        []Nota      `json:"ns"`
	Linhas       int         `json:"l"`            // linhas de notas das unidades
	NotasEmDobro int         `json:"dd,omitempty"` // coladas mais de uma vez (contadas uma vez)
	Canceladas   int         `json:"cc,omitempty"` // não transmitidas: fora da conferência
	Ignoradas    map[int]int `json:"ig,omitempty"` // linhas de outras empresas, por código
	De           string      `json:"de"`
	Ate          string      `json:"ate"`
	// Do ATM: as notas averbadas e os relatórios lidos. As notas não
	// transmitidas ficam fora da conferência, mas são cruzadas com elas.
	Averbacoes      []Averbacao    `json:"av,omitempty"`
	ATM             []RelatorioATM `json:"atm,omitempty"`
	NaoTransmitidas []Nota         `json:"nt,omitempty"`
	Avisos          []string       `json:"w,omitempty"`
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

// Entrada: um arquivo enviado (nome e conteúdo).
type Entrada struct {
	Nome  string
	Dados []byte
}

// Ler lê um arquivo só (o relatório de notas, com ou sem as outras abas).
func Ler(r io.Reader, nome string) (*Arquivo, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, erro("Não foi possível ler o arquivo enviado.")
	}
	return LerArquivos([]Entrada{{nome, b}})
}

// percorrer chama fn com cada linha de cada aba, em .xlsx ou .xls (as
// células com o valor bruto: número sem formato). fn devolve false para
// pular o resto da aba.
// maxDescompactado: o teto do conteúdo de um .xlsx depois de descompactar,
// como nas outras importações de planilha.
const maxDescompactado = 200 << 20

func percorrer(e Entrada, fn func(aba string, i int, l []string) bool) error {
	if xls.EhXLS(e.Dados) {
		err := xls.Percorrer(e.Dados, fn)
		switch {
		case err == nil:
			return nil
		case errors.Is(err, xls.ErrProtegido):
			return erro("O arquivo %s está protegido por senha: abra no Excel, tire a senha e envie de novo.", e.Nome)
		case errors.Is(err, xls.ErrFormatoAntigo):
			return erro("O arquivo %s é de uma versão muito antiga do Excel: abra e salve como .xlsx.", e.Nome)
		case errors.Is(err, xls.ErrGrande):
			return erro("O arquivo %s é grande demais.", e.Nome)
		}
		return erro("Não foi possível ler o arquivo %s: envie a planilha .xlsx ou .xls.", e.Nome)
	}
	// Teto do conteúdo descompactado (01/12/2026): um .xlsx pequeno pode
	// virar GBs de XML ("bomba zip") e esgotar a memória do servidor.
	f, err := excelize.OpenReader(bytes.NewReader(e.Dados), excelize.Options{UnzipSizeLimit: maxDescompactado})
	if err != nil {
		return erro("Não foi possível abrir o arquivo %s: envie a planilha .xlsx ou .xls (até %d MB de conteúdo).", e.Nome, maxDescompactado>>20)
	}
	defer f.Close()
	for _, aba := range f.GetSheetList() {
		rows, err := f.Rows(aba)
		if err != nil {
			return fmt.Errorf("%s, aba %s: %w", e.Nome, aba, err)
		}
		for i := 0; rows.Next(); i++ {
			l, err := rows.Columns(excelize.Options{RawCellValue: true})
			if err != nil {
				rows.Close()
				return fmt.Errorf("%s, aba %s: %w", e.Nome, aba, err)
			}
			if !fn(aba, i, l) {
				break
			}
		}
		rows.Close()
	}
	return nil
}

// Cabeçalhos que identificam cada aba: o relatório de notas do ERP e a aba
// de controle da planilha antiga (o do ATM é cabecalhoATM).
var (
	cabecalhoNotas    = []string{"CODIGO EMPRESA", "DOCUMENTO", "DATA EMISSAO", "CATEGORIA", "UF", "VALOR TOTAL"}
	cabecalhoControle = []string{"UNIDADE", "DATA", "AVERBADO TOTAL DO DIA"}
)

// linhasDoCabecalho: o cabeçalho de cada aba fica nas primeiras linhas.
const linhasDoCabecalho = 12

// LerArquivos lê os arquivos enviados juntos: o relatório de notas fiscais
// de saída do ERP (Código Empresa, Série, Documento, Data Emissão, Chave de
// Acesso, Categoria, Situação NFe, UF, Valor Total...), os relatórios do ATM
// (.xls, um por unidade) com as notas averbadas e, se houver, a aba de
// controle da planilha antiga (PLANILHA INFORMAÇÃO: o averbado de cada
// dia). Cada aba é reconhecida pelo cabeçalho. A nota colada mais de uma vez
// conta uma vez; outras empresas ficam de fora.
func LerArquivos(es []Entrada) (*Arquivo, error) {
	a := &Arquivo{Ignoradas: map[int]int{}, Averbados: map[string]float64{}}
	notas := map[string]*notaLida{}
	var ordem, nomes []string
	for _, e := range es {
		type aba struct {
			tipo  string // "notas", "controle" ou "atm"
			cab   colunas
			antes []string // as linhas de cima do cabeçalho (título, período)
			atm   *leituraATM
		}
		abas := map[string]*aba{}
		var ordemAbas []string
		err := percorrer(e, func(nome string, i int, l []string) bool {
			st := abas[nome]
			if st == nil {
				st = &aba{}
				abas[nome] = st
				ordemAbas = append(ordemAbas, nome)
			}
			if st.tipo == "" {
				if i >= linhasDoCabecalho {
					return false
				}
				if c, ok := lerCabecalho(l, cabecalhoNotas...); ok {
					st.tipo, st.cab = "notas", c
				} else if c, ok := lerCabecalho(l, cabecalhoATM...); ok {
					st.tipo, st.atm = "atm", novoATM(e.Nome, c, st.antes)
				} else if c, ok := lerCabecalho(l, cabecalhoControle...); ok {
					st.tipo, st.cab = "controle", c
				} else {
					st.antes = append(st.antes, strings.Join(l, " "))
				}
				return true
			}
			switch st.tipo {
			case "notas":
				lerLinhaNota(st.cab, l, a, notas, &ordem)
			case "controle":
				lerLinhaControle(st.cab, l, a)
			case "atm":
				st.atm.linha(l, a)
			}
			return true
		})
		if err != nil {
			return nil, err
		}
		reconhecido := false
		for _, nome := range ordemAbas {
			st := abas[nome]
			switch st.tipo {
			case "notas":
				if len(nomes) == 0 || nomes[len(nomes)-1] != e.Nome {
					nomes = append(nomes, e.Nome)
				}
			case "atm":
				st.atm.fechar(a)
			}
			reconhecido = reconhecido || st.tipo != ""
		}
		if !reconhecido {
			return nil, erro("O arquivo %s não é o relatório de notas do ERP nem o relatório do ATM (o cabeçalho não foi encontrado).", e.Nome)
		}
	}
	if len(nomes) == 0 {
		return nil, erro("Falta o relatório de notas do ERP (cabeçalho com Código Empresa, Documento, Data Emissão, Categoria, UF e Valor Total).")
	}
	a.Nome = strings.Join(nomes, ", ")
	for _, k := range ordem {
		n := notas[k]
		if tirarDobras(n) > 1 {
			a.NotasEmDobro++
		}
		if n.situacao != SituacaoQueEntra {
			a.Canceladas++
			somar(n)
			nt := n.Nota
			nt.Situacao = n.situacao
			a.NaoTransmitidas = append(a.NaoTransmitidas, nt)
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
		if entraNaRegra(it.categoria, n.UF, n.Destinatario) {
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

package averbacao

import (
	"context"
	"database/sql"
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
)

// DiferencaControle: dia em que o faturamento da planilha de controle não
// bate com o calculado pelas notas.
type DiferencaControle struct {
	Unidade, Data       string
	Planilha, Calculado float64
}

// Relatorio da importação.
type Relatorio struct {
	Arquivo          string
	Simulacao        bool
	Linhas           int            // linhas de notas das unidades
	Notas            int            // notas das unidades no arquivo
	NotasNovas       int            // ainda não estavam no banco
	NotasAtualizadas int            // já estavam: trocadas pelas do arquivo
	NotasEmDobro     int            // coladas mais de uma vez no arquivo (contadas uma vez)
	PorUnidade       map[string]int // notas por unidade
	Ignoradas        map[int]int    // linhas de outras empresas, por código
	De, Ate          string         // período de emissão (aaaa-mm-dd)
	// Lançamentos da aba de controle (PLANILHA INFORMAÇÃO), se pedidos.
	DiasControle        int
	OcorrenciasControle int
	DiasJaLancados      int // ficaram como estavam no banco
	Diferencas          []DiferencaControle
}

var errSimulacao = errors.New("simulação")

// item: uma linha do relatório (um produto da nota).
type item struct {
	categoria                          *int64
	operacao, cfop, produto, descricao string
	quantidade                         *float64
	medida                             string
	valor                              float64
}

func (it item) assinatura() string {
	q := ""
	if it.quantidade != nil {
		q = strconv.FormatFloat(*it.quantidade, 'f', -1, 64)
	}
	c := ""
	if it.categoria != nil {
		c = strconv.FormatInt(*it.categoria, 10)
	}
	return strings.Join([]string{c, it.cfop, it.produto, it.descricao, q, strconv.FormatFloat(it.valor, 'f', -1, 64)}, "\x1f")
}

// nota: uma nota fiscal do relatório, com os itens.
type nota struct {
	chave, unidade, serie, numero, emissao, situacao, uf, destinatario string
	empresa                                                            int
	itens                                                              []item
}

// linhaControle: uma linha da aba de controle da planilha.
type linhaControle struct {
	unidade, data             string
	averbado, casco, fat      *float64
	mercado, notas, motivo    string
	valor                     *float64
	dataAverbacao             string
	temOcorrencia, temValores bool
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

// Importar lê o relatório de notas fiscais de saída do ERP (o da aba DADOS:
// Código Empresa, Série, Documento, Data Emissão, Chave de Acesso,
// Categoria, Situação NFe, UF, Valor Total...) e grava as notas das
// unidades. Cada nota do arquivo substitui a que já estava no banco; a nota
// colada mais de uma vez no arquivo conta uma vez só. Com controle, também
// grava o averbado, o casco e as ocorrências da aba de controle (PLANILHA
// INFORMAÇÃO), só nos dias que ainda não têm lançamento.
func Importar(ctx context.Context, b *Banco, autor Autor, r io.Reader, nome string, controle, simular bool) (*Relatorio, error) {
	f, err := excelize.OpenReader(r)
	if err != nil {
		return nil, fmt.Errorf("não foi possível abrir a planilha: %w", err)
	}
	defer f.Close()
	rel := &Relatorio{Arquivo: nome, Simulacao: simular, PorUnidade: map[string]int{}, Ignoradas: map[int]int{}}
	notas := map[string]*nota{}
	var ordem []string
	var ctrl []linhaControle
	achouNotas := false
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
			switch tipo {
			case "":
				if i >= 12 {
					break
				}
				if c, ok := lerCabecalho(l, "CODIGO EMPRESA", "DOCUMENTO", "DATA EMISSAO", "CATEGORIA", "UF", "VALOR TOTAL"); ok {
					cab, tipo, achouNotas = c, "notas", true
				} else if c, ok := lerCabecalho(l, "UNIDADE", "DATA", "CASCO", "AVERBADO TOTAL DO DIA"); ok && controle {
					cab, tipo = c, "controle"
				}
				continue
			case "notas":
				lerLinhaNota(cab, l, rel, notas, &ordem)
			case "controle":
				if lc, ok := lerLinhaControle(cab, l); ok {
					ctrl = append(ctrl, lc)
				}
			}
			if tipo == "" && i >= 12 {
				break
			}
		}
		rows.Close()
	}
	if !achouNotas {
		return nil, erro("Nenhuma aba com o relatório de notas (cabeçalho com Código Empresa, Documento, Data Emissão, Categoria, UF e Valor Total).")
	}
	// Nota colada mais de uma vez: todos os itens repetidos o mesmo número
	// de vezes; fica uma cópia (itens iguais de verdade continuam).
	for _, k := range ordem {
		n := notas[k]
		if g := tirarDobras(n); g > 1 {
			rel.NotasEmDobro++
		}
		rel.Notas++
		rel.PorUnidade[n.unidade]++
		if rel.De == "" || n.emissao < rel.De {
			rel.De = n.emissao
		}
		if n.emissao > rel.Ate {
			rel.Ate = n.emissao
		}
	}
	if rel.Notas == 0 {
		return nil, erro("O relatório não tem notas das unidades (empresas %s).", empresasTexto())
	}

	err = b.Escrever(ctx, autor, func(tx *Tx) error {
		res, err := tx.ExecContext(ctx, "INSERT INTO importacoes (em, usuario, arquivo, de, ate) VALUES (?, ?, ?, ?, ?)",
			fmtHora(tx.agora), autor.Nome, nome, rel.De, rel.Ate)
		if err != nil {
			return err
		}
		imp, _ := res.LastInsertId()
		for _, k := range ordem {
			n := notas[k]
			var id int64
			err := tx.QueryRowContext(ctx, "SELECT id FROM notas WHERE chave = ?", n.chave).Scan(&id)
			switch {
			case err == sql.ErrNoRows:
				res, err := tx.ExecContext(ctx, `INSERT INTO notas (chave, empresa, unidade, serie, numero, emissao, situacao, uf, destinatario, importacao_id)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, n.chave, n.empresa, n.unidade, n.serie, n.numero, n.emissao, n.situacao, n.uf, n.destinatario, imp)
				if err != nil {
					return err
				}
				id, _ = res.LastInsertId()
				rel.NotasNovas++
			case err != nil:
				return err
			default:
				if _, err := tx.ExecContext(ctx, `UPDATE notas SET empresa = ?, unidade = ?, serie = ?, numero = ?, emissao = ?, situacao = ?, uf = ?,
					destinatario = ?, importacao_id = ? WHERE id = ?`, n.empresa, n.unidade, n.serie, n.numero, n.emissao, n.situacao, n.uf, n.destinatario, imp, id); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, "DELETE FROM itens WHERE nota_id = ?", id); err != nil {
					return err
				}
				rel.NotasAtualizadas++
			}
			for s, it := range n.itens {
				var cat, qtd any
				if it.categoria != nil {
					cat = *it.categoria
				}
				if it.quantidade != nil {
					qtd = *it.quantidade
				}
				if _, err := tx.ExecContext(ctx, `INSERT INTO itens (nota_id, seq, categoria, operacao, cfop, produto, descricao, quantidade, medida, valor)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, id, s+1, cat, it.operacao, it.cfop, it.produto, it.descricao, qtd, it.medida, it.valor); err != nil {
					return err
				}
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE importacoes SET notas_novas = ?, notas_atualizadas = ? WHERE id = ?", rel.NotasNovas, rel.NotasAtualizadas, imp); err != nil {
			return err
		}
		if err := tx.Historico("", "", "importar", "", fmt.Sprintf("%d nota(s) de %s (%d nova(s))", rel.Notas, nome, rel.NotasNovas)); err != nil {
			return err
		}
		if err := importarControle(tx, ctrl, rel); err != nil {
			return err
		}
		if simular {
			return errSimulacao
		}
		return nil
	})
	if err != nil && !errors.Is(err, errSimulacao) {
		return nil, err
	}
	return rel, nil
}

func empresasTexto() string {
	var s []string
	for _, u := range Unidades {
		s = append(s, fmt.Sprintf("%d %s", u.Empresa, u.Nome))
	}
	return strings.Join(s, ", ")
}

func lerLinhaNota(c colunas, l []string, rel *Relatorio, notas map[string]*nota, ordem *[]string) {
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
		rel.Ignoradas[int(emp)]++
		return
	}
	emissao := dataCelula(c.cel(l, "DATA EMISSAO"))
	if emissao == "" {
		return
	}
	rel.Linhas++
	serie, num := textoNumero(c.cel(l, "SERIE")), textoNumero(c.cel(l, "DOCUMENTO"))
	k := strings.ReplaceAll(c.cel(l, "CHAVE DE ACESSO"), " ", "")
	if len(k) < 20 {
		k = fmt.Sprintf("%d-%s-%s", emp, serie, num)
	}
	n := notas[k]
	if n == nil {
		n = &nota{chave: k, unidade: u.Key, empresa: int(emp), serie: serie, numero: num, emissao: emissao,
			situacao: c.cel(l, "SITUACAO NFE"), uf: strings.ToUpper(c.cel(l, "UF")), destinatario: c.cel(l, "RAZAO SOCIAL")}
		notas[k] = n
		*ordem = append(*ordem, k)
	}
	it := item{operacao: c.cel(l, "OPERACAO"), cfop: textoNumero(c.cel(l, "CFOP")), produto: textoNumero(c.cel(l, "PRODUTO")),
		descricao: c.cel(l, "DESCRICAO"), medida: c.cel(l, "UNIDADE")}
	if cat, ok := inteiro(c.cel(l, "CATEGORIA")); ok {
		it.categoria = &cat
	}
	if q, ok := numero(c.cel(l, "QUANTIDADE")); ok {
		it.quantidade = &q
	}
	it.valor, _ = numero(c.cel(l, "VALOR TOTAL"))
	n.itens = append(n.itens, it)
}

// tirarDobras: com todos os itens repetidos k vezes (a nota colada k vezes),
// deixa uma cópia; devolve k.
func tirarDobras(n *nota) int {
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
		a := it.assinatura()
		if vistos[a] < cont[a]/g {
			itens = append(itens, it)
		}
		vistos[a]++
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

func lerLinhaControle(c colunas, l []string) (linhaControle, bool) {
	u, ok := unidadePeloNome(c.cel(l, "UNIDADE"))
	if !ok {
		return linhaControle{}, false
	}
	data := dataCelula(c.cel(l, "DATA"))
	if data == "" {
		return linhaControle{}, false
	}
	lc := linhaControle{unidade: u.Key, data: data, mercado: strings.ToUpper(c.cel(l, "MERCADO")),
		notas: textoNumero(c.cel(l, "NOTA FISCAL")), motivo: c.cel(l, "MOTIVO"), dataAverbacao: dataCelula(c.cel(l, "DATA DE AVERBACAO"))}
	if lc.mercado != "MI" && lc.mercado != "ME" {
		lc.mercado = ""
	}
	if v, ok := numero(c.cel(l, "AVERBADO TOTAL DO DIA")); ok {
		v = arred(v)
		lc.averbado = &v
	}
	if v, ok := numero(c.cel(l, "CASCO")); ok {
		v = arred(v)
		lc.casco = &v
	}
	if v, ok := numero(c.cel(l, "FATURAMENTO TOTAL DO DIA")); ok {
		v = arred(v)
		lc.fat = &v
	}
	if v, ok := numero(c.cel(l, "VALOR NF")); ok {
		v = arred(v)
		lc.valor = &v
	}
	lc.temOcorrencia = lc.notas != "" || lc.valor != nil || lc.motivo != ""
	lc.temValores = lc.averbado != nil || lc.casco != nil
	return lc, lc.temOcorrencia || lc.temValores
}

// importarControle grava os lançamentos da aba de controle nos dias que
// ainda não têm nada (averbado, casco ou ocorrência) no banco.
func importarControle(tx *Tx, ls []linhaControle, rel *Relatorio) error {
	if len(ls) == 0 {
		return nil
	}
	de, ate := ls[0].data, ls[0].data
	for _, l := range ls {
		de, ate = min(de, l.data), max(ate, l.data)
	}
	fats, err := faturamentos(tx.ctx, tx, de, ate)
	if err != nil {
		return err
	}
	for _, l := range ls {
		var n int
		if err := tx.QueryRowContext(tx.ctx, "SELECT (SELECT COUNT(*) FROM dias WHERE unidade = ? AND data = ?) + (SELECT COUNT(*) FROM ocorrencias WHERE unidade = ? AND data = ?)",
			l.unidade, l.data, l.unidade, l.data).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			rel.DiasJaLancados++
			continue
		}
		if l.temValores {
			if _, err := tx.ExecContext(tx.ctx, "INSERT INTO dias (unidade, data, averbado, casco, atualizado_em, atualizado_por) VALUES (?, ?, ?, ?, ?, ?)",
				l.unidade, l.data, ptr(l.averbado), ptr(l.casco), fmtHora(tx.agora), tx.autor.Nome); err != nil {
				return err
			}
			rel.DiasControle++
		}
		if l.temOcorrencia {
			var dataAv any
			if l.dataAverbacao != "" {
				dataAv = l.dataAverbacao
			}
			if _, err := tx.ExecContext(tx.ctx, `INSERT INTO ocorrencias (unidade, data, mercado, notas, valor, motivo, data_averbacao, criado_em, atualizado_em, atualizado_por)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, l.unidade, l.data, l.mercado, l.notas, ptr(l.valor), l.motivo, dataAv,
				fmtHora(tx.agora), fmtHora(tx.agora), tx.autor.Nome); err != nil {
				return err
			}
			rel.OcorrenciasControle++
		}
		if err := tx.Historico(l.unidade, l.data, "importar controle", "", "averbado "+FmtValor(l.averbado)); err != nil {
			return err
		}
		if l.fat != nil {
			if calc := fats[diaKey{l.unidade, l.data}].Valor; centavos(calc-*l.fat) != 0 {
				rel.Diferencas = append(rel.Diferencas, DiferencaControle{Unidade: l.unidade, Data: l.data, Planilha: *l.fat, Calculado: calc})
			}
		}
	}
	sort.Slice(rel.Diferencas, func(i, j int) bool {
		if rel.Diferencas[i].Data != rel.Diferencas[j].Data {
			return rel.Diferencas[i].Data < rel.Diferencas[j].Data
		}
		return rel.Diferencas[i].Unidade < rel.Diferencas[j].Unidade
	})
	return nil
}

func ptr(v *float64) any {
	if v == nil {
		return nil
	}
	return *v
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

// textoNumero: "90180" (e não "90180.0" ou "9.018E4") para número; o texto
// como está.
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

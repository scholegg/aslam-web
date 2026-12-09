package orcamento

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"time"

	"unicode"

	"github.com/xuri/excelize/v2"
	"golang.org/x/text/unicode/norm"
)

// ─────────────────────────────────────────────────────────────
//  PLANILHAS: a revisão inteira em .xlsx (uma aba por grade, que também é
//  o modelo da importação), a carga do ERP (layout da aba BI) e o BI Frete
//  Venda (unidade × veículo × UF × mês).
// ─────────────────────────────────────────────────────────────

type estilos struct {
	f                                    *excelize.File
	cab, calc, calcTot, num, txt, titulo int
	moeda, pct, data                     int
}

func novosEstilos(f *excelize.File) *estilos {
	st := func(s *excelize.Style) int { id, _ := f.NewStyle(s); return id }
	cinza := excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"EDEDED"}}
	borda := []excelize.Border{{Type: "bottom", Color: "BFBFBF", Style: 1}}
	fmtNum, fmtMoeda, fmtPct, fmtData := "#,##0.######", "#,##0.00", "0.00", "mm/yyyy"
	return &estilos{f: f,
		cab:     st(&excelize.Style{Font: &excelize.Font{Bold: true, Color: "FFFFFF"}, Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"1F4E79"}}, Border: borda, Alignment: &excelize.Alignment{Vertical: "center", WrapText: true}}),
		calc:    st(&excelize.Style{Font: &excelize.Font{Italic: true, Color: "595959"}, Fill: cinza, CustomNumFmt: &fmtMoeda}),
		calcTot: st(&excelize.Style{Font: &excelize.Font{Bold: true, Color: "404040"}, Fill: cinza, CustomNumFmt: &fmtMoeda}),
		num:     st(&excelize.Style{CustomNumFmt: &fmtNum}),
		txt:     st(&excelize.Style{}),
		titulo:  st(&excelize.Style{Font: &excelize.Font{Bold: true, Size: 13}}),
		moeda:   st(&excelize.Style{CustomNumFmt: &fmtMoeda}),
		pct:     st(&excelize.Style{CustomNumFmt: &fmtPct}),
		data:    st(&excelize.Style{CustomNumFmt: &fmtData}),
	}
}

func cel(c, l int) string { s, _ := excelize.CoordinatesToCellName(c, l); return s }

// PlanilhaRevisao: as premissas da revisão, uma aba por grade. As colunas
// e linhas cinzas são calculadas (a importação as ignora).
func PlanilhaRevisao(rev *Revisao, d *Dados, r *Resultado) ([]byte, error) {
	f := excelize.NewFile()
	defer f.Close()
	es := novosEstilos(f)
	const leia = "Leia-me"
	f.SetSheetName("Sheet1", leia)
	linhas := []string{
		"Orçamento de Logística MI · " + rev.Rotulo() + " (" + rev.Status + ")",
		"Unidades: Matupá (3), Sinop (2) e Nova Canaã (6). Ji-Paraná não faz parte do orçamento.",
		"Realizado até: " + NomeCorte(rev.MesCorte) + ".",
		"",
		"Para importar: preencha as células brancas e envie o arquivo em Orçamento → Importar .xlsx.",
		"As linhas são encontradas pelos rótulos da esquerda e as colunas pelo cabeçalho; não os altere.",
		"Células e linhas cinzas são calculadas pelo sistema e não são importadas.",
		"Célula vazia apaga o valor. Números com vírgula ou ponto decimal; percentuais como número (8,6 = 8,6%).",
		"Abas ausentes ficam como estão no sistema.",
	}
	for i, s := range linhas {
		f.SetCellStr(leia, cel(1, i+1), s)
	}
	f.SetCellStyle(leia, "A1", "A1", es.titulo)
	f.SetColWidth(leia, "A", "A", 110)

	for _, g := range TodasGrades(rev, d, r, true) {
		if _, err := f.NewSheet(g.Aba); err != nil {
			return nil, err
		}
		col := 1
		for _, c := range g.Cab {
			f.SetCellStr(g.Aba, cel(col, 1), c)
			col++
		}
		for _, c := range g.Cols {
			f.SetCellStr(g.Aba, cel(col, 1), c.Cabecalho())
			col++
		}
		f.SetCellStyle(g.Aba, cel(1, 1), cel(col-1, 1), es.cab)
		f.SetRowHeight(g.Aba, 1, 32)
		f.SetPanes(g.Aba, &excelize.Panes{Freeze: true, Split: false, XSplit: len(g.Cab), YSplit: 1, TopLeftCell: cel(len(g.Cab)+1, 2), ActivePane: "bottomRight"})
		for li, l := range g.Linhas {
			lin := li + 2
			for ci, rot := range l.Rotulos {
				f.SetCellStr(g.Aba, cel(ci+1, lin), rot)
			}
			for ci, c := range l.Cels {
				ref := cel(len(g.Cab)+ci+1, lin)
				calc := !c.Edit
				switch {
				case c.Tipo == TipoTexto:
					f.SetCellStr(g.Aba, ref, c.Valor)
				case c.TemNum:
					f.SetCellFloat(g.Aba, ref, c.Num, -1, 64)
				}
				switch {
				case calc && (l.Calc && l.Cls == "tot" || strings.Contains(c.Cls, "tot")):
					f.SetCellStyle(g.Aba, ref, ref, es.calcTot)
				case calc:
					f.SetCellStyle(g.Aba, ref, ref, es.calc)
				case c.Tipo == TipoNum || c.Tipo == TipoFlag:
					f.SetCellStyle(g.Aba, ref, ref, es.num)
				}
			}
			if l.Calc {
				f.SetCellStyle(g.Aba, cel(1, lin), cel(len(g.Cab), lin), es.calc)
			}
		}
		larg := 34.0
		if len(g.Cab) > 1 {
			larg = 28
		}
		if g.Cab[0] == "UF" || g.Cab[0] == "Faixa" {
			larg = 7
		}
		f.SetColWidth(g.Aba, "A", "A", larg)
		if len(g.Cab) > 1 {
			ult, _ := excelize.ColumnNumberToName(len(g.Cab))
			f.SetColWidth(g.Aba, "B", ult, 14)
		}
		ini, _ := excelize.ColumnNumberToName(len(g.Cab) + 1)
		fim, _ := excelize.ColumnNumberToName(len(g.Cab) + len(g.Cols))
		f.SetColWidth(g.Aba, ini, fim, 15)
		for ci, c := range g.Cols {
			if c.Tipo == TipoTexto {
				n, _ := excelize.ColumnNumberToName(len(g.Cab) + ci + 1)
				f.SetColWidth(g.Aba, n, n, 26)
			}
		}
	}
	f.SetActiveSheet(0)
	return gravarXLSX(f)
}

func gravarXLSX(f *excelize.File) ([]byte, error) {
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// RelImportacao: o que a leitura da planilha encontrou.
type RelImportacao struct {
	Abas      []string // abas lidas
	Celulas   int      // células de entrada lidas
	Ignoradas []string // linhas e colunas não reconhecidas
}

// LerPlanilha lê a planilha da revisão (o mesmo layout de PlanilhaRevisao)
// e devolve as alterações (todas as células de entrada das abas
// presentes; as iguais ao sistema não mudam nada ao gravar).
func LerPlanilha(dados []byte, rev *Revisao, d *Dados, r *Resultado) ([]Alteracao, *RelImportacao, error) {
	f, err := excelize.OpenReader(bytes.NewReader(dados))
	if err != nil {
		return nil, nil, erro("Não foi possível ler o arquivo: envie a planilha .xlsx exportada desta tela.")
	}
	defer f.Close()
	rel := &RelImportacao{}
	var alts []Alteracao
	for _, g := range TodasGrades(rev, d, r, true) {
		if idx, _ := f.GetSheetIndex(g.Aba); idx < 0 {
			continue
		}
		rows, err := f.GetRows(g.Aba, excelize.Options{RawCellValue: true})
		if err != nil {
			return nil, nil, err
		}
		if len(rows) == 0 {
			continue
		}
		rel.Abas = append(rel.Abas, g.Aba)
		pos := map[string]int{}
		for i, h := range rows[0] {
			pos[strings.TrimSpace(h)] = i
		}
		idxCab := make([]int, len(g.Cab))
		faltaCab := false
		for i, c := range g.Cab {
			p, ok := pos[c]
			if !ok {
				faltaCab = true
			}
			idxCab[i] = p
		}
		if faltaCab {
			rel.Ignoradas = append(rel.Ignoradas, g.Aba+": cabeçalho dos rótulos ("+strings.Join(g.Cab, ", ")+") não encontrado; aba ignorada")
			continue
		}
		idxCol := make([]int, len(g.Cols))
		for ci, c := range g.Cols {
			p, ok := pos[c.Cabecalho()]
			if !ok {
				p = -1
				if !c.Calc {
					rel.Ignoradas = append(rel.Ignoradas, g.Aba+": coluna "+c.Cabecalho()+" não encontrada")
				}
			}
			idxCol[ci] = p
		}
		porRot := map[string]LinGrade{}
		for _, l := range g.Linhas {
			if !l.Calc {
				porRot[l.ChaveRotulo()] = l
			}
		}
		valor := func(row []string, i int) string {
			if i < 0 || i >= len(row) {
				return ""
			}
			return strings.TrimSpace(row[i])
		}
		for li, row := range rows[1:] {
			rots := make([]string, len(idxCab))
			vazio := true
			for i, p := range idxCab {
				rots[i] = valor(row, p)
				vazio = vazio && rots[i] == ""
			}
			if vazio {
				continue
			}
			l, ok := porRot[strings.Join(rots, "|")]
			if !ok {
				if !calcRotulo(g, rots) {
					rel.Ignoradas = append(rel.Ignoradas, fmt.Sprintf("%s, linha %d: %s não reconhecida", g.Aba, li+2, strings.Join(rots, " · ")))
				}
				continue
			}
			for ci, c := range l.Cels {
				if !c.Edit || idxCol[ci] < 0 {
					continue
				}
				raw := valor(row, idxCol[ci])
				a := Alteracao{G: c.K.G, U: c.K.U, I: c.K.I, M: c.K.M, SemConferir: true}
				switch c.Tipo {
				case TipoTexto:
					a.Texto, a.Valor = true, raw
				case TipoFlag:
					a.Valor = lerFlag(raw)
				default:
					a.Valor = raw
					if v, err := strconv.ParseFloat(raw, 64); err == nil {
						a.Valor = FmtEntrada(v)
					}
				}
				rel.Celulas++
				alts = append(alts, a)
			}
		}
	}
	if len(rel.Abas) == 0 {
		return nil, rel, erro("Nenhuma aba do orçamento na planilha. Exporte a planilha da revisão, preencha e envie de volta.")
	}
	return alts, rel, nil
}

// calcRotulo: a linha é uma das calculadas da grade (Total, t ME...).
func calcRotulo(g *Grade, rots []string) bool {
	k := strings.Join(rots, "|")
	for _, l := range g.Linhas {
		if l.Calc && l.ChaveRotulo() == k {
			return true
		}
	}
	return false
}

func lerFlag(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "":
		return ""
	case "1", "sim", "s", "x", "true", "verdadeiro":
		return "1"
	case "0", "não", "nao", "n", "false", "falso":
		return "0"
	}
	return s
}

// CargaERP: o layout de carga do ERP (aba BI da planilha): empresa × conta
// × centro de custo × mês, nos meses calculados.
func CargaERP(rev *Revisao, r *Resultado) ([]byte, error) {
	f := excelize.NewFile()
	defer f.Close()
	es := novosEstilos(f)
	const aba = "Carga ERP"
	f.SetSheetName("Sheet1", aba)
	cab := []string{"Empresa", "Unidade", "Conta", "Descrição", "Centro de custo", "Mês", "Valor"}
	for i, c := range cab {
		f.SetCellStr(aba, cel(i+1, 1), c)
	}
	f.SetCellStyle(aba, "A1", cel(len(cab), 1), es.cab)
	lin := 2
	for _, u := range Unidades {
		emp, _ := strconv.Atoi(u.Cod)
		for _, c := range Contas {
			cc, _ := strconv.Atoi(c.CC)
			conta, _ := strconv.Atoi(c.Cod)
			for m := rev.MesCorte + 1; m <= 12; m++ {
				f.SetCellInt(aba, cel(1, lin), int64(emp))
				f.SetCellStr(aba, cel(2, lin), u.Nome)
				f.SetCellInt(aba, cel(3, lin), int64(conta))
				f.SetCellStr(aba, cel(4, lin), c.Nome)
				f.SetCellInt(aba, cel(5, lin), int64(cc))
				f.SetCellValue(aba, cel(6, lin), time.Date(rev.Ano, time.Month(m), 1, 0, 0, 0, 0, time.UTC))
				f.SetCellStyle(aba, cel(6, lin), cel(6, lin), es.data)
				f.SetCellFloat(aba, cel(7, lin), round2(r.Valor(c.Cod, u.Cod, m)), 2, 64)
				f.SetCellStyle(aba, cel(7, lin), cel(7, lin), es.moeda)
				lin++
			}
		}
	}
	f.SetColWidth(aba, "A", "A", 10)
	f.SetColWidth(aba, "B", "B", 14)
	f.SetColWidth(aba, "C", "C", 10)
	f.SetColWidth(aba, "D", "D", 42)
	f.SetColWidth(aba, "E", "F", 14)
	f.SetColWidth(aba, "G", "G", 18)
	f.SetPanes(aba, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"})
	f.AutoFilter(aba, "A1:"+cel(len(cab), lin-1), nil)

	const contas = "Contas"
	f.NewSheet(contas)
	for i, c := range []string{"Conta", "Descrição", "Centro de custo", "Nome do centro de custo"} {
		f.SetCellStr(contas, cel(i+1, 1), c)
	}
	f.SetCellStyle(contas, "A1", "D1", es.cab)
	for i, c := range Contas {
		f.SetCellStr(contas, cel(1, i+2), c.Cod)
		f.SetCellStr(contas, cel(2, i+2), c.Nome)
		f.SetCellStr(contas, cel(3, i+2), c.CC)
		f.SetCellStr(contas, cel(4, i+2), c.CCNome)
	}
	f.SetColWidth(contas, "B", "B", 42)
	f.SetColWidth(contas, "C", "D", 22)
	return gravarXLSX(f)
}

func round2(v float64) float64 {
	s := strconv.FormatFloat(v, 'f', 2, 64)
	x, _ := strconv.ParseFloat(s, 64)
	return x
}

// NomeVeiculoFV: o veículo como o BI Frete Venda mostra.
func NomeVeiculoFV(v string) string {
	switch v {
	case "container":
		return "Container (ME)"
	case "transf":
		return "Transferência Nova Canaã → Sinop"
	}
	for _, x := range Veiculos {
		if x.Cod == v {
			return x.Nome
		}
	}
	return v
}

// BIFreteVenda: o frete de venda aberto por unidade × veículo × UF × mês.
func BIFreteVenda(rev *Revisao, r *Resultado) ([]byte, error) {
	f := excelize.NewFile()
	defer f.Close()
	es := novosEstilos(f)
	const aba = "BI Frete Venda"
	f.SetSheetName("Sheet1", aba)
	cab := []string{"Empresa", "Unidade", "Veículo", "UF", "Mês", "% mix", "t", "Frete por viagem", "R$/t", "R$"}
	for i, c := range cab {
		f.SetCellStr(aba, cel(i+1, 1), c)
	}
	f.SetCellStyle(aba, "A1", cel(len(cab), 1), es.cab)
	lin := 2
	for _, l := range r.FV {
		u, _ := UnidadePorCod(l.Unidade)
		emp, _ := strconv.Atoi(u.Cod)
		f.SetCellInt(aba, cel(1, lin), int64(emp))
		f.SetCellStr(aba, cel(2, lin), u.Nome)
		f.SetCellStr(aba, cel(3, lin), NomeVeiculoFV(l.Veiculo))
		f.SetCellStr(aba, cel(4, lin), l.UF)
		f.SetCellValue(aba, cel(5, lin), time.Date(rev.Ano, time.Month(l.Mes), 1, 0, 0, 0, 0, time.UTC))
		f.SetCellStyle(aba, cel(5, lin), cel(5, lin), es.data)
		if l.Pct != 0 {
			f.SetCellFloat(aba, cel(6, lin), l.Pct, -1, 64)
			f.SetCellStyle(aba, cel(6, lin), cel(6, lin), es.pct)
		}
		if l.T != 0 {
			f.SetCellFloat(aba, cel(7, lin), l.T, -1, 64)
			f.SetCellStyle(aba, cel(7, lin), cel(7, lin), es.moeda)
		}
		f.SetCellFloat(aba, cel(8, lin), l.Tarifa, -1, 64)
		if l.RpT != 0 {
			f.SetCellFloat(aba, cel(9, lin), l.RpT, -1, 64)
		}
		f.SetCellFloat(aba, cel(10, lin), l.Valor, -1, 64)
		f.SetCellStyle(aba, cel(8, lin), cel(10, lin), es.moeda)
		lin++
	}
	f.SetColWidth(aba, "A", "A", 10)
	f.SetColWidth(aba, "B", "B", 14)
	f.SetColWidth(aba, "C", "C", 32)
	f.SetColWidth(aba, "D", "E", 10)
	f.SetColWidth(aba, "F", "J", 15)
	f.SetPanes(aba, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"})
	if lin > 2 {
		f.AutoFilter(aba, "A1:"+cel(len(cab), lin-1), nil)
	}
	return gravarXLSX(f)
}

// NomeArquivo: "Orcamento-Logistica-RV-maio-2026-<sufixo>.xlsx".
func NomeArquivo(rev *Revisao, sufixo string) string {
	var b strings.Builder
	for _, c := range norm.NFD.String(rev.Nome) {
		if unicode.Is(unicode.Mn, c) {
			continue
		}
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
			b.WriteRune(c)
		default:
			b.WriteByte('-')
		}
	}
	n := strings.Trim(strings.Join(strings.FieldsFunc(b.String(), func(r rune) bool { return r == '-' }), "-"), "-")
	return fmt.Sprintf("Orcamento-Logistica-%s-%d-%s.xlsx", n, rev.Ano, sufixo)
}

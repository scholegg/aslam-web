// Package planilha lê a pasta de trabalho do sistema antigo (migração) e
// gera .xlsx no mesmo layout A:AR (exportação para outras áreas).
package planilha

import (
	"fmt"
	"io"

	"aslam/internal/domain"
	"aslam/internal/store"

	"github.com/xuri/excelize/v2"
)

// CalcSheetName é o nome da aba de histórico da calculadora.
const CalcSheetName = "Cálculos Descarga"

const moneyFmt = `"R$" #,##0.00`

// CompData é uma competência a exportar.
type CompData struct {
	Comp  store.Comp
	Trips []*domain.Trip
}

type styles struct {
	header, text, dateTime, date, money, peso, num2, int0, calcPeso int
}

func newStyles(f *excelize.File) (*styles, error) {
	mk := func(fmtStr string, bold bool) (int, error) {
		st := &excelize.Style{CustomNumFmt: &fmtStr}
		if bold {
			st.Font = &excelize.Font{Bold: true}
		}
		return f.NewStyle(st)
	}
	s := &styles{}
	var err error
	for _, x := range []struct {
		dst  *int
		fmt  string
		bold bool
	}{
		{&s.header, "@", true}, {&s.text, "@", false}, {&s.dateTime, "dd/mm/yyyy hh:mm:ss", false},
		{&s.date, "dd/mm/yyyy", false}, {&s.money, moneyFmt, false}, {&s.peso, "0.000", false},
		{&s.num2, "0.00", false}, {&s.int0, "0", false}, {&s.calcPeso, "#,##0.000", false},
	} {
		if *x.dst, err = mk(x.fmt, x.bold); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// styleFor replica GetNumberFormatForField.
func (s *styles) styleFor(f domain.Field) int {
	switch {
	case f.Kind == domain.KDate:
		return s.date
	case f.Kind == domain.KDateTime:
		return s.dateTime
	case domain.IsMoneyField(f.Key):
		return s.money
	case f.Key == "peso":
		return s.peso
	case f.Key == "horasNaDiaria":
		return s.num2
	case f.Kind == domain.KInt:
		return s.int0
	case f.Kind == domain.KNumber:
		return s.num2
	}
	return s.text
}

func cellValue(t *domain.Trip, f domain.Field) any {
	v := t.Get(f.Key)
	switch f.Kind {
	case domain.KDate, domain.KDateTime:
		if v.T == nil {
			return nil
		}
		return domain.ToExcelSerial(*v.T)
	case domain.KNumber:
		if v.N == nil {
			if v.S != "" {
				return v.S // "Sem diárias"
			}
			return nil
		}
		return *v.N
	case domain.KInt:
		if v.I == nil {
			return nil
		}
		return *v.I
	}
	if v.S == "" {
		return nil
	}
	return v.S
}

func colName(n int) string {
	s, _ := excelize.ColumnNumberToName(n)
	return s
}

// ColunasPainel: as colunas do .xlsx baixado pelo botão Exportar do painel,
// na ordem do layout. A exportação vai para outras áreas, que só precisam
// destas; o layout completo (A:AR) fica em Export.
var ColunasPainel = []string{
	"cidadeOrigem", "documento", "destinatario", "cidadeDestinatario", "estadoDestinatario",
	"motorista", "placaVeiculo", "placaCarreta", "transportadora", "chegadaCliente",
	"dataHoraInicio", "saidaCliente", "horasNaDiaria", "valorAutorizado", "local", "areaResponsavel",
}

var camposPainel = func() []domain.Field {
	out := make([]domain.Field, 0, len(ColunasPainel))
	for _, k := range ColunasPainel {
		f := domain.FieldByKey(k)
		if f == nil {
			panic("planilha: coluna de exportação desconhecida: " + k)
		}
		out = append(out, *f)
	}
	return out
}()

func writeMonthSheet(f *excelize.File, st *styles, name string, c CompData, campos []domain.Field) error {
	sw, err := f.NewStreamWriter(name)
	if err != nil {
		return err
	}
	for i, fl := range campos {
		if err := sw.SetColWidth(i+1, i+1, fl.Width); err != nil {
			return err
		}
	}
	if err := sw.SetPanes(&excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"}); err != nil {
		return err
	}
	header := make([]any, len(campos))
	for i, fl := range campos {
		header[i] = excelize.Cell{StyleID: st.header, Value: fl.Header}
	}
	if err := sw.SetRow("A1", header); err != nil {
		return err
	}
	for r, t := range c.Trips {
		row := make([]any, len(campos))
		for i, fl := range campos {
			row[i] = excelize.Cell{StyleID: st.styleFor(fl), Value: cellValue(t, fl)}
		}
		if err := sw.SetRow(fmt.Sprintf("A%d", r+2), row); err != nil {
			return err
		}
	}
	last := len(c.Trips) + 1
	if last < 2 {
		last = 2 // a tabela do Excel exige ao menos uma linha de corpo
	}
	if err := sw.AddTable(&excelize.Table{
		Range:     fmt.Sprintf("A1:%s%d", colName(len(campos)), last),
		Name:      tableName(c.Comp),
		StyleName: "TableStyleMedium2",
	}); err != nil {
		return err
	}
	return sw.Flush()
}

func tableName(c store.Comp) string {
	n := domain.NormalizeHeader(domain.MonthName(c.Mes))
	return fmt.Sprintf("tbl_%s_%d", n, c.Ano)
}

var calcHeaders = []string{
	"Data/Hora do Cálculo", "Mês", "Cliente", "Documento", "Peso",
	"Valor Descarga", "R$/Ton", "Valor Solicitado", "R$/Ton Solicitado",
}

// writeCalcSheet replica a aba "Cálculos Descarga": um registro a cada duas
// linhas (uma em branco entre eles), como FindNextCalcRow gravava.
func writeCalcSheet(f *excelize.File, st *styles, calcs []store.Calc) error {
	sw, err := f.NewStreamWriter(CalcSheetName)
	if err != nil {
		return err
	}
	for i, w := range []float64{21, 14, 34, 16, 12, 16, 14, 16, 18} {
		if err := sw.SetColWidth(i+1, i+1, w); err != nil {
			return err
		}
	}
	head := make([]any, len(calcHeaders))
	for i, h := range calcHeaders {
		head[i] = excelize.Cell{StyleID: st.header, Value: h}
	}
	if err := sw.SetRow("A1", head); err != nil {
		return err
	}
	opt := func(p *float64) any {
		if p == nil {
			return nil
		}
		return *p
	}
	row := 2
	for _, c := range calcs {
		vals := []any{
			excelize.Cell{StyleID: st.dateTime, Value: domain.ToExcelSerial(c.CriadoEm)},
			excelize.Cell{StyleID: st.text, Value: c.MesNome},
			excelize.Cell{StyleID: st.text, Value: c.Cliente},
			excelize.Cell{StyleID: st.text, Value: c.Documento},
			excelize.Cell{StyleID: st.calcPeso, Value: c.Peso},
			excelize.Cell{StyleID: st.money, Value: opt(c.ValorDescarga)},
			excelize.Cell{StyleID: st.money, Value: opt(c.RsTon)},
			excelize.Cell{StyleID: st.money, Value: c.ValorSolicitado},
			excelize.Cell{StyleID: st.money, Value: c.RsTonSolicitado},
		}
		if err := sw.SetRow(fmt.Sprintf("A%d", row), vals); err != nil {
			return err
		}
		row += 2
	}
	return sw.Flush()
}

// Export grava as competências no layout completo A:AR (uma aba por mês,
// nome = mês) e, se houver, o histórico de cálculos. Mais de um ano no mesmo
// arquivo usa "JUNHO 2026". É o formato que a importação de planilha lê.
func Export(w io.Writer, comps []CompData, calcs []store.Calc) error {
	return exportar(w, comps, calcs, domain.Fields)
}

// ExportPainel grava as competências só com as ColunasPainel, sem a aba de
// cálculos: é o arquivo do botão Exportar do painel.
func ExportPainel(w io.Writer, comps []CompData) error {
	return exportar(w, comps, nil, camposPainel)
}

func exportar(w io.Writer, comps []CompData, calcs []store.Calc, campos []domain.Field) error {
	f := excelize.NewFile()
	defer f.Close()
	st, err := newStyles(f)
	if err != nil {
		return err
	}
	anos := map[int]bool{}
	for _, c := range comps {
		anos[c.Comp.Ano] = true
	}
	first := true
	for _, c := range comps {
		name := domain.MonthName(c.Comp.Mes)
		if len(anos) > 1 {
			name = fmt.Sprintf("%s %d", name, c.Comp.Ano)
		}
		if first {
			if err := f.SetSheetName("Sheet1", name); err != nil {
				return err
			}
			first = false
		} else if _, err := f.NewSheet(name); err != nil {
			return err
		}
		if err := writeMonthSheet(f, st, name, c, campos); err != nil {
			return err
		}
	}
	if len(calcs) > 0 {
		if _, err := f.NewSheet(CalcSheetName); err != nil {
			return err
		}
		if err := writeCalcSheet(f, st, calcs); err != nil {
			return err
		}
	}
	f.SetActiveSheet(0)
	return f.Write(w)
}

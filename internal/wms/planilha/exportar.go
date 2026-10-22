// Package planilha lê e gera o .xlsx do WMS no layout da aba CARGAS
// (A:AC) da WMS_Frigorifico_Estrutura.xlsx.
package planilha

import (
	"bytes"
	"strconv"
	"time"

	"aslam/internal/domain"
	"aslam/internal/wms"

	"github.com/xuri/excelize/v2"
)

// Aba principal.
const Aba = "CARGAS"

// Cores do cabeçalho, as mesmas da planilha (legenda do LEIA-ME).
var corSecao = map[wms.Secao]string{
	wms.SecaoLogistica: "D9E2F3",
	wms.SecaoPatio:     "FFF2CC",
	wms.SecaoEmbarque:  "E2EFDA",
	wms.SecaoFiscal:    "FCE4D6",
	wms.SecaoSanitaria: "E4DFEC",
	wms.SecaoCalculada: "F2F2F2",
}

// Tons da coluna W (formatação condicional da planilha): fundo e fonte.
var corStatus = map[int][2]string{
	12: {"C6EFCE", "006100"},
	11: {"E2EFDA", "375623"},
	5:  {"DDEBF7", "1F4E79"},
	8:  {"FFF2CC", "7F6000"},
	9:  {"FFF2CC", "7F6000"},
	10: {"FFF2CC", "7F6000"},
	2:  {"F2F2F2", "808080"},
}

// Exportar gera o .xlsx com as cargas (status e permanência como valores).
func Exportar(cargas []*wms.Carga, metas wms.Metas) ([]byte, error) {
	f := excelize.NewFile()
	defer f.Close()
	if err := f.SetSheetName("Sheet1", Aba); err != nil {
		return nil, err
	}
	estilo := func(s *excelize.Style) int {
		id, _ := f.NewStyle(s)
		return id
	}
	borda := []excelize.Border{{Type: "bottom", Color: "BFBFBF", Style: 1}}
	cab := map[wms.Secao]int{}
	for sec, cor := range corSecao {
		cab[sec] = estilo(&excelize.Style{Font: &excelize.Font{Bold: true}, Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{cor}},
			Border: borda, Alignment: &excelize.Alignment{Vertical: "center", WrapText: true}})
	}
	fmtData, fmtHora, fmtDH, fmtNum2, fmtInt := "dd/mm/yyyy", "hh:mm", "dd/mm/yyyy hh:mm", "0.00", "0"
	stData := estilo(&excelize.Style{CustomNumFmt: &fmtData})
	stHora := estilo(&excelize.Style{CustomNumFmt: &fmtHora})
	stDH := estilo(&excelize.Style{CustomNumFmt: &fmtDH, Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"F2F2F2"}}})
	stInt := estilo(&excelize.Style{CustomNumFmt: &fmtInt})
	stCinza := estilo(&excelize.Style{Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"F2F2F2"}}})
	stPerm := estilo(&excelize.Style{CustomNumFmt: &fmtNum2, Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"F2F2F2"}}})
	stPermAlta := estilo(&excelize.Style{CustomNumFmt: &fmtNum2, Font: &excelize.Font{Bold: true, Color: "9C0006"},
		Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"FFC7CE"}}})
	stStatus := map[int]int{}
	for cod, c := range corStatus {
		stStatus[cod] = estilo(&excelize.Style{Font: &excelize.Font{Bold: true, Color: c[1]}, Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{c[0]}}})
	}

	for i, c := range wms.Campos {
		cel, _ := excelize.CoordinatesToCellName(i+1, 1)
		f.SetCellStr(Aba, cel, c.Rotulo)
		f.SetCellStyle(Aba, cel, cel, cab[c.Secao])
		larg := 14.0
		switch c.Tipo {
		case wms.TipoHora:
			larg = 11
		case wms.TipoLista, wms.TipoAuditoria:
			larg = 20
		}
		if c.Chave == "status" {
			larg = 34
		}
		if c.Chave == "id" {
			larg = 7
		}
		f.SetColWidth(Aba, c.Coluna, c.Coluna, larg)
	}
	f.SetRowHeight(Aba, 1, 30)

	for r, c := range cargas {
		lin := r + 2
		for i, cp := range wms.Campos {
			cel, _ := excelize.CoordinatesToCellName(i+1, lin)
			v := c.Valor(cp.Chave)
			if v == "" && cp.Chave != "permanencia" {
				continue
			}
			switch {
			case cp.Chave == "id":
				f.SetCellInt(Aba, cel, c.ID)
				f.SetCellStyle(Aba, cel, cel, stCinza)
			case cp.Chave == "status":
				st := c.Status()
				f.SetCellStr(Aba, cel, st.Rotulo())
				if id, ok := stStatus[st.Codigo]; ok {
					f.SetCellStyle(Aba, cel, cel, id)
				} else {
					f.SetCellStyle(Aba, cel, cel, stCinza)
				}
			case cp.Chave == "permanencia":
				if h, ok := c.Permanencia(); ok {
					f.SetCellFloat(Aba, cel, h, 2, 64)
					if metas.Permanencia > 0 && h > metas.Permanencia {
						f.SetCellStyle(Aba, cel, cel, stPermAlta)
					} else {
						f.SetCellStyle(Aba, cel, cel, stPerm)
					}
				} else {
					f.SetCellStyle(Aba, cel, cel, stCinza)
				}
			case cp.Chave == "alterado_em":
				f.SetCellValue(Aba, cel, semFuso(c.AlteradoEm))
				f.SetCellStyle(Aba, cel, cel, stDH)
			case cp.Chave == "alterado_por":
				f.SetCellStr(Aba, cel, v)
				f.SetCellStyle(Aba, cel, cel, stCinza)
			case cp.Tipo == wms.TipoData:
				if t := c.Data(cp.Chave); t != nil {
					f.SetCellValue(Aba, cel, semFuso(*t))
					f.SetCellStyle(Aba, cel, cel, stData)
				}
			case cp.Tipo == wms.TipoHora:
				if t := c.Hora(cp.Chave); t != nil {
					f.SetCellValue(Aba, cel, semFuso(*t))
					f.SetCellStyle(Aba, cel, cel, stHora)
				}
			case cp.Tipo == wms.TipoInteiro:
				if n, err := strconv.ParseInt(v, 10, 64); err == nil {
					f.SetCellInt(Aba, cel, n)
					f.SetCellStyle(Aba, cel, cel, stInt)
				}
			case cp.Tipo == wms.TipoDecimal:
				if n, err := strconv.ParseFloat(v, 64); err == nil {
					f.SetCellFloat(Aba, cel, n, -1, 64)
				}
			default:
				f.SetCellStr(Aba, cel, v)
			}
		}
	}
	f.SetPanes(Aba, &excelize.Panes{Freeze: true, XSplit: 2, YSplit: 1, TopLeftCell: "C2", ActivePane: "bottomRight"})
	if len(cargas) > 0 {
		ult, _ := excelize.CoordinatesToCellName(len(wms.Campos), len(cargas)+1)
		f.AutoFilter(Aba, "A1:"+ult, nil)
	}
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// semFuso: o Excel não guarda fuso; grava o horário local como está.
func semFuso(t time.Time) time.Time {
	l := t.In(domain.Loc)
	return time.Date(l.Year(), l.Month(), l.Day(), l.Hour(), l.Minute(), l.Second(), 0, time.UTC)
}

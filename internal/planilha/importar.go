package planilha

import (
	"context"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"

	"aslam/internal/domain"
	"aslam/internal/store"

	"github.com/xuri/excelize/v2"
)

// Modo define o que fazer quando a competência já tem documentos no banco.
type Modo string

const (
	ModoRecusar     Modo = "recusar"     // padrão: não mexe em competência com dados
	ModoSubstituir  Modo = "substituir"  // apaga a competência e grava a da planilha
	ModoAcrescentar Modo = "acrescentar" // grava depois das linhas existentes
)

// SheetReport é o resultado de uma aba.
type SheetReport struct {
	Aba         string
	Comp        store.Comp
	Linhas      int // linhas de dados lidas (sem cabeçalho)
	Importadas  int
	Vazias      int
	Anomalias   []string // células que não puderam ser convertidas
	Totais      domain.Totals
	AEs         int
	Recusada    string // motivo, quando a aba não foi gravada
	FormulaDifs int    // Valor Autorizado da planilha ≠ calculado
	SemColunas  []string
}

// Report é o resultado da migração.
type Report struct {
	Arquivo   string
	Ano       int
	Simulacao bool
	Abas      []SheetReport
	Ignoradas []string // abas que não são mensais
	Calculos  int
}

// aliases: cabeçalhos antigos que EnsureProjectColumns renomeava.
var aliases = map[string][]string{
	"motivo":         {"Motivo"},
	"semanaEmbarque": {"Semana"},
	"placaCarreta":   {"Placa carreta"},
}

var sciRe = regexp.MustCompile(`^-?\d+(\.\d+)?[eE][+-]?\d+$`)

// textValue replica ReadTextValue: número inteiro sem casas; texto aparado.
func textValue(raw string) string {
	s := strings.TrimSpace(raw)
	if sciRe.MatchString(s) {
		if n, err := strconv.ParseFloat(s, 64); err == nil {
			if n == math.Trunc(n) && math.Abs(n) < 1e15 {
				return strconv.FormatInt(int64(n), 10)
			}
			return strconv.FormatFloat(n, 'g', 15, 64)
		}
	}
	return s
}

var excelErrors = map[string]bool{"#DIV/0!": true, "#N/A": true, "#NAME?": true, "#NULL!": true, "#NUM!": true, "#REF!": true, "#VALUE!": true}

// numberValue replica ReadNumberValueAsJson: número nativo, ou texto em
// que a última vírgula/ponto decide o padrão (pt-BR ou invariante).
func numberValue(raw string) (float64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	if n, err := strconv.ParseFloat(s, 64); err == nil {
		return n, true
	}
	return domain.ParseNumberCS(s)
}

// dateValue replica TryConvertExcelCellValueToDateTime.
func dateValue(raw string) (*domain.Value, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return &domain.Value{}, true
	}
	if n, err := strconv.ParseFloat(s, 64); err == nil {
		if n > 20000 && n < 90000 {
			t := domain.FromExcelSerial(n)
			return &domain.Value{T: &t}, true
		}
		return nil, false
	}
	if t, ok := domain.ParseDateString(s); ok {
		return &domain.Value{T: &t}, true
	}
	return nil, false
}

// Importar lê a pasta de trabalho e grava as abas mensais do ano informado.
// Com simular = true, nada é gravado: só o relatório.
func Importar(ctx context.Context, s *store.Store, actor store.Actor, r io.Reader, nomeArquivo string, ano int, modo Modo, simular bool) (*Report, error) {
	if ano < 2000 || ano > 2100 {
		return nil, fmt.Errorf("ano inválido: %d", ano)
	}
	f, err := excelize.OpenReader(r)
	if err != nil {
		return nil, fmt.Errorf("não foi possível abrir a planilha: %w", err)
	}
	defer f.Close()

	rep := &Report{Arquivo: nomeArquivo, Ano: ano, Simulacao: simular}
	type abaLida struct {
		rep   *SheetReport
		trips []*domain.Trip
	}
	var abas []abaLida
	var calcRows [][]string

	for _, name := range f.GetSheetList() {
		if domain.NormalizeHeader(name) == domain.NormalizeHeader(CalcSheetName) {
			calcRows, _ = f.GetRows(name, excelize.Options{RawCellValue: true})
			continue
		}
		mes := domain.MonthFromName(name)
		if mes == 0 {
			rep.Ignoradas = append(rep.Ignoradas, name)
			continue
		}
		rows, err := f.GetRows(name, excelize.Options{RawCellValue: true})
		if err != nil {
			return nil, fmt.Errorf("aba %s: %w", name, err)
		}
		sr := &SheetReport{Aba: name, Comp: store.Comp{Ano: ano, Mes: mes}}
		trips := lerAba(rows, sr)
		abas = append(abas, abaLida{rep: sr, trips: trips})
	}

	// Cards de cada aba com o relógio de agora, para comparar com o painel antigo.
	ctxRules := domain.NewCtx(s.Params)
	for _, a := range abas {
		for _, t := range a.trips {
			planilhaVA := t.ValorAutorizado
			planilhaSD := t.SemDiarias
			domain.ComputeFormulas(t, s.Params)
			if planilhaSD != t.SemDiarias || (planilhaVA != nil && t.ValorAutorizado != nil && math.Abs(*planilhaVA-*t.ValorAutorizado) > 0.01) {
				a.rep.FormulaDifs++
			}
		}
		idx := domain.BuildAeIndex(a.trips, ctxRules)
		a.rep.Totais = domain.CountAeByStatus(a.trips, idx)
		a.rep.AEs = idx.Size()
	}

	if simular {
		for _, a := range abas {
			a.rep.Importadas = len(a.trips)
			rep.Abas = append(rep.Abas, *a.rep)
		}
		rep.Calculos = countCalcs(calcRows)
		return rep, nil
	}

	err = s.Write(ctx, actor, func(tx *store.Tx) error {
		for _, a := range abas {
			c := a.rep.Comp
			existentes, err := tx.TripsForUpdate(c)
			if err != nil {
				return err
			}
			if len(existentes) > 0 {
				switch modo {
				case ModoSubstituir:
					if _, err := tx.ExecContext(ctx, "DELETE FROM viagens WHERE ano = ? AND mes = ?", c.Ano, c.Mes); err != nil {
						return err
					}
					if err := tx.Audit(store.AuditEntry{Acao: "importar_planilha", Comp: c,
						Detalhe: fmt.Sprintf("%d documento(s) substituído(s) pela planilha %s", len(existentes), nomeArquivo)}); err != nil {
						return err
					}
				case ModoAcrescentar:
				default:
					a.rep.Recusada = fmt.Sprintf("a competência já tem %d documento(s) no banco", len(existentes))
					continue
				}
			}
			if err := tx.EnsureComp(c); err != nil {
				return err
			}
			ordem, err := tx.NextOrdem(c)
			if err != nil {
				return err
			}
			for _, t := range a.trips {
				t.Ano, t.Mes, t.Ordem = c.Ano, c.Mes, ordem
				ordem++
				if err := tx.InsertTrip(t, "importar_planilha"); err != nil {
					return err
				}
			}
			a.rep.Importadas = len(a.trips)
		}
		for _, a := range abas {
			rep.Abas = append(rep.Abas, *a.rep)
		}
		n, err := importarCalculos(tx, calcRows, ano)
		rep.Calculos = n
		if err != nil {
			return err
		}
		return tx.Audit(store.AuditEntry{Acao: "importar_planilha", Detalhe: fmt.Sprintf("%s (ano %d): %d aba(s), %d cálculo(s)", nomeArquivo, ano, len(abas), n)})
	})
	if err != nil {
		return nil, err
	}
	return rep, nil
}

func lerAba(rows [][]string, sr *SheetReport) []*domain.Trip {
	if len(rows) == 0 {
		return nil
	}
	head := map[string]int{}
	for i, h := range rows[0] {
		n := domain.NormalizeHeader(h)
		if _, ok := head[n]; !ok && n != "" {
			head[n] = i
		}
	}
	colOf := map[string]int{}
	for _, fl := range domain.Fields {
		if i, ok := head[domain.NormalizeHeader(fl.Header)]; ok {
			colOf[fl.Key] = i
			continue
		}
		found := false
		for _, a := range aliases[fl.Key] {
			if i, ok := head[domain.NormalizeHeader(a)]; ok {
				colOf[fl.Key] = i
				found = true
				break
			}
		}
		if !found && !fl.Formula {
			sr.SemColunas = append(sr.SemColunas, fl.Header)
		}
	}

	var trips []*domain.Trip
	for r := 1; r < len(rows); r++ {
		row := rows[r]
		sr.Linhas++
		t := &domain.Trip{}
		cell := func(key string) string {
			i, ok := colOf[key]
			if !ok || i >= len(row) {
				return ""
			}
			return row[i]
		}
		anomalia := func(fl domain.Field, v string) {
			if len(sr.Anomalias) < 200 {
				sr.Anomalias = append(sr.Anomalias, fmt.Sprintf("linha %d, %s: \"%s\"", r+1, fl.Header, v))
			}
		}
		for _, fl := range domain.Fields {
			raw := cell(fl.Key)
			if excelErrors[strings.TrimSpace(raw)] {
				if !fl.Formula {
					anomalia(fl, raw)
				}
				continue
			}
			switch fl.Kind {
			case domain.KText:
				_ = t.Set(fl.Key, domain.Value{Kind: domain.KText, S: textValue(raw)})
			case domain.KDate, domain.KDateTime:
				v, ok := dateValue(raw)
				if !ok {
					if !fl.Formula {
						anomalia(fl, raw)
					}
					continue
				}
				v.Kind = fl.Kind
				_ = t.Set(fl.Key, *v)
			case domain.KNumber:
				if strings.TrimSpace(raw) == "" {
					continue
				}
				n, ok := numberValue(raw)
				if !ok {
					if fl.Key == "valorAutorizado" && strings.EqualFold(strings.TrimSpace(raw), domain.SemDiariasText) {
						t.SemDiarias = true
					} else if !fl.Formula {
						anomalia(fl, raw)
					}
					continue
				}
				_ = t.Set(fl.Key, domain.Value{Kind: domain.KNumber, N: &n})
			case domain.KInt:
				if strings.TrimSpace(raw) == "" {
					continue
				}
				n, ok := numberValue(raw)
				if !ok {
					anomalia(fl, raw)
					continue
				}
				i := int(math.Floor(n))
				if fl.Key != "casoDevolucao" {
					i = int(math.Round(n))
				}
				_ = t.Set(fl.Key, domain.Value{Kind: domain.KInt, I: &i})
			}
		}
		if t.IsBlankRow() || t.IsHeaderEcho() {
			sr.Vazias++
			continue
		}
		trips = append(trips, t)
	}
	return trips
}

func countCalcs(rows [][]string) int {
	n := 0
	for i, r := range rows {
		if i > 0 && len(r) > 3 && strings.TrimSpace(r[3]) != "" {
			n++
		}
	}
	return n
}

// importarCalculos grava o histórico; a competência é a do mês da coluna
// "Mês" no ano da pasta, e o cálculo é ligado ao documento quando existe.
func importarCalculos(tx *store.Tx, rows [][]string, ano int) (int, error) {
	n := 0
	for i, r := range rows {
		if i == 0 || len(r) < 9 || strings.TrimSpace(r[3]) == "" {
			continue
		}
		get := func(j int) string { return strings.TrimSpace(r[j]) }
		em, ok := dateValue(get(0))
		if !ok || em.T == nil {
			continue
		}
		mes := domain.MonthFromName(get(1))
		if mes == 0 {
			mes = int(em.T.Month())
		}
		peso, _ := numberValue(get(4))
		solic, _ := numberValue(get(7))
		rsSolic, _ := numberValue(get(8))
		c := &store.Calc{CriadoEm: *em.T, Comp: store.Comp{Ano: ano, Mes: mes}, MesNome: domain.MonthName(mes),
			Cliente: get(2), Documento: get(3), Peso: peso, ValorSolicitado: solic, RsTonSolicitado: rsSolic, Usuario: "planilha"}
		if v, ok := numberValue(get(5)); ok {
			c.ValorDescarga = &v
		}
		if v, ok := numberValue(get(6)); ok {
			c.RsTon = &v
		}
		var id int64
		_ = tx.QueryRowContext(context.Background(), "SELECT id FROM viagens WHERE ano = ? AND mes = ? AND documento_chave = ? ORDER BY ordem LIMIT 1",
			ano, mes, domain.NormalizeDocumentKey(c.Documento)).Scan(&id)
		c.ViagemID = id
		if err := tx.InsertCalc(c); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

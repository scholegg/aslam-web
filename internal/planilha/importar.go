package planilha

import (
	"context"
	"fmt"
	"io"
	"math"
	"regexp"
	"sort"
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

// SheetReport é o resultado de uma aba numa competência. Uma aba sem nome
// de mês pode gerar vários (um por mês das datas); os dados que são da aba
// inteira (colunas, linhas vazias, valores ilegíveis) vêm só no primeiro.
type SheetReport struct {
	Aba         string
	Comp        store.Comp
	PorData     bool // aba sem nome de mês: o mês vem da data de cada linha
	LinhaCab    int  // linha do cabeçalho na aba (1 = primeira)
	Linhas      int  // linhas de dados lidas (sem cabeçalho)
	Importadas  int
	Vazias      int
	SemData     int      // linhas sem data para definir o mês (abas sem nome de mês)
	Anomalias   []string // células que não puderam ser convertidas
	Totais      domain.Totals
	AEs         int
	Recusada    string // motivo, quando a aba não foi gravada
	Aviso       string // simulação: o que aconteceria com a competência que já tem dados
	FormulaDifs int    // Valor Autorizado da planilha ≠ calculado
	SemColunas  []string
	Ignoradas   []string // colunas da planilha que não existem no sistema
	SemanasCalc bool     // semanas calculadas porque a planilha não as trazia
}

// Report é o resultado da importação.
type Report struct {
	Arquivo   string
	Ano       int // 0: automático, pelas datas
	Simulacao bool
	Abas      []SheetReport
	Ignoradas []string // abas não lidas, com o motivo
	Calculos  int
	// PesoSemNota: linhas com várias notas que vieram com Peso ou
	// Data/Horário NFe: o banco fiscal guarda por nota, e esses valores
	// esperam a importação das DANFEs.
	PesoSemNota int
}

// aliases: outros nomes aceitos para cada coluna. Inclui os cabeçalhos
// antigos que EnsureProjectColumns renomeava e os do CSV de acompanhamento.
// A comparação ignora acentos, maiúsculas, pontuação, espaços e "(BRA)".
var aliases = map[string][]string{
	"autEmbarque":        {"Aut. embarque", "Autorização de embarque", "AE"},
	"motorista":          {"Motorista 1"},
	"placaVeiculo":       {"Placa", "Placa cavalo", "Cavalo"},
	"placaCarreta":       {"Placa carreta", "Carreta"},
	"estadoDestinatario": {"UF", "UF destinatário", "Estado"},
	"previsaoInicio":     {"Previsão início"},
	"inicioViagem":       {"Inicio da primeira viagem", "Início viagem"},
	"previsaoEntrega":    {"Previsão entrega"},
	"gastosDescargas":    {"Gastos c/ Descargas", "Gastos Descargas", "Gastos de Descargas"},
	"valorAutorizado":    {"Valor Autorizado"},
	"areaResponsavel":    {"Área Responsável Diárias"},
	"motivo":             {"Motivo"},
	"mesCompetencia":     {"Mês Competência"},
	"semanaEmbarque":     {"Semana"},
}

// Datas que definem o mês de uma linha numa aba sem nome de mês, na ordem
// de preferência (a primeira é a mesma regra do CSV: Previsão de Início).
var datasRoteamento = []string{"previsaoInicio", "dataHoraNfe", "inicioViagem", "previsaoEntrega", "chegadaCliente"}

// Quantas linhas do topo da aba são examinadas à procura do cabeçalho.
const maxLinhasCabecalho = 15

var sciRe = regexp.MustCompile(`^-?\d+(\.\d+)?[eE][+-]?\d+$`)
var braRe = regexp.MustCompile(`(?i)\(\s*BRA\s*\)`)

// chaveColuna: forma comparável de um cabeçalho ("Aut. de embarque" e
// "AUT DE EMBARQUE" dão a mesma chave).
func chaveColuna(h string) string {
	n := domain.NormalizeHeader(braRe.ReplaceAllString(h, ""))
	var b strings.Builder
	for _, r := range n {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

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

// Limites de uma planilha importada. Uma célula solta na coluna XFD fazia
// cada linha virar 16 mil células (GBs de memória com um arquivo de 17 KB).
const (
	maxDescompactado = 200 << 20 // bytes de XML depois de descompactar
	maxColunas       = 256
	maxLinhasAba     = 100_000
)

// lerAba lê as linhas de uma aba com os valores crus, cortando as colunas
// além de maxColunas e recusando abas com linhas demais.
func lerAba(f *excelize.File, aba string) ([][]string, error) {
	it, err := f.Rows(aba)
	if err != nil {
		return nil, &store.MsgErro{Msg: "aba " + aba + ": não foi possível ler"}
	}
	defer it.Close()
	var rows [][]string
	for it.Next() {
		if len(rows) == maxLinhasAba {
			return nil, &store.MsgErro{Msg: fmt.Sprintf("aba %s com mais de %d linhas: divida a planilha", aba, maxLinhasAba)}
		}
		cols, err := it.Columns(excelize.Options{RawCellValue: true})
		if err != nil {
			return nil, &store.MsgErro{Msg: "aba " + aba + ": não foi possível ler"}
		}
		if len(cols) > maxColunas {
			cols = append([]string(nil), cols[:maxColunas]...)
		}
		rows = append(rows, cols)
	}
	// GetRows não devolve as linhas vazias do fim; o iterador devolve.
	for len(rows) > 0 && len(rows[len(rows)-1]) == 0 {
		rows = rows[:len(rows)-1]
	}
	return rows, it.Error()
}

// Importar lê a pasta de trabalho e grava as viagens. Não precisa ter todas
// as colunas do sistema, nem na mesma ordem: cada coluna é reconhecida pelo
// cabeçalho, que pode estar em qualquer uma das primeiras linhas.
//
//   - Aba com nome de mês (JANEIRO..DEZEMBRO): vai inteira para esse mês, no
//     ano informado; com ano = 0, no ano mais frequente nas datas da aba.
//   - Outra aba com cabeçalho de viagens: cada linha vai para o mês da sua
//     Previsão de Início (ou da primeira outra data preenchida).
//   - Aba "Cálculos Descarga": histórico da calculadora.
//
// Com simular = true, nada é gravado: só o relatório.
func Importar(ctx context.Context, s *store.Store, actor store.Actor, r io.Reader, nomeArquivo string, ano int, modo Modo, simular bool) (*Report, error) {
	if ano != 0 && (ano < 2000 || ano > 2100) {
		return nil, &store.MsgErro{Msg: fmt.Sprintf("ano inválido: %d", ano)}
	}
	// Teto do conteúdo descompactado: um .xlsx pequeno pode virar GBs de XML.
	f, err := excelize.OpenReader(r, excelize.Options{UnzipSizeLimit: maxDescompactado})
	if err != nil {
		return nil, &store.MsgErro{Msg: "não foi possível abrir a planilha: envie um arquivo .xlsx válido (até " + strconv.Itoa(maxDescompactado>>20) + " MB de conteúdo)"}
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
		rows, err := lerAba(f, name)
		if err != nil {
			return nil, err
		}
		if domain.NormalizeHeader(name) == domain.NormalizeHeader(CalcSheetName) {
			calcRows = rows
			continue
		}
		if len(rows) == 0 {
			rep.Ignoradas = append(rep.Ignoradas, name+" (vazia)")
			continue
		}
		cab, colOf, desconhecidas := detectarCabecalho(rows)
		if cab < 0 {
			rep.Ignoradas = append(rep.Ignoradas, name+" (sem cabeçalho de viagens)")
			continue
		}
		base := &SheetReport{Aba: name, LinhaCab: cab + 1, Ignoradas: desconhecidas}
		for _, fl := range domain.Fields {
			if _, ok := colOf[fl.Key]; !ok && !fl.Formula {
				base.SemColunas = append(base.SemColunas, fl.Header)
			}
		}
		trips := lerLinhas(rows, cab, colOf, base)

		// Agrupa por competência: a do nome da aba, ou a da data de cada linha.
		grupos := map[store.Comp][]*domain.Trip{}
		if mes := domain.MonthFromName(name); mes != 0 {
			anoAba := ano
			if anoAba == 0 {
				if anoAba = anoDasDatas(trips); anoAba == 0 {
					anoAba = domain.Now().Year()
				}
			}
			grupos[store.Comp{Ano: anoAba, Mes: mes}] = trips
		} else {
			base.PorData = true
			for _, t := range trips {
				c, ok := compDaLinha(t)
				if !ok {
					base.SemData++
					continue
				}
				grupos[c] = append(grupos[c], t)
			}
		}
		comps := make([]store.Comp, 0, len(grupos))
		for c := range grupos {
			comps = append(comps, c)
		}
		sort.Slice(comps, func(i, j int) bool { return comps[i].Before(comps[j]) })
		if len(comps) == 0 {
			base.Recusada = "nenhuma linha tem data para definir o mês (Previsão de Início, NF-e, início, previsão de entrega ou chegada)"
			rep.Abas = append(rep.Abas, *base)
			continue
		}
		for i, c := range comps {
			sr := base
			if i > 0 {
				sr = &SheetReport{Aba: name, PorData: true, LinhaCab: base.LinhaCab}
			}
			sr.Comp = c
			sr.Linhas = len(grupos[c])
			if i == 0 {
				sr.Linhas += base.Vazias + base.SemData
			}
			// Sem as colunas de semana, calcula pela menor data da AE (como no CSV).
			if _, ok := colOf["semanaEmbarque"]; !ok {
				domain.ApplySemanaByAe(grupos[c], "previsaoInicio", "semanaEmbarque")
				sr.SemanasCalc = true
			}
			if _, ok := colOf["semanaEntrega"]; !ok {
				domain.ApplySemanaByAe(grupos[c], "previsaoEntrega", "semanaEntrega")
				sr.SemanasCalc = true
			}
			abas = append(abas, abaLida{rep: sr, trips: grupos[c]})
		}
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
		existentes := map[store.Comp]int{}
		for _, a := range abas {
			c := a.rep.Comp
			n, ok := existentes[c]
			if !ok {
				ts, err := s.Trips(ctx, c)
				if err != nil {
					return nil, err
				}
				n = len(ts)
				existentes[c] = n
			}
			if n > 0 {
				switch modo {
				case ModoSubstituir:
					a.rep.Aviso = fmt.Sprintf("substituiria os %d documento(s) que a competência já tem", n)
				case ModoAcrescentar:
					a.rep.Aviso = fmt.Sprintf("entraria depois dos %d documento(s) que a competência já tem", n)
				default:
					a.rep.Aviso = fmt.Sprintf("não seria gravada: a competência já tem %d documento(s) (escolha substituir ou acrescentar)", n)
				}
			}
			a.rep.Importadas = len(a.trips)
			rep.Abas = append(rep.Abas, *a.rep)
		}
		rep.Calculos = countCalcs(calcRows)
		return rep, nil
	}

	err = s.Write(ctx, actor, func(tx *store.Tx) error {
		// A decisão sobre a competência que já tem dados é tomada uma vez,
		// antes de qualquer gravação nela (várias abas podem cair no mesmo mês).
		decidida := map[store.Comp]string{}
		preservadas := map[store.Comp]store.NotasPreservadas{}
		for _, a := range abas {
			c := a.rep.Comp
			motivo, ok := decidida[c]
			if !ok {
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
						motivo = fmt.Sprintf("a competência já tem %d documento(s) no banco", len(existentes))
					}
				}
				decidida[c] = motivo
			}
			if motivo != "" {
				a.rep.Recusada = motivo
				continue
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
		// Unidade, chave e CTe do frete não vêm na planilha: voltam das notas
		// de mesmo documento e número que a competência tinha.
		for c, p := range preservadas {
			if err := tx.RestaurarNotas(c, p); err != nil {
				return err
			}
		}
		rep.PesoSemNota = tx.FiscalSemNota()
		for _, a := range abas {
			rep.Abas = append(rep.Abas, *a.rep)
		}
		n, err := importarCalculos(tx, calcRows, ano)
		rep.Calculos = n
		if err != nil {
			return err
		}
		anoTxt := "automático"
		if ano != 0 {
			anoTxt = strconv.Itoa(ano)
		}
		return tx.Audit(store.AuditEntry{Acao: "importar_planilha", Detalhe: fmt.Sprintf("%s (ano %s): %d aba(s)/mês(es), %d cálculo(s)", nomeArquivo, anoTxt, len(abas), n)})
	})
	if err != nil {
		return nil, err
	}
	return rep, nil
}

// mapearColunas: em que coluna da linha está cada campo do sistema.
func mapearColunas(row []string) map[string]int {
	head := map[string]int{}
	for i, h := range row {
		if k := chaveColuna(h); k != "" {
			if _, ok := head[k]; !ok {
				head[k] = i
			}
		}
	}
	colOf := map[string]int{}
	for _, fl := range domain.Fields {
		for _, nome := range append([]string{fl.Header}, aliases[fl.Key]...) {
			if i, ok := head[chaveColuna(nome)]; ok {
				colOf[fl.Key] = i
				break
			}
		}
	}
	return colOf
}

// detectarCabecalho procura, nas primeiras linhas, a que mais tem nomes de
// coluna do sistema. Precisa reconhecer pelo menos três, entre elas
// Documento ou Aut. de embarque; senão a aba não é de viagens (-1).
// Devolve também os cabeçalhos que não correspondem a nenhuma coluna.
func detectarCabecalho(rows [][]string) (int, map[string]int, []string) {
	cab, melhor := -1, map[string]int{}
	for i := 0; i < len(rows) && i < maxLinhasCabecalho; i++ {
		if cols := mapearColunas(rows[i]); len(cols) > len(melhor) {
			cab, melhor = i, cols
		}
	}
	_, doc := melhor["documento"]
	_, ae := melhor["autEmbarque"]
	if cab < 0 || len(melhor) < 3 || (!doc && !ae) {
		return -1, nil, nil
	}
	usadas := map[int]bool{}
	for _, i := range melhor {
		usadas[i] = true
	}
	var desconhecidas []string
	for i, h := range rows[cab] {
		if h = strings.TrimSpace(h); h != "" && !usadas[i] && len(desconhecidas) < 30 {
			desconhecidas = append(desconhecidas, h)
		}
	}
	return cab, melhor, desconhecidas
}

// compDaLinha: competência pela primeira data válida de datasRoteamento
// (datas fora de 2000–2100, como o 01/01/1900 do Excel, são puladas).
func compDaLinha(t *domain.Trip) (store.Comp, bool) {
	for _, k := range datasRoteamento {
		if d := t.Get(k).T; d != nil {
			l := d.In(domain.Loc)
			if c := (store.Comp{Ano: l.Year(), Mes: int(l.Month())}); c.Valid() {
				return c, true
			}
		}
	}
	return store.Comp{}, false
}

// anoDasDatas: o ano mais frequente nas datas das linhas (0 se não há datas).
func anoDasDatas(trips []*domain.Trip) int {
	cont := map[int]int{}
	for _, t := range trips {
		if c, ok := compDaLinha(t); ok {
			cont[c.Ano]++
		}
	}
	melhor, n := 0, 0
	for a, k := range cont {
		if k > n || (k == n && a > melhor) {
			melhor, n = a, k
		}
	}
	return melhor
}

// lerLinhas converte as linhas abaixo do cabeçalho em viagens.
func lerLinhas(rows [][]string, cab int, colOf map[string]int, sr *SheetReport) []*domain.Trip {
	var trips []*domain.Trip
	for r := cab + 1; r < len(rows); r++ {
		row := rows[r]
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
// "Mês" no ano da pasta (com ano = 0, o ano da data do cálculo), e o
// cálculo é ligado ao documento quando existe.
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
		anoCalc := ano
		if anoCalc == 0 {
			anoCalc = em.T.In(domain.Loc).Year()
		}
		peso, _ := numberValue(get(4))
		solic, _ := numberValue(get(7))
		rsSolic, _ := numberValue(get(8))
		c := &store.Calc{CriadoEm: *em.T, Comp: store.Comp{Ano: anoCalc, Mes: mes}, MesNome: domain.MonthName(mes),
			Cliente: get(2), Documento: get(3), Peso: peso, ValorSolicitado: solic, RsTonSolicitado: rsSolic, Usuario: "planilha"}
		if v, ok := numberValue(get(5)); ok {
			c.ValorDescarga = &v
		}
		if v, ok := numberValue(get(6)); ok {
			c.RsTon = &v
		}
		var id int64
		_ = tx.QueryRowContext(context.Background(), "SELECT id FROM viagens WHERE ano = ? AND mes = ? AND documento_chave = ? ORDER BY ordem LIMIT 1",
			anoCalc, mes, domain.NormalizeDocumentKey(c.Documento)).Scan(&id)
		c.ViagemID = id
		if err := tx.InsertCalc(c); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

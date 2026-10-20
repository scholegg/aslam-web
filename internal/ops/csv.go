package ops

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"aslam/internal/domain"
	"aslam/internal/store"

	"golang.org/x/text/encoding/charmap"
)

// ─────────────────────────────────────────────────────────────
//  LEITURA DO CSV (ReadCsvText / ReadCsvRows / BuildHeaderIndex)
// ─────────────────────────────────────────────────────────────

// bom: marca de ordem de bytes UTF-8 que o Excel grava no início do CSV.
var bom = string(rune(0xFEFF))

// RouteDateHeader: a data que define o mês da importação.
const RouteDateHeader = "Previsão início(BRA)"

// RequiredCSVHeaders são as colunas obrigatórias do CSV de acompanhamento.
var RequiredCSVHeaders = []string{
	"Cidade origem", "Aut. de embarque", "Situação", "Situação tempo entrega/tratativa",
	"Documento", "Destinatário", "Cidade destinatário", "Motorista 1", "Placa veículo",
	"Placa carreta", "Transportadora", RouteDateHeader, "Inicio da primeira viagem(BRA)",
	"Previsão entrega (BRA)", "Chegada no cliente (BRA)", "Saída do cliente(BRA)",
}

// CSVFile é o CSV já lido e com o índice de cabeçalhos.
type CSVFile struct {
	Rows   [][]string // Rows[0] é o cabeçalho
	header map[string]int
}

// decodeCSV: UTF-8 (com ou sem BOM) quando os bytes são UTF-8 válido;
// senão Windows-1252, como as exportações ANSI (B13).
func decodeCSV(b []byte) string {
	if utf8.Valid(b) {
		return strings.TrimPrefix(string(b), bom)
	}
	out, err := charmap.Windows1252.NewDecoder().Bytes(b)
	if err != nil {
		return string(b)
	}
	return string(out)
}

// Limites do CSV: a exportação real tem algumas dezenas de colunas e
// campos curtos. Sem teto, 20 MB de ";" viravam 20 milhões de strings
// (mais de 1 GB de memória) antes mesmo de conferir o cabeçalho.
const (
	maxCSVColunas = 300
	maxCSVCampo   = 8 << 10 // bytes por campo
	maxCSVLinhas  = 200_000
	maxCSVCelulas = 3_000_000 // no arquivo todo
)

// parseCSVRows replica o parser do C#: separador ";", aspas com escape "",
// CR/LF/CRLF, linha "sep=" ignorada. Percorre os bytes (os separadores são
// ASCII e nunca aparecem dentro de um caractere UTF-8 de vários bytes).
func parseCSVRows(text string) ([][]string, error) {
	var rows [][]string
	var values []string
	var cur strings.Builder
	inQuotes := false
	hasAny := false
	celulas := 0
	var errLimite error

	flush := func() {
		if hasAny || cur.Len() > 0 || len(values) > 0 {
			values = append(values, cur.String())
			if len(rows) == 0 && len(values) > 0 {
				values[0] = strings.TrimPrefix(values[0], bom)
			}
			if !(len(values) == 1 && strings.HasPrefix(strings.ToLower(strings.TrimSpace(values[0])), "sep=")) {
				rows = append(rows, values)
				if len(rows) > maxCSVLinhas {
					errLimite = Userf("CSV com mais de %d linhas: divida o arquivo.", maxCSVLinhas)
				}
			}
		}
		values = nil
		cur.Reset()
		hasAny = false
	}

	for i := 0; i < len(text) && errLimite == nil; i++ {
		c := text[i]
		if c == '"' {
			hasAny = true
			if inQuotes && i+1 < len(text) && text[i+1] == '"' {
				cur.WriteByte('"')
				i++
			} else {
				inQuotes = !inQuotes
			}
			continue
		}
		if c == ';' && !inQuotes {
			values = append(values, cur.String())
			cur.Reset()
			hasAny = true
			if celulas++; celulas > maxCSVCelulas {
				errLimite = Userf("CSV grande demais (mais de %d células): divida o arquivo.", maxCSVCelulas)
			}
			if len(values) > maxCSVColunas {
				errLimite = Userf("CSV inválido: linha %d com mais de %d colunas.", len(rows)+1, maxCSVColunas)
			}
			continue
		}
		if (c == '\r' || c == '\n') && !inQuotes {
			if c == '\r' && i+1 < len(text) && text[i+1] == '\n' {
				i++
			}
			flush()
			continue
		}
		cur.WriteByte(c)
		hasAny = true
		if cur.Len() > maxCSVCampo {
			errLimite = Userf("CSV inválido: linha %d tem um campo com mais de %d KB.", len(rows)+1, maxCSVCampo>>10)
		}
	}
	if errLimite != nil {
		return nil, errLimite
	}
	flush()
	if errLimite != nil {
		return nil, errLimite
	}
	return rows, nil
}

// LoadCSV lê o arquivo e valida as colunas obrigatórias.
func LoadCSV(b []byte) (*CSVFile, error) {
	rows, err := parseCSVRows(decodeCSV(b))
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, Userf("CSV vazio.")
	}
	f := &CSVFile{Rows: rows, header: map[string]int{}}
	for i, h := range rows[0] {
		n := domain.NormalizeHeader(h)
		if n == "" {
			continue
		}
		if _, ok := f.header[n]; !ok {
			f.header[n] = i
		}
	}
	var missing []string
	for _, h := range RequiredCSVHeaders {
		if _, ok := f.header[domain.NormalizeHeader(h)]; !ok {
			missing = append(missing, h)
		}
	}
	if len(missing) > 0 {
		return nil, Userf("CSV inválido. Faltam as colunas obrigatórias: %s", strings.Join(missing, ", "))
	}
	return f, nil
}

func cleanCSV(v string) string {
	c := strings.TrimSpace(v)
	if c == "..." {
		return ""
	}
	return c
}

func (f *CSVFile) value(row []string, header string) string {
	i, ok := f.header[domain.NormalizeHeader(header)]
	if !ok || i < 0 || i >= len(row) {
		return ""
	}
	return row[i]
}

// optional: a coluna só conta se existir no CSV (evita apagar dado manual).
func (f *CSVFile) optional(row []string, headers ...string) (string, bool) {
	for _, h := range headers {
		i, ok := f.header[domain.NormalizeHeader(h)]
		if !ok {
			continue
		}
		if i >= 0 && i < len(row) {
			return row[i], true
		}
		return "", true
	}
	return "", false
}

func isCSVRowBlank(row []string) bool {
	for _, c := range row {
		if strings.TrimSpace(c) != "" && strings.TrimSpace(c) != "..." {
			return false
		}
	}
	return true
}

// routeDate: "Previsão início(BRA)" define a competência.
func (f *CSVFile) routeDate(row []string) (time.Time, bool) {
	v := cleanCSV(f.value(row, RouteDateHeader))
	if v == "" {
		return time.Time{}, false
	}
	return domain.ParseDateToken(v)
}

// mapRow replica MapCsvRowToProjectFields.
func (f *CSVFile) mapRow(row []string) map[string]string {
	m := map[string]string{
		"cidadeOrigem":                  cleanCSV(f.value(row, "Cidade origem")),
		"autEmbarque":                   cleanCSV(f.value(row, "Aut. de embarque")),
		"situacao":                      cleanCSV(f.value(row, "Situação")),
		"situacaoTempoEntregaTratativa": cleanCSV(f.value(row, "Situação tempo entrega/tratativa")),
		"documento":                     cleanCSV(f.value(row, "Documento")),
		"destinatario":                  cleanCSV(f.value(row, "Destinatário")),
		"cidadeDestinatario":            cleanCSV(f.value(row, "Cidade destinatário")),
		"motorista":                     cleanCSV(f.value(row, "Motorista 1")),
		"placaVeiculo":                  cleanCSV(f.value(row, "Placa veículo")),
		"placaCarreta":                  cleanCSV(f.value(row, "Placa carreta")),
		"transportadora":                cleanCSV(f.value(row, "Transportadora")),
		"previsaoInicio":                cleanCSV(f.value(row, RouteDateHeader)),
		"inicioViagem":                  cleanCSV(f.value(row, "Inicio da primeira viagem(BRA)")),
		"previsaoEntrega":               cleanCSV(f.value(row, "Previsão entrega (BRA)")),
		"chegadaCliente":                cleanCSV(f.value(row, "Chegada no cliente (BRA)")),
		"saidaCliente":                  cleanCSV(f.value(row, "Saída do cliente(BRA)")),
	}
	opt := func(key string, headers ...string) {
		if v, ok := f.optional(row, headers...); ok {
			m[key] = cleanCSV(v)
		}
	}
	opt("estadoDestinatario", "Estado destinatário", "Estado Destinatario", "UF")
	opt("gastosDescargas", "Gastos c/ Descargas", "Gastos Descargas", "Gastos de Descargas")
	opt("local", "Local")
	opt("areaResponsavel", "Área Responsável", "Área Responsável Diárias", "Area Responsavel", "Area Responsavel Diarias")
	opt("placaCarreta", "Placa carreta")
	opt("motivo", "Motivo")
	opt("mesCompetencia", "Mês de Competência", "Mes de Competencia", "Mês Competência", "Mes Competencia")
	return m
}

// ─────────────────────────────────────────────────────────────
//  PRÉVIA: meses disponíveis pela Previsão de Início
// ─────────────────────────────────────────────────────────────

// PreviewMonth é uma opção do seletor de mês da importação.
type PreviewMonth struct {
	Comp      store.Comp
	Label     string
	StartDate string
	EndDate   string
	Count     int
}

// Preview é o resumo do CSV antes de importar.
type Preview struct {
	Months      []PreviewMonth
	InvalidRows int
	TotalRows   int
}

// PreviewCSV replica PreviewCsvMonths.
func PreviewCSV(f *CSVFile) Preview {
	counts := map[store.Comp]int{}
	p := Preview{TotalRows: len(f.Rows) - 1}
	for _, row := range f.Rows[1:] {
		if isCSVRowBlank(row) {
			continue
		}
		d, ok := f.routeDate(row)
		if !ok {
			p.InvalidRows++
			continue
		}
		counts[store.CompOf(d)]++
	}
	comps := make([]store.Comp, 0, len(counts))
	for c := range counts {
		comps = append(comps, c)
	}
	sort.Slice(comps, func(i, j int) bool { return comps[i].Before(comps[j]) })
	for _, c := range comps {
		first := time.Date(c.Ano, time.Month(c.Mes), 1, 0, 0, 0, 0, domain.Loc)
		last := first.AddDate(0, 1, -1)
		p.Months = append(p.Months, PreviewMonth{
			Comp: c, Label: c.Label(), Count: counts[c],
			StartDate: first.Format("02/01/2006"), EndDate: last.Format("02/01/2006"),
		})
	}
	return p
}

// ─────────────────────────────────────────────────────────────
//  IMPORTAÇÃO
// ─────────────────────────────────────────────────────────────

// CSVResult é o resumo da importação (mesmos campos da resposta do C#).
type CSVResult struct {
	Comp                    store.Comp
	Eligible                int
	Imported                int
	Updated                 int
	Processed               int
	Skipped                 int
	SkippedBlank            int
	SkippedInvalidDate      int
	SkippedDifferentMonth   int
	SkippedMissingDocument  int
	SkippedAlreadyClosed    int
	DuplicateDocumentsInCsv int
	TotalCsvRows            int
	ValidRouteDateRows      int
	SelectedMonthRows       int
}

type csvItem struct {
	docKey string
	fields map[string]string
}

// valueFromCSV converte um texto do CSV para o tipo da coluna
// (GetExcelValueFromToken). Data ou número inválido aborta a importação.
func valueFromCSV(f domain.Field, raw string) (domain.Value, error) {
	v := domain.Value{Kind: f.Kind}
	if domain.IsBlank(raw) {
		return v, nil
	}
	switch f.Kind {
	case domain.KText:
		v.S = strings.TrimSpace(raw)
	case domain.KDate, domain.KDateTime:
		t, ok := domain.ParseDateToken(raw)
		if !ok {
			return v, Userf("Data inválida para o campo %s: %s", f.Header, raw)
		}
		v.T = &t
	case domain.KNumber:
		n, ok := domain.ParseNumberCS(raw)
		if !ok {
			return v, Userf("Número inválido para o campo %s: %s", f.Header, raw)
		}
		v.N = &n
	case domain.KInt:
		n, ok := domain.ParseNumberCS(raw)
		if !ok {
			return v, Userf("Número inválido para o campo %s: %s", f.Header, raw)
		}
		i := int(n)
		v.I = &i
	}
	return v, nil
}

// ImportCSV replica ImportCsvFile: importa as linhas cuja Previsão de
// Início cai na competência escolhida. Tudo numa transação: ou a
// importação inteira entra, ou nada muda.
func ImportCSV(ctx context.Context, s *store.Store, actor store.Actor, f *CSVFile, comp store.Comp, fileName string) (*CSVResult, error) {
	if !comp.Valid() {
		return nil, Userf("Mês inválido para importação.")
	}
	r := &CSVResult{Comp: comp, TotalCsvRows: len(f.Rows) - 1}

	var items []csvItem
	seen := map[string]bool{}
	for _, row := range f.Rows[1:] {
		if isCSVRowBlank(row) {
			r.Skipped++
			r.SkippedBlank++
			continue
		}
		d, ok := f.routeDate(row)
		if !ok {
			r.Skipped++
			r.SkippedInvalidDate++
			continue
		}
		r.ValidRouteDateRows++
		if store.CompOf(d) != comp {
			r.Skipped++
			r.SkippedDifferentMonth++
			continue
		}
		doc := cleanCSV(f.value(row, "Documento"))
		key := domain.NormalizeDocumentKey(doc)
		if key == "" {
			r.Skipped++
			r.SkippedMissingDocument++
			continue
		}
		if seen[key] {
			r.DuplicateDocumentsInCsv++
		}
		seen[key] = true
		items = append(items, csvItem{docKey: key, fields: f.mapRow(row)})
	}
	r.Eligible = len(items)
	r.SelectedMonthRows = len(items)

	err := s.Write(ctx, actor, func(tx *store.Tx) error {
		if err := tx.EnsureComp(comp); err != nil {
			return err
		}
		existing, err := tx.TripsForUpdate(comp)
		if err != nil {
			return err
		}
		byDoc := map[string]*domain.Trip{}
		for _, t := range existing {
			k := domain.NormalizeDocumentKey(t.Documento)
			if k != "" && byDoc[k] == nil {
				byDoc[k] = t
			}
		}

		// ── Atualização de linhas existentes ──
		// As regras comparam com o valor ORIGINAL da linha (o bloco lido do
		// Excel); duas linhas do CSV para o mesmo documento: vence a última.
		after := map[int64]*domain.Trip{}
		var newItems []csvItem
		for _, it := range items {
			orig := byDoc[it.docKey]
			if orig == nil {
				newItems = append(newItems, it)
				continue
			}
			a := after[orig.ID]
			if a == nil {
				a = orig.Clone()
				after[orig.ID] = a
			}
			// Início da Viagem: só preenche vazio, ANTES da preservação.
			if err := fillDateIfEmpty(orig, a, it.fields, "inicioViagem"); err != nil {
				return err
			}
			// Saída preenchida = viagem encerrada: linha preservada.
			if orig.SaidaCliente != nil {
				r.SkippedAlreadyClosed++
				continue
			}
			r.Updated++
			for _, k := range []string{"situacao", "situacaoTempoEntregaTratativa"} {
				csv := strings.TrimSpace(it.fields[k])
				if csv != "" && csv != strings.TrimSpace(orig.Get(k).S) {
					_ = a.Set(k, domain.Value{Kind: domain.KText, S: csv})
				}
			}
			for _, k := range []string{"chegadaCliente", "saidaCliente"} {
				if err := fillDateIfEmpty(orig, a, it.fields, k); err != nil {
					return err
				}
			}
		}
		for _, orig := range existing {
			if a := after[orig.ID]; a != nil {
				if _, err := tx.UpdateTrip(orig, a, "importar_csv"); err != nil {
					return err
				}
			}
		}
		r.Skipped += r.SkippedAlreadyClosed

		// ── Linhas novas: nascem com Revisada = 0 ──
		ordem, err := tx.NextOrdem(comp)
		if err != nil {
			return err
		}
		for _, it := range newItems {
			t := &domain.Trip{Ano: comp.Ano, Mes: comp.Mes, Ordem: ordem}
			ordem++
			for _, fld := range domain.StoredFields {
				raw, ok := it.fields[fld.Key]
				if !ok {
					continue
				}
				v, err := valueFromCSV(fld, raw)
				if err != nil {
					return err
				}
				_ = t.Set(fld.Key, v)
			}
			t.Revisada = domain.IntPtr(0)
			if err := tx.InsertTrip(t, "importar_csv"); err != nil {
				return err
			}
		}
		r.Imported = len(newItems)
		r.Processed = r.Imported + r.Updated

		if r.Processed+r.SkippedAlreadyClosed != r.Eligible {
			return Userf("Importação incompleta. Linhas elegíveis: %d; linhas processadas: %d; linhas preservadas: %d. Nenhum registro deve ser descartado silenciosamente.",
				r.Eligible, r.Processed, r.SkippedAlreadyClosed)
		}

		// ── Pós-importação: padrões de negócio e semanas, na aba inteira ──
		if err := applyImportDefaults(tx, s, comp); err != nil {
			return err
		}
		if err := tx.RefreshWeeks(comp); err != nil {
			return err
		}
		return tx.Audit(store.AuditEntry{Acao: "importar_csv", Comp: comp, Detalhe: fmt.Sprintf(
			"%s: %d linha(s) no CSV, %d do mês, %d nova(s), %d atualizada(s), %d ignorada(s)",
			fileName, r.TotalCsvRows, r.SelectedMonthRows, r.Imported, r.Updated, r.Skipped)})
	})
	if err != nil {
		return nil, err
	}
	return r, nil
}

func fillDateIfEmpty(orig, a *domain.Trip, fields map[string]string, key string) error {
	if orig.Get(key).T != nil {
		return nil
	}
	raw := strings.TrimSpace(fields[key])
	if raw == "" {
		return nil
	}
	t, ok := domain.ParseDateToken(raw)
	if !ok {
		return Userf("Data inválida no CSV para o campo %s: %s", key, raw)
	}
	return a.Set(key, domain.Value{Kind: domain.KDateTime, T: &t})
}

// applyImportDefaults replica ApplyImportBusinessDefaults:
//   - Motivo Diárias vazio: "Não gerou diárias" quando Valor Autorizado é
//     "Sem diárias", senão "Ag. Descarga";
//   - com Saída preenchida: Local vazio -> "CLIENTE"; Área Responsável vazia
//     -> "LOGÍSTICA" ("Sem diárias") ou "COMERCIAL".
func applyImportDefaults(tx *store.Tx, s *store.Store, comp store.Comp) error {
	trips, err := tx.TripsForUpdate(comp)
	if err != nil {
		return err
	}
	for _, t := range trips {
		domain.ComputeFormulas(t, s.Params)
		a := t.Clone()
		semDiarias := t.SemDiarias
		if domain.IsBlank(t.Motivo) {
			if semDiarias {
				a.Motivo = "Não gerou diárias"
			} else {
				a.Motivo = "Ag. Descarga"
			}
		}
		if t.SaidaCliente != nil {
			if domain.IsBlank(t.Local) {
				a.Local = "CLIENTE"
			}
			if domain.IsBlank(t.AreaResponsavel) {
				if semDiarias {
					a.AreaResponsavel = "LOGÍSTICA"
				} else {
					a.AreaResponsavel = "COMERCIAL"
				}
			}
		}
		if _, err := tx.UpdateTrip(t, a, "importar_csv"); err != nil {
			return err
		}
	}
	return nil
}

// Message: texto do aviso, igual ao do painel antigo.
func (r *CSVResult) Message() string {
	return fmt.Sprintf("CSV importado em %s. Total CSV: %d. Mês selecionado por Previsão de Início: %d. Novos: %d. Atualizados: %d. Ignorados: %d.",
		r.Comp.Label(), r.TotalCsvRows, r.SelectedMonthRows, r.Imported, r.Updated, r.Skipped)
}

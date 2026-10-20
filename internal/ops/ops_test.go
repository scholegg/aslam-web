package ops

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aslam/internal/domain"
	"aslam/internal/store"
)

func openTestStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "teste.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

const csvHeader = "Cidade origem;Aut. de embarque;Situação;Situação tempo entrega/tratativa;Documento;Destinatário;Cidade destinatário;Motorista 1;Placa veículo;Placa carreta;Transportadora;Previsão início(BRA);Inicio da primeira viagem(BRA);Previsão entrega (BRA);Chegada no cliente (BRA);Saída do cliente(BRA);UF"

func csvLine(fields ...string) string { return strings.Join(fields, ";") }

func TestImportCSVAndUpdate(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	actor := store.Actor{Nome: "teste"}

	csv1 := strings.Join([]string{
		csvHeader,
		csvLine("SINOP", "AE1", "EM VIAGEM", "NO PRAZO", "88607", "CLIENTE A", "CUIABÁ", "JOÃO", "ABC1D23", "XYZ9876", "TRANSP", "15/06/2026 08:00", "15/06/2026 09:00", "18/06/2026 10:00", "", "", "MT"),
		csvLine("SINOP", "AE1", "EM VIAGEM", "", "88608", "CLIENTE B", "CUIABÁ", "JOÃO", "ABC1D23", "", "TRANSP", "16/06/2026 08:00", "", "17/06/2026 10:00", "", "", "MT"),
		csvLine("SINOP", "AE2", "ENTREGUE", "", "90000", "CLIENTE C", "SORRISO", "ANA", "DEF2G34", "", "TRANSP", "02/07/2026 08:00", "", "", "", "", "MT"),
		";;;;;;;;;;;;;;;;",
	}, "\r\n")

	f, err := LoadCSV([]byte(bom + csv1))
	if err != nil {
		t.Fatal(err)
	}
	p := PreviewCSV(f)
	if len(p.Months) != 2 || p.Months[0].Comp != (store.Comp{Ano: 2026, Mes: 6}) || p.Months[0].Count != 2 {
		t.Fatalf("prévia: %+v", p)
	}

	jun := store.Comp{Ano: 2026, Mes: 6}
	r, err := ImportCSV(ctx, s, actor, f, jun, "a.csv")
	if err != nil {
		t.Fatal(err)
	}
	if r.Imported != 2 || r.Updated != 0 || r.SkippedDifferentMonth != 1 || r.SkippedBlank != 1 {
		t.Fatalf("resultado 1: %+v", r)
	}

	trips, _ := s.Trips(ctx, jun)
	if len(trips) != 2 {
		t.Fatalf("linhas: %d", len(trips))
	}
	a := trips[0]
	if a.Revisada == nil || *a.Revisada != 0 || a.EstadoDestinatario != "MT" {
		t.Errorf("linha nova: revisada=%v uf=%q", a.Revisada, a.EstadoDestinatario)
	}
	// Semana pela MENOR Previsão de Início da AE (15/06 -> S25) nas duas.
	if *trips[0].SemanaEmbarque != 25 || *trips[1].SemanaEmbarque != 25 || *trips[1].SemanaEntrega != 25 {
		t.Errorf("semanas: %v %v %v", *trips[0].SemanaEmbarque, *trips[1].SemanaEmbarque, *trips[1].SemanaEntrega)
	}
	if a.Motivo != "Ag. Descarga" && a.Motivo != "Não gerou diárias" {
		t.Errorf("motivo padrão: %q", a.Motivo)
	}
	if a.Motivo != "Não gerou diárias" {
		t.Errorf("sem chegada = sem diárias: %q", a.Motivo)
	}

	// Segunda importação: atualiza situação e preenche chegada/saída vazias;
	// a linha com saída já preenchida fica preservada na terceira.
	csv2 := strings.Join([]string{
		csvHeader,
		csvLine("SINOP", "AE1", "ENTREGUE", "ATRASADA", "88607", "CLIENTE A", "CUIABÁ", "JOÃO", "ABC1D23", "", "TRANSP", "15/06/2026 08:00", "", "18/06/2026 10:00", "18/06/2026 11:00", "21/06/2026 11:00", "MT"),
	}, "\n")
	f2, _ := LoadCSV([]byte(csv2))
	r2, err := ImportCSV(ctx, s, actor, f2, jun, "b.csv")
	if err != nil {
		t.Fatal(err)
	}
	if r2.Updated != 1 || r2.Imported != 0 {
		t.Fatalf("resultado 2: %+v", r2)
	}
	trips, _ = s.Trips(ctx, jun)
	a = trips[0]
	if a.Situacao != "ENTREGUE" || a.SaidaCliente == nil || a.Local != "CLIENTE" || a.AreaResponsavel != "LOGÍSTICA" {
		t.Errorf("atualização: sit=%q saida=%v local=%q area=%q", a.Situacao, a.SaidaCliente, a.Local, a.AreaResponsavel)
	}

	csv3 := strings.Join([]string{csvHeader,
		csvLine("SINOP", "AE1", "EM VIAGEM", "NO PRAZO", "88607", "X", "X", "X", "X", "", "X", "15/06/2026 08:00", "", "", "", "", "MT")}, "\n")
	f3, _ := LoadCSV([]byte(csv3))
	r3, err := ImportCSV(ctx, s, actor, f3, jun, "c.csv")
	if err != nil {
		t.Fatal(err)
	}
	if r3.SkippedAlreadyClosed != 1 || r3.Updated != 0 || r3.Skipped != 1 {
		t.Fatalf("preservação: %+v", r3)
	}

	// Edição pelo painel: só campos permitidos, sem negativo, revisada 0/1.
	b := trips[1]
	if _, err := UpdateTrip(ctx, s, actor, UpdateRequest{ID: b.ID, Fields: map[string]string{"documento": "1"}}); err == nil {
		t.Error("documento não é editável")
	}
	if _, err := UpdateTrip(ctx, s, actor, UpdateRequest{ID: b.ID, Fields: map[string]string{"gastosDescargas": "-1"}}); err == nil {
		t.Error("negativo recusado")
	}
	up, err := UpdateTrip(ctx, s, actor, UpdateRequest{ID: b.ID, KeepSheet: true,
		Fields:   map[string]string{"previsaoEntrega": "2026-06-30T10:00:00", "revisada": "1", "casoDevolucao": "7"},
		Expected: map[string]string{"revisada": "0"}})
	if err != nil {
		t.Fatal(err)
	}
	if *up.Revisada != 1 || *up.CasoDevolucao != 3 || up.Mes != 6 || *up.SemanaEntrega != 25 {
		t.Errorf("update: rev=%v caso=%v mes=%d sem=%v", *up.Revisada, *up.CasoDevolucao, up.Mes, *up.SemanaEntrega)
	}
	// Conflito: o valor esperado não bate mais.
	_, err = UpdateTrip(ctx, s, actor, UpdateRequest{ID: b.ID, Fields: map[string]string{"revisada": "0"}, Expected: map[string]string{"revisada": "0"}})
	if _, ok := err.(*ConflictError); !ok {
		t.Errorf("conflito esperado, veio %v", err)
	}

	// Calculadora: sem peso não grava.
	if _, err := SaveDischargeCalc(ctx, s, actor, b.ID, "250,00", "x"); err == nil {
		t.Error("sem peso deveria recusar")
	}
	// Com peso e Valor Descarga: grava a diferença e a Obs. Valor Descarga.
	peso, valor := 25000.0, 1000.0
	if err := s.Write(ctx, actor, func(tx *store.Tx) error {
		antes, err := tx.TripForUpdate(b.ID)
		if err != nil {
			return err
		}
		depois := antes.Clone()
		depois.Peso, depois.GastosDescargas = &peso, &valor
		_, err = tx.UpdateTrip(antes, depois, "teste")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	res, err := SaveDischargeCalc(ctx, s, actor, b.ID, "1.100,00", "  cliente aceitou a diferença  ")
	if err != nil {
		t.Fatal(err)
	}
	gravada, _ := s.Trip(ctx, b.ID)
	if res.ValorDifDescarga == nil || *res.ValorDifDescarga != 100 || gravada.ObsValorDescarga != "cliente aceitou a diferença" {
		t.Errorf("cálculo: dif=%v obs=%q", res.ValorDifDescarga, gravada.ObsValorDescarga)
	}
	if _, err := SaveDischargeCalc(ctx, s, actor, b.ID, "1.100,00", strings.Repeat("a", MaxObsValorDescarga+1)); err == nil {
		t.Error("observação longa demais deveria recusar")
	}
	if gravada, _ = s.Trip(ctx, b.ID); gravada.ObsValorDescarga != "cliente aceitou a diferença" {
		t.Errorf("recusa não pode alterar a observação: %q", gravada.ObsValorDescarga)
	}

	entries, total, _ := s.AuditLog(ctx, store.AuditFilter{Limit: 500})
	if total == 0 || len(entries) == 0 {
		t.Error("auditoria vazia")
	}
	_ = time.Now
	_ = domain.Now
}

// CSV hostil: muitas colunas, campo enorme ou células demais são recusados
// cedo, sem montar milhões de strings.
func TestCSVLimites(t *testing.T) {
	casos := map[string]string{
		"colunas": strings.Repeat(";", maxCSVColunas+5) + "\r\n",
		"campo":   "a;" + strings.Repeat("x", maxCSVCampo+1) + "\r\n",
		"celulas": strings.Repeat(strings.Repeat(";", 250)+"\r\n", maxCSVCelulas/250+2),
	}
	for nome, txt := range casos {
		if _, err := parseCSVRows(txt); err == nil || !IsUserError(err) {
			t.Errorf("%s: %v", nome, err)
		}
	}
	rows, err := parseCSVRows("a;\"b;\"\"c\"\"\";ç\r\nd;e;f")
	if err != nil || len(rows) != 2 || rows[0][1] != `b;"c"` || rows[0][2] != "ç" || rows[1][2] != "f" {
		t.Errorf("CSV normal: %q %v", rows, err)
	}
}

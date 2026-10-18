package planilha

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"aslam/internal/domain"
	"aslam/internal/store"

	"github.com/xuri/excelize/v2"
)

// Planilha "parecida": título acima do cabeçalho, poucas colunas fora de
// ordem, nomes do CSV, coluna estranha, aba sem nome de mês e aba de resumo.
func planilhaFlexivel(t *testing.T) *bytes.Buffer {
	t.Helper()
	f := excelize.NewFile()
	defer f.Close()
	set := func(aba, cel string, v any) {
		if err := f.SetCellValue(aba, cel, v); err != nil {
			t.Fatal(err)
		}
	}
	f.SetSheetName("Sheet1", "Dados")
	set("Dados", "A1", "Relatório de viagens — exportado do TMS")
	linhas := [][]any{
		{"Documento", "Transportadora", "AE", "Previsão início(BRA)", "Coluna Extra", "Peso", "previsao de entrega"},
		{"1001", "TRANSP A", "AE1", "05/04/2026 08:00:00", "x", "27.500,75", "08/04/2026 10:00:00"},
		{"1002", "TRANSP A", "AE1", "06/04/2026 08:00:00", "", "", ""},
		{"1003", "TRANSP B", "AE2", "02/05/2026 09:00:00", "", "", "06/05/2026 09:00:00"},
		{"1004", "TRANSP C", "AE3", "", "", "", ""},
	}
	for i, l := range linhas {
		cel, _ := excelize.CoordinatesToCellName(1, i+3)
		if err := f.SetSheetRow("Dados", cel, &l); err != nil {
			t.Fatal(err)
		}
	}
	f.NewSheet("Resumo")
	set("Resumo", "A1", "Total")
	set("Resumo", "B1", 4)
	f.NewSheet("MARÇO")
	if err := f.SetSheetRow("MARÇO", "A1", &[]any{"Aut. de embarque", "Documento", "Destinatário", "Previsão de Início"}); err != nil {
		t.Fatal(err)
	}
	if err := f.SetSheetRow("MARÇO", "A2", &[]any{"AE9", "2001", "CLIENTE", "10/03/2025 08:00:00"}); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatal(err)
	}
	return &buf
}

func TestImportarPlanilhaFlexivel(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(filepath.Join(t.TempDir(), "f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	arquivo := planilhaFlexivel(t)
	actor := store.Actor{Nome: "t"}

	rep, err := Importar(ctx, s, actor, bytes.NewReader(arquivo.Bytes()), "parecida.xlsx", 0, ModoRecusar, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Ignoradas) != 1 || !strings.HasPrefix(rep.Ignoradas[0], "Resumo") {
		t.Errorf("abas não lidas: %v", rep.Ignoradas)
	}
	if len(rep.Abas) != 3 {
		t.Fatalf("esperava Dados→abril, Dados→maio e MARÇO→2025: %+v", rep.Abas)
	}
	abr, mai, mar := rep.Abas[0], rep.Abas[1], rep.Abas[2]
	if abr.Comp != (store.Comp{Ano: 2026, Mes: 4}) || abr.Importadas != 2 || !abr.PorData || abr.LinhaCab != 3 || abr.SemData != 1 || !abr.SemanasCalc {
		t.Errorf("Dados→abril: %+v", abr)
	}
	if len(abr.Ignoradas) != 1 || abr.Ignoradas[0] != "Coluna Extra" {
		t.Errorf("colunas ignoradas: %v", abr.Ignoradas)
	}
	if mai.Comp != (store.Comp{Ano: 2026, Mes: 5}) || mai.Importadas != 1 {
		t.Errorf("Dados→maio: %+v", mai)
	}
	if mar.Comp != (store.Comp{Ano: 2025, Mes: 3}) || mar.Importadas != 1 || mar.PorData {
		t.Errorf("MARÇO com ano automático: %+v", mar)
	}

	trips, err := s.Trips(ctx, store.Comp{Ano: 2026, Mes: 4})
	if err != nil || len(trips) != 2 {
		t.Fatalf("abril gravado: %d %v", len(trips), err)
	}
	a := trips[0]
	sem := domain.IsoWeek(a.PrevisaoInicio)
	if a.Documento != "1001" || a.AutEmbarque != "AE1" || a.Transportadora != "TRANSP A" || a.Peso == nil || *a.Peso != 27500.75 ||
		a.PrevisaoEntrega == nil || a.SemanaEmbarque == nil || *a.SemanaEmbarque != *sem || trips[1].SemanaEmbarque == nil || *trips[1].SemanaEmbarque != *sem {
		t.Errorf("linha mapeada: doc=%q ae=%q transp=%q peso=%v prevEntrega=%v semana=%v", a.Documento, a.AutEmbarque, a.Transportadora, a.Peso, a.PrevisaoEntrega, a.SemanaEmbarque)
	}

	// Reimportar: com o padrão "não mexer", a simulação avisa que não gravaria.
	rep, err = Importar(ctx, s, actor, bytes.NewReader(arquivo.Bytes()), "parecida.xlsx", 0, ModoRecusar, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range rep.Abas {
		if !strings.Contains(a.Aviso, "não seria gravada") {
			t.Errorf("%s %s: aviso %q", a.Aba, a.Comp.Label(), a.Aviso)
		}
	}
}

func TestImportarSemCabecalhoDeViagens(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(filepath.Join(t.TempDir(), "g.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	f := excelize.NewFile()
	_ = f.SetSheetRow("Sheet1", "A1", &[]any{"Nome", "Telefone"})
	_ = f.SetSheetRow("Sheet1", "A2", &[]any{"Fulano", "123"})
	var buf bytes.Buffer
	_ = f.Write(&buf)
	f.Close()
	rep, err := Importar(ctx, s, store.Actor{Nome: "t"}, &buf, "outra.xlsx", 0, ModoRecusar, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Abas) != 0 || len(rep.Ignoradas) != 1 {
		t.Errorf("aba sem colunas de viagem deveria ser ignorada: %+v", rep)
	}
}

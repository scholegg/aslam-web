package planilha

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aslam/internal/domain"
	"aslam/internal/store"

	"github.com/xuri/excelize/v2"
)

func TestExportImportRoundTrip(t *testing.T) {
	ctx := context.Background()
	src, err := store.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	comp := store.Comp{Ano: 2026, Mes: 3}
	chegada := time.Date(2026, 3, 10, 8, 0, 0, 0, domain.Loc)
	saida := chegada.Add(72 * time.Hour)
	trips := []*domain.Trip{
		{Documento: "00123", AutEmbarque: "AE9", Situacao: "ENTREGUE", Destinatario: "CLIENTE Ç",
			ChegadaCliente: &chegada, SaidaCliente: &saida, Peso: domain.FloatPtr(27500.75),
			GastosDescargas: domain.FloatPtr(1100.5), Revisada: domain.IntPtr(0), CasoDevolucao: domain.IntPtr(2),
			Observacoes: "linha 1\nlinha 2", DataPedido: domain.TimePtr(time.Date(2026, 3, 1, 0, 0, 0, 0, domain.Loc))},
		{Documento: "88607-88608", Situacao: "EM VIAGEM", SemanaEmbarque: domain.IntPtr(11)},
	}
	err = src.Write(ctx, store.Actor{Nome: "t"}, func(tx *store.Tx) error {
		if err := tx.EnsureComp(comp); err != nil {
			return err
		}
		for i, tr := range trips {
			tr.Ano, tr.Mes, tr.Ordem = comp.Ano, comp.Mes, int64(i+1)
			if err := tx.InsertTrip(tr, "teste"); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := src.Trips(ctx, comp)

	var buf bytes.Buffer
	if err := Export(&buf, []CompData{{Comp: comp, Trips: got}}, nil); err != nil {
		t.Fatal(err)
	}

	dst, err := store.Open(filepath.Join(t.TempDir(), "b.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	rep, err := Importar(ctx, dst, store.Actor{Nome: "t"}, bytes.NewReader(buf.Bytes()), "x.xlsx", 2026, ModoRecusar, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Abas) != 1 || rep.Abas[0].Importadas != 2 || len(rep.Abas[0].Anomalias) != 0 || rep.Abas[0].FormulaDifs != 0 {
		t.Fatalf("relatório: %+v", rep.Abas)
	}
	back, _ := dst.Trips(ctx, comp)
	for i := range got {
		for _, f := range domain.StoredFields {
			if a, b := got[i].Get(f.Key).Raw(), back[i].Get(f.Key).Raw(); a != b {
				t.Errorf("linha %d campo %s: %q != %q", i, f.Key, a, b)
			}
		}
	}
	// Segunda importação na mesma competência é recusada por padrão.
	rep2, err := Importar(ctx, dst, store.Actor{Nome: "t"}, bytes.NewReader(buf.Bytes()), "x.xlsx", 2026, ModoRecusar, false)
	if err != nil || rep2.Abas[0].Recusada == "" {
		t.Errorf("recusa esperada: %v %+v", err, rep2)
	}
}

// Botão Exportar do painel: só as 16 colunas pedidas, nessa ordem, com os
// valores da viagem e sem a aba de cálculos.
func TestExportPainelColunas(t *testing.T) {
	chegada := time.Date(2026, 3, 10, 8, 0, 0, 0, domain.Loc)
	saida := chegada.Add(30 * time.Hour)
	trip := &domain.Trip{CidadeOrigem: "SINOP", Documento: "00123", Destinatario: "CLIENTE Ç", CidadeDestinatario: "CUIABÁ",
		EstadoDestinatario: "MT", Motorista: "JOÃO", PlacaVeiculo: "ABC1D23", PlacaCarreta: "DEF4G56", Transportadora: "TRANSP",
		ChegadaCliente: &chegada, SaidaCliente: &saida, Local: "PÁTIO", AreaResponsavel: "LOGÍSTICA",
		Situacao: "ENTREGUE", Peso: domain.FloatPtr(27500), Observacoes: "não exportar"}
	var buf bytes.Buffer
	if err := ExportPainel(&buf, []CompData{{Comp: store.Comp{Ano: 2026, Mes: 3}, Trips: []*domain.Trip{trip}}}); err != nil {
		t.Fatal(err)
	}
	f, err := excelize.OpenReader(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if abas := f.GetSheetList(); len(abas) != 1 || abas[0] != "MARÇO" {
		t.Fatalf("abas: %v", abas)
	}
	rows, err := f.GetRows("MARÇO")
	if err != nil || len(rows) != 2 {
		t.Fatalf("linhas: %v %v", len(rows), err)
	}
	quer := []string{"Cidade origem", "Documento", "Destinatário", "Cidade destinatário", "Estado destinatário", "Motorista",
		"Placa veículo", "Placa da carreta", "Transportadora", "Chegada no Cliente", "Data/Hora Início", "Saída do Cliente",
		"Horas na Diária", "Valor Autorizado R$", "Local", "Área Responsável"}
	if strings.Join(rows[0], "|") != strings.Join(quer, "|") {
		t.Errorf("cabeçalho:\n%v\nquer\n%v", rows[0], quer)
	}
	linha := strings.Join(rows[1], "|")
	for _, v := range []string{"SINOP", "00123", "CLIENTE Ç", "ABC1D23", "TRANSP", "10/03/2026 08:00:00", "11/03/2026 14:00:00", "PÁTIO", "LOGÍSTICA"} {
		if !strings.Contains(linha, v) {
			t.Errorf("valor %q ausente na linha: %s", v, linha)
		}
	}
	for _, v := range []string{"ENTREGUE", "27500", "não exportar"} {
		if strings.Contains(linha, v) {
			t.Errorf("coluna fora da lista exportada (%q): %s", v, linha)
		}
	}
}

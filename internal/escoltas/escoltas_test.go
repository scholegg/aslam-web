package escoltas

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"

	"aslam/internal/domain"
)

func novoBanco(t *testing.T) *Banco {
	t.Helper()
	b, err := Abrir(filepath.Join(t.TempDir(), "escoltas.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Fechar() })
	return b
}

// planilha no formato da de escoltas: datas e horas como no Excel.
func planilha(t *testing.T) *bytes.Buffer {
	t.Helper()
	f := excelize.NewFile()
	cab := []any{"DATA DE SOLICITAÇÃO", "MOTORISTA", "PLACAS", "CLIENTE", "PONTO DE ENCONTRO", "Nº SLC", "UNIDADE", "DATA DE AGENDAMENTO", "HORA", "QUANT. ENTREGA", "VALOR DA OPERAÇÃO"}
	data := func(d, m, a int) float64 {
		return domain.ToExcelSerial(time.Date(a, time.Month(m), d, 0, 0, 0, 0, domain.Loc))
	}
	cinco := 5.0 / 24
	f.SetSheetName("Sheet1", "JANEIRO")
	linhasJan := [][]any{
		cab,
		{data(20, 12, 2025), "emerson viana", "RAW9A30/QCJ5703 ", "SUPERMERCADOS MUNDIAL - RIO DE JANEIRO - RJ", "PEDAGIO", 663, "JI-PARANÁ", data(23, 12, 2025), cinco, "01 ENTREGA", 340},
		{data(2, 1, 2026), "JOAO SANTANA", "RYS9C06", "ZONA SUL", "PEDAGIO", 685, "\tMATUPA", data(2, 1, 2026), cinco, "02 ENTREGAS", "CANCELADO", "AUTO FOI SOZINHO"},
		{nil, nil, nil, nil, nil, nil, nil, nil, "ESCOLTAS SOLICITADAS", nil, "TOTAL GERAL"},
		{nil, nil, nil, nil, nil, nil, nil, nil, 2, nil, 340},
	}
	for i, l := range linhasJan {
		cel, _ := excelize.CoordinatesToCellName(1, i+1)
		f.SetSheetRow("JANEIRO", cel, &l)
	}
	f.NewSheet("OUTUBRO")
	cabOut := append(append([]any{}, cab...), "DATA FINALIZAÇÃO", "QTD. ACL")
	linhasOut := [][]any{
		cabOut,
		{data(12, 9, 2026), "IURY BUENO", "FZE6F72/FNU6B94", "NUTRY MAX (RIO DE JANEIRO/RJ)", "PEDAGIO", 1169, "MATUPA/MT", data(16, 9, 2026), 1 + cinco, "02 ENTREGAS", 520, data(22, 9, 2026), 2},
		{data(16, 9, 2026), "DENIS", "NDP9492", "MUNDIAL", "PEDAGIO", 1175, "SINOP", data(21, 9, 2026), cinco, "01 ENTREGA", "VAZIO", data(21, 9, 2026)},
		{data(14, 10, 2026), "OSMIR", "UQD1E63", "RIO SUL", "PEDAGIO", 1220, "MATUPA/MT", data(19, 10, 2026), cinco, "05 ENTREGAS", "FAZENDO ENTREGA", "01°/05"},
		{data(19, 10, 2026), "ALZENIR", "NFM6J98", "TOP ALTO", "PEDAGIO", 1230, "NOVA CANAÃ", data(22, 10, 2026), cinco, "01 ENTREGA", "CHEGANDO"},
		{nil, nil, nil, nil, "PEDAGIO", 1232, nil, nil, cinco, nil, "CHEGANDO"},
		{nil, "FRANCK - SP // RJ", nil, nil, "PEDAGIO", 1233, nil, nil, cinco, nil, "CHEGANDO"},
		{data(16, 10, 2026), "JEILZA", "SXB6B71", "FRIGO SERRA", "PEDAGIO", 1227, "MATUPA/MT", data(20, 10, 2026), cinco, "02 ENTREGAS", "COBRASCAM", "01°/02"},
		{data(20, 1, 2026), "REPETIDO", "AAA1A11", "X", "PEDAGIO", 1169, "SINOP", data(21, 1, 2026), cinco, "01 ENTREGA", 680},
	}
	for i, l := range linhasOut {
		cel, _ := excelize.CoordinatesToCellName(1, i+1)
		f.SetSheetRow("OUTUBRO", cel, &l)
	}
	f.NewSheet("RESUMO")
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatal(err)
	}
	return &buf
}

func porSLC(t *testing.T, b *Banco, ano, mes int) map[int64]*Escolta {
	t.Helper()
	es, err := b.DoMes(context.Background(), ano, mes)
	if err != nil {
		t.Fatal(err)
	}
	out := map[int64]*Escolta{}
	for _, e := range es {
		if e.SLC != nil && out[*e.SLC] == nil {
			out[*e.SLC] = e
		}
	}
	return out
}

func TestImportarPlanilha(t *testing.T) {
	ctx := context.Background()
	b := novoBanco(t)
	autor := Autor{Nome: "t"}
	rel, err := Importar(ctx, b, autor, planilha(t), "ESCOLTA_RIO_DE_JANEIRO_2026.xlsx", 0, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := b.Total(ctx); n != 0 || !rel.Simulacao || rel.Total != 10 {
		t.Fatalf("simulação gravou ou contou errado: %d no banco, %d lidas", n, rel.Total)
	}
	rel, err = Importar(ctx, b, autor, planilha(t), "ESCOLTA_RIO_DE_JANEIRO_2026.xlsx", 0, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if rel.Ano != 2026 || rel.Total != 10 || len(rel.Ignoradas) != 1 || len(rel.Repetidos) != 1 || rel.Repetidos[0] != 1169 ||
		rel.PorSit[Finalizada] != 4 || rel.PorSit[Cancelada] != 1 || rel.PorSit[NoCliente] != 2 || rel.PorSit[EmTransito] != 1 || rel.PorSit[Reservada] != 2 {
		t.Fatalf("relatório: %+v", rel)
	}
	jan := porSLC(t, b, 2026, 1)
	if e := jan[663]; e == nil || e.Situacao != Finalizada || e.Valor == nil || *e.Valor != 340 || e.Motorista != "EMERSON VIANA" ||
		e.Placas != "RAW9A30/QCJ5703" || e.Unidade != "Ji-Paraná - RO" || e.Texto("data_agendamento") != "23/12/2025" || e.Hora != "05:00" ||
		e.QtdEntregas == nil || *e.QtdEntregas != 1 {
		t.Errorf("finalizada de janeiro: %+v", e)
	}
	if e := jan[685]; e == nil || e.Situacao != Cancelada || e.Observacao != "AUTO FOI SOZINHO" || e.Unidade != "Matupá - MT" {
		t.Errorf("cancelada com motivo: %+v", e)
	}
	out := porSLC(t, b, 2026, 10)
	if e := out[1169]; e == nil || e.Situacao != Finalizada || e.Texto("data_finalizacao") != "22/09/2026" || e.QtdACL == nil || *e.QtdACL != 2 || e.Hora != "05:00" {
		t.Errorf("finalizada com data e ACL: %+v", e)
	}
	if e := out[1175]; e == nil || e.Situacao != Finalizada || e.Valor != nil {
		t.Errorf("VAZIO = finalizada sem valor: %+v", e)
	}
	if e := out[1220]; e == nil || e.Situacao != NoCliente || e.EntregasFeitas == nil || *e.EntregasFeitas != 1 || *e.QtdEntregas != 5 {
		t.Errorf("fazendo entrega 01°/05: %+v", e)
	}
	if e := out[1230]; e == nil || e.Situacao != EmTransito || e.Unidade != "Nova Canaã do Norte - MT" {
		t.Errorf("chegando: %+v", e)
	}
	if e := out[1232]; e == nil || e.Situacao != Reservada {
		t.Errorf("reservada vazia: %+v", e)
	}
	if e := out[1233]; e == nil || e.Situacao != Reservada || e.Motorista != "FRANCK - SP // RJ" {
		t.Errorf("reservada só com motorista: %+v", e)
	}
	if e := out[1227]; e == nil || e.Situacao != NoCliente || e.Observacao != "COBRASCAM" {
		t.Errorf("texto desconhecido no valor vira observação: %+v", e)
	}
	// Banco preenchido: só substituindo.
	if _, err := Importar(ctx, b, autor, planilha(t), "x.xlsx", 2026, false, false); err == nil {
		t.Error("importou por cima sem substituir")
	}
	if _, err := Importar(ctx, b, autor, planilha(t), "x.xlsx", 2026, false, true); err != nil {
		t.Errorf("substituir: %v", err)
	}
	if n, _ := b.Total(ctx); n != 10 {
		t.Errorf("substituir duplicou: %d", n)
	}
}

func TestGravacoes(t *testing.T) {
	ctx := context.Background()
	b := novoBanco(t)
	ana := Autor{Login: "ana", Nome: "Ana"}
	if _, err := Importar(ctx, b, ana, planilha(t), "e2026.xlsx", 0, false, false); err != nil {
		t.Fatal(err)
	}
	out := porSLC(t, b, 2026, 10)
	res := out[1232]

	// Reservada que ganha motorista passa a Em trânsito.
	e, err := b.GravarCampo(ctx, ana, res.ID, "motorista", "jose", "")
	if err != nil || e.Motorista != "jose" || e.Situacao != EmTransito || e.AtualizadoPor != "Ana" {
		t.Fatalf("motorista na reservada: %v %+v", err, e)
	}
	// Conflito: a tela mostrava outro valor.
	var msg *Erro
	if _, err := b.GravarCampo(ctx, ana, res.ID, "motorista", "pedro", "outro"); !errors.As(err, &msg) {
		t.Errorf("conflito não detectado: %v", err)
	}
	// Validações e normalizações.
	for _, c := range []struct{ campo, valor string }{{"data_agendamento", "32/13/2026"}, {"hora", "25:00"}, {"valor", "abc"}, {"qtd_entregas", "-1"}, {"inventado", "x"}} {
		if _, err := b.GravarCampo(ctx, ana, res.ID, c.campo, c.valor, ""); err == nil {
			t.Errorf("aceitou %s = %q", c.campo, c.valor)
		}
	}
	e, _ = b.GravarCampo(ctx, ana, res.ID, "valor", "1.234,5", "")
	e, _ = b.GravarCampo(ctx, ana, res.ID, "viagem", " ae7 ", "")
	e, _ = b.GravarCampo(ctx, ana, res.ID, "placas", "abc 1d23/xyz9a99", "")
	e, _ = b.GravarCampo(ctx, ana, res.ID, "unidade", "sinop/mt", "")
	e, _ = b.GravarCampo(ctx, ana, res.ID, "hora", "0730", "05:00")
	if e.Texto("valor") != "1.234,50" || e.Viagem != "AE7" || e.Placas != "ABC1D23/XYZ9A99" || e.Unidade != "Sinop - MT" || e.Hora != "07:30" {
		t.Errorf("normalização: %+v", e)
	}

	// Situação pelo seletor; Finalizada ganha a data de hoje.
	if _, err := b.MudarSituacao(ctx, ana, res.ID, NoCliente, "reservada"); err == nil {
		t.Error("situação com orig velho")
	}
	e, err = b.MudarSituacao(ctx, ana, res.ID, Estacionamento, "em_transito")
	if err != nil || e.Situacao != Estacionamento {
		t.Fatalf("estacionamento: %v %+v", err, e)
	}

	// Documentos da viagem: entrega põe No cliente; todos entregues = Finalizada.
	docs := []string{"500-501", "502"}
	if _, err := b.MarcarEntregue(ctx, ana, res.ID, "999", true, docs); err == nil {
		t.Error("documento de fora da viagem")
	}
	e, err = b.MarcarEntregue(ctx, ana, res.ID, "502", true, docs)
	if err != nil || e.Situacao != NoCliente || e.EntregasFeitas == nil || *e.EntregasFeitas != 1 {
		t.Fatalf("primeira entrega: %v %+v", err, e)
	}
	e, _ = b.MarcarEntregue(ctx, ana, res.ID, "502", true, docs) // de novo: nada muda
	e, err = b.MarcarEntregue(ctx, ana, res.ID, "500-501", true, docs)
	if err != nil || e.Situacao != Finalizada || e.DataFinalizacao == nil || *e.EntregasFeitas != 2 {
		t.Fatalf("todas entregues: %v %+v", err, e)
	}
	ent, _ := b.Entregues(ctx, []int64{res.ID})
	if len(ent[res.ID]) != 2 || ent[res.ID]["502"].Por != "Ana" {
		t.Errorf("entregues gravadas: %+v", ent)
	}
	e, _ = b.MarcarEntregue(ctx, ana, res.ID, "502", false, docs)
	if e.Situacao != NoCliente || *e.EntregasFeitas != 1 {
		t.Errorf("desmarcar volta para No cliente: %+v", e)
	}

	// Reserva: os números seguintes ao maior.
	slcs, err := b.Reservar(ctx, ana, 2026, 10, 2)
	if err != nil || len(slcs) != 2 || slcs[0] != 1234 || slcs[1] != 1235 {
		t.Fatalf("reservar: %v %v", err, slcs)
	}
	if _, err := b.Reservar(ctx, ana, 2026, 10, 0); err == nil {
		t.Error("reservar zero")
	}
	if n, _ := b.ProximoSLC(ctx); n != 1236 {
		t.Errorf("próximo SLC: %d", n)
	}
	// Histórico de tudo.
	var n int
	b.r.QueryRowContext(ctx, "SELECT COUNT(*) FROM historico WHERE escolta_id = ?", res.ID).Scan(&n)
	if n < 10 {
		t.Errorf("histórico: %d registro(s)", n)
	}
}

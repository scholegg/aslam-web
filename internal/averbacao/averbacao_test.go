package averbacao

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
	b, err := Abrir(filepath.Join(t.TempDir(), "averbacao.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Fechar() })
	return b
}

func serial(d, m, a int) float64 {
	return domain.ToExcelSerial(time.Date(a, time.Month(m), d, 0, 0, 0, 0, domain.Loc))
}

// linhaNF: Código Empresa, Série, Documento, Data Emissão, Chave, Categoria,
// Operação, Situação NFe, Razão Social, UF, Produto, Descrição, Quantidade,
// Unidade, Valor Total, CFOP.
func linhaNF(emp, serie int, doc any, dia int, chave string, cat int, uf, situacao string, prod int, valor float64) []any {
	return []any{nil, emp, 55, "00", serie, doc, serial(dia, 10, 2026), chave, cat, "Venda", situacao, "CLIENTE " + chave, uf, prod,
		"PRODUTO " + chave, 10.5, "KG", valor, 6101, "08", "01"}
}

// planilha no formato da de averbação: aba DADOS (cabeçalho na linha 3, com
// colunas repetidas, como no relatório) e, se controle, a PLANILHA INFORMAÇÃO.
func planilha(t *testing.T, linhas [][]any, controle [][]any) *bytes.Buffer {
	t.Helper()
	f := excelize.NewFile()
	f.SetSheetName("Sheet1", "Planilha3")
	f.SetCellValue("Planilha3", "A1", "tabela dinâmica")
	f.NewSheet("DADOS")
	cab := []any{"Conf.", "Código Empresa", "Modelo", "Situação", "Série", "Documento", "Data Emissão", "Chave de Acesso", "Categoria", "Operação",
		"Situação NFe", "Razão Social", "UF", "Produto", "Descrição", "Quantidade", "Unidade", "Valor Total", "CFOP", "CST", "CST"}
	f.SetSheetRow("DADOS", "A2", &[]any{"", nil, nil, nil, "Nota Fiscal de Saída"})
	f.SetSheetRow("DADOS", "A3", &cab)
	for i, l := range linhas {
		cel, _ := excelize.CoordinatesToCellName(1, i+4)
		f.SetSheetRow("DADOS", cel, &l)
	}
	if controle != nil {
		f.NewSheet("PLANILHA INFORMAÇÃO")
		cabC := []any{"UNIDADE", "DATA", "MÊS", "MERCADO", "NOTA FISCAL", "VALOR NF", "CASCO", "MOTIVO", "DATA DE AVERBAÇÃO", "FATURAMENTO TOTAL DO DIA",
			" AVERBADO TOTAL DO DIA", "DIFERENÇA", "STATUS"}
		f.SetSheetRow("PLANILHA INFORMAÇÃO", "A1", &cabC)
		for i, l := range controle {
			cel, _ := excelize.CoordinatesToCellName(1, i+2)
			f.SetSheetRow("PLANILHA INFORMAÇÃO", cel, &l)
		}
	}
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatal(err)
	}
	return &buf
}

func dia(t *testing.T, b *Banco, unidade, data string) *Dia {
	t.Helper()
	d, err := b.Dia(context.Background(), unidade, data)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestImportarEConferir(t *testing.T) {
	ctx := context.Background()
	b := novoBanco(t)
	ana := Autor{Login: "ana", Nome: "Ana"}
	k := func(s string) string { return "512610060887410005865500300000" + s }
	notas := [][]any{
		// Sinop (empresa 2): NF 100 em dois itens (entra 1.000), 101 vai
		// para MT, 102 é de categoria fora da regra, 103 é exportação, 104
		// cancelada.
		linhaNF(2, 3, 100, 10, k("100"), 65, "RJ", "Transmitida", 1, 600),
		linhaNF(2, 3, 100, 10, k("100"), 65, "RJ", "Transmitida", 2, 400),
		linhaNF(2, 3, 101, 10, k("101"), 65, "MT", "Transmitida", 1, 7000),
		linhaNF(2, 3, 102, 10, k("102"), 622, "SP", "Transmitida", 1, 8000),
		linhaNF(2, 3, 103, 10, k("103"), 67, "EX", "Transmitida", 1, 500),
		linhaNF(2, 3, 104, 10, k("104"), 65, "SP", "Cancelada", 1, 0),
		// Matupá (empresa 3): NF 200 colada duas vezes no relatório; NF 201
		// com dois itens iguais de verdade.
		linhaNF(3, 1, 200, 10, k("200"), 650, "SC", "Transmitida", 9, 300),
		linhaNF(3, 1, 200, 10, k("200"), 650, "SC", "Transmitida", 9, 300),
		linhaNF(3, 1, 201, 10, k("201"), 65, "RJ", "Transmitida", 5, 50),
		linhaNF(3, 1, 201, 10, k("201"), 65, "RJ", "Transmitida", 5, 50),
		linhaNF(3, 1, 201, 10, k("201"), 65, "RJ", "Transmitida", 6, 20),
		// Outra empresa (loja) e linha de totais: fora.
		linhaNF(40, 1, 900, 10, k("900"), 590, "MT", "Transmitida", 1, 99),
		{nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, 99999},
	}
	controle := [][]any{
		{"SINOP", serial(10, 10, 2026), "out", nil, nil, nil, 200000, nil, nil, 1500, 1500, "=K2-J2", "AVERBADO"},
		{"MATUPÁ ", serial(10, 10, 2026), "out", "MI ", "200", 300, nil, "Notas de transferencia ", serial(13, 10, 2026), 420, 720, "=K3-J3"},
		{"NOVA CANAÃ", serial(10, 10, 2026), "out", nil, nil, nil, 0, nil, nil, 999, 0, "=K4-J4"},
		{nil, nil, `=TEXT(B5,"mmm")`, nil, nil, nil, nil, nil, nil, nil, nil, "=K5-J5"},
	}
	// Simulação: relatório sem gravar.
	rel, err := Importar(ctx, b, ana, planilha(t, notas, controle), "AVERBAÇÃO.xlsx", true, true)
	if err != nil || !rel.Simulacao || rel.Notas != 7 {
		t.Fatalf("simulação: %v %+v", err, rel)
	}
	if ds, _ := b.DiasDoMes(ctx, 2026, 10); len(ds) != 0 {
		t.Fatalf("simulação gravou: %d dia(s)", len(ds))
	}
	rel, err = Importar(ctx, b, ana, planilha(t, notas, controle), "AVERBAÇÃO.xlsx", true, false)
	if err != nil {
		t.Fatal(err)
	}
	if rel.Notas != 7 || rel.NotasNovas != 7 || rel.NotasEmDobro != 1 || rel.Ignoradas[40] != 1 || rel.PorUnidade["sinop"] != 5 ||
		rel.De != "2026-10-10" || rel.Ate != "2026-10-10" || rel.DiasControle != 3 || rel.OcorrenciasControle != 1 {
		t.Fatalf("relatório: %+v", rel)
	}
	// Nova Canaã: a planilha dizia 999 de faturamento; as notas, 0.
	if len(rel.Diferencas) != 1 || rel.Diferencas[0].Unidade != "nova_canaa" || rel.Diferencas[0].Planilha != 999 {
		t.Errorf("diferenças com a planilha: %+v", rel.Diferencas)
	}
	s := dia(t, b, "sinop", "2026-10-10")
	if s.Faturamento != 1500 || s.Notas != 2 || s.Averbado == nil || *s.Averbado != 1500 || s.Casco == nil || *s.Casco != 200000 || s.Status != Averbado {
		t.Errorf("Sinop: %+v", s)
	}
	m := dia(t, b, "matupa", "2026-10-10")
	if m.Faturamento != 420 || *m.Diferenca() != 300 || m.Status != Justificado || len(m.Ocorrencias) != 1 {
		t.Fatalf("Matupá: %+v", m)
	}
	if o := m.Ocorrencias[0]; o.Mercado != "MI" || o.Notas != "200" || *o.Valor != 300 || o.Motivo != "Notas de transferencia" || o.Texto("data_averbacao") != "13/10/2026" {
		t.Errorf("ocorrência da planilha: %+v", o)
	}
	ns, _ := b.NotasDoDia(ctx, "sinop", "2026-10-10")
	if len(ns) != 2 || ns[0].Numero != "100" || ns[0].Valor != 1000 || ns[1].UF != "EX" {
		t.Errorf("notas do dia: %+v", ns)
	}
	if ds, _ := b.DiasDoMes(ctx, 2026, 10); len(ds) != 3 {
		t.Errorf("um dia, três unidades: %d", len(ds))
	}
	if ms, _ := b.Meses(ctx); len(ms) != 1 || ms[0].Ano != 2026 || ms[0].Mes != 10 {
		t.Errorf("meses: %+v", ms)
	}

	// Relatório novo com a NF 100 corrigida: substitui; o lançado fica.
	rel, err = Importar(ctx, b, ana, planilha(t, [][]any{linhaNF(2, 3, 100, 10, k("100"), 65, "RJ", "Transmitida", 1, 2000)}, controle), "novo.xlsx", true, false)
	if err != nil || rel.NotasAtualizadas != 1 || rel.NotasNovas != 0 || rel.DiasJaLancados != 3 || rel.DiasControle != 0 {
		t.Fatalf("reimportar: %v %+v", err, rel)
	}
	if s := dia(t, b, "sinop", "2026-10-10"); s.Faturamento != 2500 || *s.Averbado != 1500 || s.Status != Divergente {
		t.Errorf("depois da correção: %+v", s)
	}
	if im, _ := b.UltimaImportacao(ctx); im == nil || im.Arquivo != "novo.xlsx" || im.Usuario != "Ana" {
		t.Errorf("última importação: %+v", im)
	}
	// Arquivo sem o relatório de notas.
	f := excelize.NewFile()
	var buf bytes.Buffer
	f.Write(&buf)
	var e *Erro
	if _, err := Importar(ctx, b, ana, &buf, "vazio.xlsx", false, false); !errors.As(err, &e) {
		t.Errorf("sem notas: %v", err)
	}
}

func TestLancamentos(t *testing.T) {
	ctx := context.Background()
	b := novoBanco(t)
	ana := Autor{Login: "ana", Nome: "Ana"}
	if _, err := Importar(ctx, b, ana, planilha(t, [][]any{linhaNF(6, 1, 300, 14, "", 67, "EX", "Transmitida", 1, 1234.56)}, nil), "x.xlsx", false, false); err != nil {
		t.Fatal(err)
	}
	if d := dia(t, b, "nova_canaa", "2026-10-14"); d.Status != Pendente || d.Faturamento != 1234.56 {
		t.Fatalf("pendente: %+v", d)
	}
	var e *Erro
	for _, c := range []struct{ unidade, data, campo, valor, orig string }{
		{"xingu", "2026-10-14", "averbado", "1", ""}, {"nova_canaa", "14/10/2026", "averbado", "1", ""},
		{"nova_canaa", "2026-10-14", "faturamento", "1", ""}, {"nova_canaa", "2026-10-14", "averbado", "abc", ""}, {"nova_canaa", "2026-10-14", "averbado", "-5", ""},
	} {
		if err := b.GravarDia(ctx, ana, c.unidade, c.data, c.campo, c.valor, c.orig); !errors.As(err, &e) {
			t.Errorf("aceitou %+v: %v", c, err)
		}
	}
	if err := b.GravarDia(ctx, ana, "nova_canaa", "2026-10-14", "averbado", "R$ 1.234,56", ""); err != nil {
		t.Fatal(err)
	}
	if d := dia(t, b, "nova_canaa", "2026-10-14"); d.Status != Averbado || d.AtualizadoPor != "Ana" || d.Texto("averbado") != "1.234,56" {
		t.Errorf("averbado: %+v", d)
	}
	// Conflito: a tela mostrava outro valor.
	if err := b.GravarDia(ctx, ana, "nova_canaa", "2026-10-14", "averbado", "1000", ""); !errors.As(err, &e) {
		t.Errorf("conflito não detectado: %v", err)
	}
	if err := b.GravarDia(ctx, ana, "nova_canaa", "2026-10-14", "averbado", "1000", "1.234,56"); err != nil {
		t.Fatal(err)
	}
	if err := b.GravarDia(ctx, ana, "nova_canaa", "2026-10-14", "casco", "200.000", ""); err != nil {
		t.Fatal(err)
	}
	d := dia(t, b, "nova_canaa", "2026-10-14")
	if d.Status != Divergente || *d.Diferenca() != -234.56 || d.DiferencaTom() != "falta" || *d.Casco != 200000 {
		t.Errorf("divergente (o casco não entra na conta): %+v", d)
	}
	// Ocorrências.
	if _, err := b.IncluirOcorrencia(ctx, ana, "nova_canaa", "2026-10-14", map[string]string{"mercado": "ME"}); !errors.As(err, &e) {
		t.Errorf("ocorrência vazia: %v", err)
	}
	if _, err := b.IncluirOcorrencia(ctx, ana, "nova_canaa", "2026-10-14", map[string]string{"mercado": "XX", "notas": "1"}); !errors.As(err, &e) {
		t.Errorf("mercado inválido: %v", err)
	}
	id, err := b.IncluirOcorrencia(ctx, ana, "nova_canaa", "2026-10-14", map[string]string{"mercado": "me", "notas": "300", "valor": "234,56", "motivo": "Averbada em outro dia"})
	if err != nil {
		t.Fatal(err)
	}
	if d := dia(t, b, "nova_canaa", "2026-10-14"); d.Status != Justificado || d.ValorOcorrencias() != 234.56 || d.Ocorrencias[0].Mercado != "ME" {
		t.Errorf("com ocorrência: %+v", d)
	}
	if _, err := b.GravarOcorrencia(ctx, ana, id, "data_averbacao", "31/02/2026", ""); !errors.As(err, &e) {
		t.Errorf("data inválida: %v", err)
	}
	if _, err := b.GravarOcorrencia(ctx, ana, id, "motivo", "outro", "motivo velho"); !errors.As(err, &e) {
		t.Errorf("conflito na ocorrência: %v", err)
	}
	o, err := b.GravarOcorrencia(ctx, ana, id, "data_averbacao", "16/10/2026", "")
	if err != nil || o.DataAverbacao != "2026-10-16" {
		t.Fatalf("data de averbação: %v %+v", err, o)
	}
	if o, err := b.ExcluirOcorrencia(ctx, ana, id); err != nil || o.Unidade != "nova_canaa" {
		t.Fatalf("excluir: %v", err)
	}
	if _, err := b.ExcluirOcorrencia(ctx, ana, id); !errors.Is(err, ErrNaoEncontrada) {
		t.Errorf("excluir de novo: %v", err)
	}
	if d := dia(t, b, "nova_canaa", "2026-10-14"); d.Status != Divergente {
		t.Errorf("sem a ocorrência: %+v", d.Status)
	}
	var n int
	b.r.QueryRowContext(ctx, "SELECT COUNT(*) FROM historico WHERE unidade = 'nova_canaa'").Scan(&n)
	if n < 6 {
		t.Errorf("histórico: %d registro(s)", n)
	}
}

func TestStatusDoDia(t *testing.T) {
	v := func(f float64) *float64 { return &f }
	for _, c := range []struct {
		fat  float64
		av   *float64
		ocs  int
		quer Status
	}{
		{0, nil, 0, SemMovimento}, {10, nil, 0, Pendente}, {10, v(10.004), 0, Averbado}, {0, v(0), 0, Averbado},
		{10, v(12), 0, Divergente}, {10, v(8), 1, Justificado},
	} {
		if s := StatusDoDia(c.fat, c.av, c.ocs); s != c.quer {
			t.Errorf("%+v: %s", c, s)
		}
	}
	if CategoriasTexto() != "65, 67, 517, 520, 650, 651 e 660" {
		t.Errorf("categorias: %s", CategoriasTexto())
	}
}

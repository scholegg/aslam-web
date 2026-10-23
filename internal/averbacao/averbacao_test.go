package averbacao

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"

	"aslam/internal/domain"
)

func serial(d, m, a int) float64 {
	return domain.ToExcelSerial(time.Date(a, time.Month(m), d, 0, 0, 0, 0, domain.Loc))
}

// linhaNF: Código Empresa, Série, Documento, Data Emissão, Chave, Categoria,
// Operação, Situação NFe, Razão Social, UF, Produto, Descrição, Quantidade,
// Unidade, Valor Total, CFOP.
func linhaNF(emp, serie, doc, dia int, cat int, op, uf, situacao string, prod int, valor float64) []any {
	return []any{nil, emp, 55, "00", serie, doc, serial(dia, 10, 2026), "", cat, op, situacao, "CLIENTE " + uf, uf, prod,
		"PRODUTO", 10.5, "KG", valor, 6101, "08", "01"}
}

// planilha no formato da de averbação: aba DADOS (cabeçalho na linha 3, com
// colunas repetidas, como no relatório) e, se controle, a PLANILHA INFORMAÇÃO.
func planilha(t *testing.T, linhas [][]any, controle [][]any) *bytes.Buffer {
	t.Helper()
	f := excelize.NewFile()
	f.SetSheetName("Sheet1", "Planilha3")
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
		f.SetSheetRow("PLANILHA INFORMAÇÃO", "A1", &[]any{"UNIDADE", "DATA", "MÊS", "MERCADO", "NOTA FISCAL", "VALOR NF", "CASCO", "MOTIVO",
			"DATA DE AVERBAÇÃO", "FATURAMENTO TOTAL DO DIA", " AVERBADO TOTAL DO DIA", "DIFERENÇA", "STATUS"})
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

func relatorioTeste(t *testing.T) *bytes.Buffer {
	return planilha(t, [][]any{
		// Sinop (empresa 2): 100 entra (dois itens), 101 vai para MT, 102 é
		// transferência, 103 é exportação, 104 cancelada.
		linhaNF(2, 3, 100, 10, 65, "Venda", "RJ", "Transmitida", 1, 600),
		linhaNF(2, 3, 100, 10, 65, "Venda", "RJ", "Transmitida", 2, 400),
		linhaNF(2, 3, 101, 10, 65, "Venda", "MT", "Transmitida", 1, 7000),
		linhaNF(2, 3, 102, 10, 357, "Transferência", "MT", "Transmitida", 1, 300),
		linhaNF(2, 3, 103, 10, 67, "Venda", "EX", "Transmitida", 1, 500),
		linhaNF(2, 3, 104, 10, 65, "Venda", "SP", "Cancelada", 1, 0),
		// Matupá (empresa 3): 200 colada duas vezes; 201 é venda em MT; 202 exportação.
		linhaNF(3, 1, 200, 10, 650, "Outras Operações", "SC", "Transmitida", 9, 300),
		linhaNF(3, 1, 200, 10, 650, "Outras Operações", "SC", "Transmitida", 9, 300),
		linhaNF(3, 1, 201, 10, 205, "Venda", "MT", "Transmitida", 5, 120),
		linhaNF(3, 1, 202, 10, 67, "Venda", "EX", "Transmitida", 6, 450),
		// Outra empresa (loja) e linha de totais: fora.
		linhaNF(40, 1, 900, 10, 590, "Venda", "MT", "Transmitida", 1, 99),
		{nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, 99999},
	}, [][]any{
		{"SINOP", serial(10, 10, 2026), "out", nil, nil, nil, 200000, nil, nil, 1500, 1800, "=K2-J2"},
		{"MATUPÁ ", serial(10, 10, 2026), "out", nil, nil, nil, nil, nil, nil, 750, 300, "=K3-J3"},
		{"NOVA CANAÃ", serial(10, 10, 2026), "out", nil, nil, nil, 0, nil, nil, 0, 999, "=K4-J4"},
		{nil, nil, `=TEXT(B5,"mmm")`, nil, nil, nil, nil, nil, nil, nil, nil, "=K5-J5"},
	})
}

func TestLerEConferir(t *testing.T) {
	a, err := Ler(relatorioTeste(t), "AVERBAÇÃO.xlsx")
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Notas) != 7 || a.NotasEmDobro != 1 || a.Canceladas != 1 || a.Ignoradas[40] != 1 || a.De != "2026-10-10" || a.Ate != "2026-10-10" ||
		len(a.Averbados) != 3 || a.Averbados["sinop|2026-10-10"] != 1800 {
		t.Fatalf("leitura: %+v", a)
	}
	var n101, n102 Nota
	for _, n := range a.Notas {
		switch n.Numero {
		case "101":
			n101 = n
		case "102":
			n102 = n
		}
	}
	if n101.Fora != 7000 || n101.Verificavel != 0 || n101.MotivoFora() != "Categoria 65 com destino MT" || n102.MotivoFora() != "Categoria 357 · Transferência" {
		t.Errorf("notas fora da regra: %+v %+v", n101, n102)
	}

	c := Conferir(a, a.Averbados)
	if len(c.Linhas) != 3 {
		t.Fatalf("linhas: %d", len(c.Linhas))
	}
	s, m, nc := c.Linhas[0], c.Linhas[1], c.Linhas[2]
	if s.Unidade.Key != "sinop" || s.Faturamento != 1500 || s.Situacao != AMais || !s.Explicada || len(s.Explicam) != 1 || s.Explicam[0].Numero != "102" {
		t.Errorf("Sinop (sobra = a transferência): %+v", s)
	}
	if m.Faturamento != 750 || m.Situacao != AMenos || len(m.Explicam) != 1 || m.Explicam[0].Numero != "202" || m.DiferencaTom() != "falta" {
		t.Errorf("Matupá (falta = a exportação 202): %+v", m)
	}
	if nc.Situacao != AMais || nc.Explicada || len(c.SemExplicacao) != 1 || c.SemExplicacao[0] != nc {
		t.Errorf("Nova Canaã (sobra sem notas): %+v", nc)
	}
	if c.TotalAverbadasFora != 300 || c.TotalNaoAverb != 450 || len(c.PorMotivo) != 1 || c.PorMotivo[0].Rotulo != "Categoria 357 · Transferência" ||
		c.Conferido != 2250 || c.Averbado != 3099 || c.Diferenca != 849 || c.Contagem[AMais] != 2 || c.Contagem[AMenos] != 1 {
		t.Errorf("totais: %+v", c)
	}
	if u := c.PorUnidade[0]; u.U.Key != "sinop" || u.AverbadoFora != 300 || u.AMais != 1 {
		t.Errorf("por unidade: %+v", u)
	}

	// Averbado corrigido na tela: Sinop confere; sem averbado da Matupá.
	c = Conferir(a, map[string]float64{"sinop|2026-10-10": 1500, "xingu|2026-10-10": 1, "sinop|10/10/2026": 1})
	if c.Linhas[0].Situacao != Confere || c.Linhas[1].Situacao != SemAverbado || c.SemAverbado != 750 || len(c.Linhas) != 2 {
		t.Errorf("recalculada: %+v %+v", c.Linhas[0], c.Linhas[1])
	}

	// O PDF sai inteiro.
	pdf := c.PDF("Ana", time.Date(2026, 10, 23, 9, 0, 0, 0, domain.Loc))
	if !bytes.HasPrefix(pdf, []byte("%PDF-1.4")) || !bytes.HasSuffix(pdf, []byte("%%EOF\n")) || !bytes.Contains(pdf, []byte("/Count 1")) {
		t.Errorf("pdf: %d bytes", len(pdf))
	}

	// Arquivo sem o relatório de notas.
	f := excelize.NewFile()
	var buf bytes.Buffer
	f.Write(&buf)
	var e *Erro
	if _, err := Ler(&buf, "vazio.xlsx"); !errors.As(err, &e) {
		t.Errorf("sem notas: %v", err)
	}
	if _, err := Ler(strings.NewReader("não é planilha"), "x.xlsx"); !errors.As(err, &e) {
		t.Errorf("arquivo inválido: %v", err)
	}
}

func TestCombinacao(t *testing.T) {
	vs := []int64{50000, 30000, 20000, 10000, 0}
	for _, c := range []struct {
		alvo int64
		quer []int
	}{
		{30000, []int{1}}, {40000, []int{1, 3}}, {70000, []int{0, 2}}, {110000, []int{0, 1, 2, 3}}, {30001, []int{1}}, {5000, nil}, {0, nil},
	} {
		got := combinacao(vs, c.alvo, 8)
		if len(got) != len(c.quer) {
			t.Errorf("alvo %d: %v (queria %v)", c.alvo, got, c.quer)
			continue
		}
		soma := int64(0)
		for _, i := range got {
			soma += vs[i]
		}
		if c.quer != nil && (soma < c.alvo-1 || soma > c.alvo+1) {
			t.Errorf("alvo %d: soma %d", c.alvo, soma)
		}
	}
}

func TestDadosAssinados(t *testing.T) {
	a, err := Ler(relatorioTeste(t), "x.xlsx")
	if err != nil {
		t.Fatal(err)
	}
	s, err := a.Codificar([]byte("segredo"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := Decodificar(s, []byte("segredo"))
	if err != nil || len(b.Notas) != len(a.Notas) || b.Notas[0] != a.Notas[0] || b.De != a.De || b.Averbados != nil {
		t.Fatalf("ida e volta: %v %+v", err, b)
	}
	var e *Erro
	for _, ruim := range []string{s[:len(s)-2] + "xx", "x" + s, "", "abc"} {
		if _, err := Decodificar(ruim, []byte("segredo")); !errors.As(err, &e) {
			t.Errorf("aceitou dados adulterados: %q", ruim[:min(len(ruim), 10)])
		}
	}
	if _, err := Decodificar(s, []byte("outro")); !errors.As(err, &e) {
		t.Error("aceitou outra chave (servidor reiniciado)")
	}
}

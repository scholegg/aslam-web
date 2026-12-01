package averbacao

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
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
		linhaNF(2, 3, 102, 10, 385, "Transferência", "MT", "Transmitida", 1, 300),
		linhaNF(2, 3, 103, 10, 67, "Venda", "EX", "Transmitida", 1, 500),
		linhaNF(2, 3, 104, 10, 65, "Venda", "SP", "Cancelada", 1, 0),
		// Matupá (empresa 3): 200 colada duas vezes; 201 é venda em MT; 202 exportação.
		linhaNF(3, 1, 200, 10, 650, "Outras Operações", "SC", "Transmitida", 9, 300),
		linhaNF(3, 1, 200, 10, 650, "Outras Operações", "SC", "Transmitida", 9, 300),
		linhaNF(3, 1, 201, 10, 650, "Venda", "MT", "Transmitida", 5, 120),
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
	if n101.Fora != 7000 || n101.Verificavel != 0 || n101.MotivoFora() != "Categoria 65 com destino MT" || n102.MotivoFora() != "Categoria 385 · Transferência" {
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
	if c.TotalAverbadasFora != 300 || c.TotalNaoAverb != 450 || len(c.PorMotivo) != 1 || c.PorMotivo[0].Rotulo != "Categoria 385 · Transferência" ||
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

// Destino MT fica fora da regra, menos nas categorias 205, 327, 357, 376 e 622
// quando o destinatário é a Vale Grande (com ou sem acento e pontuação).
func TestCategoriasTambemMT(t *testing.T) {
	const vg, outro = "VALE GRANDE INDUSTRIA E COMERCIO DE ALIMENTOS S/A", "RIO VERDE INDUSTRIA DE GORDURAS E PROTEINAS LTDA"
	for _, c := range []struct {
		cat   int
		uf    string
		dest  string
		entra bool
	}{{65, "SP", outro, true}, {65, "MT", outro, false}, {65, "MT", vg, false}, {90, "PR", outro, true}, {90, "MT", vg, false},
		{205, "MT", outro, false}, {205, "MT", vg, true}, {327, "MT", " Vale  Grande Indústria e Comércio de Alimentos S.A. ", true},
		{376, "MT", outro, false}, {376, "MT", vg, true}, {622, "MT", outro, false}, {622, "MT", vg, true}, {622, "GO", outro, true},
		{205, "MT", "VALE GRANDE TRANSPORTES LTDA", false}, {357, "MT", vg, true}, {357, "MT", outro, false}, {357, "SP", outro, true},
		{385, "MT", vg, false}} {
		if got := entraNaRegra(c.cat, c.uf, c.dest); got != c.entra {
			t.Errorf("categoria %d para %s (%s): %v", c.cat, c.uf, c.dest, got)
		}
	}
	if n := (Nota{Categoria: 65, UF: "MT"}); n.MotivoFora() != "Categoria 65 com destino MT" {
		t.Errorf("motivo: %s", n.MotivoFora())
	}
	if n := (Nota{Categoria: 205, UF: "MT", Destinatario: outro}); n.MotivoFora() != "Categoria 205 com destino MT (outro destinatário)" {
		t.Errorf("motivo: %s", n.MotivoFora())
	}
	if !strings.Contains(RegraTexto(), "nas categorias 205, 327, 357, 376 e 622, o destino MT entra quando o destinatário é a VALE GRANDE") {
		t.Errorf("regra: %s", RegraTexto())
	}
	// Na leitura do relatório: a mesma categoria para MT, uma para a Vale
	// Grande (entra) e outra para outro destinatário (fica fora).
	paraVG := linhaNF(2, 3, 300, 22, 205, "Venda", "MT", "Transmitida", 1, 1000)
	paraVG[11] = vg
	a, err := Ler(planilha(t, [][]any{paraVG, linhaNF(2, 3, 301, 22, 205, "Venda", "MT", "Transmitida", 1, 700)}, nil), "x.xlsx")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range a.Notas {
		if n.Numero == "300" && (n.Verificavel != 1000 || n.Fora != 0) || n.Numero == "301" && (n.Verificavel != 0 || n.Fora != 700) {
			t.Errorf("nota %s: verificável %.2f, fora %.2f", n.Numero, n.Verificavel, n.Fora)
		}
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

// textoPDF: o conteúdo (descomprimido) das páginas do PDF.
func textoPDF(t *testing.T, pdf []byte) string {
	t.Helper()
	if !bytes.HasPrefix(pdf, []byte("%PDF")) {
		t.Fatal("não é PDF")
	}
	var sb strings.Builder
	for resto := pdf; ; {
		i := bytes.Index(resto, []byte("stream\n"))
		if i < 0 {
			break
		}
		resto = resto[i+7:]
		j := bytes.Index(resto, []byte("\nendstream"))
		if j < 0 {
			break
		}
		if zr, err := zlib.NewReader(bytes.NewReader(resto[:j])); err == nil {
			b, _ := io.ReadAll(zr)
			sb.Write(b)
		}
		resto = resto[j+len("\nendstream"):]
	}
	return sb.String()
}

// atmTeste: o relatório do ATM no formato do sistema (título, segurado,
// período, bloco de documentos, bloco de cancelados e totais).
func atmTeste(t *testing.T, docs, cancelados [][]any) *bytes.Buffer {
	t.Helper()
	f := excelize.NewFile()
	aba := "Relatório analítico geral"
	f.SetSheetName("Sheet1", aba)
	f.SetCellValue(aba, "C2", "Relatório Analítico Geral com Valores e Cancelados por data de Embarque")
	f.SetCellValue(aba, "C3", "Segurado: VALE GRANDE IND[006088741000586]")
	f.SetCellValue(aba, "C4", "Embarque de 22/10/2026 até 23/10/2026")
	cab := []any{"Filial", "CNPJ Emissor", "Documento", "Série", "Número", "Ramo", "Origem", "Destino", "País", "Emissão", "Embarque", "Chancela",
		"Valor Original", "Valor Mercadoria", "Valor Container", "Valor Acessórios", "Valor Impostos", "Valor Lucro", "Valor Frete", "Valor Despesas",
		"Valor Avarias", "Total"}
	lin := 7
	bloco := func(titulo string, ls [][]any) {
		f.SetCellValue(aba, fmt.Sprintf("A%d", lin), titulo)
		f.SetSheetRow(aba, fmt.Sprintf("A%d", lin+1), &cab)
		lin += 2
		for _, l := range ls {
			f.SetSheetRow(aba, fmt.Sprintf("A%d", lin), &l)
			lin++
		}
		lin++
	}
	bloco("Documentos", docs)
	bloco("Cancelados", cancelados)
	f.SetSheetRow(aba, fmt.Sprintf("A%d", lin), &[]any{"Total Documentos", nil, nil, fmt.Sprintf("Doctos: %d", len(docs))})
	f.SetSheetRow(aba, fmt.Sprintf("A%d", lin+2), &[]any{"Total Cancelados", nil, nil, fmt.Sprintf("Doctos: %d", len(cancelados))})
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatal(err)
	}
	return &buf
}

// docATM: uma nota averbada (CNPJ de Sinop, série 3).
func docATM(num, emissao, embarque string, original, mercadoria, container float64) []any {
	return []any{nil, "006088741000586 ", "Nota Fisc", 3, num, 21, "MT", "SP", nil, emissao, embarque, embarque + " 10:00",
		original, mercadoria, container, 0, 0, 0, 0, 0, 0, mercadoria + container}
}

// Com o ATM, a conferência é nota a nota: o averbado do dia é a soma das
// notas com embarque nele, e cada diferença vira uma ocorrência que, somada,
// dá a diferença do dia. Sem o ATM (Matupá), vale o averbado informado.
func TestConferenciaComATM(t *testing.T) {
	erp := planilha(t, [][]any{
		linhaNF(2, 3, 100, 22, 65, "Venda", "RJ", "Transmitida", 1, 1000),            // averbada no dia
		linhaNF(2, 3, 101, 22, 65, "Venda", "SP", "Transmitida", 1, 2000),            // não averbada (a averbação foi cancelada)
		linhaNF(2, 3, 102, 22, 136, "Outras Operações", "PR", "Transmitida", 1, 500), // fora das categorias, averbada como DDR
		linhaNF(2, 3, 103, 22, 65, "Venda", "GO", "Transmitida", 1, 3000),            // embarque no dia seguinte
		linhaNF(2, 3, 104, 22, 67, "Venda", "EX", "Transmitida", 1, 4000),            // averbada por 3.900, com contêiner
		linhaNF(2, 3, 105, 23, 65, "Venda", "RJ", "Transmitida", 1, 700),             // averbada duas vezes
		linhaNF(2, 3, 106, 22, 65, "Venda", "SP", "Cancelada", 1, 900),               // não transmitida e averbada
		linhaNF(3, 1, 200, 22, 65, "Venda", "SP", "Transmitida", 1, 5000),            // Matupá: sem ATM
	}, [][]any{{"MATUPÁ", serial(22, 10, 2026), "out", nil, nil, nil, nil, nil, nil, 5000, 5000}})
	atm := atmTeste(t, [][]any{
		docATM("100", "22/10/2026", "22/10/2026", 1000, 1000, 0),
		docATM("102", "22/10/2026", "22/10/2026", 500, 0.01, 0),
		docATM("103", "22/10/2026", "23/10/2026", 3000, 3000, 0),
		docATM("104", "22/10/2026", "22/10/2026", 4000, 3900, 50000),
		docATM("105", "23/10/2026", "23/10/2026", 700, 700, 0),
		docATM("105", "23/10/2026", "23/10/2026", 700, 700, 0),
		docATM("106", "22/10/2026", "22/10/2026", 900, 900, 0),
		docATM("90", "20/10/2026", "22/10/2026", 800, 800, 0),
		docATM("107", "22/10/2026", "22/10/2026", 600, 600, 0),
	}, [][]any{docATM("101", "22/10/2026", "22/10/2026", 2000, 2000, 0)})
	a, err := LerArquivos([]Entrada{{"APURAÇÃO.xlsx", erp.Bytes()}, {"ATM_sinop.xlsx", atm.Bytes()}})
	if err != nil {
		t.Fatal(err)
	}
	if len(a.ATM) != 1 || a.ATM[0].De != "2026-10-22" || a.ATM[0].Ate != "2026-10-23" || a.ATM[0].Lidas != 9 || a.ATM[0].CanceladasLidas != 1 ||
		len(a.ATM[0].Unidades) != 1 || len(a.Avisos) != 0 || a.Nome != "APURAÇÃO.xlsx" || len(a.NaoTransmitidas) != 1 {
		t.Fatalf("leitura do ATM: %+v avisos=%v", a.ATM, a.Avisos)
	}
	c := Conferir(a, a.Averbados)
	if len(c.Linhas) != 3 {
		t.Fatalf("linhas: %d", len(c.Linhas))
	}
	s22, m22, s23 := c.Linhas[0], c.Linhas[1], c.Linhas[2]
	if !s22.ATM || s22.Faturamento != 10000 || *s22.Averbado != 7200.01 || *s22.Diferenca() != -2799.99 || !s22.Explicada || s22.Casco != 50000 {
		t.Errorf("Sinop 22/10: %+v", s22)
	}
	if !s23.ATM || s23.Faturamento != 700 || *s23.Averbado != 4400 || !s23.Explicada || s23.SomaOcorrencias() != 3700 {
		t.Errorf("Sinop 23/10: %+v", s23)
	}
	if m22.ATM || m22.Situacao != Confere || *m22.Averbado != 5000 {
		t.Errorf("Matupá (sem ATM, averbado da aba de controle): %+v", m22)
	}
	tipos := map[string]TipoOcorrencia{}
	for _, o := range s22.Ocorrencias {
		tipos[o.Nota.Numero] = o.Tipo
	}
	quer := map[string]TipoOcorrencia{"101": NaoAverbada, "102": AverbadaFora, "103": OutroDia, "104": ValorDiferente, "106": NaoTransmitida,
		"90": ForaDoPeriodo, "107": SemNotaNoERP}
	for n, tp := range quer {
		if tipos[n] != tp {
			t.Errorf("nota %s: %q, queria %q", n, tipos[n], tp)
		}
	}
	if len(tipos) != len(quer) {
		t.Errorf("ocorrências de 22/10: %v", tipos)
	}
	if len(c.NaoAverbadas) != 1 || c.NaoAverbadas[0].Numero != "101" || !c.NaoAverbadas[0].Certa || c.NaoAverbadas[0].Detalhe != "a averbação foi cancelada no ATM" ||
		len(c.AverbadasFora) != 1 || c.AverbadasFora[0].Valor != 0.01 || !strings.Contains(c.AverbadasFora[0].Detalhe, "DDR") ||
		len(c.Ocorrencias) != 6 || c.Casco != 50000 || c.TotalNaoAverb != 2000 || c.ComProvaveis() {
		t.Errorf("listas: não averbadas %+v; fora %+v; outras %d", c.NaoAverbadas, c.AverbadasFora, len(c.Ocorrencias))
	}
	if m := s22.Marcas[chaveNota("sinop", "3", "100")]; m.Tom != "pos" || s22.Marcas[chaveNota("sinop", "3", "103")].Texto != "embarque em 23/10" {
		t.Errorf("marcas: %+v", s22.Marcas)
	}
	// O averbado digitado não muda os dias com o ATM.
	c = Conferir(a, map[string]float64{"sinop|2026-10-22": 1, "matupa|2026-10-22": 4000})
	if *c.Linhas[0].Averbado != 7200.01 || c.Linhas[1].Situacao != AMenos {
		t.Errorf("digitado em dia com ATM: %v; Matupá %s", *c.Linhas[0].Averbado, c.Linhas[1].Situacao)
	}
	// Os dados assinados levam as averbações (recalcular e PDF).
	sgn, err := a.Codificar([]byte("k"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := Decodificar(sgn, []byte("k"))
	if err != nil || len(b.Averbacoes) != len(a.Averbacoes) || len(b.ATM) != 1 || len(b.NaoTransmitidas) != 1 {
		t.Fatalf("ida e volta: %v", err)
	}
	if txt := textoPDF(t, Conferir(b, nil).PDF("Ana", time.Now())); !strings.Contains(txt, "Outras diferen") || !strings.Contains(txt, "CASCO") {
		t.Error("PDF com o ATM: sem as outras diferenças ou o casco")
	}
	// Só o ATM, sem o relatório do ERP: erro; arquivo que não é nenhum dos dois: erro.
	var e *Erro
	if _, err := LerArquivos([]Entrada{{"ATM.xlsx", atm.Bytes()}}); !errors.As(err, &e) || !strings.Contains(e.Msg, "Falta o relatório de notas") {
		t.Errorf("só o ATM: %v", err)
	}
	vazia := excelize.NewFile()
	var vb bytes.Buffer
	vazia.Write(&vb)
	if _, err := LerArquivos([]Entrada{{"APURAÇÃO.xlsx", erp.Bytes()}, {"outra.xlsx", vb.Bytes()}}); !errors.As(err, &e) || !strings.Contains(e.Msg, "outra.xlsx") {
		t.Errorf("arquivo desconhecido: %v", err)
	}
}

// Bomba zip (01/12/2026): um .xlsx pequeno cujo conteúdo descompactado passa
// do teto é recusado antes de ser lido, sem esgotar a memória.
func TestPlanilhaBombaZip(t *testing.T) {
	f := excelize.NewFile()
	var base bytes.Buffer
	if err := f.Write(&base); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(base.Bytes()), int64(base.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var bomba bytes.Buffer
	zw := zip.NewWriter(&bomba)
	for _, arq := range zr.File {
		w, err := zw.Create(arq.Name)
		if err != nil {
			t.Fatal(err)
		}
		r, _ := arq.Open()
		io.Copy(w, r)
		r.Close()
	}
	w, err := zw.Create("xl/media/bomba.bin")
	if err != nil {
		t.Fatal(err)
	}
	zeros := make([]byte, 1<<20)
	for i := 0; i < (maxDescompactado>>20)+10; i++ {
		w.Write(zeros)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if bomba.Len() > 2<<20 {
		t.Fatalf("arquivo de teste grande demais: %d bytes", bomba.Len())
	}
	_, err = Ler(bytes.NewReader(bomba.Bytes()), "bomba.xlsx")
	if err == nil || !strings.Contains(err.Error(), "até 200 MB de conteúdo") {
		t.Errorf("bomba zip: %v", err)
	}
}

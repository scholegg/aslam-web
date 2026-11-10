package danfe

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

const paginaVenda = "DANFE\r\nDOCUMENTO AUXILIAR DA NOTA FISCAL ELETRÔNICA\r\n" +
	"Nº 000.088.607\r\nSÉRIE 1\r\nCHAVE DE ACESSO\r\n" +
	"5126 0612 3456 7800 0190 5500 1000 0886 0710 1234 5678\r\n" +
	"NATUREZA DA OPERAÇÃO\r\n6118 VENDA DE PRODUÇÃO DO ESTABELECIMENTO\r\n" +
	"PROTOCOLO DE AUTORIZAÇÃO DE USO\r\n151260000123456 - 22/06/2026 14:35:10\r\n" +
	"TRANSPORTADOR / VOLUMES TRANSPORTADOS\r\nPLACA DO VEÍCULO ABC1D23\r\nLACRE 065122/SIF4490\r\n" +
	"QUANTIDADE ESPÉCIE MARCA NUMERAÇÃO PESO BRUTO PESO LÍQUIDO\r\n1.200 CAIXA 12.391,429 11.900,000\r\n" +
	"DADOS DOS PRODUTOS\r\n519,9520 685.270,84\r\n" +
	"INFORMAÇÕES COMPLEMENTARES\r\nNro pedido: 506222. Mot\r\norista JOSÉ. NFe de remessa No 88608\r\n"

func TestParseFileVenda(t *testing.T) {
	notas, ign := ParseFile("a.pdf", []string{paginaVenda, ""}, nil, nil)
	if len(notas) != 1 {
		t.Fatalf("notas: %d", len(notas))
	}
	n := notas[0]
	if n.NumeroNf != "88607" || len(n.Chave) != 44 {
		t.Errorf("número/chave: %q %q", n.NumeroNf, n.Chave)
	}
	if n.Protocolo == nil || n.Protocolo.Format("2006-01-02 15:04:05") != "2026-06-22 14:35:10" {
		t.Errorf("protocolo: %v", n.Protocolo)
	}
	if n.PesoBruto == nil || *n.PesoBruto != 12391.429 {
		t.Errorf("peso bruto: %v", n.PesoBruto)
	}
	if n.NroPedido != "506222" || n.Cfop != "6118" || !n.IsVendaTriangular() || n.RefRemessa != "88608" {
		t.Errorf("pedido/cfop/ref: %q %q %q", n.NroPedido, n.Cfop, n.RefRemessa)
	}
	if !n.Placas["ABC1D23"] || n.Placas["SIF4490"] {
		t.Errorf("placas: %v", n.Placas)
	}
	if len(ign) != 1 {
		t.Errorf("página vazia ignorada: %v", ign)
	}
	if len(n.Divergencias) != 0 {
		t.Errorf("divergências: %v", n.Divergencias)
	}
}

func TestScanners(t *testing.T) {
	// 12 grupos espaçados: como no C#, casam os 11 primeiros (o espaço
	// depois do 11º satisfaz o (?!\d)).
	if got := ExtractChave("1111 5126 0612 3456 7800 0190 5500 1000 0886 0710 1234 5678"); len(got) != 44 || got[:4] != "1111" {
		t.Errorf("chave em sequência longa: %q", got)
	}
	if got := ExtractChave("51260612345678000190550010000886071012345678X"); len(got) != 44 {
		t.Errorf("chave sem espaços: %q", got)
	}
	if got := ExtractChave("512606123456780001905500100008860710123456789"); got != "" {
		t.Errorf("45 dígitos não é chave: %q", got)
	}
	if got := ExtractPlacas("PLACA ABC1234 E XYZ1A23, /QWE1234"); !reflect.DeepEqual(got, []string{"ABC1234", "XYZ1A23"}) {
		t.Errorf("placas: %v", got)
	}
}

func TestParseDocumentoCell(t *testing.T) {
	cases := map[string][]string{
		"88607":           {"88607"},
		"88607-88608":     {"88607", "88608"},
		"88607/88608":     {"88607", "88608"},
		"88607 E 88608":   {"88607", "88608"},
		"88607 A 88609":   {"88607", "88608", "88609"},
		"88607 ATE 88608": {"88607", "88608"},
		"088607":          {"88607"},
	}
	for in, want := range cases {
		if got := ParseDocumentoCell(in); !reflect.DeepEqual(got, want) {
			t.Errorf("ParseDocumentoCell(%q) = %v; quer %v", in, got, want)
		}
	}
	if got := ParseDocumentoCell("1 A 9999"); len(got) != 0 {
		t.Errorf("intervalo grande não expande: %v", got)
	}
}

// Célula Documento forjada (milhares de intervalos) não trava a DANFE.
func TestParseDocumentoCellLimites(t *testing.T) {
	cel := strings.Repeat("100000 A 100199 ", 2000)
	ini := time.Now()
	nfs := ParseDocumentoCell(cel)
	if d := time.Since(ini); d > time.Second {
		t.Errorf("célula forjada levou %s", d)
	}
	if len(nfs) > 500 {
		t.Errorf("NFs: %d", len(nfs))
	}
	if got := ParseDocumentoCell("88607 A 88609 / 88607"); strings.Join(got, ",") != "88607,88608,88609" {
		t.Errorf("célula normal: %v", got)
	}
}

// paginaDestinatario: uma DANFE na ordem em que o PDFium tira o texto das
// notas da Vale Grande: os rótulos, depois os valores (o CNPJ do emitente
// colado à inscrição estadual; o do destinatário colado à data da emissão),
// e só então o título DESTINATÁRIO/REMETENTE; o transportador com o CNPJ
// depois do nome. doc vazio: sem CNPJ/CPF (exportação).
func paginaDestinatario(natureza, nome, doc string) string {
	return "NATUREZA DA OPERAÇÃO\r\nINSCRIÇÃO ESTADUAL INSCRIÇÃO ESTADUAL SUB. TRIBUTARIA CNPJ\r\nCHAVE DE ACESSO\r\n" +
		"Nº \r\nSÉRIE :\r\n3\r\n000.090.783\r\n" + natureza + "\r\n136084842 06.088.741/0005-86\r\n" +
		"BAIRRO DE CHACARAS SINOP 5126 1006 0887 4100 0586 5500 3000 0907 8317 1457 7942\r\nSinop \r\nMT \r\n" +
		"VALE GRANDE INDUSTRIA E\r\nCOMERCIO DE ALIMENTOS S/A\r\nDANFE\r\nPROTOCOLO DE AUTORIZAÇÃO DE USO\r\n151260000123456 - 23/10/2026 10:58:03\r\n" +
		"NOME/RAZÃO SOCIAL CNPJ/CPF DATA DA EMISSÃO\r\nCEP DATA DE SAÍDA/ENTRADA\r\n" + nome + "\r\n" +
		strings.TrimSpace(doc+" 23/10/2026") + "\r\n23/10/2026\r\nDESTINATÁRIO/REMETENTE\r\nCÁLCULO DO IMPOSTO\r\n" +
		"TRANSPORTADOR/VOLUMES TRANSPORTADOS\r\nRAZÃO SOCIAL FRETE POR CONTA CÓDIGO ANTT PLACA DO VEÍCULO UF CNPJ/CPF\r\n" +
		"TRANSPORTES TESTE LTDA 07.520.949/0001-61\r\nQUANTIDADE ESPÉCIE MARCA NUMERAÇÃO PESO BRUTO PESO LIQUIDO\r\n" +
		"9007 02013000 0 90 6923 KG 301,8270\r\n"
}

// O CNPJ é o do destinatário (o colado à data da emissão, não o do
// emitente nem o do transportador), com os dígitos verificadores certos; o
// CFOP da natureza diz se é venda, se é no Brasil e se é a venda com
// remessa (o cliente é quem recebe, na nota de remessa).
func TestDestinatarioENatureza(t *testing.T) {
	const cliente, armazem = "01060735000416", "11222333000181"
	for _, c := range []struct {
		nome, natureza, doc string
		cnpj, cfop          string
		cpf                 bool
		interno, venda      bool
		aOrdem, remessa     bool
	}{
		{"venda", "6101 VENDAS", "01.060.735/0004-16", cliente, "6101", false, true, true, false, false},
		{"venda no estado com ST", "5405 VENDA MERC.ADQ.SUBST.TRIBUTARIA", "01.060.735/0004-16", cliente, "5405", false, true, true, false, false},
		{"venda com remessa (quem comprou)", "6118 VENDA C/REM.P/CONTA E ORDEM TERC.", "01.060.735/0004-16", cliente, "6118", false, true, true, true, false},
		{"remessa (quem recebe)", "6923 REMESSA P/CONTA E ORDEM DE TERC.", "11.222.333/0001-81", armazem, "6923", false, true, false, false, true},
		{"exportação (sem CNPJ)", "7101 VENDA EXPORTACAO", "", "", "7101", false, false, true, false, false},
		{"transferência", "5151 TRANSF.PRODUCAO ESTABELEC.", "06.088.741/0004-03", "06088741000403", "5151", false, true, false, false, false},
		{"devolução", "5202 DEVOLUCAO DE COMPRA P/COMERCIALIZACAO", "01.060.735/0004-16", cliente, "5202", false, true, false, false, false},
		{"pessoa física", "6101 VENDAS", "015.298.931-51", "", "6101", true, true, true, false, false},
		{"CNPJ com dígito errado", "6101 VENDAS", "01.060.735/0004-17", "", "6101", false, true, true, false, false},
		{"natureza sem CFOP", "VENDA DE PRODUÇÃO DO ESTABELECIMENTO", "01.060.735/0004-16", cliente, "", false, false, false, false, false},
	} {
		notas, _ := ParseFile("a.pdf", []string{paginaDestinatario(c.natureza, "CLIENTE DE TESTE LTDA", c.doc)}, nil, nil)
		if len(notas) != 1 || notas[0].NumeroNf != "90783" {
			t.Fatalf("%s: notas %+v", c.nome, notas)
		}
		n := notas[0]
		if n.DestCNPJ != c.cnpj || n.DestCPF != c.cpf || n.Cfop != c.cfop {
			t.Errorf("%s: CNPJ %q cpf=%v CFOP %q", c.nome, n.DestCNPJ, n.DestCPF, n.Cfop)
		}
		if n.MercadoInterno() != c.interno || n.EhVenda() != c.venda || n.IsVendaAOrdem() != c.aOrdem || n.IsRemessa() != c.remessa {
			t.Errorf("%s: interno=%v venda=%v à ordem=%v remessa=%v", c.nome, n.MercadoInterno(), n.EhVenda(), n.IsVendaAOrdem(), n.IsRemessa())
		}
	}
	// Sem a data ao lado, o CNPJ do bloco DESTINATÁRIO / REMETENTE quando os
	// valores vêm depois do título (até o bloco seguinte).
	depois := "DESTINATÁRIO / REMETENTE\r\nNOME / RAZÃO SOCIAL\r\nCLIENTE\r\nCNPJ / CPF\r\n01.060.735/0004-16\r\n" +
		"FATURA / DUPLICATA\r\nTRANSPORTADOR / VOLUMES TRANSPORTADOS\r\nCNPJ / CPF 07.520.949/0001-61"
	if cnpj, cpf := ExtractDestinatario(Flatten(depois, " ")); cnpj != cliente || cpf {
		t.Errorf("valores depois do título: %q", cnpj)
	}
	// Só o emitente e o transportador: nada.
	if cnpj, cpf := ExtractDestinatario(Flatten("136084842 06.088.741/0005-86\r\nTRANSPORTES TESTE LTDA 07.520.949/0001-61", " ")); cnpj != "" || cpf {
		t.Errorf("sem destinatário: %q", cnpj)
	}
}

// A unidade emitente sai, pela ordem, do CNPJ dentro da chave de acesso,
// do CNPJ de uma unidade no cabeçalho e da cidade do cabeçalho.
func TestUnidadeEmitente(t *testing.T) {
	chave := func(cnpj string) string { return "512610" + cnpj + "55003000091133" + "1492916860" }
	casos := []struct{ nome, chave, flat, quer string }{
		{"chave de Sinop", chave("06088741000586"), "", "Sinop"},
		{"chave de Matupá", chave("06088741000403"), "", "Matupá"},
		{"chave de Nova Canaã", chave("06088741000829"), "", "Nova Canaã do Norte"},
		// A chave vence o texto: transferência com as duas cidades no cabeçalho.
		{"chave vence o cabeçalho", chave("06088741000403"), "VALE GRANDE SINOP - MT 06.088.741/0005-86 DESTINATARIO/REMETENTE", "Matupá"},
		// Sem chave (folha ilegível): o CNPJ da unidade no cabeçalho.
		{"CNPJ do cabeçalho", "", "VALE GRANDE 06.088.741/0008-29 CUIABA DESTINATARIO/REMETENTE CLIENTE 06.088.741/0005-86 SINOP - MT", "Nova Canaã do Norte"},
		{"CNPJ sem pontuação", "", "EMITENTE 06088741000403 DESTINATARIO/REMETENTE", "Matupá"},
		// Dois CNPJs de unidades no cabeçalho: vale a cidade com a UF.
		{"dois CNPJs, cidade decide", "", "06.088.741/0005-86 06.088.741/0004-03 RUA A MATUPA/MT DESTINATARIO/REMETENTE", "Matupá"},
		// Chave de outro emitente e sem CNPJ das unidades: a cidade do cabeçalho.
		{"só a cidade", chave("12345678000190"), "FRIALTO AV DAS FIGUEIRAS SINOP - MT DESTINATARIO/REMETENTE CLIENTE MATUPA MT", "Sinop"},
		{"nada conhecido", chave("12345678000190"), "EMITENTE QUALQUER CUIABA - MT DESTINATARIO/REMETENTE SINOP - MT", ""},
	}
	for _, c := range casos {
		if got := UnidadeEmitente(c.chave, c.flat); got != c.quer {
			t.Errorf("%s: UnidadeEmitente = %q; quer %q", c.nome, got, c.quer)
		}
	}
}

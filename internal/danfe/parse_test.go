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

// paginaDestinatario: uma DANFE com o CNPJ do emitente antes do bloco do
// destinatário e os do transportador e do local de entrega depois.
func paginaDestinatario(natureza, destinatario string) string {
	return "RECEBEMOS DE VALE GRANDE INDUSTRIA E COMERCIO DE ALIMENTOS S/A OS PRODUTOS CONSTANTES DA NOTA FISCAL\r\n" +
		"DANFE\r\nNº 000.090.783\r\nSÉRIE 3\r\nCHAVE DE ACESSO\r\n5126 1006 0887 4100 0586 5500 3000 0907 8317 1457 7942\r\n" +
		"VALE GRANDE INDUSTRIA E COMERCIO DE ALIMENTOS S/A\r\nROD BR 163 KM 820 SINOP - MT\r\n" +
		"NATUREZA DA OPERAÇÃO\r\n" + natureza + "\r\nPROTOCOLO DE AUTORIZAÇÃO DE USO\r\n151260000123456 - 22/10/2026 09:30:00\r\n" +
		"INSCRIÇÃO ESTADUAL\r\n136084842\r\nCNPJ\r\n06.088.741/0005-86\r\n" +
		"DESTINATÁRIO / REMETENTE\r\n" + destinatario + "\r\n" +
		"INFORMAÇÕES DO LOCAL DE ENTREGA\r\nCNPJ 59.296.275/0004-00\r\n" +
		"FATURA / DUPLICATA\r\n001 22/11/2026 218.227,19\r\n" +
		"TRANSPORTADOR / VOLUMES TRANSPORTADOS\r\nCNPJ / CPF 07.520.949/0001-61\r\n"
}

// O CNPJ é o do bloco do destinatário (não o do emitente, do local de
// entrega ou do transportador), com os dígitos verificadores certos; e a
// natureza diz se é venda.
func TestDestinatarioENatureza(t *testing.T) {
	krolow := "NOME / RAZÃO SOCIAL\r\nMACRO ATACADO KROLOW LTDA\r\nCNPJ / CPF\r\n01.060.735/0004-16\r\nDATA DA EMISSÃO\r\n22/10/2026\r\nMUNICÍPIO\r\nPELOTAS\r\nUF\r\nRS"
	for _, c := range []struct {
		nome, natureza, dest string
		cnpj                 string
		cpf                  bool
		tipo                 string
	}{
		{"venda", "VENDA DE PRODUÇÃO DO ESTABELECIMENTO", krolow, "01060735000416", false, "VENDA"},
		{"CFOP antes da natureza", "6118 VENDA DE PRODUÇÃO DO ESTABELECIMENTO", krolow, "01060735000416", false, "VENDA"},
		{"rótulos e valores em linhas separadas", "", "NOME / RAZÃO SOCIAL CNPJ / CPF DATA DA EMISSÃO\r\nMACRO ATACADO KROLOW LTDA 01.060.735/0004-16 22/10/2026", "01060735000416", false, ""},
		{"CNPJ sem pontuação", "VENDA", "MACRO ATACADO KROLOW LTDA\r\n01060735000416\r\nIE 0170132811", "01060735000416", false, "VENDA"},
		{"pessoa física", "VENDA", "EDIMILSON MACHADO\r\nCNPJ / CPF\r\n015.298.931-51", "", true, "VENDA"},
		{"exportação (sem CNPJ)", "VENDA DE PRODUÇÃO DO ESTABELECIMENTO PARA O EXTERIOR", "LLC STRONG\r\nCNPJ / CPF\r\n\r\nMUNICÍPIO EXTERIOR UF EX", "", false, "VENDA"},
		{"CNPJ com dígito errado", "VENDA", "CLIENTE\r\n01.060.735/0004-17", "", false, "VENDA"},
		{"remessa por conta e ordem", "6923 REMESSA POR CONTA E ORDEM DE TERCEIROS, EM VENDA À ORDEM", krolow, "01060735000416", false, "REMESSA"},
		{"devolução", "DEVOLUÇÃO DE COMPRA PARA COMERCIALIZAÇÃO", krolow, "01060735000416", false, "DEVOLUCAO"},
		{"transferência", "TRANSFERÊNCIA DE PRODUÇÃO DO ESTABELECIMENTO", "VALE GRANDE\r\n06.088.741/0004-03", "06088741000403", false, "TRANSFERENCIA"},
	} {
		flat := Flatten(paginaDestinatario(c.natureza, c.dest), " ")
		cnpj, cpf := ExtractDestinatario(flat)
		if cnpj != c.cnpj || cpf != c.cpf {
			t.Errorf("%s: CNPJ %q cpf=%v", c.nome, cnpj, cpf)
		}
		if c.tipo != "" {
			if got := ExtractNatureza(flat); got != c.tipo {
				t.Errorf("%s: natureza %q", c.nome, got)
			}
		}
	}
	// Sem o bloco do destinatário: nada (o CNPJ do emitente não vale).
	if cnpj, cpf := ExtractDestinatario(Flatten("EMITENTE CNPJ 06.088.741/0005-86", " ")); cnpj != "" || cpf {
		t.Errorf("sem bloco: %q", cnpj)
	}
	// Na leitura da página: o registro leva o destinatário e a natureza.
	notas, _ := ParseFile("a.pdf", []string{paginaDestinatario("VENDA DE PRODUÇÃO DO ESTABELECIMENTO", krolow)}, nil, nil)
	if len(notas) != 1 || notas[0].DestCNPJ != "01060735000416" || !notas[0].EhVenda() || notas[0].NumeroNf != "90783" {
		t.Errorf("ParseFile: %+v", notas)
	}
}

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
	if len(nfs) > maxDocNotas {
		t.Errorf("NFs: %d", len(nfs))
	}
	if got := ParseDocumentoCell("88607 A 88609 / 88607"); strings.Join(got, ",") != "88607,88608,88609" {
		t.Errorf("célula normal: %v", got)
	}
}

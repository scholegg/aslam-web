package danfe

import (
	"fmt"
	"strings"
	"testing"
)

// chaveTeste monta uma chave de acesso com o dígito verificador certo.
func chaveTeste(modelo, cnpj string, numero int) string {
	base := "51" + "2611" + cnpj + modelo + "001" + fmt.Sprintf("%09d", numero) + "1" + "12345678"
	for dv := 0; dv <= 9; dv++ {
		if k := base + fmt.Sprint(dv); ChaveValida(k) {
			return k
		}
	}
	panic("sem dígito")
}

func emGrupos(k, sep string) string {
	var g []string
	for i := 0; i < len(k); i += 4 {
		g = append(g, k[i:i+4])
	}
	return strings.Join(g, sep)
}

// pontuada: a chave com a pontuação do CNPJ e dos campos, como alguns
// emissores imprimem ("51.2611.15.125.243/0003-95-57-001-000.004.681-103.973.593-0").
func pontuada(k string) string {
	c := k[6:20]
	return k[0:2] + "." + k[2:6] + "." + c[0:2] + "." + c[2:5] + "." + c[5:8] + "/" + c[8:12] + "-" + c[12:14] + "-" + k[20:22] + "-" +
		k[22:25] + "-" + k[25:28] + "." + k[28:31] + "." + k[31:34] + "-" + k[34:35] + k[35:37] + "." + k[37:40] + "." + k[40:43] + "-" + k[43:44]
}

func numeros(ns []NotaCitada) string {
	var out []string
	for _, n := range ns {
		s := n.Numero
		if n.Chave == "" {
			s += "*"
		}
		out = append(out, s)
	}
	return strings.Join(out, ",")
}

func TestChaveValida(t *testing.T) {
	// Chave de NF-e publicada no manual (DV 1).
	if !ChaveValida("52060433009911002506550120000007800267301615") {
		t.Error("chave do manual recusada")
	}
	k := chaveTeste("57", "06088741000586", 1234)
	if !ChaveValida(k) || ChaveValida(k[:43]+string('0'+(k[43]-'0'+1)%10)) || ChaveValida(k[:40]) {
		t.Error("dígito verificador")
	}
	// UF ou mês impossíveis: não é chave, mesmo com o dígito certo.
	for _, base := range []string{"99" + k[2:43], k[:4] + "13" + k[6:43]} {
		for dv := 0; dv <= 9; dv++ {
			if ChaveValida(base + fmt.Sprint(dv)) {
				t.Errorf("chave impossível aceita: %s%d", base, dv)
			}
		}
	}
}

// O CT-e é a 1ª chave de modelo 57 da página; as NF-e são as de modelo 55,
// impressas como os DACTEs reais (juntas, em grupos de 4 com espaço ou
// ponto, pontuadas, em blocos de tamanhos diferentes) ou citadas sem a
// chave (CNPJ, série e número); a 2ª página sem chave de CT-e continua a
// 1ª; páginas de DANFE e de MDF-e no mesmo PDF ficam de fora.
func TestLerDactes(t *testing.T) {
	const sinop, canaa, matupa = "06088741000586", "06088741000829", "06088741000403"
	cte1 := chaveTeste("57", "12345678000199", 1234)
	cte2 := chaveTeste("57", "12345678000199", 1235)
	cte3 := chaveTeste("57", "15125243000395", 4681)
	cte4 := chaveTeste("57", "08643153000592", 3766)
	nf1 := chaveTeste("55", sinop, 90792)
	nf2 := chaveTeste("55", sinop, 90793)
	nf3 := chaveTeste("55", sinop, 90794)
	nf4 := chaveTeste("55", canaa, 93183)
	nf5 := chaveTeste("55", matupa, 203969)
	invalida := nf1[:43] + string('0'+(nf1[43]-'0'+1)%10)
	paginas := []string{
		"DACTE\nCHAVE DE ACESSO\n" + emGrupos(cte1, " ") + "\nDOCUMENTOS ORIGINARIOS\nNF-E " + nf1 + "\nNF-E " + invalida,
		"CONTINUACAO\nNF-E " + emGrupos(nf2, " ") + "\nNF-E " + nf1,
		"DACTE\n" + cte2 + "\nCT-E ANTERIOR " + cte1 + "\nNF-E " + nf3,
		// DANFE da nota no mesmo PDF: não é do CT-e de cima.
		"DANFE\nDOCUMENTO AUXILIAR DA NOTA FISCAL ELETRONICA\n" + emGrupos(nf4, " "),
		// DACTE com a chave pontuada e a nota em blocos de tamanhos diferentes.
		"DACTE\n" + pontuada(cte3) + "\nDOCUMENTOS ORIGINARIOS\nNFE 06.088.741/0008-29 " + nf4[:22] + " " + nf4[22:25] + " " + nf4[25:34] + " " + nf4[34:],
		// DACTE com a chave em grupos com ponto e a nota sem a chave; outra em 3 blocos.
		"DACTE\n" + emGrupos(cte4, ".") + "\nNFE 06.088.741/0005-86 3 / 091837\nNF-E " + nf5[:6] + " " + nf5[6:20] + " " + nf5[20:] + " 1 / 000203969",
		// MDF-e: cita os CT-e, mas não é DACTE.
		"DAMDFE - DOCUMENTO AUXILIAR DE MANIFESTO ELETRONICO DE DOCUMENTOS FISCAIS\nCT-E " + cte2 + "\nNF-E " + nf1,
	}
	ds := LerDactes("frete.pdf", paginas)
	if len(ds) != 4 {
		t.Fatalf("CT-e lidos: %d", len(ds))
	}
	quer := []struct{ num, notas string }{{"1234", "90792,90793"}, {"1235", "90794"}, {"4681", "93183"}, {"3766", "203969,91837*"}}
	for i, q := range quer {
		if ds[i].Numero != q.num || numeros(ds[i].Notas) != q.notas || ds[i].Arquivo != "frete.pdf" {
			t.Errorf("CT-e %d: %s %s, queria %s %s", i+1, ds[i].Numero, numeros(ds[i].Notas), q.num, q.notas)
		}
	}
	if ds[0].Chave != cte1 || ds[2].Chave != cte3 || ds[0].Notas[0].Chave != nf1 {
		t.Error("chaves do CT-e e da nota")
	}
	if u := ds[2].Notas[0].Unidade(); u == "" || u == ds[0].Notas[0].Unidade() {
		t.Errorf("unidade da nota pelo CNPJ: %q", u)
	}
	if UnidadeDaChave(nf1) == "" || NumeroDaChave(nf2) != "90793" {
		t.Errorf("unidade %q / número %q pela chave", UnidadeDaChave(nf1), NumeroDaChave(nf2))
	}
	// Sem chave de CT-e (uma DANFE, por exemplo): nada.
	if ds := LerDactes("danfe.pdf", []string{"DANFE\n" + nf1}); len(ds) != 0 {
		t.Errorf("DANFE lida como CT-e: %+v", ds)
	}
	// Número com mais de 44 dígitos colados não é chave; nem a soma de
	// números soltos que não fecha uma chave válida.
	if ks := ExtrairChaves(nf1 + "9"); len(ks) != 0 {
		t.Errorf("45 dígitos: %v", ks)
	}
	if ks := ExtrairChaves("CNPJ 06.088.741/0005-86 FONE (66) 3511-8020 CEP 78515-000 " + nf1[:30]); len(ks) != 0 {
		t.Errorf("números soltos viraram chave: %v", ks)
	}
	// PDF escaneado: sem texto.
	if !SemTexto([]string{" \n ", ""}) || SemTexto([]string{"DACTE"}) {
		t.Error("PDF sem texto")
	}
}

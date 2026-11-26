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

func emGrupos(k string) string {
	var g []string
	for i := 0; i < len(k); i += 4 {
		g = append(g, k[i:i+4])
	}
	return strings.Join(g, " ")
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
}

// O CT-e é a 1ª chave de modelo 57 da página; as NF-e são as de modelo 55
// (juntas ou em grupos de 4); a 2ª página sem chave de CT-e continua a 1ª;
// um 2º CT-e no mesmo arquivo vira outro.
func TestLerDactes(t *testing.T) {
	cte1 := chaveTeste("57", "12345678000199", 1234)
	cte2 := chaveTeste("57", "12345678000199", 1235)
	nf1 := chaveTeste("55", "06088741000586", 90792)
	nf2 := chaveTeste("55", "06088741000586", 90793)
	nf3 := chaveTeste("55", "06088741000586", 90794)
	invalida := nf1[:43] + string('0'+(nf1[43]-'0'+1)%10)
	paginas := []string{
		"DACTE\nCHAVE DE ACESSO\n" + emGrupos(cte1) + "\nDOCUMENTOS ORIGINARIOS\nNF-E " + nf1 + "\nNF-E " + invalida,
		"CONTINUACAO\nNF-E " + emGrupos(nf2) + "\nNF-E " + nf1,
		"DACTE\n" + cte2 + "\nCT-E ANTERIOR " + cte1 + "\nNF-E " + nf3,
	}
	ds := LerDactes("frete.pdf", paginas)
	if len(ds) != 2 {
		t.Fatalf("CT-e lidos: %d", len(ds))
	}
	if ds[0].Numero != "1234" || ds[0].Chave != cte1 || strings.Join(ds[0].NFes, ",") != nf1+","+nf2 || ds[0].Arquivo != "frete.pdf" {
		t.Errorf("1º CT-e: %+v", ds[0])
	}
	if ds[1].Numero != "1235" || strings.Join(ds[1].NFes, ",") != nf3 {
		t.Errorf("2º CT-e: %+v", ds[1])
	}
	if UnidadeDaChave(nf1) == "" || NumeroDaChave(nf2) != "90793" {
		t.Errorf("unidade %q / número %q pela chave", UnidadeDaChave(nf1), NumeroDaChave(nf2))
	}
	// Sem chave de CT-e (uma DANFE, por exemplo): nada.
	if ds := LerDactes("danfe.pdf", []string{"DANFE\n" + nf1}); len(ds) != 0 {
		t.Errorf("DANFE lida como CT-e: %+v", ds)
	}
	// Número com mais de 44 dígitos colados não é chave.
	if ks := ExtrairChaves(nf1 + "9"); len(ks) != 0 {
		t.Errorf("45 dígitos: %v", ks)
	}
}

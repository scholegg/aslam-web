package municipios

import (
	"math"
	"testing"
)

func TestMunicipios(t *testing.T) {
	if n := Quantos(); n < 5570 {
		t.Fatalf("base com %d municípios", n)
	}
	// Um ponto na Anhanguera, perto de Ribeirão Preto.
	m, d := MaisProximo(-21.19, -47.83)
	if m.String() != "RIBEIRÃO PRETO/SP" || d > 5 {
		t.Errorf("mais próximo: %s a %.1f km", m, d)
	}
	// As cidades de origem do painel (sem acento, em maiúsculas).
	for _, c := range []struct{ nome, quer string }{{"SINOP", "SINOP/MT"}, {"MATUPA", "MATUPÁ/MT"}, {"NOVA CANAA DO NORTE", "NOVA CANAÃ DO NORTE/MT"}} {
		if m, ok := PorNome(c.nome, "MT"); !ok || m.String() != c.quer || math.Abs(m.Lat) < 9 {
			t.Errorf("PorNome(%q) = %s %v", c.nome, m, ok)
		}
	}
	// Nome em mais de um estado: só com a UF preferida.
	if _, ok := PorNome("SANTA HELENA", ""); ok {
		t.Error("Santa Helena (vários estados) sem UF não deveria valer")
	}
	if m, ok := PorNome("santa helena", "pr"); !ok || m.UF != "PR" {
		t.Errorf("Santa Helena no PR: %s %v", m, ok)
	}
	if _, ok := PorNome("CIDADE QUE NAO EXISTE", "MT"); ok {
		t.Error("cidade inexistente encontrada")
	}
}

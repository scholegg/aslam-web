package clientes

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

const (
	krolow  = "01060735000416" // CNPJs reais (dígitos verificadores certos)
	rioVerd = "28744298000163"
)

func abrirTeste(t *testing.T) *Banco {
	t.Helper()
	b, err := Abrir(filepath.Join(t.TempDir(), "clientes.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Fechar() })
	return b
}

// Cada CNPJ entra uma vez (sem nome); o vendedor, o representante e a
// descarga por tonelada são gravados depois, com histórico; um valor
// inválido não grava nada.
func TestCadastro(t *testing.T) {
	ctx := context.Background()
	b := abrirTeste(t)
	ana := Autor{Login: "ana", Nome: "Ana"}

	novos, err := b.Incluir(ctx, ana, []string{krolow, rioVerd}, "DANFE 90783")
	if err != nil || len(novos) != 2 {
		t.Fatalf("incluir: %v %v", novos, err)
	}
	if novos, err = b.Incluir(ctx, ana, []string{rioVerd}, "DANFE 90788"); err != nil || len(novos) != 0 {
		t.Fatalf("incluir de novo: %v %v", novos, err)
	}
	var e *Erro
	if _, err := b.Incluir(ctx, ana, []string{"01060735000417"}, ""); !errors.As(err, &e) {
		t.Errorf("CNPJ com dígito errado: %v", err)
	}

	n, err := b.Gravar(ctx, ana, []Alteracao{{CNPJ: "01.060.735/0004-16", Vendedor: "  João   Silva ", Representante: "Rep Sul", Descarga: "R$ 12,50"},
		{CNPJ: rioVerd, Vendedor: "Maria"}})
	if err != nil || n != 2 {
		t.Fatalf("gravar: %d %v", n, err)
	}
	cs, err := b.PorCNPJ(ctx, []string{krolow, rioVerd, "99999999999999"})
	if err != nil || len(cs) != 2 {
		t.Fatalf("por CNPJ: %v %v", cs, err)
	}
	k := cs[krolow]
	if k.Vendedor != "João Silva" || k.Representante != "Rep Sul" || k.DescargaTon == nil || *k.DescargaTon != 12.5 || k.Pendente() ||
		k.AtualizadoPor != "Ana" || k.CNPJFmt() != "01.060.735/0004-16" {
		t.Errorf("Krolow: %+v", k)
	}
	if r := cs[rioVerd]; r.Vendedor != "Maria" || r.DescargaTon != nil || !r.Pendente() {
		t.Errorf("Rio Verde: %+v", r)
	}

	// Um valor inválido: erro com o CNPJ e nada gravado (nem o válido).
	for _, ruim := range []Alteracao{{CNPJ: rioVerd, Descarga: "abc"}, {CNPJ: rioVerd, Descarga: "-3"}, {CNPJ: rioVerd, Vendedor: strings.Repeat("x", 121)},
		{CNPJ: rioVerd, Representante: "a​b"}} {
		_, err := b.Gravar(ctx, ana, []Alteracao{{CNPJ: krolow, Vendedor: "Outro"}, ruim})
		if !errors.As(err, &e) || !strings.Contains(e.Msg, "28.744.298/0001-63") {
			t.Errorf("inválido %+v: %v", ruim, err)
		}
	}
	if _, err := b.Gravar(ctx, ana, []Alteracao{{CNPJ: "99999999999999", Vendedor: "X"}}); !errors.As(err, &e) {
		t.Errorf("fora do cadastro: %v", err)
	}
	cs, _ = b.PorCNPJ(ctx, []string{krolow})
	if cs[krolow].Vendedor != "João Silva" {
		t.Errorf("gravou parte: %+v", cs[krolow])
	}

	// Histórico: a inclusão e cada campo alterado; gravar igual não muda nada.
	if n, err := b.Gravar(ctx, ana, []Alteracao{{CNPJ: krolow, Vendedor: "João Silva", Representante: "Rep Sul", Descarga: "12,50"}}); err != nil || n != 0 {
		t.Errorf("gravar igual: %d %v", n, err)
	}
	var hist int
	b.r.QueryRow("SELECT COUNT(*) FROM historico WHERE cnpj = ?", krolow).Scan(&hist)
	if hist != 4 {
		t.Errorf("histórico de Krolow: %d", hist)
	}

	lista, err := b.Lista(ctx)
	if err != nil || len(lista) != 2 {
		t.Fatalf("lista: %v %v", lista, err)
	}
	dest := filepath.Join(t.TempDir(), "copia.db")
	if err := b.Backup(ctx, dest); err != nil {
		t.Fatal(err)
	}
	c, err := Abrir(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Fechar()
	if l, _ := c.Lista(ctx); len(l) != 2 {
		t.Errorf("backup: %d clientes", len(l))
	}
}

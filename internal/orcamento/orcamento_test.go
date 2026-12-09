package orcamento

import (
	"bytes"
	"context"
	"math"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

func perto(t *testing.T, nome string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-6*math.Max(1, math.Abs(want)) {
		t.Errorf("%s = %.6f; quer %.6f", nome, got, want)
	}
}

// dadosBase: Matupá com produção em maio e as premissas mínimas.
func dadosBase() *Dados {
	d := &Dados{V: Padroes(), T: map[Chave]string{}}
	set := func(g, u, i string, m int, v float64) { d.V[Chave{g, u, i, m}] = v }
	set(GProd, "3", "kg_entrada_abate", 5, 1_000_000) // 1.000 t
	set(GProd, "3", "kg_desossa", 5, 2_000_000)       // 2.000 t
	set(GProd, "3", "kg_cosso", 5, 280_000)           // 280 t
	set(GProd, "3", "cabecas", 5, 9_000)
	set(GProd, "3", "faturamento", 5, 50_000) // R$ 50 mi
	set(GMix, "3", "SP|carreta", 0, 60)
	set(GMix, "3", "GO|carreta", 0, 40)
	set(GMix, "3", "SP|bitruck", 0, 100)
	set(GMix, "3", "RJ|cosso", 0, 100)
	set(GTar, "mtpcan", "SP|carreta_ant", 0, 10_000)
	set(GTar, "mtpcan", "SP|carreta_reaj", 0, 5)
	set(GTar, "mtpcan", "GO|carreta_ant", 0, 8_000)
	set(GTar, "mtpcan", "SP|bitruck_ant", 0, 9_600)
	set(GTar, "mtpcan", "RJ|cosso_ant", 0, 14_000)
	set(GTar, "mtpcan", "EX|container_ant", 0, 13_500)
	return d
}

func TestVolumesEFreteVenda(t *testing.T) {
	d := dadosBase()
	rev := &Revisao{Ano: 2026, MesCorte: 4}
	r := Calcular(rev, d)
	v := r.Vol["3"][5]
	// miúdos: 1.000 t × (8,6% − 1,35%) = 72,5 t; bucharia 13,5 t
	perto(t, "TMiudos", v.TMiudos, 72.5)
	perto(t, "TBucharia", v.TBucharia, 13.5)
	// ME = 2.000 × 49% + 86 × 45% = 980 + 38,7
	perto(t, "TME", v.TME, 1018.7)
	perto(t, "TMI", v.TMI, 1020+47.3)
	perto(t, "Containers", v.Containers, 1018.7/27)
	perto(t, "TCarreta", v.TCarreta, 1067.3*0.85)
	perto(t, "Bitrucks", v.Bitrucks, 1067.3*0.15/16)
	perto(t, "CarretasMI", v.CarretasMI, 1067.3*0.85/28+280.0/28)

	// Frete de venda: cada veículo com a sua tarifa, capacidade e mix.
	me := 1018.7 * 13500 / 27
	carreta := 1067.3*0.85*0.6*(10000*1.05/28) + 1067.3*0.85*0.4*(8000.0/28)
	bitruck := 1067.3 * 0.15 * (9600.0 / 16) // mix do bitruck (SP 100%), não o da carreta
	cosso := 280.0 * (14000.0 / 28)
	perto(t, "ME", r.Comp("3", CompME, 5), me)
	perto(t, "carreta", r.Comp("3", "carreta", 5), carreta)
	perto(t, "bitruck", r.Comp("3", "bitruck", 5), bitruck)
	perto(t, "cosso", r.Comp("3", "cosso", 5), cosso)
	perto(t, "frete venda", r.Valor(ContaFreteVenda, "3", 5), me+carreta+bitruck+cosso)

	// Pedágio e seguro no próprio mês (o erro 5 da planilha puxava o anterior).
	viagens := v.CarretasMI + v.Bitrucks + v.Containers
	perto(t, "pedágio venda", r.Valor(ContaPedVenda, "3", 5), viagens*1743.33*1.0005)
	perto(t, "pedágio compra", r.Valor(ContaPedCompra, "3", 5), 9000*2.31*1.0005)
	premio := 50_000.0 * 1000 * 0.977 * 0.0004
	perto(t, "seguro", r.Valor(ContaSeguro, "3", 5), premio*1.0738)
	perto(t, "seguro junho", r.Valor(ContaSeguro, "3", 6), 0)

	// Monitoramento: isca e termógrafo por veículo; containers com 2,5 termógrafos de 120 dias.
	veic := v.CarretasMI + v.Bitrucks
	perto(t, "monitoramento", r.Valor(ContaMonit, "3", 5), veic*286+veic*70.71+v.Containers*286+v.Containers*70.74*2.5)

	// Carga/descarga: só Matupá tem carretas, então leva 100% das verbas mensais;
	// as desmarcadas (diárias etc.) aparecem na memória, mas não somam.
	mensal := 100000.0 + 25000 + 130000 + 20500 + 27000 + 22000
	perto(t, "carga/descarga", r.Valor(ContaCargaDesc, "3", 5), mensal+220*v.CarretasCosso)
	fora := 0
	for _, p := range r.Celula(ContaCargaDesc, "3", 5).Parcelas {
		if p.Fora {
			fora++
		}
	}
	if fora != 4 {
		t.Errorf("verbas fora do total na memória = %d; quer 4", fora)
	}
	// Mensalidade Corp (pedágio) fora do total por padrão.
	perto(t, "pedágio venda sem Corp", r.Valor(ContaPedVenda, "3", 5), viagens*1743.33*1.0005)
	d.V[Chave{G: GVerba, I: "corp_pedagio|entra"}] = 1
	perto(t, "pedágio venda com Corp", Calcular(rev, d).Valor(ContaPedVenda, "3", 5), viagens*1743.33*1.0005+599)

	// Até o corte, vale o realizado.
	d.V[Chave{GReal, "3", ContaFreteVenda, 4}] = 123.45
	d.V[Chave{GProd, "3", "kg_desossa", 4}] = 2_000_000
	r = Calcular(rev, d)
	perto(t, "realizado abril", r.Valor(ContaFreteVenda, "3", 4), 123.45)
	if !r.Celula(ContaFreteVenda, "3", 4).Realizado {
		t.Error("abril deveria ser realizado")
	}
}

func TestRateioEntreUnidades(t *testing.T) {
	d := dadosBase()
	d.V[Chave{GProd, "2", "kg_cosso", 5}] = 840_000 // Sinop: 30 carretas c/osso
	rev := &Revisao{Ano: 2026}
	r := Calcular(rev, d)
	mtp, sin := r.Vol["3"][5].CarretasMI, r.Vol["2"][5].CarretasMI
	mensal := 100000.0 + 25000 + 130000 + 20500 + 27000 + 22000
	perto(t, "Sinop", r.Valor(ContaCargaDesc, "2", 5), mensal*sin/(mtp+sin)+220*30)
	perto(t, "soma das verbas mensais", r.Valor(ContaCargaDesc, "3", 5)-220*r.Vol["3"][5].CarretasCosso+r.Valor(ContaCargaDesc, "2", 5)-220*30, mensal)
}

func TestFreteCompra(t *testing.T) {
	d := &Dados{V: Padroes(), T: map[Chave]string{}}
	set := func(i string, v float64) { d.V[Chave{GFC, "2", i, 0}] = v }
	d.V[Chave{GProd, "2", "cabecas", 7}] = 10_000
	// Sinop: carreta 35%, julieta 15%, truck 50%
	set("f1|viag_carreta", 30)
	set("f9|viag_carreta", 10)
	set("f1|tar_carreta", 1000)
	set("f9|tar_carreta", 12)
	set("f2|viag_truck", 5)
	set("f2|tar_truck", 400)
	r := Calcular(&Revisao{Ano: 2026}, d)
	carretas := 10_000 * 0.35 / 45
	trucks := 10_000 * 0.5 / 18
	want := carretas*0.75*1000 + carretas*0.25*12*318 + trucks*400
	perto(t, "frete compra", r.Valor(ContaFreteCompra, "2", 7), want)
	cs := Checar(&Revisao{Ano: 2026}, d, r)
	achou := false
	for _, c := range cs {
		achou = achou || strings.Contains(c.Texto, "Sinop · Julieta: meta de 15")
	}
	if !achou {
		t.Errorf("checagem da julieta sem histórico não apareceu: %+v", cs)
	}
}

func TestChecagensMixETarifa(t *testing.T) {
	d := dadosBase()
	d.V[Chave{GMix, "3", "GO|carreta", 0}] = 30 // soma 90%
	d.V[Chave{GMix, "3", "BA|cosso", 0}] = 0
	delete(d.V, Chave{GTar, "mtpcan", "RJ|cosso_ant", 0})
	r := Calcular(&Revisao{Ano: 2026, MesCorte: 4}, d)
	var txt []string
	for _, c := range Checar(&Revisao{Ano: 2026, MesCorte: 4}, d, r) {
		txt = append(txt, c.Nivel+": "+c.Texto)
	}
	todas := strings.Join(txt, "\n")
	for _, quer := range []string{"Matupá · Carreta caixaria: o mix por UF soma 90,00%", "Matupá · Carreta carne c/osso: UF com mix e tarifa zerada na tabela Mtp/Can (Matupá e Nova Canaã): RJ"} {
		if !strings.Contains(todas, quer) {
			t.Errorf("faltou %q em:\n%s", quer, todas)
		}
	}
}

func TestChaves(t *testing.T) {
	boas := []Chave{{GProd, "3", "cabecas", 5}, {GTransf, "6", "dias", 1}, {GPar, "2", "cap_carreta", 0}, {GPar, "", "isca", 0},
		{GTar, "sinop", "SP|bitruck_reaj", 0}, {GTar, "mtpcan", "EX|container_ant", 0}, {GMix, "6", "TO|cosso", 0},
		{GFC, "3", "f9|tar_truck", 0}, {GVerba, "", "ganchos", 0}, {GVerba, "", "ganchos|entra", 0}, {GAnt, "2", "3436", 12}}
	for _, k := range boas {
		if !ChaveValida(k) {
			t.Errorf("%+v deveria ser válida", k)
		}
	}
	ruins := []Chave{{GProd, "54", "cabecas", 5}, {GProd, "3", "cabecas", 0}, {GTransf, "3", "dias", 1}, {GPar, "", "cap_carreta", 0},
		{GPar, "3", "isca", 0}, {GTar, "jipa", "SP|carreta_ant", 0}, {GTar, "sinop", "XX|carreta_ant", 0}, {GMix, "3", "SP|truck", 0},
		{GFC, "3", "f10|tar_truck", 0}, {GVerba, "", "ganchos|x", 0}, {GAnt, "3", "999", 1}, {"outro", "", "", 0}}
	for _, k := range ruins {
		if ChaveValida(k) {
			t.Errorf("%+v não deveria ser válida", k)
		}
	}
}

func TestBancoRevisoes(t *testing.T) {
	ctx := context.Background()
	b, err := Abrir(filepath.Join(t.TempDir(), "orcamento.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Fechar()
	ana := Autor{Login: "ana", Nome: "Ana"}
	id, err := b.Criar(ctx, ana, NovaRevisao{Ano: 2026, Nome: " RV  maio ", MesCorte: 4})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Criar(ctx, ana, NovaRevisao{Ano: 2026, Nome: "RV maio"}); err == nil || !strings.Contains(err.Error(), "Já existe") {
		t.Fatalf("nome repetido: %v", err)
	}
	rev, _ := b.Revisao(ctx, id)
	if rev.Nome != "RV maio" || rev.MesCorte != 4 || !rev.Aberta() {
		t.Fatalf("revisão: %+v", rev)
	}
	d, _ := b.Dados(ctx, id)
	perto(t, "padrão cap_container Sinop", d.Param("cap_container", "2"), 26)

	// Gravação: célula inválida, conflito e gravação boa.
	_, erros, err := b.Gravar(ctx, ana, id, []Alteracao{{G: GProd, U: "54", I: "cabecas", M: 5, Valor: "10"}}, "valor")
	if err != nil || len(erros) != 1 {
		t.Fatalf("célula inválida: %v %v", erros, err)
	}
	_, erros, _ = b.Gravar(ctx, ana, id, []Alteracao{{G: GPar, U: "2", I: "cap_container", Valor: "27", Orig: "25"}}, "valor")
	if len(erros) != 1 || !strings.Contains(erros[0].Msg, "agora: 26") {
		t.Fatalf("conflito: %v", erros)
	}
	n, erros, err := b.Gravar(ctx, ana, id, []Alteracao{
		{G: GProd, U: "3", I: "kg_desossa", M: 5, Valor: "2.000.000"},
		{G: GPar, U: "2", I: "cap_container", Valor: "26,5", Orig: "26"},
		{G: GTar, U: "mtpcan", I: "SP|destino", Texto: true, Valor: "São Paulo"},
		{G: GMix, U: "3", I: "SP|carreta", Valor: "100"},
		{G: GTar, U: "mtpcan", I: "SP|carreta_ant", Valor: "10.000"},
		{G: GTar, U: "mtpcan", I: "EX|container_ant", Valor: "13500"},
		{G: GPar, U: "", I: "isca", Valor: "", Orig: "286"}, // apaga
	}, "valor")
	if err != nil || len(erros) > 0 || n != 7 {
		t.Fatalf("gravar: n=%d %v %v", n, erros, err)
	}
	d, _ = b.Dados(ctx, id)
	perto(t, "kg_desossa", d.Val(GProd, "3", "kg_desossa", 5), 2_000_000)
	perto(t, "cap_container", d.Param("cap_container", "2"), 26.5)
	if d.T[Chave{G: GTar, U: "mtpcan", I: "SP|destino"}] != "São Paulo" || d.Tem(Chave{G: GPar, I: "isca"}) {
		t.Fatalf("texto ou exclusão: %+v", d.T)
	}
	hs, total, _ := b.Historico(ctx, id, 50)
	if total != 8 || hs[len(hs)-1].Acao != "criar" || !strings.Contains(hs[0].Onde, "Parâmetros gerais · Monitoramento: isca") {
		t.Fatalf("histórico: %d %+v", total, hs)
	}

	// Fechar congela; a fechada não aceita alteração; reabrir libera.
	rev, _ = b.Revisao(ctx, id)
	if err := b.FecharRevisao(ctx, ana, id, rev.Versao); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.Gravar(ctx, ana, id, []Alteracao{{G: GProd, U: "3", I: "cabecas", M: 5, Valor: "1"}}, "valor"); err == nil {
		t.Fatal("gravou numa revisão fechada")
	}
	rev, _ = b.Revisao(ctx, id)
	if rev.Resultado == "" || rev.Status != Fechada {
		t.Fatalf("fechada: %+v", rev)
	}
	d, _ = b.Dados(ctx, id)
	res := Calcular(rev, d)
	AplicarCongelado(res, rev.Resultado)
	if res.Diferencas != 0 || res.TotalGeral(5, 12) <= 0 {
		t.Fatalf("congelado: dif=%d total=%v", res.Diferencas, res.TotalGeral(5, 12))
	}

	// Nova revisão copiada, com o orçamento anterior = resultado da origem.
	id2, err := b.Criar(ctx, ana, NovaRevisao{Ano: 2026, Nome: "RV setembro", MesCorte: 8, Origem: id, AnteriorDaOrigem: true})
	if err != nil {
		t.Fatal(err)
	}
	d2, _ := b.Dados(ctx, id2)
	perto(t, "anterior = origem", d2.Val(GAnt, "3", ContaFreteVenda, 5), math.Round(res.Valor(ContaFreteVenda, "3", 5)*100)/100)
	if d2.T[Chave{G: GTar, U: "mtpcan", I: "SP|destino"}] != "São Paulo" {
		t.Fatal("cópia sem os textos")
	}
	if err := b.Excluir(ctx, ana, id, 0); err == nil {
		t.Fatal("excluiu revisão fechada")
	}
	if err := b.Reabrir(ctx, ana, id, 0); err != nil {
		t.Fatal(err)
	}
	if err := b.Excluir(ctx, ana, id, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Revisao(ctx, id); err != ErrNaoEncontrada {
		t.Fatalf("excluída: %v", err)
	}
}

func TestGradesCobremAsChaves(t *testing.T) {
	// Toda célula de entrada das grades é uma chave válida, e não há
	// cabeçalho repetido numa grade (a importação lê pelo cabeçalho).
	rev := &Revisao{Ano: 2026, MesCorte: 4}
	d := dadosBase()
	gs := TodasGrades(rev, d, Calcular(rev, d), true)
	abas := map[string]bool{}
	for _, g := range gs {
		if abas[g.Aba] || len([]rune(g.Aba)) > 31 || strings.ContainsAny(g.Aba, ":\\/?*[]") {
			t.Errorf("aba %q repetida ou longa", g.Aba)
		}
		abas[g.Aba] = true
		cab := map[string]bool{}
		for _, c := range g.Cols {
			if cab[c.Cabecalho()] {
				t.Errorf("%s: cabeçalho repetido %q", g.Aba, c.Cabecalho())
			}
			cab[c.Cabecalho()] = true
		}
		for _, l := range g.Linhas {
			for _, c := range l.Cels {
				if !c.Edit {
					continue
				}
				ok := ChaveValida(c.K)
				if c.Tipo == TipoTexto {
					ok = TextoValido(c.K)
				}
				if !ok {
					t.Errorf("%s · %s: chave inválida %+v", g.Aba, l.ChaveRotulo(), c.K)
				}
			}
		}
	}
	if len(gs) != 3+2+3+1+3+1+3+3 {
		t.Errorf("grades = %d", len(gs))
	}
}

func TestPlanilhaIdaEVolta(t *testing.T) {
	ctx := context.Background()
	b, err := Abrir(filepath.Join(t.TempDir(), "orcamento.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Fechar()
	ana := Autor{Login: "ana", Nome: "Ana"}
	id, _ := b.Criar(ctx, ana, NovaRevisao{Ano: 2026, Nome: "RV maio", MesCorte: 4})
	rev, _ := b.Revisao(ctx, id)
	d, _ := b.Dados(ctx, id)
	xlsx, err := PlanilhaRevisao(rev, d, Calcular(rev, d))
	if err != nil {
		t.Fatal(err)
	}
	// Preenche como a área faria: produção, mix, tarifa, faixa e verba.
	f, err := excelize.OpenReader(bytes.NewReader(xlsx))
	if err != nil {
		t.Fatal(err)
	}
	f.SetCellValue("Produção Matupá", "F3", 9500)         // cabeças em maio (linha 3 = Cabeças abatidas)
	f.SetCellValue("Mix por UF", "B27", 62.5)             // SP, Matupá, carreta (linha 27 = SP)
	f.SetCellValue("Tarifas Mtp-Can", "B27", "São Paulo") // destino de referência de SP
	f.SetCellValue("Tarifas Mtp-Can", "D27", "10.500,00") // texto com vírgula também vale
	f.SetCellValue("Frete compra Sinop", "B10", "Mais de 200 km")
	f.SetCellValue("Verbas", "E9", "sim")          // diárias de cliente passam a entrar
	f.SetCellValue("Parâmetros gerais", "C2", nil) // apaga a taxa do pedágio
	f.SetCellValue("Produção Matupá", "A40", "Linha estranha")
	var buf bytes.Buffer
	f.Write(&buf)
	alts, rel, err := LerPlanilha(buf.Bytes(), rev, d, Calcular(rev, d))
	if err != nil {
		t.Fatal(err)
	}
	if len(rel.Ignoradas) != 1 || !strings.Contains(rel.Ignoradas[0], "Linha estranha") {
		t.Errorf("ignoradas: %v", rel.Ignoradas)
	}
	n, erros, err := b.Gravar(ctx, ana, id, alts, "importar")
	if err != nil || len(erros) > 0 {
		t.Fatalf("gravar importação: %v %v", erros, err)
	}
	if n != 7 {
		t.Errorf("células alteradas = %d; quer 7", n)
	}
	d, _ = b.Dados(ctx, id)
	perto(t, "cabeças", d.Val(GProd, "3", "cabecas", 5), 9500)
	perto(t, "mix", d.Val(GMix, "3", "SP|carreta", 0), 62.5)
	perto(t, "tarifa", d.Val(GTar, "mtpcan", "SP|carreta_ant", 0), 10500)
	perto(t, "verba", d.Val(GVerba, "", "diarias_cliente|entra", 0), 1)
	if d.Tem(Chave{G: GPar, I: "pedagio_taxa"}) || d.T[Chave{G: GFC, U: "2", I: "f9|nome"}] != "Mais de 200 km" || d.T[Chave{G: GTar, U: "mtpcan", I: "SP|destino"}] != "São Paulo" {
		t.Errorf("texto/exclusão: %+v", d.T)
	}
	// Reimportar o mesmo arquivo não muda nada.
	alts, _, _ = LerPlanilha(buf.Bytes(), rev, d, Calcular(rev, d))
	if n, _, _ := b.Gravar(ctx, ana, id, alts, "importar"); n != 0 {
		t.Errorf("reimportação alterou %d células", n)
	}
	// Saídas do ERP e do BI abrem.
	r := Calcular(rev, d)
	for _, gerar := range []func(*Revisao, *Resultado) ([]byte, error){CargaERP, BIFreteVenda} {
		x, err := gerar(rev, r)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := excelize.OpenReader(bytes.NewReader(x)); err != nil {
			t.Fatal(err)
		}
	}
	if NomeArquivo(rev, "premissas") != "Orcamento-Logistica-RV-maio-2026-premissas.xlsx" {
		t.Errorf("nome: %s", NomeArquivo(rev, "premissas"))
	}
}

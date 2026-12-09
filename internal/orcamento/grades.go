package orcamento

import (
	"strconv"
	"strings"

	"aslam/internal/domain"
)

// ─────────────────────────────────────────────────────────────
//  GRADES: as tabelas de premissas. A mesma definição monta a tela, a
//  planilha exportada e a leitura da planilha importada (linhas pelo
//  rótulo, colunas pelo cabeçalho).
// ─────────────────────────────────────────────────────────────

// Aba da tela.
type Aba struct{ Key, Nome string }

// Abas, na ordem da tela.
var Abas = []Aba{
	{"resumo", "Resumo"}, {"premissas", "Produção"}, {"parametros", "Parâmetros"}, {"tarifas", "Tarifas"}, {"mix", "Mix por UF"},
	{"compra", "Frete compra"}, {"verbas", "Verbas"}, {"anterior", "Orç. anterior"}, {"realizado", "Realizado"},
	{"checagens", "Checagens"}, {"historico", "Histórico"},
}

// AbasGrade: as abas feitas de grades (as que se editam e vão para a
// planilha).
var AbasGrade = []string{"premissas", "parametros", "tarifas", "mix", "compra", "verbas", "anterior", "realizado"}

// AbaValida: a aba existe.
func AbaValida(k string) bool {
	for _, a := range Abas {
		if a.Key == k {
			return true
		}
	}
	return false
}

// Tipos de célula.
const (
	TipoNum   = "num"
	TipoTexto = "texto"
	TipoFlag  = "flag"
)

// ColGrade: uma coluna de valores. U, I e M compõem a chave da célula com
// a linha (U substitui o da linha; I se junta ao da linha com "|").
type ColGrade struct {
	Rotulo, Grupo, Tipo string
	U, I                string
	M                   int
	Calc                bool
	Realizado           bool // mês realizado (sombreado)
	Cls                 string
}

// Cabecalho: o rótulo completo (com o grupo), como na planilha.
func (c ColGrade) Cabecalho() string {
	if c.Grupo != "" {
		return c.Grupo + " · " + c.Rotulo
	}
	return c.Rotulo
}

// CelGrade: uma célula.
type CelGrade struct {
	Edit   bool
	Tipo   string
	K      Chave
	Valor  string // texto do campo (ou o valor exibido, na célula calculada)
	Num    float64
	TemNum bool
	Cls    string
	Dica   string // a célula por extenso (leitor de tela, histórico)
}

// Marcada: a célula de flag está ligada.
func (c CelGrade) Marcada() bool { return c.TemNum && c.Num != 0 }

// LinGrade: uma linha.
type LinGrade struct {
	Rotulos []string
	Dica    string
	Calc    bool
	Cls     string
	Cels    []CelGrade
	g, u, i string
}

// Chave da linha na planilha (os rótulos).
func (l LinGrade) ChaveRotulo() string { return strings.Join(l.Rotulos, "|") }

// GrupoCab: cabeçalho que agrupa colunas.
type GrupoCab struct {
	Rotulo string
	Span   int
}

// Grade: uma tabela de premissas.
type Grade struct {
	Aba, Titulo, Ajuda string // Aba: nome da aba na planilha (até 31 letras)
	Cab                []string
	Cols               []ColGrade
	Linhas             []LinGrade
}

// GruposCab: os grupos do cabeçalho (vazio quando nenhuma coluna tem).
func (g *Grade) GruposCab() []GrupoCab {
	tem := false
	for _, c := range g.Cols {
		tem = tem || c.Grupo != ""
	}
	if !tem {
		return nil
	}
	var out []GrupoCab
	for _, c := range g.Cols {
		if n := len(out); n > 0 && out[n-1].Rotulo == c.Grupo {
			out[n-1].Span++
			continue
		}
		out = append(out, GrupoCab{c.Grupo, 1})
	}
	return out
}

type montador struct {
	d    *Dados
	r    *Resultado
	rev  *Revisao
	edit bool
}

func juntar(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	}
	return a + "|" + b
}

// celula: a célula de entrada da linha na coluna.
func (mt *montador) celula(l *LinGrade, c ColGrade) CelGrade {
	u := l.u
	if c.U != "" {
		u = c.U
	}
	k := Chave{G: l.g, U: u, I: juntar(l.i, c.I), M: c.M}
	cel := CelGrade{Edit: mt.edit, Tipo: c.Tipo, K: k, Cls: c.Cls, Dica: Descrever(k)}
	if c.Realizado {
		cel.Cls = strings.TrimSpace(cel.Cls + " real")
	}
	if c.Tipo == TipoTexto {
		cel.Valor = mt.d.T[k]
		return cel
	}
	if v, ok := mt.d.V[k]; ok {
		cel.Num, cel.TemNum, cel.Valor = v, true, FmtEntrada(v)
	}
	return cel
}

func calcCel(v float64, casas int, cls string) CelGrade {
	return CelGrade{Tipo: TipoNum, Valor: domain.FormatNumberBR(v, casas), Num: v, TemNum: true, Cls: strings.TrimSpace("calc " + cls)}
}

func vazia(cls string) CelGrade {
	return CelGrade{Tipo: TipoNum, Cls: strings.TrimSpace("calc " + cls)}
}

// linhaEntrada: linha só de células de entrada (e as colunas calculadas
// preenchidas por calc, quando houver).
func (mt *montador) linhaEntrada(g *Grade, rot []string, dica, grupo, u, i string, calc func(c ColGrade, cels []CelGrade) CelGrade) {
	l := LinGrade{Rotulos: rot, Dica: dica, g: grupo, u: u, i: i}
	for _, c := range g.Cols {
		if c.Calc {
			if calc != nil {
				l.Cels = append(l.Cels, calc(c, l.Cels))
			} else {
				l.Cels = append(l.Cels, vazia(c.Cls))
			}
			continue
		}
		l.Cels = append(l.Cels, mt.celula(&l, c))
	}
	g.Linhas = append(g.Linhas, l)
}

// somaMeses: a coluna Total das grades mensais (somaReais: em R$, com
// os centavos, como a linha Total).
func somaMeses(c ColGrade, cels []CelGrade) CelGrade { return somaCasas(cels, 0) }

func somaReais(c ColGrade, cels []CelGrade) CelGrade { return somaCasas(cels, 2) }

func somaCasas(cels []CelGrade, casas int) CelGrade {
	s := 0.0
	for _, c := range cels {
		if c.TemNum {
			s += c.Num
		}
	}
	return calcCel(s, casas, "tot")
}

func colsMeses(ate, corte int) []ColGrade {
	var out []ColGrade
	for m := 1; m <= ate; m++ {
		out = append(out, ColGrade{Rotulo: domain.MonthsShortPtBR[m-1], Tipo: TipoNum, M: m, Realizado: m <= corte})
	}
	return append(out, ColGrade{Rotulo: "Total", Tipo: TipoNum, Calc: true, Cls: "tot"})
}

// Grades monta as grades de uma aba. editavel: o usuário pode alterar (a
// revisão está em rascunho e o acesso permite).
func Grades(aba string, rev *Revisao, d *Dados, r *Resultado, editavel bool) []*Grade {
	mt := &montador{d: d, r: r, rev: rev, edit: editavel}
	switch aba {
	case "premissas":
		return mt.premissas()
	case "parametros":
		return mt.parametros()
	case "tarifas":
		return mt.tarifas()
	case "mix":
		return mt.mix()
	case "compra":
		return mt.compra()
	case "verbas":
		return mt.verbas()
	case "anterior":
		return mt.porConta(GAnt, "Anterior", 12)
	case "realizado":
		if rev.MesCorte == 0 {
			return nil
		}
		return mt.porConta(GReal, "Realizado", rev.MesCorte)
	}
	return nil
}

// TodasGrades: as grades de todas as abas (planilha da revisão).
func TodasGrades(rev *Revisao, d *Dados, r *Resultado, editavel bool) []*Grade {
	var out []*Grade
	for _, a := range AbasGrade {
		out = append(out, Grades(a, rev, d, r, editavel)...)
	}
	return out
}

func (mt *montador) premissas() []*Grade {
	var out []*Grade
	for _, un := range Unidades {
		g := &Grade{Aba: "Produção " + un.Nome, Titulo: un.Nome, Cab: []string{"Indicador"}, Cols: colsMeses(12, mt.rev.MesCorte)}
		for _, ind := range Producao {
			mt.linhaEntrada(g, []string{ind.Nome}, ind.Ajuda, GProd, un.Cod, ind.Key, somaMeses)
		}
		if un.Cod == UnidadeTransf {
			for _, ind := range Transferencia {
				mt.linhaEntrada(g, []string{ind.Nome}, ind.Ajuda, GTransf, un.Cod, ind.Key, nil)
			}
		}
		vols := mt.r.Vol[un.Cod]
		derivada := func(nome, dica string, casas int, f func(v Volumes) float64) {
			l := LinGrade{Rotulos: []string{nome}, Dica: dica, Calc: true}
			s := 0.0
			for m := 1; m <= 12; m++ {
				v := f(vols[m])
				s += v
				cls := ""
				if m <= mt.rev.MesCorte {
					cls = "real"
				}
				l.Cels = append(l.Cels, calcCel(v, casas, cls))
			}
			l.Cels = append(l.Cels, calcCel(s, casas, "tot"))
			g.Linhas = append(g.Linhas, l)
		}
		derivada("t miúdos sem bucharia", "Kg abate ÷ 1.000 × (% miúdos − % bucharia).", 1, func(v Volumes) float64 { return v.TMiudos })
		derivada("t bucharia", "Kg abate ÷ 1.000 × % bucharia.", 1, func(v Volumes) float64 { return v.TBucharia })
		derivada("t ME (desossa + miúdos)", "Desossa × % ME + (miúdos + bucharia) × % ME.", 1, func(v Volumes) float64 { return v.TME })
		derivada("t MI (desossa + miúdos)", "O restante da desossa e dos miúdos.", 1, func(v Volumes) float64 { return v.TMI })
		derivada("t MI caixaria em carreta", "t MI × % em carreta.", 1, func(v Volumes) float64 { return v.TCarreta })
		derivada("t MI caixaria em bitruck", "t MI × (100% − % em carreta).", 1, func(v Volumes) float64 { return v.TBitruck })
		derivada("t carne c/osso", "Kg carne c/osso ÷ 1.000.", 1, func(v Volumes) float64 { return v.TCosso })
		derivada("Containers", "t ME ÷ capacidade do container.", 1, func(v Volumes) float64 { return v.Containers })
		derivada("Carretas MI (caixaria + c/osso)", "t caixaria em carreta ÷ capacidade + t c/osso ÷ capacidade.", 1, func(v Volumes) float64 { return v.CarretasMI })
		derivada("Carretas c/osso", "t c/osso ÷ capacidade da carreta c/osso.", 1, func(v Volumes) float64 { return v.CarretasCosso })
		derivada("Bitrucks", "t caixaria em bitruck ÷ capacidade.", 1, func(v Volumes) float64 { return v.Bitrucks })
		if un.Cod == UnidadeTransf {
			derivada("Carretas de transferência", "Peças/dia × dias ÷ peças por carreta.", 1, func(v Volumes) float64 { return v.CarretasTransf })
		}
		out = append(out, g)
	}
	return out
}

func (mt *montador) parametros() []*Grade {
	pu := &Grade{Aba: "Parâmetros por unidade", Titulo: "Por unidade", Cab: []string{"Parâmetro", "Unid."}}
	for _, un := range Unidades {
		pu.Cols = append(pu.Cols, ColGrade{Rotulo: un.Nome, Tipo: TipoNum, U: un.Cod})
	}
	pg := &Grade{Aba: "Parâmetros gerais", Titulo: "Gerais (valem para todas as unidades)", Cab: []string{"Parâmetro", "Unid."},
		Cols: []ColGrade{{Rotulo: "Valor", Tipo: TipoNum}}}
	for _, p := range Params {
		if p.PorUnidade {
			mt.linhaEntrada(pu, []string{p.Nome, p.Unid}, p.Ajuda, GPar, "", p.Key, nil)
		} else {
			mt.linhaEntrada(pg, []string{p.Nome, p.Unid}, p.Ajuda, GPar, "", p.Key, nil)
		}
	}
	return []*Grade{pu, pg}
}

func (mt *montador) tarifas() []*Grade {
	var out []*Grade
	for _, tab := range Tabelas {
		g := &Grade{Aba: "Tarifas " + strings.ReplaceAll(strings.SplitN(tab.Nome, " ", 2)[0], "/", "-"), Titulo: "Tabela " + tab.Nome, Cab: []string{"UF"},
			Ajuda: "Frete por viagem: tabela anterior × (1 + reajuste). O R$/t é o frete ÷ a capacidade do veículo (Parâmetros)."}
		g.Cols = []ColGrade{{Rotulo: "Destino de referência", Tipo: TipoTexto, I: "destino", Cls: "txt"}, {Rotulo: "Km", Tipo: TipoNum, I: "km"}}
		for _, v := range Veiculos {
			g.Cols = append(g.Cols,
				ColGrade{Rotulo: "Tabela anterior", Grupo: v.Nome, Tipo: TipoNum, I: v.Cod + "_ant"},
				ColGrade{Rotulo: "Reajuste %", Grupo: v.Nome, Tipo: TipoNum, I: v.Cod + "_reaj", Cls: "pct"},
				ColGrade{Rotulo: "Vigente", Grupo: v.Nome, Tipo: TipoNum, Calc: true, I: v.Cod})
		}
		for _, uf := range UFs {
			mt.linhaEntrada(g, []string{uf}, "", GTar, tab.Cod, uf, mt.vigente(tab.Cod, uf))
		}
		out = append(out, g)
	}
	ex := &Grade{Aba: "Tarifas container", Titulo: "Container (exportação, Santos)", Cab: []string{"Tabela"},
		Ajuda: "Frete do ME: t ME ÷ capacidade do container × frete por container."}
	ex.Cols = []ColGrade{{Rotulo: "Destino de referência", Tipo: TipoTexto, I: "destino", Cls: "txt"}, {Rotulo: "Km", Tipo: TipoNum, I: "km"},
		{Rotulo: "Tabela anterior", Tipo: TipoNum, I: "container_ant"}, {Rotulo: "Reajuste %", Tipo: TipoNum, I: "container_reaj", Cls: "pct"},
		{Rotulo: "Vigente", Tipo: TipoNum, Calc: true, I: "container"}}
	for _, tab := range Tabelas {
		mt.linhaEntrada(ex, []string{tab.Nome}, "", GTar, tab.Cod, UFExport, mt.vigente(tab.Cod, UFExport))
	}
	return append(out, ex)
}

// vigente: a coluna calculada da tarifa (o I da coluna é o veículo).
func (mt *montador) vigente(tab, uf string) func(c ColGrade, _ []CelGrade) CelGrade {
	return func(c ColGrade, _ []CelGrade) CelGrade {
		if !mt.d.Tem(Chave{G: GTar, U: tab, I: uf + "|" + c.I + "_ant"}) {
			return vazia("")
		}
		return calcCel(Tarifa(mt.d, tab, uf, c.I), 2, "")
	}
}

func (mt *montador) mix() []*Grade {
	g := &Grade{Aba: "Mix por UF", Titulo: "Mix de toneladas por UF", Cab: []string{"UF"},
		Ajuda: "Cada coluna (unidade × veículo) soma 100%. As toneladas de cada veículo vão para as UFs nesta proporção."}
	for _, un := range Unidades {
		for _, v := range Veiculos {
			g.Cols = append(g.Cols, ColGrade{Rotulo: v.Curto + " %", Grupo: un.Nome, Tipo: TipoNum, U: un.Cod, I: v.Cod, Cls: "pct"})
		}
	}
	for _, uf := range UFs {
		mt.linhaEntrada(g, []string{uf}, "", GMix, "", uf, nil)
	}
	tot := LinGrade{Rotulos: []string{"Total"}, Calc: true, Cls: "tot"}
	for ci := range g.Cols {
		s := 0.0
		for _, l := range g.Linhas {
			s += l.Cels[ci].Num
		}
		cls := "tot"
		if s != 0 && (s < 99.995 || s > 100.005) {
			cls += " erro"
		}
		tot.Cels = append(tot.Cels, calcCel(s, 2, cls))
	}
	g.Linhas = append(g.Linhas, tot)
	return []*Grade{g}
}

func (mt *montador) compra() []*Grade {
	var out []*Grade
	for _, un := range Unidades {
		g := &Grade{Aba: "Frete compra " + un.Nome, Titulo: un.Nome, Cab: []string{"Faixa"},
			Ajuda: "Viagens da faixa = cabeças × meta da frota ÷ cabeças por veículo × % da faixa no histórico. R$ = viagens × tarifa; na última faixa, tarifa em R$/km × km médio."}
		g.Cols = []ColGrade{{Rotulo: "Nome", Tipo: TipoTexto, I: "nome", Cls: "txt"}}
		for _, f := range Frotas {
			g.Cols = append(g.Cols, ColGrade{Rotulo: f.Nome, Grupo: "Histórico de viagens", Tipo: TipoNum, I: "viag_" + f.Cod})
		}
		for _, f := range Frotas {
			g.Cols = append(g.Cols, ColGrade{Rotulo: f.Nome, Grupo: "% da faixa", Tipo: TipoNum, Calc: true, I: f.Cod})
		}
		for _, f := range Frotas {
			g.Cols = append(g.Cols, ColGrade{Rotulo: f.Nome, Grupo: "Tarifa (R$/viagem)", Tipo: TipoNum, I: "tar_" + f.Cod})
		}
		for i := 1; i <= NFaixas; i++ {
			dica := ""
			if i == NFaixas {
				dica = "Tarifa em R$/km, multiplicada pelo km médio da unidade (Parâmetros)."
			}
			mt.linhaEntrada(g, []string{strconv.Itoa(i)}, dica, GFC, un.Cod, "f"+strconv.Itoa(i), nil)
		}
		// % da faixa: o histórico da frota em cada faixa.
		for ci, c := range g.Cols {
			if !c.Calc {
				continue
			}
			hc := -1
			for cj, c2 := range g.Cols {
				if c2.I == "viag_"+c.I {
					hc = cj
				}
			}
			s := 0.0
			for _, l := range g.Linhas {
				s += l.Cels[hc].Num
			}
			for li := range g.Linhas {
				if s > 0 {
					g.Linhas[li].Cels[ci] = calcCel(g.Linhas[li].Cels[hc].Num/s*100, 1, "")
				}
			}
		}
		out = append(out, g)
	}
	return out
}

func (mt *montador) verbas() []*Grade {
	g := &Grade{Aba: "Verbas", Titulo: "Verbas", Cab: []string{"Verba", "Conta", "Base de cálculo"},
		Ajuda: "Desmarque \"Entra no total\" para calcular a verba sem somar na conta (como a planilha fazia com diárias, despesa de descarga, itens de container e a mensalidade Corp)."}
	g.Cols = []ColGrade{{Rotulo: "Valor (R$)", Tipo: TipoNum}, {Rotulo: "Entra no total", Tipo: TipoFlag, I: "entra"}}
	for _, v := range Verbas {
		mt.linhaEntrada(g, []string{v.Nome, v.Conta, NomeBase(v.Base)}, "", GVerba, "", v.Key, nil)
	}
	return []*Grade{g}
}

func (mt *montador) porConta(grupo, nome string, ate int) []*Grade {
	var out []*Grade
	for _, un := range Unidades {
		g := &Grade{Aba: nome + " " + un.Nome, Titulo: un.Nome, Cab: []string{"Conta"}, Cols: colsMeses(ate, 0)}
		for _, c := range Contas {
			mt.linhaEntrada(g, []string{c.Cod + " " + c.Nome}, "", grupo, un.Cod, c.Cod, somaReais)
		}
		tot := LinGrade{Rotulos: []string{"Total"}, Calc: true, Cls: "tot"}
		for ci := range g.Cols {
			s := 0.0
			for _, l := range g.Linhas {
				s += l.Cels[ci].Num
			}
			tot.Cels = append(tot.Cels, calcCel(s, 2, "tot"))
		}
		g.Linhas = append(g.Linhas, tot)
		out = append(out, g)
	}
	return out
}

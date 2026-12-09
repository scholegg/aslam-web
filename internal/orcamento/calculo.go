package orcamento

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"aslam/internal/domain"
)

// ─────────────────────────────────────────────────────────────
//  CÁLCULO: das premissas às 7 contas por unidade e mês. Cada valor sai
//  com as parcelas que o formam (a memória de cálculo da tela). Os erros
//  da planilha (seção 6 do mapa) não se repetem: cada veículo tem a sua
//  tarifa, a sua capacidade e o seu mix; o mês é o mesmo em todas as
//  contas; capacidades e mix ficam num lugar só.
// ─────────────────────────────────────────────────────────────

// Volumes de uma unidade num mês.
type Volumes struct {
	TMiudos, TBucharia, TDesossa         float64 // t miúdos sem bucharia, t bucharia, t desossa produzida
	TMEDesossa, TMIDesossa               float64
	TMEMiudos, TMIMiudos                 float64 // miúdos + bucharia
	TME, TMI, TCosso                     float64
	TCarreta, TBitruck                   float64 // caixaria MI por veículo
	Containers                           float64
	CarretasCaixaria, CarretasCosso      float64
	CarretasMI, Bitrucks, CarretasTransf float64
}

// Parcela: um pedaço do valor de uma conta, com a conta feita.
type Parcela struct {
	Rotulo  string
	Formula string
	Valor   float64
	Fora    bool // verba calculada, mas fora do total
}

// Celula: o valor de uma conta numa unidade e mês.
type Celula struct {
	Valor     float64
	Realizado bool
	Parcelas  []Parcela
}

// LinhaFV: uma linha do BI Frete Venda (unidade × veículo × UF × mês).
type LinhaFV struct {
	Unidade, Veiculo, UF string
	Mes                  int
	Pct, T, Tarifa, RpT  float64
	Valor                float64
}

// Componentes do frete de venda (Orçamento Resumo frETE VENDA).
const (
	CompME     = "me"
	CompTransf = "transf"
)

// Componentes: rótulos, na ordem do resumo (os veículos MI no meio).
func Componentes() [][2]string {
	out := [][2]string{{CompME, "ME · container Santos"}}
	for _, v := range Veiculos {
		out = append(out, [2]string{v.Cod, "MI · " + v.Nome})
	}
	return append(out, [2]string{CompTransf, "Transferência Nova Canaã → Sinop"})
}

type celKey struct {
	Conta, U string
	M        int
}

type compKey struct {
	U, Comp string
	M       int
}

// Resultado do cálculo de uma revisão.
type Resultado struct {
	Corte int
	cel   map[celKey]*Celula
	Vol   map[string]*[13]Volumes // unidade → mês (1..12)
	comp  map[compKey]float64
	FV    []LinhaFV
	// Diferencas: células cujo valor congelado no fechamento difere do
	// cálculo atual (o cálculo mudou depois do fechamento).
	Diferencas int
}

// Valor de uma conta numa unidade e mês.
func (r *Resultado) Valor(conta, u string, m int) float64 {
	if c := r.cel[celKey{conta, u, m}]; c != nil {
		return c.Valor
	}
	return 0
}

// Celula de uma conta numa unidade e mês (nil se não existe).
func (r *Resultado) Celula(conta, u string, m int) *Celula { return r.cel[celKey{conta, u, m}] }

// Comp: valor de um componente do frete de venda.
func (r *Resultado) Comp(u, comp string, m int) float64 { return r.comp[compKey{u, comp, m}] }

// Total de uma conta (u vazio: todas as unidades; conta vazia: todas)
// nos meses de..ate.
func (r *Resultado) Total(conta, u string, de, ate int) float64 {
	s := 0.0
	for _, c := range Contas {
		if conta != "" && c.Cod != conta {
			continue
		}
		for _, un := range Unidades {
			if u != "" && un.Cod != u {
				continue
			}
			for m := de; m <= ate; m++ {
				s += r.Valor(c.Cod, un.Cod, m)
			}
		}
	}
	return s
}

// TotalGeral: todas as contas e unidades nos meses de..ate.
func (r *Resultado) TotalGeral(de, ate int) float64 { return r.Total("", "", de, ate) }

func div(a, b float64) float64 {
	if b == 0 {
		return 0
	}
	return a / b
}

// Números nas fórmulas.
func fn(v float64, casas int) string { return domain.FormatNumberBR(v, casas) }
func rs(v float64) string            { return "R$ " + domain.FormatNumberBR(v, 2) }
func pc(v float64) string {
	return strings.TrimSuffix(strings.TrimRight(domain.FormatNumberBR(v, 4), "0"), ",") + "%"
}

// Tarifa vigente (R$ por viagem) de uma UF e veículo numa tabela:
// tabela anterior × (1 + reajuste).
func Tarifa(d *Dados, tabela, uf, veic string) float64 {
	ant := d.Val(GTar, tabela, uf+"|"+veic+"_ant", 0)
	reaj := d.Val(GTar, tabela, uf+"|"+veic+"_reaj", 0)
	return ant * (1 + reaj/100)
}

// CalcVolumes: os volumes de uma unidade num mês.
func CalcVolumes(d *Dados, u string, m int) Volumes {
	p := func(k string) float64 { return d.Param(k, u) }
	kgAbate := d.Val(GProd, u, "kg_entrada_abate", m)
	v := Volumes{}
	v.TMiudos = kgAbate / 1000 * (p("pct_miudos") - p("pct_bucharia")) / 100
	v.TBucharia = kgAbate / 1000 * p("pct_bucharia") / 100
	v.TDesossa = d.Val(GProd, u, "kg_desossa", m) / 1000
	v.TMEDesossa = v.TDesossa * p("desossa_me") / 100
	v.TMIDesossa = v.TDesossa - v.TMEDesossa
	miudos := v.TMiudos + v.TBucharia
	v.TMEMiudos = miudos * p("miudos_me") / 100
	v.TMIMiudos = miudos - v.TMEMiudos
	v.TME = v.TMEDesossa + v.TMEMiudos
	v.TMI = v.TMIDesossa + v.TMIMiudos
	v.TCosso = d.Val(GProd, u, "kg_cosso", m) / 1000
	v.TCarreta = v.TMI * p("mix_carreta") / 100
	v.TBitruck = v.TMI - v.TCarreta
	v.Containers = div(v.TME, p("cap_container"))
	v.CarretasCaixaria = div(v.TCarreta, p("cap_carreta"))
	v.CarretasCosso = div(v.TCosso, p("cap_cosso"))
	v.CarretasMI = v.CarretasCaixaria + v.CarretasCosso
	v.Bitrucks = div(v.TBitruck, p("cap_bitruck"))
	if u == UnidadeTransf {
		v.CarretasTransf = div(d.Val(GTransf, u, "pecas_dia", m)*d.Val(GTransf, u, "dias", m), d.Param("transf_pecas_carreta", ""))
	}
	return v
}

// Calcular: as 7 contas de todas as unidades, mês a mês. Até o mês de
// corte, o valor é o realizado informado.
func Calcular(rev *Revisao, d *Dados) *Resultado {
	r := &Resultado{Corte: rev.MesCorte, cel: map[celKey]*Celula{}, Vol: map[string]*[13]Volumes{}, comp: map[compKey]float64{}}
	for _, u := range Unidades {
		vs := &[13]Volumes{}
		for m := 1; m <= 12; m++ {
			vs[m] = CalcVolumes(d, u.Cod, m)
		}
		r.Vol[u.Cod] = vs
	}
	for m := 1; m <= 12; m++ {
		if m <= rev.MesCorte {
			for _, c := range Contas {
				for _, u := range Unidades {
					v := d.Val(GReal, u.Cod, c.Cod, m)
					r.cel[celKey{c.Cod, u.Cod, m}] = &Celula{Valor: v, Realizado: true,
						Parcelas: []Parcela{{Rotulo: "Realizado", Formula: "informado na aba Realizado", Valor: v}}}
				}
			}
			continue
		}
		somaMI := 0.0
		for _, u := range Unidades {
			somaMI += r.Vol[u.Cod][m].CarretasMI
		}
		for _, u := range Unidades {
			r.calcularMes(d, u, m, somaMI)
		}
	}
	return r
}

func par(rotulo, formula string, valor float64) Parcela {
	return Parcela{Rotulo: rotulo, Formula: formula, Valor: valor}
}

func (r *Resultado) add(conta, u string, m int, p Parcela) {
	k := celKey{conta, u, m}
	c := r.cel[k]
	if c == nil {
		c = &Celula{}
		r.cel[k] = c
	}
	c.Parcelas = append(c.Parcelas, p)
	if !p.Fora {
		c.Valor += p.Valor
	}
}

func (r *Resultado) calcularMes(d *Dados, un Unidade, m int, somaMI float64) {
	u := un.Cod
	v := r.Vol[u][m]
	p := func(k string) float64 { return d.Param(k, u) }
	// Toda conta existe no mês calculado, mesmo zerada.
	for _, c := range Contas {
		if r.cel[celKey{c.Cod, u, m}] == nil {
			r.cel[celKey{c.Cod, u, m}] = &Celula{}
		}
	}

	// ── Frete de venda ──
	if v.TME > 0 {
		tar := Tarifa(d, un.Tabela, UFExport, "container")
		cap := p("cap_container")
		val := v.TME * div(tar, cap)
		r.add(ContaFreteVenda, u, m, par("ME · container Santos",
			fmt.Sprintf("%s t × (%s por container ÷ %s t) = %s containers × %s", fn(v.TME, 1), rs(tar), fn(cap, 1), fn(v.Containers, 1), rs(tar)), val))
		r.comp[compKey{u, CompME, m}] += val
		r.FV = append(r.FV, LinhaFV{Unidade: u, Veiculo: "container", UF: UFExport, Mes: m, Pct: 100, T: v.TME, Tarifa: tar, RpT: div(tar, cap), Valor: val})
	}
	tVeic := map[string]float64{"carreta": v.TCarreta, "bitruck": v.TBitruck, "cosso": v.TCosso}
	for _, ve := range Veiculos {
		t := tVeic[ve.Cod]
		if t == 0 {
			continue
		}
		cap := p(ve.Cap)
		for _, uf := range UFs {
			pct := d.Val(GMix, u, uf+"|"+ve.Cod, 0)
			if pct == 0 {
				continue
			}
			tUF := t * pct / 100
			tar := Tarifa(d, un.Tabela, uf, ve.Cod)
			rpt := div(tar, cap)
			val := tUF * rpt
			r.add(ContaFreteVenda, u, m, par("MI · "+ve.Nome+" · "+uf,
				fmt.Sprintf("%s t × %s (mix) = %s t × %s/t (%s ÷ %s t)", fn(t, 1), pc(pct), fn(tUF, 1), rs(rpt), rs(tar), fn(cap, 1)), val))
			r.comp[compKey{u, ve.Cod, m}] += val
			r.FV = append(r.FV, LinhaFV{Unidade: u, Veiculo: ve.Cod, UF: uf, Mes: m, Pct: pct, T: tUF, Tarifa: tar, RpT: rpt, Valor: val})
		}
	}
	if v.CarretasTransf > 0 {
		fr := d.Param("transf_frete", "")
		val := v.CarretasTransf * fr
		r.add(ContaFreteVenda, u, m, par("Transferência Nova Canaã → Sinop",
			fmt.Sprintf("%s peças/dia × %s dias ÷ %s peças por carreta = %s carretas × %s", fn(d.Val(GTransf, u, "pecas_dia", m), 0),
				fn(d.Val(GTransf, u, "dias", m), 0), fn(d.Param("transf_pecas_carreta", ""), 0), fn(v.CarretasTransf, 1), rs(fr)), val))
		r.comp[compKey{u, CompTransf, m}] += val
		r.FV = append(r.FV, LinhaFV{Unidade: u, Veiculo: "transf", UF: "MT", Mes: m, Tarifa: fr, Valor: val})
	}

	// ── Frete de compra (gado) ──
	cab := d.Val(GProd, u, "cabecas", m)
	if cab > 0 {
		for _, f := range Frotas {
			meta := p("meta_" + f.Cod)
			capG := d.Param(f.Cap, "")
			viagens := div(cab*meta/100, capG)
			hist := 0.0
			for i := 1; i <= NFaixas; i++ {
				hist += d.Val(GFC, u, "f"+strconv.Itoa(i)+"|viag_"+f.Cod, 0)
			}
			if viagens == 0 || hist == 0 {
				continue
			}
			for i := 1; i <= NFaixas; i++ {
				fx := "f" + strconv.Itoa(i)
				h := d.Val(GFC, u, fx+"|viag_"+f.Cod, 0)
				if h == 0 {
					continue
				}
				vf := viagens * h / hist
				tar := d.Val(GFC, u, fx+"|tar_"+f.Cod, 0)
				nome := d.T[Chave{G: GFC, U: u, I: fx + "|nome"}]
				if nome == "" {
					nome = NomeFaixaPadrao(i)
				}
				base := fmt.Sprintf("%s cab × %s ÷ %s cab = %s viagens × %s da faixa = %s viagens", fn(cab, 0), pc(meta), fn(capG, 0), fn(viagens, 1), pc(h/hist*100), fn(vf, 1))
				var val float64
				var formula string
				if i == NFaixas {
					km := p("km_medio")
					val = vf * tar * km
					formula = fmt.Sprintf("%s × %s/km × %s km", base, rs(tar), fn(km, 0))
				} else {
					val = vf * tar
					formula = fmt.Sprintf("%s × %s", base, rs(tar))
				}
				r.add(ContaFreteCompra, u, m, par(f.Nome+" · "+nome, formula, val))
			}
		}
	}

	// ── Pedágio ──
	taxa := d.Param("pedagio_taxa", "")
	viagensVenda := v.CarretasMI + v.Bitrucks + v.Containers
	if viagensVenda > 0 {
		pv := p("pedagio_viagem")
		r.add(ContaPedVenda, u, m, par("Viagens de venda",
			fmt.Sprintf("(carretas MI %s + bitrucks %s + containers %s) × %s × (1 + %s)", fn(v.CarretasMI, 1), fn(v.Bitrucks, 1), fn(v.Containers, 1), rs(pv), pc(taxa)),
			viagensVenda*pv*(1+taxa/100)))
	}
	if cab > 0 {
		pcab := p("pedagio_cabeca")
		r.add(ContaPedCompra, u, m, par("Cabeças abatidas",
			fmt.Sprintf("%s cab × %s × (1 + %s)", fn(cab, 0), rs(pcab), pc(taxa)), cab*pcab*(1+taxa/100)))
	}

	// ── Seguro ──
	if fat := d.Val(GProd, u, "faturamento", m); fat != 0 {
		carne, tx, iof := d.Param("seguro_pct_carne", ""), d.Param("seguro_taxa", ""), d.Param("seguro_iof", "")
		premio := fat * 1000 * carne / 100 * tx / 100
		r.add(ContaSeguro, u, m, par("Prêmio", fmt.Sprintf("R$ %s mil × %s (carne) × %s", fn(fat, 0), pc(carne), pc(tx)), premio))
		r.add(ContaSeguro, u, m, par("IOF", fmt.Sprintf("%s × %s", rs(premio), pc(iof)), premio*iof/100))
	}

	// ── Monitoramento ──
	veic := v.CarretasMI + v.Bitrucks + v.CarretasTransf
	descVeic := fmt.Sprintf("(carretas MI %s + bitrucks %s", fn(v.CarretasMI, 1), fn(v.Bitrucks, 1))
	if u == UnidadeTransf {
		descVeic += fmt.Sprintf(" + transferência %s", fn(v.CarretasTransf, 1))
	}
	descVeic += ")"
	if veic > 0 {
		isca, t20 := d.Param("isca", ""), d.Param("termo20", "")
		r.add(ContaMonit, u, m, par("Isca · carretas e bitrucks", fmt.Sprintf("%s × %s", descVeic, rs(isca)), veic*isca))
		r.add(ContaMonit, u, m, par("Termógrafo 20 dias", fmt.Sprintf("%s × %s", descVeic, rs(t20)), veic*t20))
	}
	if v.Containers > 0 {
		isca, t120, q := d.Param("isca", ""), d.Param("termo120", ""), d.Param("termo120_qtd", "")
		r.add(ContaMonit, u, m, par("Isca · containers", fmt.Sprintf("%s containers × %s", fn(v.Containers, 1), rs(isca)), v.Containers*isca))
		r.add(ContaMonit, u, m, par("Termógrafo 120 dias", fmt.Sprintf("%s containers × %s × %s", fn(v.Containers, 1), rs(t120), fn(q, 1)), v.Containers*t120*q))
	}

	// ── Verbas (carga/descarga e mensalidade de pedágio) ──
	share := div(v.CarretasMI, somaMI)
	for _, vb := range Verbas {
		valor := d.Val(GVerba, "", vb.Key, 0)
		if valor == 0 {
			continue
		}
		fora := d.Val(GVerba, "", vb.Key+"|entra", 0) == 0
		var val float64
		var formula string
		switch vb.Base {
		case BaseMensal:
			val = valor * share
			formula = fmt.Sprintf("%s × %s (%s de %s carretas MI das unidades)", rs(valor), pc(share*100), fn(v.CarretasMI, 1), fn(somaMI, 1))
		case BaseCarretaMI:
			val = valor * v.CarretasMI
			formula = fmt.Sprintf("%s carretas MI × %s", fn(v.CarretasMI, 1), rs(valor))
		case BaseCarretaCosso:
			val = valor * v.CarretasCosso
			formula = fmt.Sprintf("%s carretas c/osso × %s", fn(v.CarretasCosso, 1), rs(valor))
		case BaseContainer:
			val = valor * v.Containers
			formula = fmt.Sprintf("%s containers × %s", fn(v.Containers, 1), rs(valor))
		}
		if val == 0 {
			continue
		}
		if fora {
			formula += " · fora do total (desmarcada em Verbas)"
		}
		r.add(vb.Conta, u, m, Parcela{vb.Nome, formula, val, fora})
	}
}

// Congelar: os valores das contas para guardar no fechamento
// ("conta|unidade|mês" → R$).
func (r *Resultado) Congelar() map[string]float64 {
	out := map[string]float64{}
	for k, c := range r.cel {
		if c.Valor != 0 {
			out[k.Conta+"|"+k.U+"|"+strconv.Itoa(k.M)] = c.Valor
		}
	}
	return out
}

// AplicarCongelado: numa revisão fechada, os valores das contas são os
// gravados no fechamento; conta as células que o cálculo atual daria
// diferente.
func AplicarCongelado(r *Resultado, js string) {
	if js == "" {
		return
	}
	var cong map[string]float64
	if json.Unmarshal([]byte(js), &cong) != nil {
		return
	}
	for _, c := range Contas {
		for _, u := range Unidades {
			for m := 1; m <= 12; m++ {
				k := celKey{c.Cod, u.Cod, m}
				v := cong[c.Cod+"|"+u.Cod+"|"+strconv.Itoa(m)]
				cel := r.cel[k]
				if cel == nil {
					if v == 0 {
						continue
					}
					cel = &Celula{}
					r.cel[k] = cel
				}
				if !iguais(cel.Valor, v) && abs(cel.Valor-v) >= 0.005 {
					r.Diferencas++
					cel.Valor = v
				}
			}
		}
	}
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

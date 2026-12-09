package orcamento

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Níveis das checagens.
const (
	NivelErro  = "erro"  // distorce o valor (tonelagem sem custo, mix ≠ 100%)
	NivelAviso = "aviso" // provável falta de dado
	NivelInfo  = "info"  // para conferir
)

// Checagem: um problema nas premissas, com a aba onde se corrige.
type Checagem struct {
	Nivel, Aba, Texto string
}

// Checar confere as premissas nos meses calculados.
func Checar(rev *Revisao, d *Dados, r *Resultado) []Checagem {
	var out []Checagem
	add := func(nivel, aba, f string, a ...any) { out = append(out, Checagem{nivel, aba, fmt.Sprintf(f, a...)}) }
	de := rev.MesCorte + 1
	periodo := MesCurto(de) + "–dez"
	if de > 12 {
		return nil
	}

	for _, un := range Unidades {
		u := un.Cod
		var soma Volumes
		var semProd, semFat []string
		for m := de; m <= 12; m++ {
			v := r.Vol[u][m]
			soma.TCarreta += v.TCarreta
			soma.TBitruck += v.TBitruck
			soma.TCosso += v.TCosso
			soma.TME += v.TME
			soma.TMI += v.TMI
			if d.Val(GProd, u, "cabecas", m) == 0 && d.Val(GProd, u, "kg_entrada_abate", m) == 0 && d.Val(GProd, u, "kg_desossa", m) == 0 {
				semProd = append(semProd, MesCurto(m))
			} else if d.Val(GProd, u, "faturamento", m) == 0 {
				semFat = append(semFat, MesCurto(m))
			}
		}
		if len(semProd) > 0 {
			add(NivelAviso, "premissas", "%s: sem produção informada (cabeças, kg abate e kg desossa) em %s.", un.Nome, strings.Join(semProd, ", "))
		}
		if len(semFat) > 0 {
			add(NivelAviso, "premissas", "%s: sem faturamento em %s (o seguro fica zerado).", un.Nome, strings.Join(semFat, ", "))
		}

		// Capacidades
		for _, c := range []struct {
			t   float64
			cap string
		}{{soma.TCarreta, "cap_carreta"}, {soma.TBitruck, "cap_bitruck"}, {soma.TCosso, "cap_cosso"}, {soma.TME, "cap_container"}} {
			if c.t > 0 && d.Param(c.cap, u) == 0 {
				p, _ := ParamPorKey(c.cap)
				add(NivelErro, "parametros", "%s: %s está zerada, com %s t a transportar.", un.Nome, p.Nome, fn(c.t, 1))
			}
		}

		// Mix por UF e tarifas
		tVeic := map[string]float64{"carreta": soma.TCarreta, "bitruck": soma.TBitruck, "cosso": soma.TCosso}
		for _, ve := range Veiculos {
			t := tVeic[ve.Cod]
			if t == 0 {
				continue
			}
			s := 0.0
			var semTarifa []string
			tSem := 0.0
			for _, uf := range UFs {
				pct := d.Val(GMix, u, uf+"|"+ve.Cod, 0)
				s += pct
				if pct > 0 && Tarifa(d, un.Tabela, uf, ve.Cod) == 0 {
					semTarifa = append(semTarifa, uf)
					tSem += t * pct / 100
				}
			}
			switch {
			case s == 0:
				add(NivelErro, "mix", "%s · %s: sem mix por UF; %s t (%s) ficam sem frete.", un.Nome, ve.Nome, fn(t, 1), periodo)
			case s < 99.995 || s > 100.005:
				add(NivelErro, "mix", "%s · %s: o mix por UF soma %s%% (deveria ser 100%%); %s t (%s) com frete a %s.", un.Nome, ve.Nome,
					fn(s, 2), fn(t, 1), periodo, map[bool]string{true: "menos", false: "mais"}[s < 100])
			}
			if len(semTarifa) > 0 {
				tab, _ := tabelaPorCod(un.Tabela)
				add(NivelErro, "tarifas", "%s · %s: UF com mix e tarifa zerada na tabela %s: %s (%s t sem custo, %s).", un.Nome, ve.Nome, tab.Nome,
					strings.Join(semTarifa, ", "), fn(tSem, 1), periodo)
			}
		}
		if soma.TME > 0 && Tarifa(d, un.Tabela, UFExport, "container") == 0 {
			tab, _ := tabelaPorCod(un.Tabela)
			add(NivelErro, "tarifas", "%s: frete do container zerado na tabela %s, com %s t de ME (%s).", un.Nome, tab.Nome, fn(soma.TME, 1), periodo)
		}

		// Frete de compra
		cab := 0.0
		for m := de; m <= 12; m++ {
			cab += d.Val(GProd, u, "cabecas", m)
		}
		if cab > 0 {
			metas := 0.0
			for _, f := range Frotas {
				meta := d.Param("meta_"+f.Cod, u)
				metas += meta
				if meta == 0 {
					continue
				}
				if d.Param(f.Cap, "") == 0 {
					add(NivelErro, "parametros", "Frete compra: cabeças por %s zerado.", strings.ToLower(f.Nome))
				}
				hist := 0.0
				var semTar []string
				for i := 1; i <= NFaixas; i++ {
					fx := "f" + strconv.Itoa(i)
					h := d.Val(GFC, u, fx+"|viag_"+f.Cod, 0)
					hist += h
					if h > 0 && d.Val(GFC, u, fx+"|tar_"+f.Cod, 0) == 0 {
						semTar = append(semTar, strconv.Itoa(i))
					}
					if h > 0 && i == NFaixas && d.Param("km_medio", u) == 0 {
						add(NivelErro, "parametros", "%s: km médio acima de 200 km zerado, com viagens de %s na última faixa.", un.Nome, strings.ToLower(f.Nome))
					}
				}
				if hist == 0 {
					add(NivelErro, "compra", "%s · %s: meta de %s%% sem histórico de viagens por faixa; o frete de compra dessa frota fica zerado.", un.Nome, f.Nome, fn(meta, 1))
				}
				if len(semTar) > 0 {
					add(NivelErro, "compra", "%s · %s: faixa(s) %s com viagens no histórico e tarifa zerada.", un.Nome, f.Nome, strings.Join(semTar, ", "))
				}
			}
			if metas < 99.995 || metas > 100.005 {
				add(NivelAviso, "parametros", "%s: as metas de frota do frete de compra somam %s%% (deveriam somar 100%%).", un.Nome, fn(metas, 1))
			}
		}

		// Realizado
		if rev.MesCorte > 0 {
			s := 0.0
			for m := 1; m <= rev.MesCorte; m++ {
				for _, c := range Contas {
					s += d.Val(GReal, u, c.Cod, m)
				}
			}
			if s == 0 {
				add(NivelInfo, "realizado", "%s: jan–%s sem realizado informado (esses meses ficam zerados no Resumo).", un.Nome, MesCurto(rev.MesCorte))
			}
		}
	}

	// Transferência
	pecas := 0.0
	for m := de; m <= 12; m++ {
		pecas += d.Val(GTransf, UnidadeTransf, "pecas_dia", m) * d.Val(GTransf, UnidadeTransf, "dias", m)
	}
	if pecas > 0 && d.Param("transf_pecas_carreta", "") == 0 {
		add(NivelErro, "parametros", "Transferência: peças por carreta zerado, com peças a transferir.")
	}

	// Orçamento anterior
	temAnt := false
	for k := range d.V {
		if k.G == GAnt {
			temAnt = true
			break
		}
	}
	if !temAnt {
		add(NivelInfo, "anterior", "Sem orçamento anterior: a comparação do Resumo fica zerada.")
	}

	// Verbas fora do total (item 15 do mapa da planilha)
	var fora []string
	for _, v := range Verbas {
		if d.Val(GVerba, "", v.Key, 0) != 0 && d.Val(GVerba, "", v.Key+"|entra", 0) == 0 {
			fora = append(fora, v.Nome)
		}
	}
	if len(fora) > 0 {
		add(NivelInfo, "verbas", "Calculadas, mas fora do total: %s.", strings.Join(fora, ", "))
	}

	if r.Diferencas > 0 {
		add(NivelAviso, "resumo", "%d valor(es) congelado(s) no fechamento diferem do cálculo atual (o cálculo mudou depois do fechamento). O Resumo e as saídas mostram os valores do fechamento.", r.Diferencas)
	}

	ordem := map[string]int{NivelErro: 0, NivelAviso: 1, NivelInfo: 2}
	sort.SliceStable(out, func(i, j int) bool { return ordem[out[i].Nivel] < ordem[out[j].Nivel] })
	return out
}

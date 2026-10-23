package averbacao

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"aslam/internal/domain"
	"aslam/internal/relpdf"
)

// Cores do relatório impresso (fundo branco): tinta, apoio e as duas
// séries (validadas para o fundo claro).
var (
	pdfTinta  = relpdf.Hex("#1f2328")
	pdfApoio  = relpdf.Hex("#5f6368")
	pdfFraco  = relpdf.Hex("#8a9099")
	pdfLinha  = relpdf.Hex("#d5d9de")
	pdfFundo  = relpdf.Hex("#f4f5f7")
	pdfFat    = relpdf.Hex("#2a78d6") // faturamento das categorias
	pdfAverb  = relpdf.Hex("#eb6834") // averbado
	pdfBom    = relpdf.Hex("#0b7a0b")
	pdfRuim   = relpdf.Hex("#b42318")
	pdfAlerta = relpdf.Hex("#9a5b00")
)

const (
	pdfMargem = 40.0
	pdfLarg   = relpdf.Largura - 2*pdfMargem
	pdfTopo   = 44.0
	pdfFim    = relpdf.Altura - 46
)

type relatorio struct {
	d *relpdf.Doc
	y float64
}

// cabe: começa outra página se não houver h pontos livres.
func (r *relatorio) cabe(h float64) {
	if r.y+h > pdfFim {
		r.d.Pagina()
		r.y = pdfTopo
	}
}

func (r *relatorio) titulo(s string) {
	r.cabe(40)
	r.y += 14
	r.d.Texto(pdfMargem, r.y, 11.5, true, pdfTinta, s)
	r.y += 6
}

func (r *relatorio) paragrafo(s string, tam float64, cor relpdf.Cor) {
	for _, l := range r.d.Quebrar(s, pdfLarg, tam, false) {
		r.cabe(tam + 3)
		r.y += tam + 3
		r.d.Texto(pdfMargem, r.y, tam, false, cor, l)
	}
}

func moedaBR(v float64) string { return "R$ " + domain.FormatNumberBR(v, 2) }

// moedaCurta: "R$ 37,6 mi", "R$ 980 mil" (rótulos dos gráficos).
func moedaCurta(v float64) string {
	a := math.Abs(v)
	switch {
	case a >= 1e6:
		return "R$ " + domain.FormatNumberBR(v/1e6, 1) + " mi"
	case a >= 1e3:
		return "R$ " + domain.FormatNumberBR(v/1e3, 0) + " mil"
	}
	return "R$ " + domain.FormatNumberBR(v, 0)
}

// coluna de tabela: título, largura e alinhamento à direita.
type coluna struct {
	tit     string
	larg    float64
	direita bool
}

// tabela com o cabeçalho repetido a cada página.
func (r *relatorio) tabela(cols []coluna, linhas [][]string, total []string) {
	const tam, alt = 7.6, 13.0
	cab := func() {
		r.cabe(alt * 2)
		x := pdfMargem
		r.y += alt
		for _, c := range cols {
			if c.direita {
				r.d.TextoDireita(x+c.larg-4, r.y-3.5, 6.8, true, pdfApoio, strings.ToUpper(c.tit))
			} else {
				r.d.Texto(x+4, r.y-3.5, 6.8, true, pdfApoio, strings.ToUpper(c.tit))
			}
			x += c.larg
		}
		r.d.Linha(pdfMargem, r.y, pdfMargem+pdfLarg, r.y, .8, pdfLinha)
	}
	linha := func(l []string, negrito bool, zebra bool) {
		if r.y+alt > pdfFim {
			r.d.Pagina()
			r.y = pdfTopo
			cab()
		}
		if zebra {
			r.d.Retangulo(pdfMargem, r.y, pdfLarg, alt, pdfFundo)
		}
		r.y += alt
		x := pdfMargem
		for i, c := range cols {
			s := ""
			if i < len(l) {
				s = r.d.Caber(l[i], c.larg-8, tam, negrito)
			}
			if c.direita {
				r.d.TextoDireita(x+c.larg-4, r.y-3.8, tam, negrito, pdfTinta, s)
			} else {
				r.d.Texto(x+4, r.y-3.8, tam, negrito, pdfTinta, s)
			}
			x += c.larg
		}
	}
	cab()
	for i, l := range linhas {
		linha(l, false, i%2 == 1)
	}
	if total != nil {
		linha(total, true, false)
		r.d.Linha(pdfMargem, r.y-alt, pdfMargem+pdfLarg, r.y-alt, .6, pdfLinha)
	}
	r.y += 4
}

// cartoes: os números principais, lado a lado.
func (r *relatorio) cartoes(itens [][2]string, cores []relpdf.Cor) {
	const alt = 44.0
	r.cabe(alt + 10)
	r.y += 8
	gap := 8.0
	w := (pdfLarg - gap*float64(len(itens)-1)) / float64(len(itens))
	for i, it := range itens {
		x := pdfMargem + float64(i)*(w+gap)
		r.d.Retangulo(x, r.y, w, alt, pdfFundo)
		rot, tr := strings.ToUpper(it[0]), 6.8
		for tr > 5.6 && r.d.Medida(rot, tr, true) > w-14 {
			tr -= .2
		}
		r.d.Texto(x+9, r.y+14, tr, true, pdfApoio, r.d.Caber(rot, w-14, tr, true))
		cor := pdfTinta
		if i < len(cores) {
			cor = cores[i]
		}
		tam := 12.0 // o valor inteiro, com a fonte menor se não couber
		for tam > 8 && r.d.Medida(it[1], tam, true) > w-14 {
			tam -= .5
		}
		r.d.Texto(x+9, r.y+33, tam, true, cor, r.d.Caber(it[1], w-14, tam, true))
	}
	r.y += alt + 6
}

// graficoUnidades: barras agrupadas por unidade (faturamento × averbado).
func (r *relatorio) graficoUnidades(c *Conferencia) {
	const alt = 150.0
	r.cabe(alt + 50)
	// Legenda (duas séries: a cor não fica sozinha).
	r.y += 10
	lx := pdfMargem
	for _, s := range []struct {
		nome string
		cor  relpdf.Cor
	}{{"Faturamento das categorias", pdfFat}, {"Averbado", pdfAverb}} {
		r.d.Retangulo(lx, r.y-7, 9, 9, s.cor)
		r.d.Texto(lx+13, r.y, 8, false, pdfApoio, s.nome)
		lx += 26 + r.d.Medida(s.nome, 8, false)
	}
	r.y += 8
	topo, base := r.y+12, r.y+alt
	max := 0.0
	for _, t := range c.PorUnidade {
		max = math.Max(max, math.Max(t.Faturamento, t.Averbado))
	}
	if max <= 0 {
		max = 1
	}
	escala := niceMax(max)
	for k := 0; k <= 4; k++ {
		v := escala * float64(k) / 4
		y := base - (base-topo)*float64(k)/4
		r.d.Linha(pdfMargem+46, y, pdfMargem+pdfLarg, y, .4, pdfLinha)
		r.d.TextoDireita(pdfMargem+42, y+2.5, 6.8, false, pdfFraco, moedaCurta(v))
	}
	area := pdfLarg - 50
	grupo := area / float64(len(c.PorUnidade))
	barra := math.Min(46, grupo*0.3)
	for i, t := range c.PorUnidade {
		gx := pdfMargem + 50 + float64(i)*grupo
		cx := gx + grupo/2
		for j, s := range []struct {
			v   float64
			cor relpdf.Cor
		}{{t.Faturamento, pdfFat}, {t.Averbado, pdfAverb}} {
			x := cx - barra - 1 + float64(j)*(barra+2)
			h := (base - topo) * s.v / escala
			if h > 0 {
				r.d.Retangulo(x, base-h, barra, h, s.cor)
			}
			r.d.TextoCentro(x+barra/2, base-h-3, 6.8, false, pdfTinta, moedaCurta(s.v))
		}
		r.d.TextoCentro(cx, base+11, 8.5, true, pdfTinta, t.U.Nome)
		dif := t.Diferenca
		cor := pdfBom
		if centavos(dif) > 0 {
			cor = pdfAlerta
		} else if centavos(dif) < 0 {
			cor = pdfRuim
		}
		if t.Faturamento == 0 && t.Averbado == 0 && t.SemAverbado > 0 {
			r.d.TextoCentro(cx, base+21, 7.2, false, pdfFraco, "sem averbado")
		} else {
			r.d.TextoCentro(cx, base+21, 7.2, false, cor, "diferença "+moedaBR(dif))
		}
	}
	r.d.Linha(pdfMargem+46, base, pdfMargem+pdfLarg, base, .8, pdfApoio)
	r.y = base + 30
}

// graficoMotivos: barras horizontais do averbado fora das categorias.
func (r *relatorio) graficoMotivos(c *Conferencia) {
	if len(c.PorMotivo) == 0 {
		r.paragrafo("Nenhuma nota fora das categorias foi identificada nas sobras de averbado.", 8.5, pdfApoio)
		r.y += 4
		return
	}
	const alt, rot = 16.0, 170.0
	max := 0.0
	for _, b := range c.PorMotivo {
		max = math.Max(max, b.Valor)
	}
	area := pdfLarg - rot - 110
	for _, b := range c.PorMotivo {
		r.cabe(alt + 2)
		r.d.Texto(pdfMargem, r.y+11, 8, false, pdfTinta, r.d.Caber(b.Rotulo, rot-8, 8, false))
		w := area * b.Valor / max
		r.d.Retangulo(pdfMargem+rot, r.y+3, math.Max(w, 1.5), alt-6, pdfAverb)
		r.d.Texto(pdfMargem+rot+w+6, r.y+11, 8, false, pdfTinta, fmt.Sprintf("%s · %d nota(s)", moedaBR(b.Valor), b.Notas))
		r.y += alt
	}
	r.y += 6
}

// niceMax: o topo do eixo, arredondado para cima (1, 2, 2,5 ou 5 × 10^n).
func niceMax(v float64) float64 {
	p := math.Pow(10, math.Floor(math.Log10(v)))
	for _, m := range []float64{1, 2, 2.5, 5, 10} {
		if v <= m*p {
			return m * p
		}
	}
	return 10 * p
}

func notasTabela(xs []Apontada, motivo bool) ([][]string, []string) {
	var linhas [][]string
	soma := 0.0
	for _, x := range xs {
		cat := "Categoria " + strconv.Itoa(x.Categoria)
		if motivo {
			cat = x.MotivoFora()
		}
		if x.Detalhe != "" {
			cat += " · " + x.Detalhe
		}
		if !x.Certa {
			cat += " · provável"
		}
		linhas = append(linhas, []string{FmtData(x.Data), x.NomeUnidade(), x.Numero, x.Destinatario, x.UF, cat, domain.FormatNumberBR(x.Valor, 2)})
		soma += x.Valor
	}
	return linhas, []string{"Total", "", fmt.Sprintf("%d nota(s)", len(xs)), "", "", "", domain.FormatNumberBR(soma, 2)}
}

// ResumoTexto: as ocorrências do dia ("fora das categorias: 90787 · outro dia: 90653").
func (l *Linha) ResumoTexto() string {
	var ps []string
	for _, r := range l.Resumo() {
		ps = append(ps, r.Tipo.Curto()+": "+r.Numeros)
	}
	return strings.Join(ps, " · ")
}

// ResumoContagem: as ocorrências do dia contadas ("4 fora categ., 2 fora período").
func (l *Linha) ResumoContagem() string {
	var ps []string
	for _, r := range l.Resumo() {
		n := 0
		for _, o := range l.Ocorrencias {
			if o.Tipo == r.Tipo {
				n++
			}
		}
		ps = append(ps, fmt.Sprintf("%d %s", n, r.Tipo.Sigla()))
	}
	return strings.Join(ps, ", ")
}

// OrigemAverbado: de onde veio o averbado (cabeçalho do PDF e da tela).
func (a *Arquivo) OrigemAverbado() string {
	if len(a.ATM) == 0 {
		return "o total de cada dia, informado na tela"
	}
	var ps []string
	for _, r := range a.ATM {
		ps = append(ps, fmt.Sprintf("%s (embarque de %s a %s)", r.NomesUnidades(), FmtData(r.De), FmtData(r.Ate)))
	}
	return "o relatório do ATM de " + strings.Join(ps, "; ") + ", nota a nota; nos demais dias, o total informado na tela"
}

// PDF: o relatório da conferência, com os gráficos e as notas.
func (c *Conferencia) PDF(quem string, quando time.Time) []byte {
	a := c.Arquivo
	r := &relatorio{d: relpdf.Novo("Conferência da averbação"), y: pdfTopo}
	r.y += 6
	r.d.Texto(pdfMargem, r.y, 17, true, pdfTinta, "Conferência da averbação")
	r.y += 6
	r.paragrafo(fmt.Sprintf("Emissão de %s a %s · arquivo %s · gerado em %s por %s.", FmtData(a.De), FmtData(a.Ate), a.Nome,
		quando.In(domain.Loc).Format("02/01/2006 15:04"), quem), 8.5, pdfApoio)
	r.paragrafo("Faturamento das categorias: "+RegraTexto()+" Averbado: "+a.OrigemAverbado()+" (valor da mercadoria, pelo dia do embarque; o contêiner fica à parte).", 7.6, pdfFraco)
	if c.ComATM {
		r.paragrafo("Com o ATM, cada diferença é explicada nota a nota. Sem ele, pelas notas cuja soma dá exatamente a diferença (prováveis).", 7.6, pdfFraco)
	} else {
		r.paragrafo("As diferenças são explicadas pelas notas cuja soma dá exatamente o valor (sobra: notas fora das categorias; falta: notas das categorias).", 7.6, pdfFraco)
	}
	for _, av := range a.Avisos {
		r.paragrafo("Atenção: "+av, 7.8, pdfRuim)
	}

	difCor := pdfBom
	if centavos(c.Diferenca) > 0 {
		difCor = pdfAlerta
	} else if centavos(c.Diferenca) < 0 {
		difCor = pdfRuim
	}
	cartoes := [][2]string{
		{"Faturado", moedaBR(c.Conferido)},
		{"Averbado", moedaBR(c.Averbado)},
		{"Diferença", moedaBR(c.Diferenca)},
		{"Averbado fora", moedaBR(c.TotalAverbadasFora)},
		{"Não averbado", moedaBR(c.TotalNaoAverb)},
	}
	naoCor := pdfBom
	if centavos(c.TotalNaoAverb) > 0 {
		naoCor = pdfRuim
	}
	cores := []relpdf.Cor{pdfTinta, pdfTinta, difCor, pdfAlerta, naoCor}
	if c.ComATM {
		cartoes = append(cartoes, [2]string{"Casco (contêiner)", moedaBR(c.Casco)})
	}
	r.cartoes(cartoes, cores)
	partes := []string{}
	for _, s := range Situacoes {
		partes = append(partes, fmt.Sprintf("%s: %d", s.Nome(), c.Contagem[s]))
	}
	resumo := strings.Join(partes, " · ") + " (dias × unidade)."
	if c.SemAverbado > 0 {
		resumo += " Sem averbado informado: " + moedaBR(c.SemAverbado) + " de faturamento fora da conta."
	}
	r.paragrafo(resumo, 8.2, pdfApoio)

	r.titulo("Faturamento das categorias × averbado, por unidade")
	r.paragrafo("Somente os dias com averbado informado.", 7.6, pdfFraco)
	r.graficoUnidades(c)

	r.titulo("Averbado fora das categorias, por categoria")
	if c.ComATM {
		r.paragrafo("Notas averbadas no ATM que não entram na regra (valor averbado).", 7.6, pdfFraco)
	} else {
		r.paragrafo("Notas que não entram na regra e cuja soma é exatamente a sobra de averbado do dia: prováveis averbações indevidas.", 7.6, pdfFraco)
	}
	r.graficoMotivos(c)

	cols := []coluna{{"Data", 50, false}, {"Unidade", 56, false}, {"Nota", 42, false}, {"Destinatário", 110, false}, {"UF", 20, false},
		{"Categoria", 160, false}, {"Valor", 77, true}}
	r.titulo("Notas averbadas fora das categorias")
	if len(c.AverbadasFora) == 0 {
		r.paragrafo("Nenhuma.", 8.2, pdfApoio)
	} else {
		ls, tot := notasTabela(c.AverbadasFora, true)
		r.tabela(cols, ls, tot)
	}
	r.titulo("Notas das categorias não averbadas")
	if len(c.NaoAverbadas) == 0 {
		r.paragrafo("Nenhuma.", 8.2, pdfApoio)
	} else {
		ls, tot := notasTabela(c.NaoAverbadas, false)
		r.tabela(cols, ls, tot)
	}
	if c.ComATM {
		r.titulo("Outras diferenças da averbação (ATM)")
		if len(c.Ocorrencias) == 0 {
			r.paragrafo("Nenhuma.", 8.2, pdfApoio)
		} else {
			r.paragrafo("Valor positivo: averbado a mais no dia; negativo: a menos.", 7.6, pdfFraco)
			var ls [][]string
			for _, o := range c.Ocorrencias {
				ls = append(ls, []string{FmtData(o.Data), o.Nota.NomeUnidade(), o.Nota.Numero, o.Tipo.Nome(), o.Detalhe, domain.FormatNumberBR(o.Valor, 2)})
			}
			r.tabela([]coluna{{"Data", 50, false}, {"Unidade", 56, false}, {"Nota", 42, false}, {"Situação", 112, false}, {"Detalhe", 178, false},
				{"Valor", 77, true}}, ls, nil)
		}
	}
	dias := []coluna{{"Data", 48, false}, {"Unidade", 54, false}, {"Faturamento", 70, true}, {"Averbado", 70, true}, {"Diferença", 66, true},
		{"Situação", 66, false}, {"Notas que explicam", 141, false}}
	linhaDia := func(l *Linha) []string {
		var ns []string
		for _, n := range l.Explicam {
			ns = append(ns, n.Numero)
		}
		exp := strings.Join(ns, ", ")
		if l.ATM {
			exp = l.ResumoContagem()
		}
		if l.Situacao == AMais || l.Situacao == AMenos {
			if !l.Explicada {
				exp = "sem combinação"
				if l.ATM {
					exp = "confira: as notas não somam a diferença"
				}
			}
		}
		return []string{FmtData(l.Data), l.Unidade.Nome, domain.FormatNumberBR(l.Faturamento, 2), FmtValor(l.Averbado), FmtValor(l.Diferenca()), l.Situacao.Nome(), exp}
	}
	if len(c.SemExplicacao) > 0 {
		r.titulo("Diferenças sem notas que as expliquem")
		r.paragrafo("As notas do dia não somam a diferença: confira (nota de outro dia, averbado digitado errado ou notas faltando no relatório).", 7.6, pdfFraco)
		var ls [][]string
		for _, l := range c.SemExplicacao {
			ls = append(ls, linhaDia(l))
		}
		r.tabela(dias, ls, nil)
	}
	r.titulo("Conferência por dia")
	var ls [][]string
	for _, l := range c.Linhas {
		ls = append(ls, linhaDia(l))
	}
	r.tabela(dias, ls, []string{"Total", "", domain.FormatNumberBR(c.Faturamento, 2), domain.FormatNumberBR(c.Averbado, 2), domain.FormatNumberBR(c.Diferenca, 2), "", ""})

	// Rodapé em todas as páginas.
	total := r.d.Paginas()
	for i := 0; i < total; i++ {
		r.d.NaPagina(i)
		r.d.Linha(pdfMargem, relpdf.Altura-34, pdfMargem+pdfLarg, relpdf.Altura-34, .5, pdfLinha)
		r.d.Texto(pdfMargem, relpdf.Altura-22, 7.2, false, pdfFraco, "Aslam · Conferência da averbação · "+FmtData(a.De)+" a "+FmtData(a.Ate))
		r.d.TextoDireita(pdfMargem+pdfLarg, relpdf.Altura-22, 7.2, false, pdfFraco, fmt.Sprintf("Página %d de %d", i+1, total))
	}
	return r.d.Bytes()
}

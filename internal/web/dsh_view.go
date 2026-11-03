package web

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"aslam/internal/domain"
	"aslam/internal/store"
)

// ─────────────────────────────────────────────────────────────
//  DASHBOARD — renderização (dashboard.js §8)
// ─────────────────────────────────────────────────────────────

func num(v float64) string           { return domain.FmtInt(v) }
func numi(v int) string              { return domain.FmtInt(float64(v)) }
func brl(v float64) string           { return domain.FmtCurrency(v) }
func pct(v float64) string           { return domain.FormatNumberBR(v, 1) + "%" }
func nf1(v float64) string           { return domain.FormatNumberBR(v, 1) }
func fmtData(t time.Time) string     { return t.Format("02/01/2006") }
func fmtDataHora(t time.Time) string { return t.Format("02/01/2006 15:04") }

func emptyHTML(titulo, msg, extra string) string {
	cls := "empty"
	if extra != "" {
		cls += " " + extra
	}
	return `<div class="` + cls + `"><b>` + e(titulo) + `</b>` + e(msg) + `</div>`
}

func iconStr(name string) string { return string(iconSVG(name)) }

// ── KPIs ────────────────────────────────────────────────

type kpiDef struct {
	lbl, title, tone, ic, unidade string
	get                           func(m *metrics) *float64
	fmt                           func(v *float64) string
	fatia, positivo               bool
	extra                         func(m *metrics) string
}

func fptr(v float64) *float64 { return &v }
func fmtNum(v *float64) string {
	if v == nil {
		return "—"
	}
	return num(*v)
}
func fmtBrl(v *float64) string {
	if v == nil {
		return "—"
	}
	return brl(*v)
}

var kpiDefs = []kpiDef{
	{lbl: "Viagens (AEs)", get: func(m *metrics) *float64 { return fptr(float64(m.aes)) }, positivo: true, tone: "accent", ic: "caminhao"},
	{lbl: "Mercado interno", get: func(m *metrics) *float64 { return fptr(float64(m.mercadoInterno)) }, fatia: true, positivo: true, tone: "info", ic: "mercadoInterno"},
	{lbl: "Mercado externo", get: func(m *metrics) *float64 { return fptr(float64(m.mercadoExterno)) }, fatia: true, positivo: true, tone: "purple", ic: "mercadoExterno"},
	{lbl: "Pontualidade %", title: "Viagens no prazo entre as viagens com todos os documentos em ENTREGUE/COLETADO, pela Situação tempo entrega do primeiro documento (a mesma regra de Entregues no prazo)",
		get: func(m *metrics) *float64 { return m.noPrazo },
		fmt: func(v *float64) string {
			if v == nil {
				return "—"
			}
			return pct(*v)
		},
		positivo: true, unidade: "pp", tone: "info", ic: "entregue",
		extra: func(m *metrics) string {
			if m.viagensEntreguesBase > 0 {
				return `<div class="kpi-sub"><span>` + numi(m.viagensEntreguesBase) + ` viagens entregues</span></div>`
			}
			return `<div class="kpi-sub">sem viagens entregues classificadas</div>`
		}},
	{lbl: "Entregues no prazo", title: "Viagens com todos os documentos em ENTREGUE/COLETADO cujo primeiro documento está no prazo",
		get: func(m *metrics) *float64 { return fptr(float64(m.aesNoPrazo)) }, positivo: true, tone: "pos", ic: "ok",
		extra: func(m *metrics) string {
			if m.pctViagensNoPrazo == nil {
				return `<div class="kpi-sub">sem viagens entregues classificadas</div>`
			}
			return `<div class="kpi-sub"><span class="tone-pos tone-strong">` + pct(*m.pctViagensNoPrazo) + `</span></div>`
		}},
	{lbl: "Entregues Atrasadas", title: "Viagens com todos os documentos em ENTREGUE/COLETADO cujo primeiro documento está ATRASADA",
		get: func(m *metrics) *float64 { return fptr(float64(m.aesAtrasadas)) }, positivo: false, tone: "crit", ic: "alerta",
		extra: func(m *metrics) string {
			if m.pctViagensAtrasadas == nil {
				return `<div class="kpi-sub">sem viagens entregues classificadas</div>`
			}
			return `<div class="kpi-sub"><span class="tone-warn tone-strong">` + pct(*m.pctViagensAtrasadas) + `</span></div>`
		}},
	{lbl: "Alertas 48h", get: func(m *metrics) *float64 { return fptr(float64(m.totals.Alerts)) }, positivo: false, tone: "crit", ic: "alerta"},
	{lbl: "Custo com descargas", get: func(m *metrics) *float64 { return fptr(m.custoDescarga) }, fmt: fmtBrl, positivo: false, tone: "purple", ic: "dinheiro"},
	{lbl: "Custo com diárias", title: "Soma da coluna Valor Autorizado R$", get: func(m *metrics) *float64 { return fptr(m.custoDiarias) },
		fmt: fmtBrl, positivo: false, tone: "blue", ic: "dinheiro"},
}

func variationHTML(atual, anterior *float64, subirEBom bool, unidade string) string {
	if atual == nil || anterior == nil {
		return `<div class="kpi-var flat">— <span>sem base anterior</span></div>`
	}
	rodape := ` <span>vs. mês anterior</span></div>`
	a, b := *atual, *anterior
	if unidade == "pp" {
		d := a - b
		if math.Abs(d) < 0.05 {
			return `<div class="kpi-var flat">0,0 p.p.` + rodape
		}
		cls, seta := "down", "▼"
		if (d > 0) == subirEBom {
			cls = "up"
		}
		if d > 0 {
			seta = "▲"
		}
		return `<div class="kpi-var ` + cls + `">` + seta + ` <b>` + nf1(math.Abs(d)) + ` p.p.</b>` + rodape
	}
	if b == 0 {
		if a == 0 {
			return `<div class="kpi-var flat">0,0%` + rodape
		}
		cls := "down"
		if subirEBom {
			cls = "up"
		}
		return `<div class="kpi-var ` + cls + `">▲ <b>novo</b>` + rodape
	}
	delta := (a - b) / math.Abs(b) * 100
	if math.Abs(delta) < 0.05 {
		return `<div class="kpi-var flat">0,0%` + rodape
	}
	subiu := delta > 0
	cls, seta := "down", "▼"
	if subiu == subirEBom {
		cls = "up"
	}
	if subiu {
		seta = "▲"
	}
	return `<div class="kpi-var ` + cls + `">` + seta + ` <b>` + nf1(math.Abs(delta)) + `%</b>` + rodape
}

func kpisHTML(m, prev *metrics, alertHours string) string {
	var b strings.Builder
	for _, c := range kpiDefs {
		atual := c.get(m)
		var antes *float64
		if prev != nil {
			antes = c.get(prev)
		}
		f := c.fmt
		if f == nil {
			f = fmtNum
		}
		lbl := c.lbl
		if lbl == "Alertas 48h" {
			lbl = "Alertas " + alertHours + "h"
		}
		title := c.title
		if title == "" {
			title = lbl
		}
		b.WriteString(`<div class="card kpi"><span class="lbl" title="` + e(title) + `">` + e(lbl) + `</span>`)
		b.WriteString(`<div class="card-ic tone-` + c.tone + `">` + iconStr(c.ic) + `</div>`)
		b.WriteString(`<div class="kpi-val">` + e(f(atual)))
		if c.fatia && m.aes > 0 && atual != nil {
			b.WriteString(`<em>` + pct(*atual/float64(m.aes)*100) + `</em>`)
		}
		b.WriteString(`</div>`)
		if c.extra != nil {
			b.WriteString(c.extra(m))
		}
		b.WriteString(variationHTML(atual, antes, c.positivo, c.unidade))
		b.WriteString(`</div>`)
	}
	return b.String()
}

// ── Evolução ────────────────────────────────────────────

func isoDate(t time.Time) string { return t.Format("2006-01-02") }

func bucketKey(t time.Time, gran string) string {
	switch gran {
	case "m":
		return t.Format("2006-01")
	case "s":
		wd := (int(t.Weekday()) + 6) % 7
		return isoDate(time.Date(t.Year(), t.Month(), t.Day()-wd, 0, 0, 0, 0, domain.Loc))
	}
	return isoDate(t)
}

func bucketLabel(key, gran string) string {
	if strings.HasPrefix(key, "S") {
		return key
	}
	p := strings.Split(key, "-")
	if gran == "m" {
		m, _ := strconv.Atoi(p[1])
		return domain.MonthsShortPtBR[m-1] + "/" + p[0][2:]
	}
	return p[2] + "/" + p[1]
}

func chaveParaData(key string) time.Time {
	p := strings.Split(key, "-")
	y, _ := strconv.Atoi(p[0])
	m, _ := strconv.Atoi(p[1])
	d := 1
	if len(p) > 2 {
		d, _ = strconv.Atoi(p[2])
	}
	return time.Date(y, time.Month(m), d, 0, 0, 0, 0, domain.Loc)
}

// janelaContinua: buckets sem movimento entram com zero em vez de sumir.
func janelaContinua(keys []string, limite int, gran string) []string {
	primeira := keys[0]
	cur := chaveParaData(keys[len(keys)-1])
	var out []string
	for len(out) < limite {
		k := bucketKey(cur, gran)
		if k < primeira {
			break
		}
		out = append([]string{k}, out...)
		switch gran {
		case "m":
			cur = cur.AddDate(0, -1, 0)
		case "s":
			cur = cur.AddDate(0, 0, -7)
		default:
			cur = cur.AddDate(0, 0, -1)
		}
	}
	return out
}

var granLimite = map[string]int{"d": 31, "s": 16, "m": 12, "e": 16}
var granUnidade = map[string]string{"d": "dias", "s": "semanas", "m": "meses", "e": "semanas"}

func (x *dshData) evolutionHTML(records []*domain.Trip, gran string) string {
	porEmbarque := gran == "e"
	type bucket struct {
		aes map[string]bool
		min int64
	}
	buckets := map[string]*bucket{}
	for _, t := range records {
		d := x.d(t)
		var k string
		if porEmbarque {
			if d.semana == 0 {
				continue
			}
			k = weekKey(d.semana)
		} else {
			if d.prevEntrega == nil {
				continue
			}
			k = bucketKey(*d.prevEntrega, gran)
		}
		b := buckets[k]
		if b == nil {
			b = &bucket{aes: map[string]bool{}, min: math.MaxInt64}
			buckets[k] = b
		}
		b.aes[domain.GroupKey(t)] = true
		if d.prevEntrega != nil && d.prevEntrega.Unix() < b.min {
			b.min = d.prevEntrega.Unix()
		}
	}
	if len(buckets) < 2 {
		if porEmbarque {
			return emptyHTML("Poucos pontos para uma série", "O recorte tem menos de duas semanas de embarque preenchidas.", "")
		}
		return emptyHTML("Poucos pontos para uma série", "Amplie o período ou troque a granularidade para ver a evolução.", "")
	}
	limite := granLimite[gran]
	keys := make([]string, 0, len(buckets))
	for k := range buckets {
		keys = append(keys, k)
	}
	var shown []string
	cortado := false
	if porEmbarque {
		sort.Slice(keys, func(i, j int) bool {
			if buckets[keys[i]].min != buckets[keys[j]].min {
				return buckets[keys[i]].min < buckets[keys[j]].min
			}
			return keys[i] < keys[j]
		})
		shown = keys
		if len(keys) > limite {
			shown = keys[len(keys)-limite:]
		}
		cortado = len(keys) > len(shown)
	} else {
		sort.Strings(keys)
		shown = janelaContinua(keys, limite, gran)
		cortado = keys[0] < shown[0]
	}
	vals := make([]int, len(shown))
	top := 0
	for i, k := range shown {
		if b, ok := buckets[k]; ok {
			vals[i] = len(b.aes)
		}
		if vals[i] > top {
			top = vals[i]
		}
	}
	if top == 0 {
		top = 1
	}
	step := 100.0
	if len(shown) > 1 {
		step = 100 / float64(len(shown)-1)
	}
	y := func(v int) float64 { return 100 - 4 - float64(v)/float64(top)*(100-12) }
	pts := make([]string, len(vals))
	for i, v := range vals {
		pts[i] = fmt.Sprintf("%.2f,%.2f", float64(i)*step, y(v))
	}
	line := "M" + strings.Join(pts, " L")
	area := line + " L100,100 L0,100 Z"

	var dots, labels strings.Builder
	for i, v := range vals {
		fmt.Fprintf(&dots, `<i class="chart-dot" style="left:%.2f%%;top:%.2f%%"></i>`, float64(i)*step, y(v))
	}
	n := len(shown)
	div := 8
	if n > 10 {
		div = 6
	}
	everyN := int(math.Ceil(float64(n) / float64(div)))
	for i, k := range shown {
		ultimo := i == n-1
		if !ultimo && (i%everyN != 0 || float64(n-1-i) < float64(everyN)/2) {
			continue
		}
		cls := ""
		if i == 0 {
			cls = "x-first"
		} else if ultimo {
			cls = "x-last"
		}
		pos := 0.0
		if n > 1 {
			pos = float64(i) / float64(n-1) * 100
		}
		fmt.Fprintf(&labels, `<span class="%s" style="left:%.2f%%">%s</span>`, cls, pos, e(bucketLabel(k, gran)))
	}
	eixo := "previsão de entrega"
	if porEmbarque {
		eixo = "semana de embarque"
	}
	legenda := "pico " + numi(top) + " AEs · por " + eixo
	if cortado {
		legenda += " · últimos " + strconv.Itoa(len(shown)) + " " + granUnidade[gran]
	}
	return `<div class="chart-plot"><svg viewBox="0 0 100 100" preserveAspectRatio="none" role="img" aria-label="Evolução de viagens por ` + eixo + `">` +
		`<defs><linearGradient id="dsh-gArea" x1="0" y1="0" x2="0" y2="1"><stop offset="0%" class="evo-stop" stop-opacity=".38"/><stop offset="100%" class="evo-stop" stop-opacity="0"/></linearGradient></defs>` +
		`<path d="` + area + `" fill="url(#dsh-gArea)"/>` +
		`<path d="` + line + `" class="evo-line" fill="none" stroke-width="1.1" vector-effect="non-scaling-stroke" stroke-linejoin="round"/>` +
		`</svg>` + dots.String() + `<div class="chart-cap">` + e(legenda) + `</div></div><div class="chart-x">` + labels.String() + `</div>`
}

func funnelHTML(m *metrics) string {
	items := []struct {
		l    string
		v    int
		tone string
	}{
		{"Planejado", m.aes, "info"}, {"Entregue", m.totals.Entregue, "pos"},
		{"Aguardando", m.totals.AguardandoDescarga, "blue"}, {"Em atraso", m.totals.EmAtraso, "warn"},
	}
	var b strings.Builder
	for _, i := range items {
		b.WriteString(`<div class="fn-item tone-` + i.tone + `"><span>` + i.l + `</span><b>` + numi(i.v) + `</b></div>`)
	}
	return b.String()
}

// ── Roscas ──────────────────────────────────────────────

type slice struct {
	label, tone string
	value       float64
}

func donutHTML(slices []slice, total float64, centerLabel string, f func(float64) string, nota string) string {
	const R = 34.0
	circ := 2 * math.Pi * R
	offset := 0.0
	var arcs, legend strings.Builder
	for _, s := range slices {
		if s.value <= 0 {
			continue
		}
		frac := 0.0
		if total > 0 {
			frac = s.value / total
		}
		fmt.Fprintf(&arcs, `<circle class="arc tone-%s" cx="42" cy="42" r="%v" fill="none" stroke-width="13" stroke-dasharray="%.2f %.2f" stroke-dashoffset="%.2f" transform="rotate(-90 42 42)"/>`,
			s.tone, R, frac*circ, circ, -offset*circ)
		offset += frac
	}
	for _, s := range slices {
		p := 0.0
		if total > 0 {
			p = s.value / total * 100
		}
		legend.WriteString(`<div class="lg"><i class="tone-` + s.tone + `"></i><span class="nm" title="` + e(s.label) + `">` + e(s.label) +
			`</span><span class="vl">` + e(f(s.value)) + `</span><span class="pc">` + nf1(p) + `%</span></div>`)
	}
	center := f(total)
	sm := ""
	if len([]rune(center)) > 9 {
		sm = "sm"
	}
	note := ""
	if nota != "" {
		note = `<div class="lg-note">` + e(nota) + `</div>`
	}
	return `<div class="donut"><svg width="84" height="84" viewBox="0 0 84 84" aria-hidden="true"><circle cx="42" cy="42" r="34" fill="none" stroke="#0E141C" stroke-width="13"/>` +
		arcs.String() + `</svg><div class="donut-mid"><b class="` + sm + `">` + e(center) + `</b><span>` + e(centerLabel) + `</span></div></div>` +
		`<div class="legend">` + legend.String() + note + `</div>`
}

func statusDonutHTML(m *metrics, alertHours string) string {
	var sl []slice
	total := 0.0
	for _, s := range dshStatusMeta {
		v := float64(statusTotal(m.totals, s.Key))
		label := s.Label
		if s.Key == domain.StAlerta {
			label = "Alerta " + alertHours + "h"
		}
		sl = append(sl, slice{label, s.Tone, v})
		total += v
	}
	if total == 0 {
		return emptyHTML("Nenhuma viagem no recorte", "Ajuste o período ou os filtros.", "")
	}
	return donutHTML(sl, total, "AEs", num, "")
}

func (x *dshData) valueDonutHTML(records []*domain.Trip) string {
	comp := []slice{{"Valores de Diárias", "blue", 0}, {"Descarga", "warn", 0}, {"Dif. descarga", "purple", 0}, {"Frete devolução", "crit", 0}}
	difNeg := 0.0
	for _, t := range records {
		d := x.d(t)
		comp[0].value += d.valorAut
		comp[1].value += d.gastos
		comp[2].value += d.valorDif
		comp[3].value += d.frete
		if d.difBruta != nil && *d.difBruta < 0 {
			difNeg += *d.difBruta
		}
	}
	total := 0.0
	for _, c := range comp {
		total += c.value
	}
	if total <= 0 {
		return emptyHTML("Sem valores lançados", "Nenhuma das quatro colunas de valor tem número no recorte.", "")
	}
	nota := ""
	if difNeg < 0 {
		nota = "Dif. descarga negativa, fora da rosca: " + brl(difNeg)
	}
	return donutHTML(comp, total, "total", brl, nota)
}

// ── Agrupamentos (groupBy) ──────────────────────────────

type aeInfo struct {
	primeiro       *deriv
	todosEntregues bool
}

type group struct {
	key                                                string
	docs, entregues                                    int
	custo, diarias, peso                               float64
	minData                                            int64
	aes                                                map[string]bool
	aeOrder                                            []string
	aeDocs                                             map[string]*aeInfo
	aesComAtraso                                       map[string]bool
	viagensEntregues, viagensNoPrazo, viagensAtrasadas int
}

func (x *dshData) groupBy(records []*domain.Trip, key func(d *deriv) string) []*group {
	m := map[string]*group{}
	var order []string
	for _, t := range records {
		d := x.d(t)
		k := strings.TrimSpace(key(d))
		if k == "" {
			k = "—"
		}
		g := m[k]
		if g == nil {
			g = &group{key: k, minData: math.MaxInt64, aes: map[string]bool{}, aeDocs: map[string]*aeInfo{}, aesComAtraso: map[string]bool{}}
			m[k] = g
			order = append(order, k)
		}
		ae := domain.GroupKey(t)
		g.docs++
		if !g.aes[ae] {
			g.aes[ae] = true
			g.aeOrder = append(g.aeOrder, ae)
		}
		if d.entregue {
			g.entregues++
		}
		g.custo += d.gastos
		g.diarias += d.valorAut
		g.peso += d.peso
		if d.prevEntrega != nil && d.prevEntrega.Unix() < g.minData {
			g.minData = d.prevEntrega.Unix()
		}
		info := g.aeDocs[ae]
		if info == nil {
			info = &aeInfo{primeiro: d, todosEntregues: true}
			g.aeDocs[ae] = info
		}
		if !d.entregue {
			info.todosEntregues = false
		}
		if d.atrasado {
			g.aesComAtraso[ae] = true
		}
	}
	out := make([]*group, 0, len(order))
	for _, k := range order {
		g := m[k]
		for _, info := range g.aeDocs {
			if !info.todosEntregues {
				continue
			}
			g.viagensEntregues++
			if !info.primeiro.temTempo {
				continue
			}
			if info.primeiro.atrasado {
				g.viagensAtrasadas++
			} else {
				g.viagensNoPrazo++
			}
		}
		out = append(out, g)
	}
	return out
}

func sortByAes(gs []*group) {
	sort.SliceStable(gs, func(i, j int) bool { return len(gs[i].aes) > len(gs[j].aes) })
}

func numOuTraco(v float64, tone, classe string, f func(float64) string) string {
	if v == 0 {
		return "—"
	}
	if f == nil {
		f = num
	}
	t := e(f(v))
	if tone == "" {
		return t
	}
	if classe == "" {
		classe = "tone-text"
	}
	return `<span class="tone-` + tone + ` ` + classe + `">` + t + `</span>`
}

func numComPct(valor, base float64, tone, classe string) string {
	corpo := numOuTraco(valor, tone, classe, nil)
	if valor == 0 || base == 0 {
		return corpo
	}
	return corpo + `<span class="pct-inline">(` + pct(valor/base*100) + `)</span>`
}

func (x *dshData) categoriaHTML(records []*domain.Trip) string {
	gs := x.groupBy(records, func(d *deriv) string { return d.transportadora })
	sortByAes(gs)
	if len(gs) == 0 {
		return emptyHTML("Sem transportadoras no recorte", "Ajuste os filtros.", "")
	}
	var aes, ent, np, at float64
	var b strings.Builder
	b.WriteString(`<table class="transp"><thead><tr><th>Transportadora</th><th class="n" title="Viagens (AEs) no recorte">Viagens</th>` +
		`<th class="n" title="Viagens com todos os documentos em ENTREGUE/COLETADO">Entregues</th>` +
		`<th class="n" title="Viagens entregues cujo primeiro documento está no prazo (% sobre as viagens ENTREGUES)">No prazo</th>` +
		`<th class="n" title="Viagens entregues cujo primeiro documento está atrasado (% sobre as viagens ENTREGUES)">Atrasadas</th></tr></thead><tbody>`)
	for _, g := range gs {
		a, en := float64(len(g.aes)), float64(g.viagensEntregues)
		aes, ent, np, at = aes+a, ent+en, np+float64(g.viagensNoPrazo), at+float64(g.viagensAtrasadas)
		b.WriteString(`<tr><td class="t" title="` + e(g.key) + `">` + e(g.key) + `</td><td class="n">` + num(a) + `</td><td class="n">` + num(en) + `</td>` +
			`<td class="n">` + numComPct(float64(g.viagensNoPrazo), en, "pos", "tone-strong") + `</td>` +
			`<td class="n">` + numComPct(float64(g.viagensAtrasadas), en, "warn", "tone-strong") + `</td></tr>`)
	}
	b.WriteString(`</tbody><tfoot><tr><td>Total</td><td class="n">` + num(aes) + `</td><td class="n">` + num(ent) + `</td><td class="n">` +
		numComPct(np, ent, "", "") + `</td><td class="n">` + numComPct(at, ent, "", "") + `</td></tr></tfoot></table>`)
	return b.String()
}

func (x *dshData) geoHTML(records []*domain.Trip) (string, string) {
	gs := x.groupBy(records, func(d *deriv) string { return d.uf })
	sortByAes(gs)
	byUf := map[string]*group{}
	top := 1
	for _, g := range gs {
		byUf[g.key] = g
		if g.key != "—" && len(g.aes) > top {
			top = len(g.aes)
		}
	}
	var mp strings.Builder
	fmt.Fprintf(&mp, `<svg class="br-map" viewBox="0 0 %v %v" role="img" aria-label="Mapa do Brasil por UF de destino">`, brMapW, brMapH)
	ufs := make([]string, 0, len(brMapPaths))
	for uf := range brMapPaths {
		ufs = append(ufs, uf)
	}
	sort.Strings(ufs)
	for _, uf := range ufs {
		n := 0
		if g := byUf[uf]; g != nil {
			n = len(g.aes)
		}
		cor := corUf(n, top)
		if cor == "" {
			cor = "rgba(255,255,255,.05)"
		}
		mp.WriteString(`<path d="` + brMapPaths[uf] + `" fill="` + cor + `"><title>` + uf + `: ` + numi(n) + ` AE(s)</title></path>`)
	}
	mp.WriteString(`</svg>`)

	if len(gs) == 0 {
		return mp.String(), emptyHTML("Sem UF de destino", "A coluna Estado destinatário está vazia no recorte.", "")
	}
	totalUf := 0
	for _, g := range gs {
		totalUf += len(g.aes)
	}
	// Cada viagem é classificada pelo PRIMEIRO documento da AE.
	primeiro := map[string]*deriv{}
	for _, t := range records {
		k := domain.GroupKey(t)
		if _, ok := primeiro[k]; !ok {
			primeiro[k] = x.d(t)
		}
	}
	var tb strings.Builder
	tb.WriteString(`<table><thead><tr><th>UF</th><th class="n" title="Viagens (AEs) da UF e sua fatia no total das linhas">AEs</th>` +
		`<th class="n" title="Viagens cujo primeiro documento não está ATRASADA (% sobre as AEs da linha)">No prazo</th>` +
		`<th class="n" title="Viagens cujo primeiro documento está ATRASADA (% sobre as AEs da linha)">Atrasadas</th></tr></thead><tbody>`)
	for i, g := range gs {
		if i >= 12 {
			break
		}
		n := len(g.aes)
		atr := 0
		for k := range g.aes {
			if p := primeiro[k]; p != nil && p.atrasado {
				atr++
			}
		}
		title := g.key
		if g.key == "—" {
			title = "UF vazia ou não reconhecida"
		}
		cor := corUf(n, top)
		dot := cor
		if dot == "" {
			dot = "transparent"
		}
		style := ""
		if cor != "" {
			style = ` style="background:` + cor + `;color:` + corUfTexto(n, top) + `"`
		}
		tb.WriteString(`<tr><td title="` + e(title) + `"><span class="uf-dot" style="background:` + dot + `"></span>` + e(g.key) + `</td>` +
			`<td class="n"` + style + `>` + numComPct(float64(n), float64(totalUf), "", "") + `</td>` +
			`<td class="n">` + numComPct(float64(n-atr), float64(n), "pos", "") + `</td>` +
			`<td class="n">` + numComPct(float64(atr), float64(n), "warn", "") + `</td></tr>`)
	}
	tb.WriteString(`</tbody></table>`)
	return mp.String(), tb.String()
}

func (x *dshData) top5HTML(records []*domain.Trip) string {
	gs := x.groupBy(records, func(d *deriv) string { return d.destinatario })
	sortByAes(gs)
	if len(gs) > 5 {
		gs = gs[:5]
	}
	if len(gs) == 0 {
		return emptyHTML("Sem destinatários no recorte", "Ajuste os filtros.", "")
	}
	var b strings.Builder
	b.WriteString(`<table><thead><tr><th></th><th>Destinatário</th><th class="n">AEs</th><th class="n">Docs</th><th class="n">Descarga</th></tr></thead><tbody>`)
	for i, g := range gs {
		desc := "—"
		if g.custo > 0 {
			desc = brl(g.custo)
		}
		b.WriteString(`<tr><td class="rank">` + strconv.Itoa(i+1) + `</td><td class="t" title="` + e(g.key) + `">` + e(g.key) + `</td><td class="n">` +
			numi(len(g.aes)) + `</td><td class="n">` + numi(g.docs) + `</td><td class="n">` + e(desc) + `</td></tr>`)
	}
	b.WriteString(`</tbody></table>`)
	return b.String()
}

// ── Operação no cliente ─────────────────────────────────

const opsMaxLinhas = 12

type opsRow struct {
	t     *domain.Trip
	horas *float64
	prev  *obsPrev
}

type opsQuadro struct {
	rows                []opsRow
	totalAes, totalDocs int
}

func (x *dshData) clientOpsRows(records []*domain.Trip, entra func(t *domain.Trip) bool, modo string) opsQuadro {
	var cands []opsRow
	aes := map[string]bool{}
	for _, t := range records {
		if !entra(t) {
			continue
		}
		aes[domain.GroupKey(t)] = true
		r := opsRow{t: t}
		if modo == "atraso" {
			r.prev = x.d(t).previsaoObs()
		} else {
			r.horas = domain.HoursAtClient(t, x.Ctx.Now)
		}
		cands = append(cands, r)
	}
	sort.SliceStable(cands, func(i, j int) bool {
		a, b := cands[i], cands[j]
		if modo == "atraso" {
			if a.prev == nil || b.prev == nil {
				return a.prev != nil && b.prev == nil
			}
			return a.prev.date.Before(b.prev.date)
		}
		ha, hb := -1.0, -1.0
		if a.horas != nil {
			ha = *a.horas
		}
		if b.horas != nil {
			hb = *b.horas
		}
		return ha > hb
	})
	q := opsQuadro{totalAes: len(aes), totalDocs: len(cands)}
	q.rows = cands
	if len(cands) > opsMaxLinhas {
		q.rows = cands[:opsMaxLinhas]
	}
	return q
}

func (x *dshData) clientOpsTable(q opsQuadro, vazio, modo string) string {
	if len(q.rows) == 0 {
		return emptyHTML(vazio, "Nada a acompanhar neste recorte.", "")
	}
	atraso := modo == "atraso"
	var b strings.Builder
	cols := `<col style="width:17%"><col style="width:15%"><col style="width:50%"><col style="width:18%">`
	thFim := `<th class="n">Parado</th>`
	if atraso {
		cols = `<col style="width:16%"><col style="width:14%"><col style="width:42%"><col style="width:28%">`
		thFim = `<th>Previsão de chegada</th>`
	}
	b.WriteString(`<div class="tw"><table class="ops"><colgroup>` + cols + `</colgroup><thead><tr><th>Origem</th><th>Documento</th><th>Cliente</th>` + thFim + `</tr></thead><tbody>`)
	for _, r := range q.rows {
		d := x.d(r.t)
		var fim string
		if atraso {
			if r.prev != nil {
				fim = `<td class="due" title="` + e(d.obs) + `">` + e(r.prev.texto) + `</td>`
			} else {
				title := d.obs
				if title == "" {
					title = `Sem "Prev:" na coluna Observações`
				}
				fim = `<td class="tone-muted tone-text" title="` + e(title) + `">—</td>`
			}
		} else {
			cls := "n"
			if r.horas != nil && *r.horas >= x.Ctx.AlertHours {
				cls += " tone-crit tone-strong"
			}
			fim = `<td class="` + cls + `">` + e(domain.FmtElapsed(r.horas)) + `</td>`
		}
		b.WriteString(`<tr><td class="t" title="` + e(d.origem) + `">` + e(domain.OrDash(d.origem)) + `</td><td class="t">` + e(domain.OrDash(d.documento)) +
			`</td><td class="t" title="` + e(d.destinatario) + `">` + e(domain.OrDash(d.destinatario)) + `</td>` + fim + `</tr>`)
		if atraso {
			if mot := motivoAtrasoObs(d.obs); mot != "" {
				b.WriteString(`<tr class="ops-motivo"><td colspan="4"><span class="ops-ref">` + e(mot) + `</span></td></tr>`)
			}
		}
	}
	b.WriteString(`</tbody></table></div>`)
	if q.totalDocs > len(q.rows) {
		b.WriteString(`<div class="more">Mostrando ` + strconv.Itoa(len(q.rows)) + ` de ` + numi(q.totalDocs) + ` documentos.</div>`)
	}
	return b.String()
}

func (x *dshData) clientOpsHTML(records []*domain.Trip, alertHours string) string {
	atraso := x.clientOpsRows(records, func(t *domain.Trip) bool { return domain.IsInTrip(t) && domain.IsLate(t) }, "atraso")
	alerta := x.clientOpsRows(records, func(t *domain.Trip) bool { return domain.IsAlert(t, x.Ctx) }, "alerta")
	return `<div><div class="split-t"><i class="tone-warn"></i>Em atraso<em>` + numi(atraso.totalDocs) + ` documento(s)</em></div>` +
		x.clientOpsTable(atraso, "Nenhum documento em atraso", "atraso") + `</div><div>` +
		`<div class="split-t"><i class="tone-crit"></i>Alerta ` + alertHours + `h <span class="sub">· parado no cliente</span><em>` + numi(alerta.totalAes) + ` viagem(ns)</em></div>` +
		x.clientOpsTable(alerta, "Nenhum alerta de "+alertHours+"h", "alerta") + `</div>`
}

// ── Semana de entrega ───────────────────────────────────

func (x *dshData) semanaEntregaHTML(records []*domain.Trip) string {
	gs := x.groupBy(records, func(d *deriv) string { return weekKey(d.semanaEntrega) })
	sort.SliceStable(gs, func(i, j int) bool {
		a, b := gs[i], gs[j]
		if a.key == "—" {
			return false
		}
		if b.key == "—" {
			return true
		}
		if a.minData != b.minData {
			return a.minData < b.minData
		}
		return a.key < b.key
	})
	if len(gs) == 0 {
		return emptyHTML("Sem semana de entrega no recorte", "A coluna Semana Entrega está vazia nos documentos filtrados.", "")
	}
	pico := 1
	var aes, ent, atr, np, custo float64
	for _, g := range gs {
		if len(g.aes) > pico {
			pico = len(g.aes)
		}
	}
	var b strings.Builder
	b.WriteString(`<table><thead><tr><th>Semana</th><th class="n">AEs</th>` +
		`<th class="n" title="Viagens com todos os documentos em ENTREGUE/COLETADO">Entregas</th>` +
		`<th class="n" title="Viagens entregues cujo primeiro documento está no prazo (% sobre as viagens da semana)">No prazo</th>` +
		`<th class="n" title="Viagens com documento marcado como atrasado (% sobre as viagens da semana)">Em atraso</th>` +
		`<th class="n">Descarga</th><th>Volume</th></tr></thead><tbody>`)
	for _, g := range gs {
		a := float64(len(g.aes))
		aes += a
		ent += float64(g.viagensEntregues)
		atr += float64(len(g.aesComAtraso))
		np += float64(g.viagensNoPrazo)
		custo += g.custo
		desc := "—"
		if g.custo > 0 {
			desc = brl(g.custo)
		}
		fmt.Fprintf(&b, `<tr><td>%s</td><td class="n">%s</td><td class="n">%s</td><td class="n">%s</td><td class="n">%s</td><td class="n">%s</td><td><span class="bar-vol tone-info" style="width:%.1f%%"></span></td></tr>`,
			e(g.key), num(a), numi(g.viagensEntregues), numComPct(float64(g.viagensNoPrazo), a, "pos", ""),
			numComPct(float64(len(g.aesComAtraso)), a, "warn", ""), e(desc), a/float64(pico)*100)
	}
	b.WriteString(`</tbody><tfoot><tr><td>Total</td><td class="n">` + num(aes) + `</td><td class="n">` + num(ent) + `</td><td class="n">` +
		numComPct(np, aes, "", "") + `</td><td class="n">` + numComPct(atr, aes, "", "") + `</td><td class="n">` + brl(custo) + `</td><td></td></tr></tfoot></table>`)
	return b.String()
}

// ── Movimentações recentes ──────────────────────────────

type evento struct {
	date  time.Time
	label string
	tone  string
}

func (x *dshData) lastEvent(t *domain.Trip, limite time.Time) *evento {
	d := x.d(t)
	var best *evento
	for _, ev := range []struct {
		v           *time.Time
		label, tone string
	}{{d.saida, "Saída do cliente", "pos"}, {d.chegada, "Chegada no cliente", "blue"}, {d.inicio, "Início da viagem", "info"}, {d.nfe, "Emissão NF-e", "purple"}} {
		if ev.v == nil || ev.v.After(limite) {
			continue
		}
		if best == nil || ev.v.After(best.date) {
			best = &evento{*ev.v, ev.label, ev.tone}
		}
	}
	return best
}

func (x *dshData) recentHTML(records []*domain.Trip, idx *domain.AeIndex) string {
	limite := x.Ctx.Now.Add(5 * time.Minute)
	type row struct {
		t  *domain.Trip
		ev *evento
	}
	var rows []row
	for _, t := range records {
		if ev := x.lastEvent(t, limite); ev != nil {
			rows = append(rows, row{t, ev})
		}
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].ev.date.After(rows[j].ev.date) })
	if len(rows) > 6 {
		rows = rows[:6]
	}
	if len(rows) == 0 {
		return emptyHTML("Nenhuma movimentação com data", "Os documentos do recorte não têm início, chegada, saída nem emissão de NF-e preenchidos.", "pad")
	}
	var b strings.Builder
	b.WriteString(`<table><thead><tr><th>Data</th><th>Evento</th><th>Documento</th><th>Destinatário</th><th>Transportadora</th><th>UF</th><th class="n">S. emb.</th><th>Impacto</th><th>Situação</th></tr></thead><tbody>`)
	for _, r := range rows {
		d := x.d(r.t)
		g := idx.GroupOf(r.t)
		st := statusMeta{Label: "—", Tone: "muted"}
		if g != nil {
			for _, s := range dshStatusMeta {
				if s.Key == g.Status {
					st = s
				}
			}
		}
		imL, imT := "Baixo", "muted"
		switch {
		case domain.IsAlert(r.t, x.Ctx) || domain.IsOpenReturn(r.t):
			imL, imT = "Alto", "crit"
		case g != nil && (g.Status == domain.StEmAtraso || g.Status == domain.StPossivelAtraso):
			imL, imT = "Médio", "warn"
		}
		b.WriteString(`<tr><td>` + fmtDataHora(r.ev.date) + `</td><td class="tone-` + r.ev.tone + ` tone-event">` + r.ev.label + `</td>` +
			`<td class="t">` + e(domain.OrDash(d.documento)) + `</td><td class="t" title="` + e(d.destinatario) + `">` + e(domain.OrDash(d.destinatario)) + `</td>` +
			`<td class="t" title="` + e(d.transportadora) + `">` + e(domain.OrDash(d.transportadora)) + `</td><td>` + e(domain.OrDash(d.uf)) + `</td>` +
			`<td class="n">` + e(domain.OrDash(weekKey(d.semana))) + `</td><td><span class="pill tone-` + imT + `">` + imL + `</span></td>` +
			`<td><span class="pill tone-` + st.Tone + `">` + e(st.Label) + `</span></td></tr>`)
	}
	b.WriteString(`</tbody></table>`)
	return b.String()
}

// ── Contadores do menu ──────────────────────────────────

func (x *dshData) navCounts(base []*domain.Trip, idx *domain.AeIndex) map[string]int {
	tot := domain.CountAeByStatus(base, idx)
	interno, externo, custo := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, t := range base {
		d := x.d(t)
		k := domain.GroupKey(t)
		if d.externo {
			externo[k] = true
		} else {
			interno[k] = true
		}
		if d.gastos > 0 || d.valorAut > 0 {
			custo[k] = true
		}
	}
	var doPeriodo []*domain.Trip
	for _, t := range x.All {
		if x.mesMatches(t, x.F.Meses) {
			doPeriodo = append(doPeriodo, t)
		}
	}
	lib := 0
	for _, ae := range x.libColetar(doPeriodo) {
		if ae.estado == "ok" {
			lib++
		}
	}
	return map[string]int{
		"geral": idx.Size(), "em-viagem": tot.EmViagem, "aguardando-descarga": tot.AguardandoDescarga,
		"em-atraso": tot.EmAtraso, "possivel-atraso": tot.PossivelAtraso, "liberacao": lib, "entregue": tot.Entregue,
		"mercado-interno": len(interno), "mercado-externo": len(externo), "custos": len(custo),
	}
}

func compsLabel(cs []store.Comp) string {
	parts := make([]string, len(cs))
	for i, c := range cs {
		parts[i] = c.Label()
	}
	return strings.Join(parts, " + ")
}

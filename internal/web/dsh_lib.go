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
//  LIBERAÇÃO DE VEÍCULOS: tempo entre a 1ª Data/Horário NFe da AE e o
//  Início da Viagem. Unidade: VIAGEM (AE). Filial = Cidade Origem.
// ─────────────────────────────────────────────────────────────

type libDim struct{ ID, Label, Plural, Vazio, Param string }

var libDims = []libDim{
	{"filial", "Filial", "Filiais", "todas", "lf"},
	{"cliente", "Cliente", "Clientes", "todos", "lc"},
	{"transportadora", "Transportadora", "Transportadoras", "todas", "lt"},
}

var libFaixas = []struct {
	ate   float64
	label string
	cor   string
}{
	{1, "até 1h", "#FFFFB2"}, {2, "1h–2h", "#FED976"}, {4, "2h–4h", "#FEB24C"},
	{8, "4h–8h", "#FD8D3C"}, {24, "8h–24h", "#F03B20"}, {math.Inf(1), "acima de 24h", "#BD0026"},
}

var libSeries = []string{"#4E79A7", "#F28E2B", "#E15759", "#76B7B2", "#59A14F"}

type libAE struct {
	chave                  string
	nfe, inicio            *time.Time
	horas                  float64
	estado                 string // ok | semDado | inconsistente
	filial, transportadora string
	clientes               []string
}

func (a *libAE) dim(d string) []string {
	switch d {
	case "cliente":
		return a.clientes
	case "transportadora":
		return []string{a.transportadora}
	}
	return []string{a.filial}
}

func (x *dshData) libColetar(records []*domain.Trip) []*libAE {
	por := map[string]*libAE{}
	var order []string
	for _, t := range records {
		k := domain.GroupKey(t)
		d := x.d(t)
		ae := por[k]
		if ae == nil {
			ae = &libAE{chave: k, estado: "ok", filial: domain.OrDash(d.origem), transportadora: domain.OrDash(d.transportadora)}
			por[k] = ae
			order = append(order, k)
		}
		if d.nfe != nil && (ae.nfe == nil || d.nfe.Before(*ae.nfe)) {
			ae.nfe = d.nfe
		}
		if d.inicio != nil && (ae.inicio == nil || d.inicio.Before(*ae.inicio)) {
			ae.inicio = d.inicio
		}
		cli := domain.OrDash(d.destinatario)
		dup := false
		for _, c := range ae.clientes {
			if c == cli {
				dup = true
			}
		}
		if !dup {
			ae.clientes = append(ae.clientes, cli)
		}
	}
	out := make([]*libAE, 0, len(order))
	for _, k := range order {
		ae := por[k]
		switch {
		case ae.nfe == nil || ae.inicio == nil:
			ae.estado = "semDado"
		case ae.inicio.Before(*ae.nfe):
			ae.estado = "inconsistente"
		default:
			ae.horas = ae.inicio.Sub(*ae.nfe).Hours()
		}
		out = append(out, ae)
	}
	return out
}

func libQuantil(v []float64, q float64) float64 {
	pos := float64(len(v)-1) * q
	base := int(math.Floor(pos))
	if base+1 >= len(v) {
		return v[base]
	}
	return v[base] + (pos-float64(base))*(v[base+1]-v[base])
}

type libStats struct {
	n                             int
	media, mediana, p90, min, max *float64
}

func libEstatisticas(horas []float64) libStats {
	v := append([]float64{}, horas...)
	sort.Float64s(v)
	if len(v) == 0 {
		return libStats{}
	}
	sum := 0.0
	for _, h := range v {
		sum += h
	}
	f := func(x float64) *float64 { return &x }
	return libStats{n: len(v), media: f(sum / float64(len(v))), mediana: f(libQuantil(v, .5)), p90: f(libQuantil(v, .9)), min: f(v[0]), max: f(v[len(v)-1])}
}

func libFaixa(h float64) int {
	for i, f := range libFaixas {
		if h <= f.ate {
			return i
		}
	}
	return len(libFaixas) - 1
}

type libGrupo struct {
	chave string
	aes   []*libAE
	libStats
}

func (x *dshData) libPassa(ae *libAE) bool {
	s := x.F.LSel
	if len(s["filial"]) > 0 && !s["filial"][ae.filial] {
		return false
	}
	if len(s["transportadora"]) > 0 && !s["transportadora"][ae.transportadora] {
		return false
	}
	if len(s["cliente"]) > 0 {
		for _, c := range ae.clientes {
			if s["cliente"][c] {
				return true
			}
		}
		return false
	}
	return true
}

func (x *dshData) libAgrupar(medidas []*libAE, dim string) []*libGrupo {
	m := map[string]*libGrupo{}
	var order []string
	for _, ae := range medidas {
		for _, k := range ae.dim(dim) {
			if dim == "cliente" && len(x.F.LSel["cliente"]) > 0 && !x.F.LSel["cliente"][k] {
				continue
			}
			g := m[k]
			if g == nil {
				g = &libGrupo{chave: k}
				m[k] = g
				order = append(order, k)
			}
			g.aes = append(g.aes, ae)
		}
	}
	out := make([]*libGrupo, 0, len(order))
	for _, k := range order {
		g := m[k]
		hs := make([]float64, len(g.aes))
		for i, ae := range g.aes {
			hs[i] = ae.horas
		}
		g.libStats = libEstatisticas(hs)
		out = append(out, g)
	}
	return out
}

// libView: o que o template da visão de liberação precisa.
type libView struct {
	Dims       []libDimView
	Dim        string
	Gran       string
	Kpis       H
	Rank, Dist H
	Evo, Heat  H
	Tab        H
	RankLbl    string
}

type libDimView struct {
	libDim
	Options []libOpt
	Summary string
}

type libOpt struct {
	Value   string
	Checked bool
}

func vf(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

func (x *dshData) liberacao() (*libView, string) {
	var doPeriodo []*domain.Trip
	for _, t := range x.All {
		if x.mesMatches(t, x.F.Meses) {
			doPeriodo = append(doPeriodo, t)
		}
	}
	todas := x.libColetar(doPeriodo)

	// Opções vêm do PERÍODO, não da seleção: marcar um cliente não some com
	// as outras filiais da lista. Seleção de valor que sumiu é descartada.
	listas := map[string][]string{}
	var fil, tra, cli []string
	for _, ae := range todas {
		fil = append(fil, ae.filial)
		tra = append(tra, ae.transportadora)
		cli = append(cli, ae.clientes...)
	}
	listas["filial"], listas["transportadora"], listas["cliente"] = uniqueSorted(fil), uniqueSorted(tra), uniqueSorted(cli)
	for _, d := range libDims {
		for v := range x.F.LSel[d.ID] {
			if !contains(listas[d.ID], v) {
				delete(x.F.LSel[d.ID], v)
			}
		}
	}

	var filtradas, medidas []*libAE
	for _, ae := range todas {
		if x.libPassa(ae) {
			filtradas = append(filtradas, ae)
			if ae.estado == "ok" {
				medidas = append(medidas, ae)
			}
		}
	}
	hs := make([]float64, len(medidas))
	for i, ae := range medidas {
		hs[i] = ae.horas
	}
	geral := libEstatisticas(hs)
	var dim libDim
	for _, d := range libDims {
		if d.ID == x.F.LDim {
			dim = d
		}
	}
	grupos := x.libAgrupar(medidas, dim.ID)

	v := &libView{Dim: dim.ID, Gran: x.F.LGran, RankLbl: "média e mediana por " + strings.ToLower(dim.Label)}
	for _, d := range libDims {
		dv := libDimView{libDim: d}
		for _, o := range listas[d.ID] {
			dv.Options = append(dv.Options, libOpt{Value: o, Checked: x.F.LSel[d.ID][o]})
		}
		n := len(x.F.LSel[d.ID])
		dv.Summary = d.Plural + ": " + d.Vazio
		if n > 0 {
			dv.Summary = d.Plural + ": " + strconv.Itoa(n) + " selecionado(s)"
		}
		v.Dims = append(v.Dims, dv)
	}

	semDado, incons := 0, 0
	for _, ae := range filtradas {
		switch ae.estado {
		case "semDado":
			semDado++
		case "inconsistente":
			incons++
		}
	}
	item := func(rot, val, dica, tom string) string {
		cls := "lib-kpi"
		if tom != "" {
			cls += " " + tom
		}
		return `<div class="` + cls + `" title="` + e(dica) + `"><span>` + e(rot) + `</span><strong>` + e(val) + `</strong></div>`
	}
	mut, warn := "", ""
	if semDado > 0 {
		mut = "mut"
	}
	if incons > 0 {
		warn = "warn"
	}
	v.Kpis = H(item("Média geral", domain.FmtHM(geral.media), "Média do tempo entre a 1ª NFe e o início da viagem", "") +
		item("Mediana", domain.FmtHM(geral.mediana), "Metade das viagens foi liberada em até este tempo", "") +
		item("P90", domain.FmtHM(geral.p90), "90% das viagens foram liberadas em até este tempo", "") +
		item("Viagens medidas", numi(len(medidas)), "AEs com as duas datas válidas", "") +
		item("Sem dado", numi(semDado), "AEs sem Data/Horário NFe ou sem Início da Viagem", mut) +
		item("Inconsistentes", numi(incons), "AEs com Início da Viagem anterior à NFe", warn))

	v.Rank = H(libRanking(grupos, geral))
	v.Dist = H(libDistribuicao(medidas, grupos))
	v.Evo = H(x.libEvolucao(medidas, grupos))
	v.Heat = H(x.libCalor(medidas))
	v.Tab = H(x.libTabela(grupos, dim))

	abas := "todas as " + strconv.Itoa(len(x.Comps)) + " competências"
	if len(x.F.Meses) > 0 {
		abas = compsLabel(x.F.Meses)
	}
	return v, "Liberação de veículos · " + numi(len(medidas)) + " viagem(ns) medida(s) · " + abas
}

func libRanking(grupos []*libGrupo, geral libStats) string {
	if len(grupos) == 0 {
		return emptyHTML("Sem liberações medidas", "Nenhuma viagem do recorte tem NFe e Início da Viagem válidos.", "")
	}
	lista := append([]*libGrupo{}, grupos...)
	sort.SliceStable(lista, func(i, j int) bool { return vf(lista[i].media) > vf(lista[j].media) })
	if len(lista) > 14 {
		lista = lista[:14]
	}
	teto := vf(geral.media)
	for _, g := range lista {
		teto = math.Max(teto, math.Max(vf(g.media), vf(g.mediana)))
	}
	teto *= 1.05
	if teto == 0 {
		teto = 1
	}
	p := func(v float64) string { return fmt.Sprintf("%.2f%%", v/teto*100) }
	var b strings.Builder
	b.WriteString(`<div class="lib-leg"><span><i style="background:#FEB24C"></i>média (cor da faixa)</span><span><i style="background:#FFFFFF;width:2px"></i>mediana</span><span>┆ média geral ` + domain.FmtHM(geral.media) + `</span></div>`)
	for _, g := range lista {
		b.WriteString(`<div class="lib-rk"><span class="lib-rk-nome" title="` + e(g.chave) + `">` + e(g.chave) + `</span><div class="lib-rk-trilho">` +
			`<i class="lib-rk-barra" style="width:` + p(vf(g.media)) + `;background:` + libFaixas[libFaixa(vf(g.media))].cor + `"></i>` +
			`<i class="lib-rk-med" style="left:` + p(vf(g.mediana)) + `" title="Mediana ` + domain.FmtHM(g.mediana) + `"></i>` +
			`<i class="lib-rk-ref" style="left:` + p(vf(geral.media)) + `"></i></div>` +
			`<span class="lib-rk-val"><b>` + domain.FmtHM(g.media) + `</b> · med ` + domain.FmtHM(g.mediana) + ` · ` + numi(g.n) + `</span></div>`)
	}
	if len(grupos) > len(lista) {
		b.WriteString(`<div class="more">Mostrando os ` + strconv.Itoa(len(lista)) + ` mais lentos de ` + numi(len(grupos)) + `.</div>`)
	}
	return b.String()
}

func libDistribuicao(medidas []*libAE, grupos []*libGrupo) string {
	if len(medidas) == 0 {
		return emptyHTML("Sem liberações medidas", "Nada a distribuir neste recorte.", "")
	}
	top := append([]*libGrupo{}, grupos...)
	sort.SliceStable(top, func(i, j int) bool { return top[i].n > top[j].n })
	if len(top) > 7 {
		top = top[:7]
	}
	linhas := append([]*libGrupo{{chave: "Geral", aes: medidas}}, top...)
	var b strings.Builder
	b.WriteString(`<div class="lib-leg">`)
	for _, f := range libFaixas {
		b.WriteString(`<span><i style="background:` + f.cor + `"></i>` + f.label + `</span>`)
	}
	b.WriteString(`</div>`)
	for _, g := range linhas {
		cont := make([]int, len(libFaixas))
		for _, ae := range g.aes {
			cont[libFaixa(ae.horas)]++
		}
		total := float64(len(g.aes))
		b.WriteString(`<div class="lib-ds"><span class="lib-ds-nome" title="` + e(g.chave) + `">` + e(g.chave) + `</span><div class="lib-ds-barra">`)
		for i, c := range cont {
			if c == 0 {
				continue
			}
			fmt.Fprintf(&b, `<i style="width:%.2f%%;background:%s" title="%s: %s (%s)"></i>`, float64(c)/total*100, libFaixas[i].cor,
				libFaixas[i].label, numi(c), pct(float64(c)/total*100))
		}
		b.WriteString(`</div><span class="lib-ds-n">` + num(total) + `</span></div>`)
	}
	return b.String()
}

func (x *dshData) libPeriodo(t time.Time) (int, string) {
	if x.F.LGran == "s" {
		y, w := t.ISOWeek()
		return y*100 + w, "S" + strconv.Itoa(w)
	}
	// Ano com 2 dígitos sem fatiar a string: um ano de 1 dígito (data
	// absurda vinda de importação) derrubava a tela.
	return t.Year()*100 + int(t.Month()), domain.MonthsShortPtBR[t.Month()-1] + "/" + fmt.Sprintf("%02d", (t.Year()%100+100)%100)
}

func libPassoHoras(max float64) float64 {
	for _, p := range []float64{0.25, 0.5, 1, 2, 4, 6, 12, 24, 48, 96} {
		if p >= max/4 {
			return p
		}
	}
	return 96
}

func (x *dshData) libEvolucao(medidas []*libAE, grupos []*libGrupo) string {
	rotulos := map[int]string{}
	periodoDe := map[*libAE]int{}
	for _, ae := range medidas {
		k, r := x.libPeriodo(*ae.nfe)
		rotulos[k] = r
		periodoDe[ae] = k
	}
	periodos := make([]int, 0, len(rotulos))
	for k := range rotulos {
		periodos = append(periodos, k)
	}
	sort.Ints(periodos)
	if len(periodos) < 2 {
		return emptyHTML("Evolução indisponível", "São necessários ao menos dois períodos com liberações medidas.", "")
	}
	media := func(aes []*libAE) []*float64 {
		out := make([]*float64, len(periodos))
		for i, p := range periodos {
			s, n := 0.0, 0
			for _, ae := range aes {
				if periodoDe[ae] == p {
					s += ae.horas
					n++
				}
			}
			if n > 0 {
				v := s / float64(n)
				out[i] = &v
			}
		}
		return out
	}
	type serie struct {
		nome, cor string
		tracejada bool
		vals      []*float64
	}
	series := []serie{{"Geral", "#9AA7B5", true, media(medidas)}}
	top := append([]*libGrupo{}, grupos...)
	sort.SliceStable(top, func(i, j int) bool { return top[i].n > top[j].n })
	for i, g := range top {
		if i >= len(libSeries) {
			break
		}
		series = append(series, serie{g.chave, libSeries[i], false, media(g.aes)})
	}
	const W, H, L, R, T, B = 640.0, 220.0, 50.0, 14.0, 12.0, 28.0
	maior := 0.0
	for _, s := range series {
		for _, v := range s.vals {
			if v != nil && *v > maior {
				maior = *v
			}
		}
	}
	passo := libPassoHoras(maior)
	teto := math.Max(passo, math.Ceil(maior/passo)*passo)
	xp := func(i int) float64 { return L + float64(i)*(W-L-R)/float64(len(periodos)-1) }
	yp := func(v float64) float64 { return T + (1-v/teto)*(H-T-B) }
	var svg strings.Builder
	for v := 0.0; v <= teto+1e-9; v += passo {
		vv := v
		fmt.Fprintf(&svg, `<line class="lib-grade" x1="%v" x2="%v" y1="%.1f" y2="%.1f"/><text class="lib-eixo" x="%v" y="%.1f" text-anchor="end">%s</text>`,
			L, W-R, yp(v), yp(v), L-6, yp(v)+3, e(domain.FmtHM(&vv)))
	}
	for i, p := range periodos {
		fmt.Fprintf(&svg, `<text class="lib-eixo" x="%.1f" y="%v" text-anchor="middle">%s</text>`, xp(i), H-8, e(rotulos[p]))
	}
	for _, s := range series {
		var d strings.Builder
		caneta := false
		for i, v := range s.vals {
			if v == nil {
				caneta = false
				continue
			}
			cmd := "M"
			if caneta {
				cmd = "L"
			}
			fmt.Fprintf(&d, "%s%.1f,%.1f", cmd, xp(i), yp(*v))
			caneta = true
		}
		sw, dash := "2", ""
		if s.tracejada {
			sw, dash = "1.6", ` stroke-dasharray="4 3"`
		}
		fmt.Fprintf(&svg, `<path d="%s" fill="none" stroke="%s" stroke-width="%s"%s/>`, d.String(), s.cor, sw, dash)
		for i, v := range s.vals {
			if v == nil {
				continue
			}
			fmt.Fprintf(&svg, `<circle cx="%.1f" cy="%.1f" r="2.6" fill="%s"><title>%s</title></circle>`, xp(i), yp(*v), s.cor,
				e(s.nome+" · "+rotulos[periodos[i]]+": "+domain.FmtHM(v)))
		}
	}
	var leg strings.Builder
	leg.WriteString(`<div class="lib-leg">`)
	for _, s := range series {
		leg.WriteString(`<span title="` + e(s.nome) + `"><i style="background:` + s.cor + `"></i>` + e(s.nome) + `</span>`)
	}
	leg.WriteString(`</div>`)
	return leg.String() + fmt.Sprintf(`<svg class="lib-evo-svg" viewBox="0 0 %v %v" role="img" aria-label="Evolução da média de liberação">`, W, H) + svg.String() + `</svg>`
}

func (x *dshData) libCalor(medidas []*libAE) string {
	if len(medidas) == 0 {
		return emptyHTML("Sem liberações medidas", "Nada a cruzar neste recorte.", "")
	}
	abrev := func(t string) string {
		r := []rune(t)
		if len(r) > 14 {
			return string(r[:13]) + "…"
		}
		return t
	}
	filiais := x.libAgrupar(medidas, "filial")
	sort.SliceStable(filiais, func(i, j int) bool { return filiais[i].n > filiais[j].n })
	if len(filiais) > 10 {
		filiais = filiais[:10]
	}
	trs := x.libAgrupar(medidas, "transportadora")
	sort.SliceStable(trs, func(i, j int) bool { return trs[i].n > trs[j].n })
	if len(trs) > 8 {
		trs = trs[:8]
	}
	var b strings.Builder
	b.WriteString(`<table class="lib-heat-t"><thead><tr><th>Filial</th>`)
	for _, c := range trs {
		b.WriteString(`<th title="` + e(c.chave) + `">` + e(abrev(c.chave)) + `</th>`)
	}
	b.WriteString(`</tr></thead><tbody>`)
	for _, f := range filiais {
		b.WriteString(`<tr><td class="t" title="` + e(f.chave) + `">` + e(f.chave) + `</td>`)
		for _, c := range trs {
			s, n := 0.0, 0
			for _, ae := range f.aes {
				if ae.transportadora == c.chave {
					s += ae.horas
					n++
				}
			}
			if n == 0 {
				b.WriteString(`<td class="lib-hc vazio">—</td>`)
				continue
			}
			m := s / float64(n)
			i := libFaixa(m)
			cor := "#FFFFFF"
			if i <= 2 {
				cor = "#0B1118"
			}
			b.WriteString(`<td class="lib-hc" style="background:` + libFaixas[i].cor + `;color:` + cor + `" title="` + e(f.chave+" × "+c.chave+": "+domain.FmtHM(&m)+" em "+numi(n)+" viagem(ns)") + `">` + domain.FmtHM(&m) + `</td>`)
		}
		b.WriteString(`</tr>`)
	}
	b.WriteString(`</tbody></table>`)
	return b.String()
}

func (x *dshData) libTabela(grupos []*libGrupo, dim libDim) string {
	if len(grupos) == 0 {
		return emptyHTML("Sem liberações medidas", "Nenhuma viagem do recorte tem as duas datas.", "")
	}
	col, dir := x.F.LCol, float64(x.F.LDir)
	val := func(g *libGrupo) float64 {
		switch col {
		case "n":
			return float64(g.n)
		case "mediana":
			return vfOr(g.mediana)
		case "min":
			return vfOr(g.min)
		case "max":
			return vfOr(g.max)
		case "p90":
			return vfOr(g.p90)
		}
		return vfOr(g.media)
	}
	ord := append([]*libGrupo{}, grupos...)
	sort.SliceStable(ord, func(i, j int) bool {
		if col == "chave" {
			if dir > 0 {
				return collate(ord[i].chave) < collate(ord[j].chave)
			}
			return collate(ord[i].chave) > collate(ord[j].chave)
		}
		return dir*(val(ord[i])-val(ord[j])) < 0
	})
	cols := [][2]string{{"chave", dim.Label}, {"n", "Viagens"}, {"media", "Média"}, {"mediana", "Mediana"}, {"min", "Mín."}, {"max", "Máx."}, {"p90", "P90"}}
	var b strings.Builder
	b.WriteString(`<table><thead><tr>`)
	for i, c := range cols {
		seta := ""
		if c[0] == col {
			seta = " ▼"
			if dir > 0 {
				seta = " ▲"
			}
		}
		cls := "lib-sort"
		if i > 0 {
			cls = "n lib-sort"
		}
		nd := -1
		if c[0] == col {
			nd = -x.F.LDir
		} else if c[0] == "chave" {
			nd = 1
		}
		b.WriteString(`<th class="` + cls + `" data-col="` + c[0] + `" data-dir="` + strconv.Itoa(nd) + `">` + e(c[1]) + seta + `</th>`)
	}
	b.WriteString(`</tr></thead><tbody>`)
	vis := ord
	if len(vis) > 60 {
		vis = vis[:60]
	}
	for _, g := range vis {
		b.WriteString(`<tr><td class="t" title="` + e(g.chave) + `">` + e(g.chave) + `</td><td class="n">` + numi(g.n) + `</td><td class="n"><b>` +
			domain.FmtHM(g.media) + `</b></td><td class="n">` + domain.FmtHM(g.mediana) + `</td><td class="n">` + domain.FmtHM(g.min) +
			`</td><td class="n">` + domain.FmtHM(g.max) + `</td><td class="n">` + domain.FmtHM(g.p90) + `</td></tr>`)
	}
	b.WriteString(`</tbody></table>`)
	if len(ord) > len(vis) {
		b.WriteString(`<div class="more">Mostrando ` + strconv.Itoa(len(vis)) + ` de ` + numi(len(ord)) + `.</div>`)
	}
	return b.String()
}

func vfOr(p *float64) float64 {
	if p == nil {
		return -1
	}
	return *p
}

func contains(l []string, v string) bool {
	for _, x := range l {
		if x == v {
			return true
		}
	}
	return false
}

// ─────────────────────────────────────────────────────────────
//  DESCARGAS E DIÁRIAS — MÊS × MÊS
// ─────────────────────────────────────────────────────────────

var cmpTons = []string{"info", "purple"}

type cmpCliente struct {
	nome                     string
	descargas, diarias       float64
	descargasAes, diariasAes map[string]bool
}

type cmpMes struct {
	comp                     store.Comp
	viagens                  map[string]bool
	descargas, diarias       float64
	descargasAes, diariasAes map[string]bool
	clientes                 map[string]*cmpCliente
}

func (x *dshData) cmpColetar(c store.Comp, pool []*domain.Trip) *cmpMes {
	m := &cmpMes{comp: c, viagens: map[string]bool{}, descargasAes: map[string]bool{}, diariasAes: map[string]bool{}, clientes: map[string]*cmpCliente{}}
	for _, t := range pool {
		if !x.matchesBase(t) || t.Ano != c.Ano || t.Mes != c.Mes {
			continue
		}
		d := x.d(t)
		k := domain.GroupKey(t)
		m.viagens[k] = true
		for _, campo := range []string{"descargas", "diarias"} {
			v := d.gastos
			if campo == "diarias" {
				v = d.valorAut
			}
			if v == 0 {
				continue
			}
			nome := domain.OrDash(d.destinatario)
			cli := m.clientes[nome]
			if cli == nil {
				cli = &cmpCliente{nome: nome, descargasAes: map[string]bool{}, diariasAes: map[string]bool{}}
				m.clientes[nome] = cli
			}
			if campo == "descargas" {
				m.descargas += v
				m.descargasAes[k] = true
				cli.descargas += v
				cli.descargasAes[k] = true
			} else {
				m.diarias += v
				m.diariasAes[k] = true
				cli.diarias += v
				cli.diariasAes[k] = true
			}
		}
	}
	return m
}

func cmpVariacao(a, b *float64, subirEBom bool, f func(float64) string, unidade string) string {
	if a == nil || b == nil {
		return "—"
	}
	diff := *b - *a
	if math.Abs(diff) < 0.005 {
		return `<span class="flat">=</span>`
	}
	cls, seta, sinal := "down", "▼", "−"
	if (diff > 0) == subirEBom {
		cls = "up"
	}
	if diff > 0 {
		seta, sinal = "▲", "+"
	}
	if unidade == "pp" {
		return `<span class="` + cls + `">` + seta + ` <b>` + nf1(math.Abs(diff)) + ` p.p.</b></span>`
	}
	rel := "novo"
	if *a != 0 {
		rel = nf1(math.Abs(diff / *a)*100) + "%"
	}
	return `<span class="` + cls + `">` + seta + ` <b>` + rel + `</b></span><span class="pct-inline">` + sinal + e(f(math.Abs(diff))) + `</span>`
}

type cmpView struct {
	Bar     H
	Aviso   H
	Tabela  H
	Barras  H
	TopDesc H
	TopDiar H
	Ok      bool
}

func (x *dshData) comparativo(prevPool []*domain.Trip) (*cmpView, string) {
	var par []store.Comp
	auto := false
	switch len(x.F.Meses) {
	case 2:
		par = append([]store.Comp{}, x.F.Meses...)
		sort.Slice(par, func(i, j int) bool { return par[i].Before(par[j]) })
	case 1:
		if p := x.previousComp(); p != nil {
			par, auto = []store.Comp{*p, x.F.Meses[0]}, true
		}
	}
	v := &cmpView{}
	if par == nil {
		n := len(x.F.Meses)
		msg := "Marque dois meses nos quadros de meses da lateral para comparar."
		if n > 2 {
			msg = "Há " + strconv.Itoa(n) + " meses marcados. Deixe exatamente dois nos quadros de meses da lateral."
		} else if n == 1 {
			msg = "O mês anterior a " + x.F.Meses[0].Label() + " não foi encontrado. Marque mais um mês nos quadros da lateral."
		}
		v.Bar = H(`<span class="lbl">Comparando</span><span class="cmp-dica">nenhum par de meses</span>`)
		v.Aviso = H(emptyHTML("Escolha dois meses", msg, "pad"))
		return v, "Descargas e diárias · escolha dois meses"
	}
	v.Ok = true
	pool := append(append([]*domain.Trip{}, prevPool...), x.All...)
	a, b := x.cmpColetar(par[0], pool), x.cmpColetar(par[1], pool)
	dica := "Troque o par nos quadros de meses da lateral."
	if auto {
		dica = "Mês anterior escolhido automaticamente. Marque dois meses para escolher outro par."
	}
	v.Bar = H(`<span class="lbl">Comparando</span><span class="cmp-tag tone-info"><i></i>` + e(a.comp.Label()) + `</span><span class="cmp-vs">×</span>` +
		`<span class="cmp-tag tone-purple"><i></i>` + e(b.comp.Label()) + `</span><span class="lib-sep"></span><span class="cmp-dica">` + dica + `</span>`)

	fatia := func(p, t int) *float64 {
		if t == 0 {
			return nil
		}
		return fptr(float64(p) / float64(t) * 100)
	}
	media := func(v float64, n int) *float64 {
		if n == 0 {
			return nil
		}
		return fptr(v / float64(n))
	}
	type linha struct {
		rot      string
		get      func(m *cmpMes) *float64
		f        func(float64) string
		subirBom bool
		unidade  string
		sep      bool
	}
	linhas := []linha{
		{"Total de viagens", func(m *cmpMes) *float64 { return fptr(float64(len(m.viagens))) }, num, true, "", false},
		{"Viagens que pagaram descarga", func(m *cmpMes) *float64 { return fptr(float64(len(m.descargasAes))) }, num, false, "", true},
		{"% das viagens com descarga", func(m *cmpMes) *float64 { return fatia(len(m.descargasAes), len(m.viagens)) }, pct, false, "pp", false},
		{"Viagens que pagaram diárias", func(m *cmpMes) *float64 { return fptr(float64(len(m.diariasAes))) }, num, false, "", false},
		{"% das viagens com diárias", func(m *cmpMes) *float64 { return fatia(len(m.diariasAes), len(m.viagens)) }, pct, false, "pp", false},
		{"Gasto com descargas", func(m *cmpMes) *float64 { return fptr(m.descargas) }, brl, false, "", true},
		{"Gasto com diárias", func(m *cmpMes) *float64 { return fptr(m.diarias) }, brl, false, "", false},
		{"Descargas + diárias", func(m *cmpMes) *float64 { return fptr(m.descargas + m.diarias) }, brl, false, "", false},
		{"Descarga média por viagem que pagou", func(m *cmpMes) *float64 { return media(m.descargas, len(m.descargasAes)) }, brl, false, "", true},
		{"Diária média por viagem que pagou", func(m *cmpMes) *float64 { return media(m.diarias, len(m.diariasAes)) }, brl, false, "", false},
	}
	valor := func(p *float64, f func(float64) string) string {
		if p == nil {
			return "—"
		}
		return f(*p)
	}
	var tb strings.Builder
	tb.WriteString(`<table class="cmp-t"><thead><tr><th>Indicador</th><th class="n tone-info"><i></i>` + e(a.comp.Label()) + `</th><th class="n tone-purple"><i></i>` +
		e(b.comp.Label()) + `</th><th class="n">Variação</th></tr></thead><tbody>`)
	for _, l := range linhas {
		va, vb := l.get(a), l.get(b)
		cls := ""
		if l.sep {
			cls = ` class="cmp-sep"`
		}
		tb.WriteString(`<tr` + cls + `><td>` + e(l.rot) + `</td><td class="n">` + e(valor(va, l.f)) + `</td><td class="n"><b>` + e(valor(vb, l.f)) +
			`</b></td><td class="n">` + cmpVariacao(va, vb, l.subirBom, l.f, l.unidade) + `</td></tr>`)
	}
	tb.WriteString(`</tbody></table>`)
	v.Tabela = H(tb.String())

	var bars strings.Builder
	for _, g := range []struct {
		label string
		a, b  float64
	}{{"Descargas", a.descargas, b.descargas}, {"Diárias", a.diarias, b.diarias}, {"Descargas + diárias", a.descargas + a.diarias, b.descargas + b.diarias}} {
		teto := math.Max(g.a, g.b)
		if teto == 0 {
			teto = 1
		}
		barra := func(val float64, c store.Comp, tom string) string {
			return fmt.Sprintf(`<div class="cmp-bl"><span class="cmp-bl-nome" title="%s">%s</span><div class="cmp-trilho tone-%s"><i style="width:%.2f%%"></i></div><span class="cmp-bl-val">%s</span></div>`,
				e(c.Label()), e(c.Label()), tom, val/teto*100, e(brl(val)))
		}
		ga, gb := g.a, g.b
		bars.WriteString(`<div><div class="cmp-bg-t">` + e(g.label) + `<span>` + cmpVariacao(&ga, &gb, false, brl, "") + `</span></div>` +
			barra(g.a, a.comp, "info") + barra(g.b, b.comp, "purple") + `</div>`)
	}
	v.Barras = H(bars.String())
	v.TopDesc = H(cmpTop("descargas", "Descargas", []*cmpMes{a, b}))
	v.TopDiar = H(cmpTop("diarias", "Diárias", []*cmpMes{a, b}))
	return v, "Descargas e diárias · " + a.comp.Label() + " × " + b.comp.Label()
}

func cmpTop(id, label string, meses []*cmpMes) string {
	var b strings.Builder
	for i, m := range meses {
		total, aesN := m.descargas, len(m.descargasAes)
		val := func(c *cmpCliente) float64 { return c.descargas }
		cAes := func(c *cmpCliente) int { return len(c.descargasAes) }
		if id == "diarias" {
			total, aesN = m.diarias, len(m.diariasAes)
			val = func(c *cmpCliente) float64 { return c.diarias }
			cAes = func(c *cmpCliente) int { return len(c.diariasAes) }
		}
		var todos []*cmpCliente
		for _, c := range m.clientes {
			if val(c) > 0 {
				todos = append(todos, c)
			}
		}
		sort.Slice(todos, func(i, j int) bool {
			if val(todos[i]) != val(todos[j]) {
				return val(todos[i]) > val(todos[j])
			}
			return todos[i].nome < todos[j].nome
		})
		lista := todos
		if len(lista) > 10 {
			lista = lista[:10]
		}
		titulo := `<div class="split-t tone-` + cmpTons[i] + `"><i></i>` + e(m.comp.Label()) + `<span class="sub">· ` + numi(aesN) + ` viagem(ns)</span><em>` + e(brl(total)) + `</em></div>`
		if len(lista) == 0 {
			b.WriteString(`<div>` + titulo + emptyHTML("Nenhum cliente", "Sem "+strings.ToLower(label)+" lançadas neste mês.", "") + `</div>`)
			continue
		}
		b.WriteString(`<div>` + titulo + `<div class="tw"><table><thead><tr><th></th><th>Cliente</th><th class="n" title="Viagens (AEs) do cliente que pagaram ` +
			strings.ToLower(label) + `">Viagens</th><th class="n" title="Valor pago e fatia no total do mês">Valor</th></tr></thead><tbody>`)
		for j, c := range lista {
			p := 0.0
			if total > 0 {
				p = val(c) / total * 100
			}
			b.WriteString(`<tr><td class="rank">` + strconv.Itoa(j+1) + `</td><td class="t" title="` + e(c.nome) + `">` + e(c.nome) + `</td><td class="n">` +
				numi(cAes(c)) + `</td><td class="n">` + e(brl(val(c))) + `<span class="pct-inline">(` + pct(p) + `)</span></td></tr>`)
		}
		b.WriteString(`</tbody></table></div>`)
		if len(todos) > len(lista) {
			b.WriteString(`<div class="more">Top 10 de ` + numi(len(todos)) + ` clientes com ` + strings.ToLower(label) + ` no mês.</div>`)
		}
		b.WriteString(`</div>`)
	}
	return b.String()
}

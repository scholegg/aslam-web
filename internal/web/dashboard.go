package web

import (
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"aslam/internal/domain"
	"aslam/internal/store"
)

type navView struct {
	navItem
	Count int
	On    bool
}

type chipView struct {
	Comp  string
	Label string
	Ano   string
	Title string
	On    bool
}

type optView struct {
	Value, Label string
	On           bool
}

// dshView é o modelo da página de relatórios.
type dshView struct {
	F          dshFilters
	Query      string // URL atual (para os links do menu)
	Nav        []navView
	Chips      []chipView
	AllOn      bool
	Anos       []optView
	Semanas    []optView
	Transps    []optView
	UFs        []optView
	Origens    []optView
	SemDisable bool
	Scope      string
	ScopeWarn  bool
	UpdatedAt  string
	Empty      string // sem dados: mensagem
	View       string
	GranOn     string
	AlertHours string

	Kpis, Evo, Funnel, StatusDonut, ValueDonut H
	Map, GeoTable, Top5, Categoria             H
	ClientOps, SemEntrega, Recent              H
	SeeAll                                     string

	Lib *libView
	Cmp *cmpView
}

// maxMesesFiltro: meses marcáveis de uma vez nos relatórios (10 anos).
const maxMesesFiltro = 120

func (s *Server) readDshFilters(q url.Values) dshFilters {
	f := dshFilters{
		Ano: q.Get("ano"), Transp: q.Get("transp"), UF: q.Get("uf"), Origem: q.Get("origem"),
		Nav: q.Get("nav"), Gran: q.Get("gran"), LDim: q.Get("ldim"), LGran: q.Get("lgran"), LCol: q.Get("lcol"),
		LSel: map[string]map[string]bool{"filial": {}, "cliente": {}, "transportadora": {}},
	}
	f.Semana, _ = strconv.Atoi(q.Get("sem"))
	// Sem repetição e com teto: m= repetido milhares de vezes multiplicava
	// o trabalho por viagem.
	vistos := map[store.Comp]bool{}
	for _, m := range q["m"] {
		if c, ok := store.ParseComp(m); ok && !vistos[c] && len(vistos) < maxMesesFiltro {
			vistos[c] = true
			f.Meses = append(f.Meses, c)
		}
	}
	sort.Slice(f.Meses, func(i, j int) bool { return f.Meses[i].Before(f.Meses[j]) })
	nav := dshNav[0]
	for _, n := range dshNav {
		if n.ID == f.Nav {
			nav = n
		}
	}
	f.Nav = nav.ID
	f.Status, f.Mercado, f.View = nav.Status, nav.Mercado, nav.View
	if f.View == "" {
		f.View = "grade"
	}
	switch f.Gran {
	case "d", "s", "m", "e":
	default:
		f.Gran = ""
	}
	if f.LDim != "cliente" && f.LDim != "transportadora" {
		f.LDim = "filial"
	}
	if f.LGran != "s" {
		f.LGran = "m"
	}
	if f.LCol == "" {
		f.LCol = "media"
	}
	f.LDir, _ = strconv.Atoi(q.Get("ldir"))
	if f.LDir != 1 {
		f.LDir = -1
	}
	for _, d := range libDims {
		for _, v := range q[d.Param] {
			f.LSel[d.ID][v] = true
		}
	}
	return f
}

func (s *Server) handleRelatorios(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	f := s.readDshFilters(q)
	v := &dshView{F: f, Query: r.URL.RawQuery, View: f.View}

	comps, err := s.st.Competencias(ctx)
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	x := &dshData{F: f, D: map[*domain.Trip]*deriv{}, Ranges: map[store.Comp]*monthRange{}, Ctx: domain.NewCtx(s.st.Params), Loaded: domain.Now()}
	v.AlertHours = domain.FormatNumberBR(x.Ctx.AlertHours, 0)
	v.UpdatedAt = fmtDataHora(x.Loaded)

	// Escopo por ano (padrão: o ano da competência corrente ou o mais recente).
	anos := map[int]bool{}
	for _, c := range comps {
		if c.Docs > 0 {
			anos[c.Ano] = true
		}
	}
	for a := range anos {
		x.Anos = append(x.Anos, a)
	}
	sort.Ints(x.Anos)
	switch {
	case f.Ano == "todos":
		x.AnoSel = 0
	case f.Ano != "":
		x.AnoSel, _ = strconv.Atoi(f.Ano)
	default:
		cur := domain.Now().Year()
		if anos[cur] || len(x.Anos) == 0 {
			x.AnoSel = cur
		} else {
			x.AnoSel = x.Anos[len(x.Anos)-1]
		}
	}
	v.Anos = append(v.Anos, optView{Value: "todos", Label: "Todos os anos", On: x.AnoSel == 0})
	for _, a := range x.Anos {
		v.Anos = append(v.Anos, optView{Value: strconv.Itoa(a), Label: strconv.Itoa(a), On: a == x.AnoSel})
	}
	existe := map[store.Comp]bool{}
	for _, c := range comps {
		existe[c.Comp] = c.Docs > 0
		if c.Docs > 0 && (x.AnoSel == 0 || c.Ano == x.AnoSel) {
			x.Comps = append(x.Comps, c.Comp)
		}
	}
	// Mês marcado fora do escopo deixa de valer (tela e estado nunca divergem).
	var meses []store.Comp
	for _, m := range f.Meses {
		for _, c := range x.Comps {
			if c == m {
				meses = append(meses, m)
			}
		}
	}
	x.F.Meses = meses
	v.F.Meses = meses

	if len(x.Comps) == 0 {
		v.Empty = "Nenhuma competência com viagens. Importe um CSV pelo painel e recarregue."
		if len(comps) == 0 {
			v.Empty = "Ainda não há competências cadastradas. Importe um CSV pelo painel."
		}
		s.renderDsh(w, r, v)
		return
	}
	x.All, err = s.st.TripsOf(ctx, x.Comps)
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	if len(x.F.Meses) == 1 {
		if p := x.F.Meses[0].Prev(); existe[p] {
			x.PrevComp = &p
			x.PrevAll, err = s.st.Trips(ctx, p)
			if err != nil {
				s.fail(w, r, err, http.StatusInternalServerError)
				return
			}
		}
	}

	// Intervalo e mediana das datas de entrega de cada competência.
	datas := map[store.Comp][]int64{}
	for _, t := range x.All {
		if t.PrevisaoEntrega != nil {
			c := store.Comp{Ano: t.Ano, Mes: t.Mes}
			datas[c] = append(datas[c], t.PrevisaoEntrega.Unix())
		}
	}
	for _, c := range x.Comps {
		mr := &monthRange{comp: c}
		if ts := datas[c]; len(ts) > 0 {
			sort.Slice(ts, func(i, j int) bool { return ts[i] < ts[j] })
			mr.hasDates = true
			mr.min, mr.max, mr.med = unixLocal(ts[0]), unixLocal(ts[len(ts)-1]), unixLocal(ts[len(ts)/2])
		}
		x.Ranges[c] = mr
		ch := chipView{Comp: c.String(), Label: domain.MonthsShortPtBR[c.Mes-1], Ano: strconv.Itoa(c.Ano)[2:], On: x.mesSel(c)}
		ch.Title = c.Label()
		if mr.hasDates {
			ch.Title += " · " + mr.min.Format("02/01") + " a " + mr.max.Format("02/01")
		}
		v.Chips = append(v.Chips, ch)
	}
	v.AllOn = len(x.F.Meses) == 0

	// Opções dos filtros (valor que sumiu dos dados deixa de filtrar).
	var trs, ufs, ors []string
	for _, t := range x.All {
		d := x.d(t)
		trs, ufs, ors = append(trs, d.transportadora), append(ufs, d.uf), append(ors, d.origem)
	}
	mkOpts := func(vals []string, sel *string) []optView {
		var out []optView
		found := false
		for _, val := range uniqueSorted(vals) {
			out = append(out, optView{Value: val, Label: val, On: val == *sel})
			found = found || val == *sel
		}
		if !found {
			*sel = ""
		}
		return out
	}
	v.Transps = mkOpts(trs, &x.F.Transp)
	v.UFs = mkOpts(ufs, &x.F.UF)
	v.Origens = mkOpts(ors, &x.F.Origem)

	// Semana de embarque: das competências marcadas, ordenada pela data real.
	minSem := map[int]int64{}
	for _, t := range x.All {
		d := x.d(t)
		if d.semana == 0 || !x.mesMatches(t, x.F.Meses) {
			continue
		}
		ts := int64(1<<62 - 1)
		if d.prevEntrega != nil {
			ts = d.prevEntrega.Unix()
		}
		if cur, ok := minSem[d.semana]; !ok || ts < cur {
			minSem[d.semana] = ts
		}
	}
	sems := make([]int, 0, len(minSem))
	for w := range minSem {
		sems = append(sems, w)
	}
	sort.Slice(sems, func(i, j int) bool {
		if minSem[sems[i]] != minSem[sems[j]] {
			return minSem[sems[i]] < minSem[sems[j]]
		}
		return sems[i] < sems[j]
	})
	semOk := false
	for _, w := range sems {
		v.Semanas = append(v.Semanas, optView{Value: strconv.Itoa(w), Label: "Semana " + weekKey(w)[1:], On: w == x.F.Semana})
		semOk = semOk || w == x.F.Semana
	}
	if !semOk {
		x.F.Semana = 0
	}
	v.SemDisable = len(sems) == 0
	v.F = x.F

	mn, mx, okR := x.currentRange()
	gran := x.F.Gran
	if gran == "" {
		gran = autoGranularity(mn, mx, okR)
	}
	v.GranOn = gran

	switch x.F.View {
	case "liberacao":
		sel := x.selecionar(x.All, x.F.Meses)
		v.Nav = s.navViews(x.navCounts(sel.base, sel.baseIdx), x.F.Nav)
		v.Lib, v.Scope = x.liberacao()
	case "custos":
		sel := x.selecionar(x.All, x.F.Meses)
		v.Nav = s.navViews(x.navCounts(sel.base, sel.baseIdx), x.F.Nav)
		v.Cmp, v.Scope = x.comparativo(x.PrevAll)
	default:
		sel := x.selecionar(x.All, x.F.Meses)
		m := x.computeMetrics(sel.records, sel.idx)
		var prev *metrics
		if p := x.previousComp(); p != nil {
			ps := x.selecionar(x.PrevAll, []store.Comp{*p})
			prev = x.computeMetrics(ps.records, ps.idx)
		}
		v.Nav = s.navViews(x.navCounts(sel.base, sel.baseIdx), x.F.Nav)

		abas := "todas as " + strconv.Itoa(len(x.Comps)) + " competências"
		if len(x.F.Meses) > 0 {
			abas = compsLabel(x.F.Meses)
		}
		if okR {
			abas += " (" + fmtData(mn) + " a " + fmtData(mx) + ")"
		}
		v.Scope = numi(len(sel.records)) + " documento(s) · " + abas

		v.Kpis = H(kpisHTML(m, prev, v.AlertHours))
		v.Evo = H(x.evolutionHTML(sel.records, gran))
		v.Funnel = H(funnelHTML(m))
		v.StatusDonut = H(statusDonutHTML(m, v.AlertHours))
		v.Categoria = H(x.categoriaHTML(sel.records))
		mp, gt := x.geoHTML(sel.records)
		v.Map, v.GeoTable = H(mp), H(gt)
		v.Top5 = H(x.top5HTML(sel.records))
		v.ValueDonut = H(x.valueDonutHTML(sel.records))
		v.ClientOps = H(x.clientOpsHTML(sel.records, v.AlertHours))
		v.SemEntrega = H(x.semanaEntregaHTML(sel.records))
		v.Recent = H(x.recentHTML(sel.records, sel.idx))
		v.SeeAll = numi(len(sel.records)) + " registros no recorte. A lista completa fica no painel principal."
	}
	s.renderDsh(w, r, v)
}

func (s *Server) navViews(counts map[string]int, on string) []navView {
	out := make([]navView, len(dshNav))
	for i, n := range dshNav {
		out[i] = navView{navItem: n, Count: counts[n.ID], On: n.ID == on}
	}
	return out
}

func (s *Server) renderDsh(w http.ResponseWriter, r *http.Request, v *dshView) {
	if isHX(r) && r.Header.Get("HX-Target") == "dsh" {
		w.Header().Set("HX-Push-Url", cleanDshURL(r.URL.Query()))
		s.fragment(w, r, "dsh_corpo", v)
		return
	}
	s.page(w, r, "relatorios", "Painel analítico de viagens", v)
}

// QueryWith devolve a URL atual trocando parâmetros (links do menu).
func (v *dshView) QueryWith(kv ...string) string {
	q, _ := url.ParseQuery(v.Query)
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] == "" {
			q.Del(kv[i])
		} else {
			q.Set(kv[i], kv[i+1])
		}
	}
	return "/relatorios?" + q.Encode()
}

var _ = strings.TrimSpace

func unixLocal(ts int64) time.Time { return time.Unix(ts, 0).In(domain.Loc) }

// dshDefaults: valores que não precisam aparecer na URL.
var dshDefaults = map[string]string{"nav": "geral", "ldim": "filial", "lgran": "m", "lcol": "media", "ldir": "-1"}

// cleanDshURL tira da URL os parâmetros vazios e os valores padrão, para o
// endereço copiado (ou favoritado) continuar legível.
func cleanDshURL(q url.Values) string {
	out := url.Values{}
	for k, vs := range q {
		for _, v := range vs {
			if v == "" || dshDefaults[k] == v {
				continue
			}
			out.Add(k, v)
		}
	}
	if len(out) == 0 {
		return "/relatorios"
	}
	return "/relatorios?" + out.Encode()
}

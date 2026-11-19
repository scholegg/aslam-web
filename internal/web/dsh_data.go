package web

import (
	"html"
	"html/template"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"aslam/internal/domain"
	"aslam/internal/store"
)

// ─────────────────────────────────────────────────────────────
//  DASHBOARD — dados derivados, filtros e métricas (dashboard.js §3–7)
// ─────────────────────────────────────────────────────────────

// e escapa texto para HTML (todo valor vindo de dados passa por aqui).
func e(s string) string { return html.EscapeString(s) }

// Cores semânticas (objeto C do dashboard.js).
var dshColors = map[string]string{
	"accent": "#D3111A", "pos": "#00E676", "info": "#22D3EE", "warn": "#F59E0B",
	"crit": "#EF4444", "purple": "#A78BFA", "blue": "#3B82F6", "muted": "#5B6878",
}

type statusMeta struct {
	Key   domain.AeStatus
	Label string
	Tone  string
}

var dshStatusMeta = []statusMeta{
	{domain.StEntregue, "Entregue", "pos"},
	{domain.StEmViagem, "Em viagem", "info"},
	{domain.StAguardandoDescarga, "Aguardando descarga", "blue"},
	{domain.StPossivelAtraso, "Possível atraso", "purple"},
	{domain.StEmAtraso, "Em atraso", "warn"},
	{domain.StAlerta, "Alerta 48h", "crit"},
}

func statusTotal(t domain.Totals, k domain.AeStatus) int {
	switch k {
	case domain.StEntregue:
		return t.Entregue
	case domain.StEmViagem:
		return t.EmViagem
	case domain.StAguardandoDescarga:
		return t.AguardandoDescarga
	case domain.StPossivelAtraso:
		return t.PossivelAtraso
	case domain.StEmAtraso:
		return t.EmAtraso
	case domain.StAlerta:
		return t.Alerts
	}
	return 0
}

type navItem struct {
	ID, Label, Status, Mercado, View, Icon string
}

var dshNav = []navItem{
	{ID: "geral", Label: "Visão geral", Icon: "casa"},
	{ID: "entregue", Label: "Entregues", Status: "entregue", Icon: "entregue"},
	{ID: "em-viagem", Label: "Em viagem", Status: "em-viagem", Icon: "caminhao"},
	{ID: "aguardando-descarga", Label: "Aguardando descarga", Status: "aguardando-descarga", Icon: "descarga"},
	{ID: "possivel-atraso", Label: "Possível atraso", Status: "possivel-atraso", Icon: "possivel"},
	{ID: "em-atraso", Label: "Em atraso", Status: "em-atraso", Icon: "relogio"},
	{ID: "mercado-interno", Label: "Mercado interno", Mercado: "interno", Icon: "mercadoInterno"},
	{ID: "mercado-externo", Label: "Mercado externo", Mercado: "externo", Icon: "mercadoExterno"},
	{ID: "liberacao", Label: "Liberação de veículos", View: "liberacao", Icon: "liberacao"},
	{ID: "custos", Label: "Descargas e diárias", View: "custos", Icon: "dinheiro"},
}

// UF por extenso -> sigla; valor desconhecido vira "" (nunca sigla inventada).
var ufPorNome = map[string]string{
	"ACRE": "AC", "ALAGOAS": "AL", "AMAPA": "AP", "AMAZONAS": "AM", "BAHIA": "BA",
	"CEARA": "CE", "DISTRITO FEDERAL": "DF", "ESPIRITO SANTO": "ES", "GOIAS": "GO",
	"MARANHAO": "MA", "MATO GROSSO": "MT", "MATO GROSSO DO SUL": "MS",
	"MINAS GERAIS": "MG", "PARA": "PA", "PARAIBA": "PB", "PARANA": "PR",
	"PERNAMBUCO": "PE", "PIAUI": "PI", "RIO DE JANEIRO": "RJ",
	"RIO GRANDE DO NORTE": "RN", "RIO GRANDE DO SUL": "RS", "RONDONIA": "RO",
	"RORAIMA": "RR", "SANTA CATARINA": "SC", "SAO PAULO": "SP", "SERGIPE": "SE",
	"TOCANTINS": "TO",
}

func normalizeUf(v string) string {
	s := strings.Join(strings.Fields(domain.NormalizeStatus(v)), " ")
	if s == "" {
		return ""
	}
	if _, ok := brMapPaths[s]; ok {
		return s
	}
	return ufPorNome[s]
}

func positivo(p *float64) float64 {
	if p != nil && !math.IsNaN(*p) && !math.IsInf(*p, 0) && *p > 0 {
		return *p
	}
	return 0
}

// deriv é o registro pré-processado (D(r) do dashboard.js).
type deriv struct {
	comp                                     store.Comp
	prevEntrega, chegada, saida, inicio, nfe *time.Time
	uf                                       string
	externo                                  bool
	semana, semanaEntrega                    int
	transportadora, origem, destinatario     string
	documento, obs                           string
	gastos, valorAut, valorDif, frete, peso  float64
	difBruta                                 *float64
	entregue, atrasado, temTempo             bool
	prevObsDone                              bool
	prevObs                                  *obsPrev
}

func weekOr0(p *int) int {
	if p != nil && *p >= 1 && *p <= 53 {
		return *p
	}
	return 0
}

func derive(t *domain.Trip) *deriv {
	d := &deriv{
		comp: store.Comp{Ano: t.Ano, Mes: t.Mes}, prevEntrega: t.PrevisaoEntrega, chegada: t.ChegadaCliente,
		saida: t.SaidaCliente, inicio: t.InicioViagem, nfe: t.DataHoraNfe, uf: normalizeUf(t.EstadoDestinatario),
		externo: domain.IsMercadoExterno(t), semana: weekOr0(domain.RecordWeek(t)), semanaEntrega: weekOr0(domain.RecordDeliveryWeek(t)),
		transportadora: strings.TrimSpace(t.Transportadora), origem: strings.TrimSpace(t.CidadeOrigem),
		destinatario: strings.TrimSpace(t.Destinatario), documento: strings.TrimSpace(t.Documento), obs: strings.TrimSpace(t.Observacoes),
		gastos: positivo(t.GastosDescargas), valorAut: positivo(t.ValorAutorizado), valorDif: positivo(t.ValorDifDescarga),
		frete: positivo(t.ValorFreteDevolucao), peso: positivo(t.Peso), difBruta: t.ValorDifDescarga,
		entregue: domain.IsDelivered(t), atrasado: domain.IsLate(t), temTempo: domain.HasTimeStatus(t),
	}
	return d
}

// ─────────────────────────────────────────────────────────────
//  "Prev:" e "Motivo:" anotados em Observações
// ─────────────────────────────────────────────────────────────

var obsPrevRe = regexp.MustCompile(`(?i)\bprev\s*:\s*`)
var obsMotivoRe = regexp.MustCompile(`(?i)\bmotivo\s*:\s*`)

type obsPrev struct {
	date    time.Time
	temHora bool
	texto   string
}

const seisMeses = 183 * 24 * time.Hour

func readDigits(s string, i, min, max int) (string, int) {
	j := i
	for j < len(s) && j-i < max && s[j] >= '0' && s[j] <= '9' {
		j++
	}
	if j-i < min {
		return "", i
	}
	return s[i:j], j
}

func skipSpaces(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\r' || s[i] == '\n' || s[i] == '\f' || s[i] == '\v') {
		i++
	}
	return i
}

func isDigitAt(s string, i int) bool { return i < len(s) && s[i] >= '0' && s[i] <= '9' }

// parsePrevAt reproduz o resto de OBS_PREV a partir do fim de "prev:":
// dd/mm[/aa|aaaa][ (às|as|ás|-|,) hh[:h][mm]].
func parsePrevAt(s string, i int, base *time.Time) *obsPrev {
	dia, j := readDigits(s, i, 1, 2)
	if dia == "" {
		return nil
	}
	j = skipSpaces(s, j)
	if j >= len(s) || s[j] != '/' {
		return nil
	}
	j = skipSpaces(s, j+1)
	mes, j := readDigits(s, j, 1, 2)
	if mes == "" || isDigitAt(s, j) {
		return nil
	}
	ano := ""
	if k := skipSpaces(s, j); k < len(s) && s[k] == '/' {
		k = skipSpaces(s, k+1)
		if a, k2 := readDigits(s, k, 4, 4); a != "" && !isDigitAt(s, k2) {
			ano, j = a, k2
		} else if a, k2 := readDigits(s, k, 2, 2); a != "" && !isDigitAt(s, k2) {
			ano, j = a, k2
		}
	}
	hh, mm, temHora := 0, 0, false
	k := skipSpaces(s, j)
	low := strings.ToLower(s[k:])
	for _, sep := range []string{"às", "as", "ás", "-", ","} {
		if strings.HasPrefix(low, sep) {
			k += len(sep)
			break
		}
	}
	k = skipSpaces(s, k)
	if h, k2 := readDigits(s, k, 1, 2); h != "" {
		k2 = skipSpaces(s, k2)
		if k2 < len(s) && (s[k2] == ':' || s[k2] == 'h' || s[k2] == 'H') {
			k2 = skipSpaces(s, k2+1)
			temHora = true
			hh, _ = strconv.Atoi(h)
			if m, _ := readDigits(s, k2, 2, 2); m != "" {
				mm, _ = strconv.Atoi(m)
			}
		}
	}
	d, _ := strconv.Atoi(dia)
	mo, _ := strconv.Atoi(mes)
	if d < 1 || d > 31 || mo < 1 || mo > 12 || hh > 23 || mm > 59 {
		return nil
	}
	y := domain.Now().Year()
	if base != nil {
		y = base.Year()
	}
	if ano != "" {
		y, _ = strconv.Atoi(ano)
		if y < 100 {
			y += 2000
		}
	}
	t := time.Date(y, time.Month(mo), d, hh, mm, 0, 0, domain.Loc)
	if t.Year() != y || int(t.Month()) != mo || t.Day() != d {
		return nil
	}
	if ano == "" && base != nil {
		if t.Sub(*base) < -seisMeses {
			t = t.AddDate(1, 0, 0)
		} else if t.Sub(*base) > seisMeses {
			t = t.AddDate(-1, 0, 0)
		}
	}
	p := &obsPrev{date: t, temHora: temHora}
	if temHora {
		p.texto = domain.FmtDateFull(&t)
	} else {
		p.texto = domain.FmtDateOnly(&t)
	}
	return p
}

// previsaoObs: vale o ÚLTIMO "Prev:" válido (renegociação mais recente).
func (d *deriv) previsaoObs() *obsPrev {
	if d.prevObsDone {
		return d.prevObs
	}
	d.prevObsDone = true
	for _, loc := range obsPrevRe.FindAllStringIndex(d.obs, -1) {
		if p := parsePrevAt(d.obs, loc[1], d.prevEntrega); p != nil {
			d.prevObs = p
		}
	}
	return d.prevObs
}

var motivoTrailRe = regexp.MustCompile(`[\s;,.–-]+$`)

// motivoAtrasoObs: texto após "Motivo:" até a quebra de linha ou um "Prev:".
func motivoAtrasoObs(obs string) string {
	motivo := ""
	for _, loc := range obsMotivoRe.FindAllStringIndex(obs, -1) {
		seg := obs[loc[1]:]
		if nl := strings.IndexAny(seg, "\r\n"); nl >= 0 {
			seg = seg[:nl]
		}
		if p := obsPrevRe.FindStringIndex(seg); p != nil {
			seg = seg[:p[0]]
		}
		if t := strings.TrimSpace(motivoTrailRe.ReplaceAllString(seg, "")); t != "" {
			motivo = t
		}
	}
	return motivo
}

// ─────────────────────────────────────────────────────────────
//  ESTADO DO DASHBOARD (vive na URL)
// ─────────────────────────────────────────────────────────────

type dshFilters struct {
	Ano     string       // "" padrão, "todos" ou o ano
	Meses   []store.Comp // competências marcadas; vazio = todas do escopo
	Semana  int
	Transp  string
	UF      string
	Origem  string
	Nav     string
	Gran    string // d s m e; "" = automática
	Status  string
	Mercado string
	View    string // grade | liberacao | custos
	LDim    string
	LGran   string
	LCol    string
	LDir    int
	LSel    map[string]map[string]bool
}

type monthRange struct {
	comp          store.Comp
	min, max, med time.Time
	hasDates      bool
}

// dshData é tudo o que uma renderização usa.
type dshData struct {
	F        dshFilters
	All      []*domain.Trip // escopo (ano), em ordem cronológica
	D        map[*domain.Trip]*deriv
	Comps    []store.Comp // competências com documentos no escopo
	Ranges   map[store.Comp]*monthRange
	Anos     []int
	AnoSel   int // 0 = todos
	Ctx      domain.Ctx
	Loaded   time.Time
	PrevComp *store.Comp
	PrevAll  []*domain.Trip
}

func (x *dshData) d(t *domain.Trip) *deriv {
	if v, ok := x.D[t]; ok {
		return v
	}
	v := derive(t)
	x.D[t] = v
	return v
}

func (x *dshData) mesMatches(t *domain.Trip, meses []store.Comp) bool {
	if len(meses) == 0 {
		return true
	}
	c := store.Comp{Ano: t.Ano, Mes: t.Mes}
	for _, m := range meses {
		if m == c {
			return true
		}
	}
	return false
}

func (x *dshData) matchesBase(t *domain.Trip) bool {
	d := x.d(t)
	f := x.F
	if f.Transp != "" && d.transportadora != f.Transp {
		return false
	}
	if f.UF != "" && d.uf != f.UF {
		return false
	}
	if f.Origem != "" && d.origem != f.Origem {
		return false
	}
	if f.Semana != 0 && d.semana != f.Semana {
		return false
	}
	if f.Mercado == "externo" && !d.externo {
		return false
	}
	if f.Mercado == "interno" && d.externo {
		return false
	}
	return true
}

type selecao struct {
	base, records []*domain.Trip
	baseIdx, idx  *domain.AeIndex
}

// selecionar: dimensões + meses; o status vem depois porque depende do
// índice de AE do próprio conjunto.
func (x *dshData) selecionar(pool []*domain.Trip, meses []store.Comp) selecao {
	var base []*domain.Trip
	for _, t := range pool {
		if x.matchesBase(t) && x.mesMatches(t, meses) {
			base = append(base, t)
		}
	}
	bi := domain.BuildAeIndex(base, x.Ctx)
	if x.F.Status == "" {
		return selecao{base: base, records: base, baseIdx: bi, idx: bi}
	}
	var recs []*domain.Trip
	for _, t := range base {
		if domain.MatchesFilter(t, x.F.Status, bi) {
			recs = append(recs, t)
		}
	}
	return selecao{base: base, records: recs, baseIdx: bi, idx: domain.BuildAeIndex(recs, x.Ctx)}
}

// currentRange: união dos intervalos das competências marcadas.
func (x *dshData) currentRange() (time.Time, time.Time, bool) {
	var mn, mx time.Time
	ok := false
	for _, c := range x.Comps {
		if len(x.F.Meses) > 0 && !x.mesSel(c) {
			continue
		}
		r := x.Ranges[c]
		if r == nil || !r.hasDates {
			continue
		}
		if !ok || r.min.Before(mn) {
			mn = r.min
		}
		if !ok || r.max.After(mx) {
			mx = r.max
		}
		ok = true
	}
	return mn, mx, ok
}

func (x *dshData) mesSel(c store.Comp) bool {
	for _, m := range x.F.Meses {
		if m == c {
			return true
		}
	}
	return false
}

// autoGranularity: até 62 dias diário, até 210 semanal, senão mensal.
func autoGranularity(start, end time.Time, ok bool) string {
	if !ok {
		return "m"
	}
	dias := end.Sub(start).Hours() / 24
	switch {
	case dias <= 62:
		return "d"
	case dias <= 210:
		return "s"
	}
	return "m"
}

// metrics é computeMetrics.
type metrics struct {
	totals                                 domain.Totals
	aes, docs                              int
	mercadoInterno, mercadoExterno         int
	noPrazo                                *float64 // Pontualidade %: o mesmo % de Entregues no prazo (por viagem)
	custoDescarga, custoDiarias            float64
	viagensEntreguesBase                   int
	pctViagensNoPrazo, pctViagensAtrasadas *float64
	aesAtrasadas, aesNoPrazo               int
}

func (x *dshData) computeMetrics(records []*domain.Trip, idx *domain.AeIndex) *metrics {
	m := &metrics{totals: domain.CountAeByStatus(records, idx), aes: idx.Size(), docs: len(records)}
	classificadas, noPrazoV, atrasadasV := 0, 0, 0
	for _, k := range idx.Order {
		g := idx.Groups[k]
		if len(g.Trips) == 0 {
			continue
		}
		// O 1º documento da viagem é o da ordem do painel (Previsão de Entrega):
		// decide o mercado e a pontualidade, como o status da AE.
		d0 := x.d(domain.PrimeiroDocumento(g.Trips))
		if d0.externo {
			m.mercadoExterno++
		} else {
			m.mercadoInterno++
		}
		todos := true
		for _, t := range g.Trips {
			if !domain.IsDelivered(t) {
				todos = false
				break
			}
		}
		if todos && d0.temTempo {
			classificadas++
			if d0.atrasado {
				atrasadasV++
			} else {
				noPrazoV++
			}
		}
	}
	for _, t := range records {
		d := x.d(t)
		m.custoDescarga += d.gastos
		m.custoDiarias += d.valorAut
	}
	// Pontualidade % e Entregues no prazo, pela mesma regra e por viagem:
	// as viagens com todas as notas entregues, pela Situação tempo da 1ª
	// nota na ordem do painel (vazia: fora da conta; desde 19/11/2026, antes
	// a 1ª de entrada). Antes a Pontualidade contava nota a nota.
	m.viagensEntreguesBase = classificadas
	if classificadas > 0 {
		a := float64(noPrazoV) / float64(classificadas) * 100
		b := float64(atrasadasV) / float64(classificadas) * 100
		m.pctViagensNoPrazo, m.pctViagensAtrasadas = &a, &b
		m.noPrazo = &a
	}
	m.aesAtrasadas, m.aesNoPrazo = atrasadasV, noPrazoV
	return m
}

// previousComp: base de comparação = o mês ANTERIOR do calendário, só com
// exatamente uma competência marcada e se ela existir.
func (x *dshData) previousComp() *store.Comp {
	if len(x.F.Meses) != 1 {
		return nil
	}
	return x.PrevComp
}

func uniqueSorted(vals []string) []string {
	set := map[string]bool{}
	for _, v := range vals {
		if v = strings.TrimSpace(v); v != "" {
			set[v] = true
		}
	}
	out := make([]string, 0, len(set))
	for v := range set {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return collate(out[i]) < collate(out[j]) })
	return out
}

// collate aproxima localeCompare('pt-BR'): sem acento e sem caixa.
func collate(s string) string { return domain.NormalizeStatus(s) + "\x00" + s }

func weekKey(w int) string {
	if w == 0 {
		return ""
	}
	if w < 10 {
		return "S0" + strconv.Itoa(w)
	}
	return "S" + strconv.Itoa(w)
}

// H é um fragmento HTML confiável.
type H = template.HTML

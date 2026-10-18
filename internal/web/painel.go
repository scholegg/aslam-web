package web

import (
	"context"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"aslam/internal/domain"
	"aslam/internal/store"
)

// PageSize: linhas por página da tabela (PAGE_SIZE do script.js).
const PageSize = 15

// Terminais omitidos do painel de atrasos.
var lateExcludedTerminals = map[string]bool{"DOCAS_SP": true}

// painelState é o estado da tela, que mora na URL: ?c=2026-06&f=em-atraso&d=&q=&p=2.
type painelState struct {
	Comp   store.Comp
	Filter string
	Date   string
	Query  string
	Page   int
}

func (s *Server) resolveComp(ctx context.Context, raw string) store.Comp {
	if c, ok := store.ParseComp(raw); ok {
		return c
	}
	cur := store.CompOf(domain.Now())
	comps, err := s.st.Competencias(ctx)
	if err != nil || len(comps) == 0 {
		return cur
	}
	for _, c := range comps {
		if c.Comp == cur {
			return cur
		}
	}
	// Sem a competência do mês corrente, abre a mais recente existente.
	return comps[len(comps)-1].Comp
}

var validFilters = map[string]bool{"all": true, "devolucao": true, "com-saida": true,
	"entregue": true, "em-viagem": true, "aguardando-descarga": true, "possivel-atraso": true, "em-atraso": true, "alerta": true}

func (s *Server) readState(r *http.Request) painelState {
	q := r.URL.Query()
	st := painelState{
		Comp:   s.resolveComp(r.Context(), q.Get("c")),
		Filter: q.Get("f"),
		Date:   strings.TrimSpace(q.Get("d")),
		Query:  q.Get("q"),
	}
	if !validFilters[st.Filter] {
		st.Filter = "all"
	}
	st.Page, _ = strconv.Atoi(q.Get("p"))
	if st.Page < 1 {
		st.Page = 1
	}
	return st
}

// ─────────────────────────────────────────────────────────────
//  BUSCA E FILTRO DE DATA (parseSearchQuery / recordMatchesDateFilter)
// ─────────────────────────────────────────────────────────────

var weekTokenRe = regexp.MustCompile(`(?i)^S\s*(\d{1,2})$`)

// parseWeekToken: "S32" -> 32; fora de 1..53 não é semana.
func parseWeekToken(v string) (int, bool) {
	m := weekTokenRe.FindStringSubmatch(strings.TrimSpace(v))
	if m == nil {
		return 0, false
	}
	n, _ := strconv.Atoi(m[1])
	return n, n >= 1 && n <= 53
}

type searchQuery struct {
	Raw            string
	Text           string
	OnlyUnreviewed bool
	Week           int // 0 = sem filtro
}

// parseSearch: "revisada"/"revisar" liga o filtro de pendência (Revisada = 0)
// e "S31" filtra a Semana Embarque; o resto continua sendo texto.
func parseSearch(raw string) searchQuery {
	q := searchQuery{Raw: strings.TrimSpace(raw)}
	if q.Raw == "" {
		return q
	}
	var kept []string
	for _, term := range strings.Fields(q.Raw) {
		n := strings.TrimSuffix(domain.NormalizeStatus(term), "S")
		if n == "REVISAR" || n == "REVISADA" {
			q.OnlyUnreviewed = true
			continue
		}
		if w, ok := parseWeekToken(term); ok {
			q.Week = w
			continue
		}
		kept = append(kept, term)
	}
	q.Text = strings.ToLower(strings.Join(kept, " "))
	return q
}

var nonDigit = regexp.MustCompile(`\D`)
var startsWithYear = regexp.MustCompile(`^(20|19)\d{2}`)
var isoFilterRe = regexp.MustCompile(`^(\d{4})-(\d{2})-(\d{2})$`)

// normalizeDateFilterKey: "22/06/2026", "22-06-2026", "22062026", "20260622", "22/06".
func normalizeDateFilterKey(v string) string {
	raw := strings.TrimSpace(v)
	if raw == "" {
		return ""
	}
	if m := isoFilterRe.FindStringSubmatch(raw); m != nil {
		return m[3] + "/" + m[2] + "/" + m[1]
	}
	digits := nonDigit.ReplaceAllString(raw, "")
	if len(digits) >= 8 {
		if startsWithYear.MatchString(digits) {
			return digits[6:8] + "/" + digits[4:6] + "/" + digits[0:4]
		}
		return digits[0:2] + "/" + digits[2:4] + "/" + digits[4:8]
	}
	return strings.NewReplacer(".", "/", "-", "/").Replace(raw)
}

func matchesDateFilter(t *domain.Trip, f string) bool {
	raw := strings.TrimSpace(f)
	if raw == "" {
		return true
	}
	// "S32": compara a SEMANA DE ENTREGA, não a data.
	if w, ok := parseWeekToken(raw); ok {
		dw := domain.RecordDeliveryWeek(t)
		return dw != nil && *dw == w
	}
	key := normalizeDateFilterKey(raw)
	if key == "" {
		return true
	}
	d := domain.FmtDateOnly(t.PrevisaoEntrega)
	return d != "" && strings.HasPrefix(d, key)
}

// ─────────────────────────────────────────────────────────────
//  MONTAGEM DA TELA
// ─────────────────────────────────────────────────────────────

type statCard struct {
	ID, Label, Icon, Tone, Filter string
	Value                         int
	On                            bool
}

type tipRow struct {
	Label, Value, Class string
}

type rowView struct {
	T          *domain.Trip
	Class      string
	Prev       string
	CidadeUF   string
	HasInfo    bool
	OpenReturn bool
	Week       string
	TipDatas   []tipRow
	TipDeriv   []tipRow
}

type painelView struct {
	State      painelState
	CompLabel  string
	CompExists bool
	Cards      []statCard
	AlertCard  statCard
	TripCount  int
	Total      int
	PageCount  int
	Rows       []rowView
	ShowClear  bool
	AlertHours string
}

func fmtElapsedOrDash(h *float64) string { return domain.FmtElapsed(h) }

func buildTips(t *domain.Trip, now time.Time) ([]tipRow, []tipRow) {
	datas := []tipRow{
		{Label: "Previsão de Início", Value: domain.OrDash(domain.FmtDateFull(t.PrevisaoInicio))},
		{Label: "Início da Viagem", Value: domain.OrDash(domain.FmtDateFull(t.InicioViagem))},
		{Label: "Previsão de Entrega", Value: domain.OrDash(domain.FmtDateFull(t.PrevisaoEntrega))},
		{Label: "Chegada no Cliente", Value: domain.OrDash(domain.FmtDateFull(t.ChegadaCliente))},
		{Label: "Saída do Cliente", Value: domain.OrDash(domain.FmtDateFull(t.SaidaCliente))},
	}
	var der []tipRow
	if t.InicioViagem != nil && t.ChegadaCliente != nil {
		der = append(der, tipRow{Label: "Trânsito", Value: fmtElapsedOrDash(domain.ElapsedHours(t.InicioViagem, t.ChegadaCliente))})
	}
	if t.ChegadaCliente != nil {
		fim := now
		label := "No cliente (em curso)"
		if t.SaidaCliente != nil {
			fim, label = *t.SaidaCliente, "No cliente"
		}
		der = append(der, tipRow{Label: label, Value: fmtElapsedOrDash(domain.ElapsedHours(t.ChegadaCliente, &fim))})
	}
	if t.PrevisaoEntrega != nil && t.ChegadaCliente != nil {
		if h := domain.ElapsedHours(t.PrevisaoEntrega, t.ChegadaCliente); h != nil {
			abs := *h
			if abs < 0 {
				abs = -abs
			}
			if *h > 0 {
				der = append(der, tipRow{Label: "Atraso na entrega", Value: domain.FmtElapsed(&abs), Class: "is-late"})
			} else {
				der = append(der, tipRow{Label: "Adiantamento", Value: domain.FmtElapsed(&abs), Class: "is-early"})
			}
		}
	}
	return datas, der
}

func (s *Server) buildPainel(ctx context.Context, st painelState) (*painelView, error) {
	trips, err := s.st.Trips(ctx, st.Comp)
	if err != nil {
		return nil, err
	}
	exists, _ := s.st.CompExists(ctx, st.Comp)
	rc := domain.NewCtx(s.st.Params)
	idx := domain.BuildAeIndex(trips, rc)
	tot := domain.CountAeByStatus(trips, idx)

	q := parseSearch(st.Query)
	var filtered []*domain.Trip
	for _, t := range trips {
		if !domain.MatchesFilter(t, st.Filter, idx) {
			continue
		}
		if st.Date != "" && !matchesDateFilter(t, st.Date) {
			continue
		}
		if q.OnlyUnreviewed && !domain.IsUnreviewed(t) {
			continue
		}
		if q.Week != 0 {
			if w := domain.RecordWeek(t); w == nil || *w != q.Week {
				continue
			}
		}
		if q.Text != "" && !strings.Contains(t.SearchText, q.Text) {
			continue
		}
		filtered = append(filtered, t)
	}

	v := &painelView{
		State: st, CompLabel: st.Comp.Label(), CompExists: exists, TripCount: idx.Size(), Total: len(filtered),
		ShowClear:  st.Date != "" || q.Raw != "" || (st.Filter != "" && st.Filter != "all"),
		AlertHours: domain.FormatNumberBR(rc.AlertHours, 0),
	}
	v.PageCount = (len(filtered) + PageSize - 1) / PageSize
	if v.PageCount < 1 {
		v.PageCount = 1
	}
	if v.State.Page > v.PageCount {
		v.State.Page = v.PageCount
	}

	v.Cards = []statCard{
		{ID: "statEntregue", Label: "Entregue", Icon: "check", Tone: "pos", Filter: "entregue", Value: tot.Entregue},
		{ID: "statEmViagem", Label: "Em viagem", Icon: "truck", Tone: "info", Filter: "em-viagem", Value: tot.EmViagem},
		{ID: "statAguardandoDescarga", Label: "Aguardando descarga", Icon: "check", Tone: "blue", Filter: "aguardando-descarga", Value: tot.AguardandoDescarga},
		{ID: "statPossivelAtraso", Label: "Possível atraso", Icon: "warnCircle", Tone: "purple", Filter: "possivel-atraso", Value: tot.PossivelAtraso},
		{ID: "statEmAtraso", Label: "Em atraso", Icon: "clock", Tone: "warn", Filter: "em-atraso", Value: tot.EmAtraso},
		{ID: "statDev", Label: "Devoluções", Icon: "return", Tone: "accent", Filter: "devolucao", Value: tot.Devolucoes},
	}
	for i := range v.Cards {
		v.Cards[i].On = v.Cards[i].Filter == st.Filter
	}
	v.AlertCard = statCard{ID: "statAlerts", Label: "Alertas " + v.AlertHours + "h", Icon: "triangle", Value: tot.Alerts}

	start := (v.State.Page - 1) * PageSize
	end := start + PageSize
	if end > len(filtered) {
		end = len(filtered)
	}
	if start > end {
		start = end
	}
	for _, t := range filtered[start:end] {
		rv := rowView{T: t, Prev: domain.OrDash(domain.FmtDate(t.PrevisaoEntrega)), CidadeUF: domain.OrDash(domain.CidadeUF(t)),
			HasInfo: !domain.IsBlank(t.Observacoes), OpenReturn: domain.IsOpenReturn(t)}
		// "Revisada = 0" vence alerta e devolução: a conferência acontece logo
		// após a importação, e a sobreposição é momentânea.
		switch {
		case domain.IsUnreviewed(t):
			rv.Class = "row-unreviewed"
		case domain.IsAlert(t, rc):
			rv.Class = "row-alert"
		case domain.CasoDevolucao(t) > 0:
			rv.Class = "row-dev-" + strconv.Itoa(domain.CasoDevolucao(t))
		}
		if w := domain.RecordWeek(t); w != nil {
			rv.Week = strconv.Itoa(*w)
		} else {
			rv.Week = "—"
		}
		rv.TipDatas, rv.TipDeriv = buildTips(t, rc.Now)
		v.Rows = append(v.Rows, rv)
	}
	return v, nil
}

func (s *Server) handlePainel(w http.ResponseWriter, r *http.Request) {
	v, err := s.buildPainel(r.Context(), s.readState(r))
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	s.page(w, r, "painel", "Controle de Viagens", v)
}

func (s *Server) handlePainelConteudo(w http.ResponseWriter, r *http.Request) {
	v, err := s.buildPainel(r.Context(), s.readState(r))
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	s.fragment(w, r, "painel_conteudo", v)
}

// ─────────────────────────────────────────────────────────────
//  PAINEL DE ATRASOS (Ctrl+Alt+A) E DE ALERTAS (card)
// ─────────────────────────────────────────────────────────────

type listaView struct {
	Comp       store.Comp
	CompLabel  string
	Trips      []*domain.Trip
	AeCount    int
	AlertHours string
	Hours      map[int64]string
	Now        time.Time
}

func (s *Server) handleAtrasos(w http.ResponseWriter, r *http.Request) {
	c := s.resolveComp(r.Context(), r.URL.Query().Get("c"))
	trips, err := s.st.Trips(r.Context(), c)
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	v := listaView{Comp: c, CompLabel: c.Label()}
	for _, t := range trips {
		if !(domain.IsLateInTripStatus(t) || domain.IsPossibleLateTripStatus(t)) {
			continue
		}
		if term := domain.FindExternalTerminal(t); term != nil && lateExcludedTerminals[term.ID] {
			continue
		}
		v.Trips = append(v.Trips, t)
	}
	name := "modal_atrasos"
	if r.URL.Query().Get("corpo") == "1" {
		name = "atrasos_corpo"
	}
	s.fragment(w, r, name, v)
}

func (s *Server) handleAlertas(w http.ResponseWriter, r *http.Request) {
	c := s.resolveComp(r.Context(), r.URL.Query().Get("c"))
	trips, err := s.st.Trips(r.Context(), c)
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	rc := domain.NewCtx(s.st.Params)
	idx := domain.BuildAeIndex(trips, rc)
	v := listaView{Comp: c, CompLabel: c.Label(), AeCount: idx.CountGroupsWithStatus(domain.StAlerta),
		AlertHours: domain.FormatNumberBR(rc.AlertHours, 0), Hours: map[int64]string{}}
	for _, t := range trips {
		if domain.IsAlert(t, rc) {
			v.Trips = append(v.Trips, t)
			v.Hours[t.ID] = domain.FmtHours(domain.HoursAtClient(t, rc.Now))
		}
	}
	name := "modal_alertas"
	if r.URL.Query().Get("corpo") == "1" {
		name = "alertas_corpo"
	}
	s.fragment(w, r, name, v)
}

// ─────────────────────────────────────────────────────────────
//  SELETOR DE MESES: só competências existentes ficam habilitadas
// ─────────────────────────────────────────────────────────────

type mesBtn struct {
	Mes     int
	Comp    string
	Enabled bool
	Current bool
	Docs    int
}

type mesesView struct {
	Ano     int
	Anos    []int
	Meses   []mesBtn
	Current store.Comp
}

func (s *Server) handleMeses(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	cur := s.resolveComp(r.Context(), q.Get("c"))
	comps, err := s.st.Competencias(r.Context())
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	ano, _ := strconv.Atoi(q.Get("ano"))
	if ano == 0 {
		ano = cur.Ano
	}
	anosSet := map[int]bool{cur.Ano: true}
	byComp := map[store.Comp]int{}
	for _, c := range comps {
		anosSet[c.Ano] = true
		byComp[c.Comp] = c.Docs
	}
	v := mesesView{Ano: ano, Current: cur}
	for a := range anosSet {
		v.Anos = append(v.Anos, a)
	}
	sort.Ints(v.Anos)
	for m := 1; m <= 12; m++ {
		c := store.Comp{Ano: ano, Mes: m}
		docs, ok := byComp[c]
		v.Meses = append(v.Meses, mesBtn{Mes: m, Comp: c.String(), Enabled: ok, Current: c == cur, Docs: docs})
	}
	name := "modal_meses"
	if q.Get("grade") == "1" {
		name = "meses_grade"
	}
	s.fragment(w, r, name, v)
}

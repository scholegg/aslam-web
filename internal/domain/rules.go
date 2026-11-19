package domain

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Regras de status, espelho de statusRules.js. Cards, filtros, painel de
// alertas, destaque da tabela e dashboard usam ESTAS funções.

// Vocabulário único da planilha.
var (
	// Entrega concluída. "COLETADA" é a redação da planilha.
	AliasEntregue = []string{"ENTREGUE", "COLETADA", "CONCLUIDO"}
	// Veículo no cliente, viagem ainda aberta.
	AliasEmDescarga = []string{"CHEGADA AO CLIENTE", "CHEGADA NO CLIENTE", "EM ENTREGA", "ENTREGA/COLETA"}
	AliasEmViagem   = []string{"EM VIAGEM"}

	AliasAtrasada       = []string{"ATRASADA"}
	AliasPossivelAtraso = []string{"POSSIVEL ATRASO"}
)

func isAZ09(b byte) bool { return b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' }

// aliasMatch reproduz o primeiro casamento de
// /(^|[^A-Z0-9])(NAO\s+)?ALIAS(?=$|[^A-Z0-9])/: palavra inteira, e informa se
// veio negada ("NÃO ENTREGUE" não é entregue; "REENTREGUE" não casa) — B11.
func aliasMatch(norm, alias string) (found, negated bool) {
	from := 0
	for from <= len(norm) {
		idx := strings.Index(norm[from:], alias)
		if idx < 0 {
			return false, false
		}
		i := from + idx
		end := i + len(alias)
		beforeOK := i == 0 || !isAZ09(norm[i-1])
		afterOK := end == len(norm) || !isAZ09(norm[end])
		if beforeOK && afterOK {
			k := i
			for k > 0 && unicode.IsSpace(rune(norm[k-1])) {
				k--
			}
			if k < i && k >= 3 && norm[k-3:k] == "NAO" && (k-3 == 0 || !isAZ09(norm[k-4])) {
				return true, true
			}
			return true, false
		}
		from = i + 1
	}
	return false, false
}

// StatusHasAny: algum alias casa sem negação.
func StatusHasAny(status string, aliases []string) bool {
	n := NormalizeStatus(status)
	if n == "" {
		return false
	}
	for _, a := range aliases {
		if f, neg := aliasMatch(n, a); f && !neg {
			return true
		}
	}
	return false
}

// ── Predicados por documento ──────────────────────────────

func IsUnloading(t *Trip) bool { return t != nil && StatusHasAny(t.Situacao, AliasEmDescarga) }

// IsDelivered testa a descarga ANTES: "EM ENTREGA/COLETA" não é entrega concluída.
func IsDelivered(t *Trip) bool {
	return t != nil && !IsUnloading(t) && StatusHasAny(t.Situacao, AliasEntregue)
}

func IsInTrip(t *Trip) bool { return t != nil && StatusHasAny(t.Situacao, AliasEmViagem) }

func IsLate(t *Trip) bool {
	return t != nil && StatusHasAny(t.SituacaoTempoEntregaTratativa, AliasAtrasada)
}

func IsPossibleLate(t *Trip) bool {
	return t != nil && StatusHasAny(t.SituacaoTempoEntregaTratativa, AliasPossivelAtraso)
}

func HasTimeStatus(t *Trip) bool { return t != nil && !IsBlank(t.SituacaoTempoEntregaTratativa) }

func IsOnTimeDelivered(t *Trip) bool { return IsDelivered(t) && HasTimeStatus(t) && !IsLate(t) }

// CasoDevolucao: 1 informada, 2 revendida, 3 entregue; 0 sem devolução.
func CasoDevolucao(t *Trip) int {
	if t == nil || t.CasoDevolucao == nil {
		return 0
	}
	n := *t.CasoDevolucao
	if n >= 1 && n <= 3 {
		return n
	}
	return 0
}

func IsOpenReturn(t *Trip) bool     { c := CasoDevolucao(t); return c >= 1 && c <= 2 }
func IsResolvedReturn(t *Trip) bool { return CasoDevolucao(t) == 3 }

// IsUnreviewed: Revisada = 0 explícito. Vazio NÃO é pendência (linhas
// anteriores à coluna não acendem a aba inteira).
func IsUnreviewed(t *Trip) bool { return t != nil && t.Revisada != nil && *t.Revisada == 0 }

// ── Terminais de mercado externo (D10) ────────────────────

type Terminal struct {
	ID, Nome string
	Tokens   []string
}

var ExternalTerminals = []Terminal{
	{ID: "DOCAS_SP", Nome: "COMPANHIA DOCAS DO ESTADO DE SÃO PAULO", Tokens: []string{"DOCAS", "SAO PAULO"}},
	{ID: "CTNRS_PARANAGUA", Nome: "TERMINAL CTNRS DE PARANAGUÁ", Tokens: []string{"CTNRS", "PARANAGUA"}},
}

var multiSpace = strings.NewReplacer("\t", " ", "\n", " ", "\r", " ")

func collapseSpaces(s string) string {
	s = multiSpace.Replace(s)
	for strings.Contains(s, "  ") {
		s = strings.ReplaceAll(s, "  ", " ")
	}
	return s
}

// FindExternalTerminal casa o destinatário por TOKENS (grafia irregular).
func FindExternalTerminal(t *Trip) *Terminal {
	nome := collapseSpaces(NormalizeStatus(t.Destinatario))
	if nome == "" {
		return nil
	}
	for i := range ExternalTerminals {
		ok := true
		for _, tk := range ExternalTerminals[i].Tokens {
			if !strings.Contains(nome, tk) {
				ok = false
				break
			}
		}
		if ok {
			return &ExternalTerminals[i]
		}
	}
	return nil
}

func IsMercadoExterno(t *Trip) bool { return FindExternalTerminal(t) != nil }

// ── Tempo no cliente e alerta ─────────────────────────────

// HoursAtClient: da chegada até a saída, ou até agora; negativo vira 0.
func HoursAtClient(t *Trip, now time.Time) *float64 {
	if t.ChegadaCliente == nil {
		return nil
	}
	fim := now
	if t.SaidaCliente != nil {
		fim = *t.SaidaCliente
	}
	h := fim.Sub(*t.ChegadaCliente).Hours()
	if h < 0 {
		h = 0
	}
	return &h
}

// ElapsedHours: (fim − início) em horas, podendo ser negativo.
func ElapsedHours(start, end *time.Time) *float64 {
	if start == nil || end == nil {
		return nil
	}
	h := end.Sub(*start).Hours()
	return &h
}

const situacaoAlerta = "CHEGADA AO CLIENTE"

func situacaoExata(t *Trip) string {
	s := NormalizeStatus(t.Situacao)
	var b strings.Builder
	// \s*/\s* -> "/"
	parts := strings.Split(s, "/")
	for i, p := range parts {
		if i > 0 {
			b.WriteByte('/')
			p = strings.TrimLeftFunc(p, unicode.IsSpace)
		}
		if i < len(parts)-1 {
			p = strings.TrimRightFunc(p, unicode.IsSpace)
		}
		b.WriteString(p)
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// Ctx carrega o relógio e o limite do alerta de uma avaliação.
type Ctx struct {
	Now        time.Time
	AlertHours float64
}

// NewCtx usa o relógio do domínio e o alerta vigente.
func NewCtx(p *Params) Ctx { return Ctx{Now: Now(), AlertHours: p.AlertHours()} }

// IsAlert: Situação = "CHEGADA AO CLIENTE" (valor exato), Chegada preenchida,
// Saída vazia e alertHours ou mais desde a chegada. A coluna de tempo de
// entrega não participa.
func IsAlert(t *Trip, c Ctx) bool {
	if t == nil || situacaoExata(t) != situacaoAlerta {
		return false
	}
	if t.ChegadaCliente == nil || t.SaidaCliente != nil {
		return false
	}
	return c.Now.Sub(*t.ChegadaCliente).Hours() >= c.AlertHours
}

// ── Status exclusivo da AE ────────────────────────────────

type AeStatus string

const (
	StAlerta             AeStatus = "alerta"
	StEmAtraso           AeStatus = "em-atraso"
	StPossivelAtraso     AeStatus = "possivel-atraso"
	StAguardandoDescarga AeStatus = "aguardando-descarga"
	StEmViagem           AeStatus = "em-viagem"
	StEntregue           AeStatus = "entregue"
)

func IsExclusiveStatus(s string) bool {
	switch AeStatus(s) {
	case StAlerta, StEmAtraso, StPossivelAtraso, StAguardandoDescarga, StEmViagem, StEntregue:
		return true
	}
	return false
}

// PrimeiroDocumento: o 1º documento da viagem na ordem do painel, a da
// Previsão de Entrega (a linha sem previsão por último; na mesma previsão,
// a ordem da competência). Desde 19/11/2026; antes, valia a ordem da
// competência (a de entrada das notas), e uma nota que entrava depois com
// a previsão mais cedo não decidia o status da viagem.
func PrimeiroDocumento(docs []*Trip) *Trip {
	if len(docs) == 0 {
		return nil
	}
	p := docs[0]
	for _, d := range docs[1:] {
		if entregaAntes(d, p) {
			p = d
		}
	}
	return p
}

// AeTripStatus classifica UMA AE a partir de todos os seus documentos
// (o 1º documento é o da ordem do painel, ver PrimeiroDocumento):
//  1. 1º documento EM VIAGEM + ATRASADA ......... EM ATRASO
//  2. 1º documento EM VIAGEM + POSSÍVEL ATRASO .. POSSÍVEL ATRASO
//  3. algum documento em alerta ................. ALERTA 48H
//  4. todos EM VIAGEM ........................... EM VIAGEM
//  5. todos entregues ........................... ENTREGUE
//  6. qualquer mistura .......................... AGUARDANDO DESCARGA
func AeTripStatus(docs []*Trip, c Ctx) AeStatus {
	if len(docs) == 0 {
		return ""
	}
	p := PrimeiroDocumento(docs)
	if IsInTrip(p) {
		if IsLate(p) {
			return StEmAtraso
		}
		if IsPossibleLate(p) {
			return StPossivelAtraso
		}
	}
	for _, d := range docs {
		if IsAlert(d, c) {
			return StAlerta
		}
	}
	all := true
	for _, d := range docs {
		if !IsInTrip(d) {
			all = false
			break
		}
	}
	if all {
		return StEmViagem
	}
	all = true
	for _, d := range docs {
		if !IsDelivered(d) {
			all = false
			break
		}
	}
	if all {
		return StEntregue
	}
	return StAguardandoDescarga
}

// GroupKey: "AE|<AE>" ou, sem AE, um grupo por documento.
func GroupKey(t *Trip) string {
	if ae := AeKey(t.AutEmbarque); ae != "" {
		return "AE|" + ae
	}
	return "DOC|" + strconv.FormatInt(t.ID, 10) + "|" + strconv.FormatInt(t.Ordem, 10) + "|" + t.Documento
}

// OrdemDeEntrega devolve os documentos com as entregas de cada viagem (AE)
// juntas e em ordem de Previsão de Entrega: a viagem fica no lugar da sua
// primeira linha, a linha sem previsão vai para o fim da viagem e, na mesma
// previsão, vale a ordem da competência. A lista recebida não muda.
func OrdemDeEntrega(trips []*Trip) []*Trip {
	pos := map[string]int{}
	var grupos [][]*Trip
	for _, t := range trips {
		k := GroupKey(t)
		i, ok := pos[k]
		if !ok {
			i = len(grupos)
			pos[k] = i
			grupos = append(grupos, nil)
		}
		grupos[i] = append(grupos[i], t)
	}
	out := make([]*Trip, 0, len(trips))
	for _, g := range grupos {
		sort.SliceStable(g, func(i, j int) bool { return entregaAntes(g[i], g[j]) })
		out = append(out, g...)
	}
	return out
}

func entregaAntes(a, b *Trip) bool {
	switch {
	case a.PrevisaoEntrega == nil:
		return false
	case b.PrevisaoEntrega == nil:
		return true
	}
	return a.PrevisaoEntrega.Before(*b.PrevisaoEntrega)
}

// AeGroup é uma viagem (AE) com seus documentos na ordem da competência.
type AeGroup struct {
	Key               string
	Status            AeStatus
	Trips             []*Trip
	HasOpenReturn     bool
	HasResolvedReturn bool
}

// AeIndex é a fonte de verdade dos cards, filtros e relatórios.
type AeIndex struct {
	Groups map[string]*AeGroup
	Order  []string
	keyOf  map[*Trip]string
}

// BuildAeIndex agrupa por AE e decide o status com a AE inteira em mãos.
func BuildAeIndex(trips []*Trip, c Ctx) *AeIndex {
	idx := &AeIndex{Groups: map[string]*AeGroup{}, keyOf: make(map[*Trip]string, len(trips))}
	for _, t := range trips {
		k := GroupKey(t)
		g := idx.Groups[k]
		if g == nil {
			g = &AeGroup{Key: k}
			idx.Groups[k] = g
			idx.Order = append(idx.Order, k)
		}
		g.Trips = append(g.Trips, t)
		idx.keyOf[t] = k
		if IsOpenReturn(t) {
			g.HasOpenReturn = true
		}
		if IsResolvedReturn(t) {
			g.HasResolvedReturn = true
		}
	}
	for _, g := range idx.Groups {
		g.Status = AeTripStatus(g.Trips, c)
	}
	return idx
}

// Size: número de viagens (AEs).
func (x *AeIndex) Size() int { return len(x.Groups) }

// GroupOf devolve o grupo do documento.
func (x *AeIndex) GroupOf(t *Trip) *AeGroup {
	k, ok := x.keyOf[t]
	if !ok {
		k = GroupKey(t)
	}
	return x.Groups[k]
}

// Totals são os números dos cards. Devoluções é a única contagem por documento.
type Totals struct {
	Entregue, EmViagem, AguardandoDescarga, EmAtraso, PossivelAtraso, Devolucoes, Alerts int
}

// CountAeByStatus conta AEs por status.
func CountAeByStatus(trips []*Trip, idx *AeIndex) Totals {
	var t Totals
	for _, r := range trips {
		if IsOpenReturn(r) {
			t.Devolucoes++
		}
	}
	for _, g := range idx.Groups {
		switch g.Status {
		case StAlerta:
			t.Alerts++
		case StEmAtraso:
			t.EmAtraso++
		case StPossivelAtraso:
			t.PossivelAtraso++
		case StAguardandoDescarga:
			t.AguardandoDescarga++
		case StEmViagem:
			t.EmViagem++
		case StEntregue:
			t.Entregue++
		}
	}
	return t
}

// CountGroupsWithStatus: AEs num status (subtítulo do painel de alertas).
func (x *AeIndex) CountGroupsWithStatus(s AeStatus) int {
	n := 0
	for _, g := range x.Groups {
		if g.Status == s {
			n++
		}
	}
	return n
}

// MatchesFilter: um documento casa quando a AE dele está no estado do card.
func MatchesFilter(t *Trip, filter string, idx *AeIndex) bool {
	if filter == "" || filter == "all" {
		return true
	}
	if filter == "devolucao" || IsExclusiveStatus(filter) {
		g := idx.GroupOf(t)
		if g == nil {
			return false
		}
		if filter == "devolucao" {
			return g.HasOpenReturn
		}
		return string(g.Status) == filter
	}
	if filter == "com-saida" {
		return t.SaidaCliente != nil
	}
	return true
}

// IsAeLate: basta um documento com tempo ATRASADA (B15).
func IsAeLate(docs []*Trip) bool {
	for _, d := range docs {
		if IsLate(d) {
			return true
		}
	}
	return false
}

// Round2 arredonda a centavos.
func Round2(v float64) float64 { return math.Round(v*100) / 100 }

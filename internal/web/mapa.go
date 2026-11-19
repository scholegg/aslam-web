package web

import (
	"context"
	"fmt"
	"html/template"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"aslam/internal/domain"
	"aslam/internal/opentech"
	"aslam/internal/rastreio"
	"aslam/internal/store"
)

// ─────────────────────────────────────────────────────────────
//  MAPA DE ENTREGAS
//
//  Viagens (AEs) por estado de destino, com o status da AE (a mesma regra
//  dos cards do painel). Uma AE com notas para mais de um estado conta em
//  cada um deles; os totais contam a AE uma vez. Cada viagem aberta ganha um
//  caminhão no estado da próxima entrega pendente; a que tem nota parada no
//  cliente além do alerta ganha o balão das diárias correndo (uma vez por
//  veículo, pela nota que chegou primeiro). Diferenças do painel: o mapa não
//  tem Possível atraso (conta em Em viagem), o No cliente se divide em
//  Aguardando e Descarregando, e MI/ME filtram o mercado das notas.
// ─────────────────────────────────────────────────────────────

type mapaStatus struct {
	ID, Label, Tone, Title string
}

func mapaStatuses(alertaH string) []mapaStatus {
	return []mapaStatus{
		{"em-viagem", "Em viagem", "info", "Todas as notas em EM VIAGEM, sem atraso (inclui as de POSSÍVEL ATRASO)"},
		{"aguardando-descarga", "No cliente", "blue", "Aguardando descarga: no cliente há menos de " + alertaH + "h, com nota PENDENTE ou com parte das notas já entregue"},
		{"alerta", "+" + alertaH + "h no cliente", "crit", "Nota em CHEGADA AO CLIENTE, sem saída, há " + alertaH + "h ou mais"},
		{"em-atraso", "Em atraso", "warn", "Em viagem com ATRASADA"},
		{"entregue", "Entregues", "pos", "Todas as notas entregues"},
	}
}

// Ordem dos caminhões num estado: os que pedem atenção primeiro.
var mapaGravidade = map[string]int{"alerta": 0, "em-atraso": 1, "aguardando-descarga": 3, "em-viagem": 4, "entregue": 5}

// statusMapa: o status da AE no mapa (Possível atraso conta em Em viagem).
func statusMapa(s domain.AeStatus) string {
	if s == domain.StPossivelAtraso {
		return string(domain.StEmViagem)
	}
	return string(s)
}

// Divisões do card No cliente (filtros dentro do card).
const (
	subAguardando    = "cli-aguardando"
	subDescarregando = "cli-descarregando"
)

// mapaSub: uma divisão do card No cliente.
type mapaSub struct {
	ID, Label, Title string
	N                int
}

var (
	aliasChegada  = []string{"CHEGADA AO CLIENTE", "CHEGADA NO CLIENTE"}
	aliasEntregaC = []string{"EM ENTREGA", "ENTREGA/COLETA"} // "EM ENTREGA/COLETA"
	aliasPendente = []string{"PENDENTE"}
)

// subNoCliente: a AE do card No cliente com alguma nota em EM ENTREGA/COLETA
// está descarregando; senão, com nota em CHEGADA AO CLIENTE, PENDENTE ou já
// entregue, aguardando. Nunca as duas.
func subNoCliente(docs []*domain.Trip) string {
	aguardando := false
	for _, t := range docs {
		if domain.StatusHasAny(t.Situacao, aliasEntregaC) {
			return subDescarregando
		}
		if domain.StatusHasAny(t.Situacao, aliasChegada) || domain.StatusHasAny(t.Situacao, aliasPendente) || domain.IsDelivered(t) {
			aguardando = true
		}
	}
	if aguardando {
		return subAguardando
	}
	return ""
}

type mapaKpi struct {
	mapaStatus
	N     int
	Pct   string     // "12%", para ler
	Barra string     // largura da barra (CSS)
	Prazo *mapaPrazo // card Entregues: no prazo × atrasadas
	Subs  []mapaSub  // card No cliente: Aguardando e Descarregando (filtros)
}

// mapaPrazo: pontualidade das viagens entregues, pela mesma regra dos
// Relatórios — a Situação tempo da 1ª nota na ordem do painel (Previsão de
// Entrega); viagem sem ela fica de fora da conta.
type mapaPrazo struct {
	NoPrazo, Atrasadas, SemTempo int
	PctNoPrazo, PctAtrasadas     string
}

type mapaBalao struct {
	Ini     int64  // início da diária, em ms (o navegador conta a partir daqui)
	PorHora string // R$ por hora, com ponto decimal
	Valor   string
	Sem     bool // nota ATRASADA: não gera diária
	Parado  string
	valor   float64
}

type mapaDoc struct {
	Documento, Cliente, Local, Situacao, Tone string
	Entrega                                   string // Previsão de Entrega ("dd/mm hh:mm")
}

type mapaViagem struct {
	I                                int
	AE                               string
	St                               mapaStatus
	Motorista, Placa, Transp, Origem string
	Carreta                          string // placa da carreta (para todos)
	Inicio                           string // início da viagem ("29/10 16:36"; vazio: sem início)
	VeInicio                         bool   // o usuário vê o início (item "Início da viagem")
	UFs                              string // estados da viagem, separados por espaço
	Docs                             []mapaDoc
	Balao                            *mapaBalao
	Local                            string   // destino da nota de referência (dica)
	CamUF                            string   // estado da próxima entrega (zoom do estado; sem posição nem origem, o caminhão fica nele)
	Pos                              *mapaPos // de onde vem a posição do caminhão (dica)
	Sub                              string   // divisão do No cliente (subAguardando ou subDescarregando)
	Km                               *mapaKm  // os km e a velocidade do balão (só o que o usuário vê)
	Caminhao                         bool     // tem caminhão no mapa: aberta, ou entregue ainda em andamento na OpenTech
	Concluida                        bool     // viagem concluída na OpenTech (não é mais lida): o aviso no lugar da cidade
	ConcluidaEm                      string   // fim da viagem na OpenTech ("29/10 16:36")
}

// Busca: o texto em que a barra de pesquisa do mapa procura o caminhão (AE,
// placa, motorista, transportadora, origem e as notas, clientes e destinos).
func (v *mapaViagem) Busca() string {
	partes := []string{"AE " + v.AE, v.Placa, v.Motorista, v.Transp, v.Origem, v.Local}
	for _, d := range v.Docs {
		partes = append(partes, d.Documento, d.Cliente, d.Local)
	}
	return strings.Join(partes, " | ")
}

// mapaPos: a posição do caminhão no mapa (dica): a da OpenTech, com o
// horário e a cidade de referência, ou a cidade de origem.
type mapaPos struct {
	Em     string // horário da posição da OpenTech ("30/10 10:45")
	Cidade string // cidade de referência, do texto da posição da OpenTech ("AMPERE/PR"), ou o texto sem cidade ("MINERVA S.A")
	Origem bool   // sem posição da OpenTech: na cidade de origem
}

type mapaTruck struct {
	V         *mapaViagem
	Left, Top string
	Delay     string
}

type mapaUF struct {
	UF, Nome, Path string
	Left, Top      string // âncora do rótulo, em %
	BBox           string // estado + caminhões, em unidades do mapa
	Total          int
	N              map[string]int
	Linhas         []mapaKpi         // status do estado (dica e painel lateral)
	Niveis         template.HTMLAttr // data-nv*: nível de cor de cada métrica
	Qtds           template.HTMLAttr // data-q*: número do rótulo em cada métrica
	x, y           float64
	minX, minY     float64
	maxX, maxY     float64
}

type mapaView struct {
	Comps      string // competências do mapa ("2026-09 2026-10"): o tempo real recarrega com elas
	AlertaH    string
	Total      int
	Kpis       []mapaKpi
	Diarias    string // soma das diárias correndo agora
	DiariasN   int
	UFs        []*mapaUF
	Trucks     []mapaTruck
	Viagens    []*mapaViagem
	SemUF      int
	Escopo     string
	MapW, MapH float64
	Vazio      bool
	MI, ME     bool         // checkboxes de mercado (os dois ou nenhum: tudo)
	Paradas    []mapaParada // AEs com a Última posição parada (só com o item "AEs paradas e notificações")
	Patio      []mapaParada // AEs da Prodelog no pátio dela em Jundiaí/SP (só com o item "Pátio Prodelog")
	// O que o usuário vê (itens do painel de administração do mapa).
	Mercado     bool        // caixinhas MI e ME (quem tem os dois mercados)
	RelatorioKm bool        // botão do Relatório de Km
	Janela      *mapaJanela // o mapa da viagem sobre o painel (Ctrl+Alt+Q)
}

// mapaJanela: a linha do painel cuja viagem o mapa sobre o painel mostra.
type mapaJanela struct {
	Trip         int64
	AE, Doc      string
	Destinatario string
}

func (s *Server) handleMapa(w http.ResponseWriter, r *http.Request) {
	v, err := s.mapaDoUsuario(r.Context(), userOf(r), r.URL.Query(), "")
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	if isHX(r) && r.Header.Get("HX-Target") == "mapa" {
		s.fragment(w, r, "mapa_corpo", v)
		return
	}
	s.page(w, r, "mapa", "Mapa de Entregas", v)
}

// GET /viagens/{id}/mapa: o mapa da viagem da linha sobre o painel
// (Ctrl+Alt+Q), sem janela: só o mapa, com o caminhão dessa viagem (a AE
// inteira; sem AE, a linha) e o balão dele aberto, com o que o usuário vê
// no balão (Administração do Mapa). Viagem fora do mapa (entregue, fora
// do período ou de um mercado que o usuário não vê): só o aviso. A
// recarga ao fim de cada consulta à OpenTech (HX-Target "mapa") troca só
// o mapa; a viagem que saiu dele vira o aviso no lugar.
func (s *Server) handleMapaLinha(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	if !u.Pode("mapa", store.Visualizacao) {
		s.fail(w, r, &userMsg{"O Mapa de Entregas é para quem tem acesso a ele (Administração → Acessos)."}, http.StatusForbidden)
		return
	}
	id, err := pathID(r)
	if err != nil {
		s.fail(w, r, err, http.StatusNotFound)
		return
	}
	t, err := s.st.Trip(r.Context(), id)
	if err != nil {
		s.fail(w, r, err, http.StatusNotFound)
		return
	}
	v, err := s.mapaDoUsuario(r.Context(), u, url.Values{}, domain.GroupKey(t))
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	j := &mapaJanela{Trip: t.ID, AE: strings.TrimSpace(t.AutEmbarque), Doc: strings.TrimSpace(t.Documento),
		Destinatario: strings.TrimSpace(t.Destinatario)}
	v.Janela = j
	if isHX(r) && r.Header.Get("HX-Target") == "mapa" {
		s.fragment(w, r, "mapa_linha_corpo", v)
		return
	}
	if len(v.Trucks) == 0 {
		qual := "da AE " + j.AE
		if j.AE == "" {
			qual = "da nota " + domain.OrDash(j.Doc) + " (sem AE)"
		}
		s.fail(w, r, &userMsg{"A viagem " + qual + " não está no mapa: já entregue e concluída na OpenTech, fora do período do mapa (o mês atual e as abertas do anterior) ou de um mercado que você não vê."}, http.StatusNotFound)
		return
	}
	s.fragment(w, r, "modal_mapa", v)
}

// mapaDoUsuario monta o mapa com o que o usuário vê nele (itens do painel
// de administração do mapa): a tela do mapa e, só com a viagem do grupo
// (domain.GroupKey), o mapa da viagem sobre o painel.
func (s *Server) mapaDoUsuario(ctx context.Context, u *store.User, q url.Values, grupo string) (*mapaView, error) {
	ver := func(item string) bool { return u.Pode(item, store.Visualizacao) }
	// MI e ME restringem o mercado: com os dois, as caixinhas filtram (vale
	// o endereço); com um só, o mapa mostra só aquele mercado; sem nenhum,
	// tudo, sem caixinhas.
	mi, me := ver("mapa_mi"), ver("mapa_me")
	switch {
	case mi && me:
	case mi:
		q.Set("mi", "1")
		q.Set("me", "0")
	case me:
		q.Set("mi", "0")
		q.Set("me", "1")
	default:
		q.Del("mi")
		q.Del("me")
	}
	v, err := s.buildMapaDe(ctx, q, grupo)
	if err != nil {
		return nil, err
	}
	v.Mercado = mi && me
	v.RelatorioKm = s.ras != nil && ver("mapa_relatorio")
	if ver("mapa_inicio") {
		for _, mv := range v.Viagens {
			mv.VeInicio = true
		}
	}
	if ver("mapa_patio") && grupo == "" { // o mapa da viagem não tem a barra das AEs
		v.Patio = s.patioProdelog(ctx, v.Viagens)
	}
	if k := (kmVisiveis{ver("mapa_km_percorrido"), ver("mapa_km_calculado"), ver("mapa_km_restante"), ver("mapa_velocidade"), ver("mapa_paradas")}); s.ras != nil && k.algum() {
		if err := s.preencherKm(ctx, v, k); err != nil {
			return nil, err
		}
	}
	return v, nil
}

func (s *Server) buildMapa(ctx context.Context, q url.Values) (*mapaView, error) {
	return s.buildMapaDe(ctx, q, "")
}

// buildMapaDe: o mapa só com as notas de um grupo (domain.GroupKey: a AE
// inteira; sem AE, a linha), depois das mesmas regras do mapa (período,
// mercado e canceladas); grupo vazio: o mapa inteiro.
func (s *Server) buildMapaDe(ctx context.Context, q url.Values, grupo string) (*mapaView, error) {
	// Período: as viagens do mês atual e as do mês anterior ainda abertas (a
	// AE inteira), sem escolha de mês nem de semana. A do mês anterior sai
	// quando está entregue e concluída na OpenTech (fora da lista das em
	// andamento da última consulta); se uma nota voltar a pendente ou à
	// chegada ao cliente, ela volta.
	rc := domain.NewCtx(s.st.Params)
	cur := store.CompOf(rc.Now)
	ant := cur.Prev()
	trips, err := s.st.Trips(ctx, cur)
	if err != nil {
		return nil, err
	}
	doAnterior, err := s.st.Trips(ctx, ant)
	if err != nil {
		return nil, err
	}
	andamento := s.andamentoMapa(ctx)
	idxAnt := domain.BuildAeIndex(doAnterior, rc)
	for _, k := range idxAnt.Order {
		g := idxAnt.Groups[k]
		if g.Status != domain.StEntregue || andamento[domain.AeKey(g.Trips[0].AutEmbarque)] {
			trips = append(trips, g.Trips...)
		}
	}
	// MI/ME: só as notas do mercado escolhido (mercado externo: os terminais
	// de exportação, domain.ExternalTerminals); os dois ou nenhum, tudo. Ao
	// abrir o mapa os dois vêm marcados: só o desmarcado vai no endereço (=0).
	mi, me := q.Get("mi") != "0", q.Get("me") != "0"
	if mi != me {
		var so []*domain.Trip
		for _, t := range trips {
			if domain.IsMercadoExterno(t) == me {
				so = append(so, t)
			}
		}
		trips = so
	}
	// Viagens canceladas na OpenTech não aparecem no mapa; as concluídas
	// ficam, com o aviso no balão do caminhão.
	sits := s.situacoesMapa(ctx, trips)
	if len(sits) > 0 {
		var so []*domain.Trip
		for _, t := range trips {
			if !sits[domain.AeKey(t.AutEmbarque)].Cancelada() {
				so = append(so, t)
			}
		}
		trips = so
	}
	if grupo != "" {
		var so []*domain.Trip
		for _, t := range trips {
			if domain.GroupKey(t) == grupo {
				so = append(so, t)
			}
		}
		trips = so
	}
	alertaH := domain.FormatNumberBR(rc.AlertHours, 0)
	sts := mapaStatuses(alertaH)
	stByID := map[string]mapaStatus{}
	for _, st := range sts {
		stByID[st.ID] = st
	}
	v := &mapaView{Comps: ant.String() + " " + cur.String(), AlertaH: alertaH, MapW: brMapW, MapH: brMapH, MI: mi, ME: me,
		Escopo: mesNome(cur.Mes) + " e abertas de " + strings.ToLower(mesNome(ant.Mes))}
	idx := domain.BuildAeIndex(trips, rc)

	geo := mapaGeo()
	ufs := map[string]*mapaUF{}
	for _, uf := range geo.ordem {
		g := geo.ufs[uf]
		ufs[uf] = &mapaUF{UF: uf, Nome: ufNome[uf], Path: brMapPaths[uf], N: map[string]int{},
			x: g.x, y: g.y, minX: g.minX, minY: g.minY, maxX: g.maxX, maxY: g.maxY}
	}

	contagem := map[string]int{}
	prazo := &mapaPrazo{}
	diarias := 0.0
	for _, k := range idx.Order {
		g := idx.Groups[k]
		st := stByID[statusMapa(g.Status)]
		mv := s.mapaViagem(g, st, rc, len(v.Viagens))
		if sit := sits[domain.AeKey(mv.AE)]; sit.Concluida() {
			mv.Concluida, mv.ConcluidaEm = true, domain.FmtDate(sit.Fim)
		}
		// O caminhão só sai do mapa com a viagem concluída na OpenTech: a
		// entregue (todas as notas ENTREGUE/COLETADO) fica enquanto a AE está
		// na lista das em andamento da última consulta.
		mv.Caminhao = st.ID != string(domain.StEntregue) || (!mv.Concluida && andamento[domain.AeKey(mv.AE)])
		if st.ID == string(domain.StAguardandoDescarga) {
			mv.Sub = subNoCliente(g.Trips)
		}
		v.Viagens = append(v.Viagens, mv)
		contagem[st.ID]++
		if mv.Sub != "" {
			contagem[mv.Sub]++
		}
		if st.ID == "entregue" {
			switch d0 := domain.PrimeiroDocumento(g.Trips); {
			case !domain.HasTimeStatus(d0):
				prazo.SemTempo++
			case domain.IsLate(d0):
				prazo.Atrasadas++
			default:
				prazo.NoPrazo++
			}
		}
		if mv.UFs == "" {
			v.SemUF++
		}
		for _, uf := range strings.Fields(mv.UFs) {
			u := ufs[uf]
			u.Total++
			u.N[st.ID]++
			if mv.Sub != "" {
				u.N[mv.Sub]++
			}
		}
		if mv.Balao != nil && !mv.Balao.Sem {
			diarias += mv.Balao.valor
			v.DiariasN++
		}
	}
	v.Total = len(v.Viagens)
	v.Vazio = v.Total == 0
	v.Diarias = domain.FmtCurrency(diarias)

	for _, st := range sts {
		k := mapaKpi{mapaStatus: st, N: contagem[st.ID]}
		if v.Total > 0 {
			k.Pct, k.Barra = fmtPct0(k.N, v.Total), pctDe(float64(k.N), float64(v.Total))
		}
		if st.ID == "entregue" {
			if c := prazo.NoPrazo + prazo.Atrasadas; c > 0 {
				// As duas somam 100%: a atrasada é o complemento da arredondada.
				np := math.Round(float64(prazo.NoPrazo) / float64(c) * 100)
				prazo.PctNoPrazo = domain.FormatNumberBR(np, 0) + "%"
				prazo.PctAtrasadas = domain.FormatNumberBR(100-np, 0) + "%"
			}
			k.Prazo = prazo
		}
		if st.ID == string(domain.StAguardandoDescarga) {
			k.Subs = []mapaSub{
				{subAguardando, "Aguardando", "Viagens no cliente com nota em CHEGADA AO CLIENTE, PENDENTE ou já entregue, sem nota em EM ENTREGA/COLETA", contagem[subAguardando]},
				{subDescarregando, "Descarregando", "Viagens no cliente com alguma nota em EM ENTREGA/COLETA", contagem[subDescarregando]},
			}
		}
		v.Kpis = append(v.Kpis, k)
	}

	// Caminhões (viagens abertas e as entregues ainda em andamento na
	// OpenTech): na última posição da OpenTech; sem ela, na cidade de origem;
	// com a origem fora de origensMapa, em espiral no estado da próxima
	// entrega (na entregue, o da última). Os mais graves vão por último (por
	// cima); caminhões no mesmo ponto se espalham numa espiral pequena.
	var abertas []*mapaViagem
	for _, mv := range v.Viagens {
		if mv.Caminhao {
			abertas = append(abertas, mv)
		}
	}
	posicoes := s.posicoesMapa(ctx, abertas)
	sort.SliceStable(abertas, func(i, j int) bool { return mapaGravidade[abertas[i].St.ID] > mapaGravidade[abertas[j].St.ID] })
	n := 0
	caminhao := func(mv *mapaViagem, x, y float64) {
		if u := ufs[mv.CamUF]; u != nil { // o zoom do estado mostra os caminhões dele
			u.minX, u.maxX = math.Min(u.minX, x-1.5), math.Max(u.maxX, x+1.5)
			u.minY, u.maxY = math.Min(u.minY, y-2.5), math.Max(u.maxY, y+1.5)
		}
		v.Trucks = append(v.Trucks, mapaTruck{V: mv, Left: pctDe(x, brMapW), Top: pctDe(y, brMapH), Delay: strconv.Itoa(min(n, 40)*25) + "ms"})
		n++
	}
	noPonto := map[[2]int]int{}
	porUF := map[string][]*mapaViagem{}
	for _, mv := range abertas {
		var x, y float64
		if p, ok := posicoes[domain.AeKey(mv.AE)]; ok {
			x, y = projetar(p.Lat, p.Lng)
			mv.Pos = &mapaPos{Em: domain.FmtDate(&p.Em), Cidade: p.Cidade}
		} else if o, ok := origensMapa[chaveCidade(mv.Origem)]; ok {
			x, y = projetar(o[0], o[1])
			mv.Pos = &mapaPos{Origem: true}
		} else {
			if mv.CamUF != "" {
				porUF[mv.CamUF] = append(porUF[mv.CamUF], mv)
			}
			continue
		}
		k := [2]int{int(math.Round(x)), int(math.Round(y))}
		if i := noPonto[k]; i > 0 {
			r := mapaPassoPonto * math.Sqrt(float64(i))
			a := float64(i) * anguloOuro
			x, y = x+r*math.Cos(a), y+r*math.Sin(a)
		}
		noPonto[k]++
		caminhao(mv, x, y)
	}
	for _, uf := range geo.ordem {
		u := ufs[uf]
		for i, mv := range porUF[uf] {
			r := mapaPasso * math.Sqrt(float64(i)+mapaFolga)
			a := float64(i) * anguloOuro
			caminhao(mv, u.x+r*math.Cos(a), u.y+r*math.Sin(a))
		}
	}

	// Estados: total e status, com o nível de cor (1–5) de cada métrica para
	// o navegador recolorir sem refazer a conta.
	tops := map[string]int{}
	for _, u := range ufs {
		tops[""] = max(tops[""], u.Total)
		for id, q := range u.N {
			tops[id] = max(tops[id], q)
		}
	}
	// Métricas do mapa: os status e as divisões do No cliente.
	metricas := make([]string, 0, len(sts)+2)
	for _, st := range sts {
		metricas = append(metricas, st.ID)
	}
	metricas = append(metricas, subAguardando, subDescarregando)
	nivel := func(q, top int) int { return faixaUf(q, top) + 1 }
	for _, uf := range geo.ordem {
		u := ufs[uf]
		var nv, qt strings.Builder
		fmt.Fprintf(&nv, `data-nv="%d"`, nivel(u.Total, tops[""]))
		fmt.Fprintf(&qt, `data-q="%d"`, u.Total)
		for _, id := range metricas {
			fmt.Fprintf(&nv, ` data-nv-%s="%d"`, id, nivel(u.N[id], tops[id]))
			fmt.Fprintf(&qt, ` data-q-%s="%d"`, id, u.N[id])
		}
		for _, st := range sts {
			k := mapaKpi{mapaStatus: st, N: u.N[st.ID]}
			if u.Total > 0 {
				k.Pct, k.Barra = fmtPct0(k.N, u.Total), pctDe(float64(k.N), float64(u.Total))
			}
			u.Linhas = append(u.Linhas, k)
		}
		u.Niveis, u.Qtds = template.HTMLAttr(nv.String()), template.HTMLAttr(qt.String())
		u.Left, u.Top = pctDe(u.x, brMapW), pctDe(u.y, brMapH)
		u.BBox = fmt.Sprintf("%.1f %.1f %.1f %.1f", u.minX, u.minY, u.maxX, u.maxY)
		v.UFs = append(v.UFs, u)
	}

	return v, nil
}

// Espirais dos caminhões, em unidades do mapa (100 de largura): a do estado
// (sem posição nem origem conhecida) e a dos caminhões no mesmo ponto.
const (
	mapaPasso      = 1.7
	mapaFolga      = 5 // deixa o centro para o rótulo do estado
	mapaPassoPonto = 1.3
	anguloOuro     = 2.399963229728653
)

// projetar: latitude e longitude → unidades do mapa do Brasil (brMapPaths).
func projetar(lat, lng float64) (x, y float64) {
	return (lng + 73.99) / 39.2 * brMapW, (5.27 - lat) / 39.02 * brMapH
}

// origensMapa: latitude e longitude das cidades de origem (as unidades),
// para o caminhão sem posição da OpenTech. Cidade nova no painel: acrescente
// aqui (chave sem acento, em maiúsculas).
var origensMapa = map[string][2]float64{
	"SINOP":               {-11.8642, -55.5025},
	"MATUPA":              {-10.1722, -54.9364},
	"NOVA CANAA DO NORTE": {-10.5581, -55.7189},
}

func chaveCidade(c string) string {
	return strings.Join(strings.Fields(domain.NormalizeStatus(c)), " ")
}

// posicoesMapa: a última posição conhecida (OpenTech) de cada viagem aberta;
// sem o rastreio ligado (ou com erro), nenhuma.
func (s *Server) posicoesMapa(ctx context.Context, vs []*mapaViagem) map[string]rastreio.PosicaoAE {
	if s.ras == nil || len(vs) == 0 {
		return nil
	}
	aes := make([]string, 0, len(vs))
	for _, mv := range vs {
		if ae := domain.AeKey(mv.AE); ae != "" {
			aes = append(aes, ae)
		}
	}
	ps, err := s.ras.UltimasPosicoes(ctx, aes)
	if err != nil {
		s.log.Printf("mapa: posições do rastreio: %v", err)
		return nil
	}
	return ps
}

// andamentoMapa: as AEs em andamento na OpenTech na última consulta; sem o
// rastreio ligado (ou com erro), nenhuma (a entregue do mês anterior sai).
func (s *Server) andamentoMapa(ctx context.Context) map[string]bool {
	if s.ras == nil {
		return nil
	}
	m, err := s.ras.EmAndamento(ctx)
	if err != nil {
		s.log.Printf("mapa: viagens em andamento do rastreio: %v", err)
		return nil
	}
	return m
}

// Pátio da Prodelog em Jundiaí/SP: a transportadora e o lugar do alerta ao
// lado das AEs em vermelho (o texto da posição no monitoramento da OpenTech
// tem o nome dela e a cidade).
const (
	patioTransportadora = "PRODELOG"
	patioCidade         = "JUNDIAI/SP"
)

// patioProdelog: as viagens abertas da PRODELOG TRANSPORTES LTDA cujo texto
// da posição da última consulta (REFERENCIAPOSICAO, como no monitoramento da
// OpenTech) tem o nome da transportadora, na cidade de JUNDIAI/SP: "Pátio
// Prodelog Transportes LTDA - JUNDIAI/SP à uma distância de 0,077 km's (L)".
// Sem o rastreio ligado (ou com erro), nenhuma.
func (s *Server) patioProdelog(ctx context.Context, vs []*mapaViagem) []mapaParada {
	if s.ras == nil {
		return nil
	}
	locais, err := s.ras.Locais(ctx)
	if err != nil {
		s.log.Printf("mapa: textos da posição do rastreio: %v", err)
		return nil
	}
	var out []mapaParada
	for _, mv := range vs {
		if mv.St.ID == string(domain.StEntregue) || mv.Concluida || !strings.Contains(domain.NormalizeStatus(mv.Transp), patioTransportadora) {
			continue
		}
		l, ok := locais[domain.AeKey(mv.AE)]
		if !ok || !strings.Contains(domain.NormalizeStatus(l.Referencia), patioTransportadora) ||
			chaveCidade(opentech.CidadeReferencia(l.Referencia)) != patioCidade {
			continue
		}
		out = append(out, mapaParada{AE: mv.AE, Desde: domain.FmtDate(l.Em)})
	}
	return out
}

// situacoesMapa: as AEs das viagens que o rastreio gravou como concluídas
// ou canceladas na OpenTech; sem o rastreio ligado (ou com erro), nenhuma.
func (s *Server) situacoesMapa(ctx context.Context, trips []*domain.Trip) map[string]rastreio.Situacao {
	if s.ras == nil || len(trips) == 0 {
		return nil
	}
	var aes []string
	vistas := map[string]bool{}
	for _, t := range trips {
		if ae := domain.AeKey(t.AutEmbarque); ae != "" && !vistas[ae] {
			vistas[ae] = true
			aes = append(aes, ae)
		}
	}
	ss, err := s.ras.Situacoes(ctx, aes)
	if err != nil {
		s.log.Printf("mapa: situações do rastreio: %v", err)
		return nil
	}
	return ss
}

// mesNome: "Outubro".
func mesNome(m int) string {
	n := domain.MonthName(m)
	if n == "" {
		return ""
	}
	return n[:1] + strings.ToLower(n[1:])
}

func pctDe(v, total float64) string { return strconv.FormatFloat(v/total*100, 'f', 2, 64) + "%" }

func (s *Server) mapaViagem(g *domain.AeGroup, st mapaStatus, rc domain.Ctx, i int) *mapaViagem {
	p := g.Trips[0]
	mv := &mapaViagem{I: i, AE: strings.TrimSpace(p.AutEmbarque), St: st, Motorista: p.Motorista, Placa: p.PlacaVeiculo,
		Transp: p.Transportadora, Origem: p.CidadeOrigem}
	var ufs []string
	visto := map[string]bool{}
	var alerta *domain.Trip
	var inicio *time.Time
	ufNoCliente, ufPendente := "", ""
	docs := map[*domain.Trip]mapaDoc{}
	for _, t := range g.Trips {
		if mv.Carreta == "" {
			mv.Carreta = strings.TrimSpace(t.PlacaCarreta)
		}
		if t.InicioViagem != nil && (inicio == nil || t.InicioViagem.Before(*inicio)) {
			inicio = t.InicioViagem
		}
		uf := normalizeUf(t.EstadoDestinatario)
		if uf != "" && !visto[uf] {
			visto[uf] = true
			ufs = append(ufs, uf)
		}
		d := mapaDoc{Documento: t.Documento, Cliente: t.Destinatario, Local: localDe(t, uf), Situacao: t.Situacao,
			Entrega: domain.FmtDate(t.PrevisaoEntrega)}
		switch {
		case domain.IsAlert(t, rc):
			d.Tone = "crit"
			if alerta == nil || t.ChegadaCliente.Before(*alerta.ChegadaCliente) {
				alerta = t
			}
		case domain.IsDelivered(t):
			d.Tone = "pos"
		case domain.IsUnloading(t):
			d.Tone = "blue"
		case domain.IsInTrip(t):
			d.Tone = "info"
		}
		docs[t] = d
		if uf != "" && ufNoCliente == "" && domain.IsUnloading(t) {
			ufNoCliente = uf
		}
		if uf != "" && ufPendente == "" && !domain.IsDelivered(t) {
			ufPendente = uf
		}
	}
	// As entregas do balão em ordem de Previsão de Entrega, como no painel
	// (a sem previsão por último).
	ordem := domain.OrdemDeEntrega(g.Trips)
	for _, t := range ordem {
		mv.Docs = append(mv.Docs, docs[t])
	}
	mv.UFs = strings.Join(ufs, " ")
	mv.Inicio = domain.FmtDate(inicio)
	// Caminhão: onde está parado (a nota do balão, ou a 1ª no cliente); senão,
	// no estado da 1ª nota ainda não entregue. Na viagem entregue (o caminhão
	// fica até ela ser concluída na OpenTech), o estado da última entrega.
	if st.ID == "entregue" {
		mv.CamUF = normalizeUf(ordem[len(ordem)-1].EstadoDestinatario)
		if mv.CamUF == "" && len(ufs) > 0 {
			mv.CamUF = ufs[len(ufs)-1]
		}
	} else {
		mv.CamUF = ufPendente
		if ufNoCliente != "" {
			mv.CamUF = ufNoCliente
		}
		if alerta != nil && normalizeUf(alerta.EstadoDestinatario) != "" {
			mv.CamUF = normalizeUf(alerta.EstadoDestinatario)
		}
		if mv.CamUF == "" && len(ufs) > 0 {
			mv.CamUF = ufs[0]
		}
	}

	ref := p
	if alerta != nil {
		ref = alerta
		b := &mapaBalao{}
		if h := domain.HoursAtClient(alerta, rc.Now); h != nil {
			b.Parado = domain.FmtElapsed(h)
		}
		if ini, porHora, ok := domain.DiariaCorrendo(alerta, s.st.Params); ok {
			b.Ini = ini.UnixMilli()
			b.PorHora = strconv.FormatFloat(porHora, 'f', 6, 64)
			b.valor = domain.ValorDiaria(ini, porHora, rc.Now)
			b.Valor = domain.FmtCurrency(b.valor)
		} else {
			b.Sem = true
			b.Valor = domain.SemDiariasText
		}
		mv.Balao = b
	}
	mv.Local = localDe(ref, normalizeUf(ref.EstadoDestinatario))
	return mv
}

func localDe(t *domain.Trip, uf string) string {
	cidade := strings.TrimSpace(t.CidadeDestinatario)
	switch {
	case cidade != "" && uf != "":
		return cidade + "/" + uf
	case cidade != "":
		return cidade
	}
	return uf
}

var ufNome = map[string]string{
	"AC": "Acre", "AL": "Alagoas", "AP": "Amapá", "AM": "Amazonas", "BA": "Bahia", "CE": "Ceará",
	"DF": "Distrito Federal", "ES": "Espírito Santo", "GO": "Goiás", "MA": "Maranhão", "MT": "Mato Grosso",
	"MS": "Mato Grosso do Sul", "MG": "Minas Gerais", "PA": "Pará", "PB": "Paraíba", "PR": "Paraná",
	"PE": "Pernambuco", "PI": "Piauí", "RJ": "Rio de Janeiro", "RN": "Rio Grande do Norte",
	"RS": "Rio Grande do Sul", "RO": "Rondônia", "RR": "Roraima", "SC": "Santa Catarina",
	"SP": "São Paulo", "SE": "Sergipe", "TO": "Tocantins",
}

// ── Geometria dos estados (âncora e contorno) ────────────────

type ufGeo struct {
	x, y                   float64
	minX, minY, maxX, maxY float64
}

type geoMapa struct {
	ufs   map[string]ufGeo
	ordem []string
}

var mapaGeo = sync.OnceValue(func() geoMapa {
	g := geoMapa{ufs: map[string]ufGeo{}}
	for uf, d := range brMapPaths {
		g.ordem = append(g.ordem, uf)
		pts := pontosDoContorno(d)
		u := ufGeo{minX: math.Inf(1), minY: math.Inf(1), maxX: math.Inf(-1), maxY: math.Inf(-1)}
		var a, cx, cy float64
		for i, p := range pts {
			q := pts[(i+1)%len(pts)]
			c := p[0]*q[1] - q[0]*p[1]
			a += c
			cx += (p[0] + q[0]) * c
			cy += (p[1] + q[1]) * c
			u.minX, u.maxX = math.Min(u.minX, p[0]), math.Max(u.maxX, p[0])
			u.minY, u.maxY = math.Min(u.minY, p[1]), math.Max(u.maxY, p[1])
		}
		u.x, u.y = cx/(3*a), cy/(3*a)
		g.ufs[uf] = u
	}
	sort.Strings(g.ordem)
	return g
})

// pontosDoContorno lê "M x,y x,y … Z".
func pontosDoContorno(d string) [][2]float64 {
	var pts [][2]float64
	for _, par := range strings.Fields(strings.NewReplacer("M", " ", "Z", " ").Replace(d)) {
		xy := strings.Split(par, ",")
		if len(xy) != 2 {
			continue
		}
		x, err1 := strconv.ParseFloat(xy[0], 64)
		y, err2 := strconv.ParseFloat(xy[1], 64)
		if err1 == nil && err2 == nil {
			pts = append(pts, [2]float64{x, y})
		}
	}
	return pts
}

func fmtPct0(n, total int) string {
	return domain.FormatNumberBR(float64(n)/float64(total)*100, 0) + "%"
}

package webui

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"aslam/internal/domain"
	"aslam/internal/store"
	"aslam/internal/wms"
	"aslam/internal/wms/banco"
	"aslam/internal/wms/ops"
)

const porPagina = 40

// Estado: filtros da tela (vão na URL, para recarregar igual). Não há
// período: a tela mostra todas as cargas em andamento (sem Saída).
type Estado struct {
	Unidade string // "*" = todas
	Status  int    // 0 = todos
	Foco    string // patio, meta, doc, pend (locais pendentes de confirmação)
	Aba     string // "" Embarques; "receb" Recebimentos (transferências que chegam)
	Q       string
	Pagina  int
}

// AbaRecebimentos: a aba das transferências que chegam à unidade (os
// Recebimentos); a outra é a dos Embarques (29/11/2026).
const AbaRecebimentos = "receb"

// Query: o estado como parâmetros de URL.
func (e Estado) Query() string {
	v := url.Values{}
	v.Set("u", e.Unidade)
	if e.Status > 0 {
		v.Set("st", strconv.Itoa(e.Status))
	}
	if e.Foco != "" {
		v.Set("f", e.Foco)
	}
	if e.Aba != "" {
		v.Set("a", e.Aba)
	}
	if e.Q != "" {
		v.Set("q", e.Q)
	}
	return v.Encode()
}

func lerEstado(r *http.Request, p *wms.Perfil) Estado {
	q := r.URL.Query()
	e := Estado{Unidade: q.Get("u"), Foco: q.Get("f"), Q: strings.TrimSpace(q.Get("q"))}
	if q.Get("a") == AbaRecebimentos {
		e.Aba = AbaRecebimentos
	}
	if !q.Has("u") {
		e.Unidade = p.Unidade
	}
	if e.Unidade == "" {
		e.Unidade = "*"
	}
	e.Status, _ = strconv.Atoi(q.Get("st"))
	if wms.InfoStatus(e.Status).Codigo == 0 {
		e.Status = 0
	}
	switch e.Foco {
	case "patio", "meta", "doc", "pend":
	default:
		e.Foco = ""
	}
	e.Pagina, _ = strconv.Atoi(q.Get("p"))
	if e.Pagina < 1 {
		e.Pagina = 1
	}
	return e
}

// CelHora: um carimbo na trilha da carga.
type CelHora struct {
	Chave, Rotulo, Curto, Secao string
	Hora                        string // hh:mm
	Dia                         string // dd/mm, quando não é o dia da chegada
	Completo                    string // dd/mm/aaaa hh:mm
	Apontar                     bool   // vazio e o usuário pode carimbar
	Bloqueio                    string // por que não pode (dica)
	Correcao                    bool   // preenchido e o usuário é ADMIN: corrige na célula
	Orig                        string // valor canônico (conflito)
	Editar                      string // dd/mm/aaaa hh:mm no campo de correção
}

// Linha: uma carga na tabela.
type Linha struct {
	C          *wms.Carga
	St         wms.Status
	Horas      []CelHora
	Perm       string // permanência final (h)
	PermAgora  string // no pátio: tempo até agora
	PermAlta   bool
	Est        wms.Estouros
	DataCarr   string
	Alterado   string
	Retro      bool
	Campos     map[string]CampoTela // campos editáveis na linha
	ChegadaMs  int64                // no pátio: chegada em ms (a tela conta a permanência sozinha)
	Fora       bool                 // atualizada pelo tempo real, mas fora dos filtros da tela
	Notas      NotasCarga           // X e Y: notas do Faturamento e o CTe delas
	Obs        ObsTela              // observações por filial (balão e a nova)
	Transporte bool                 // pode alterar algum dado do transporte (botão Transporte)
	// Locais de carregamento: Parte é o local complementar da unidade do
	// filtro (cada unidade vê a sua parte: o romaneio e os pedidos dela);
	// Fim, a unidade onde o carregamento termina; NLocais, os complementares.
	Parte   *wms.Local
	Fim     string
	NLocais int
	// Pesos da carga toda (a unidade inicial e os locais), para a carga
	// com locais: "48.500,5"; vazio sem nenhum peso.
	TotalPedido, TotalMaximo string
	// Locais pendentes de confirmação da unidade; ParteConfirmar: a parte
	// da unidade do filtro está pendente e o perfil a confirma.
	NPendentes     int
	ParteConfirmar bool
}

// pesoTotal: o peso da carga toda, no formato da tela; vazio quando
// nenhum local tem esse peso (o total seria o da unidade inicial).
func pesoTotal(c *wms.Carga, ls []wms.Local, chave string) string {
	algum := false
	for _, l := range ls {
		algum = algum || (chave == wms.CampoPesoMaximo && l.PesoMaximo != "") || (chave == wms.CampoPesoPedido && l.PesoPedido != "")
	}
	if !algum {
		return ""
	}
	cp, _ := wms.CampoPorChave(chave)
	return wms.Exibir(cp, wms.PesoTotal(c, ls, chave))
}

// colunasLinha: campos que a tabela mostra e edita na própria linha
// (além dos 12 horários).
var colunasLinha = []string{"data_carregamento", "placa_cavalo", "placa_carreta", "motorista", "unidade", "romaneio", "pedidos",
	"container", "transportador", "volume_previsto", "peso_maximo", "data_entrega", "numero_ae", "cliente", "mercado",
	"contato_motorista"}

// Tela: o painel do WMS.
type Tela struct {
	E          Estado
	Query      string
	Ind        wms.Indicadores
	Linhas     []Linha
	Total      int // após filtros de status/busca
	Paginas    []int
	Unidades   []string
	Perfil     *wms.Perfil
	Metas      wms.Metas
	PodeCriar  bool
	Manut      banco.Manutencao
	ManutAtiva bool
	Intervalo  int
	Agora      string
	AgoraMs    int64 // relógio do servidor, para a tela contar a permanência
	Vazio      string
	Horas      []wms.Campo // cabeçalho das 12 colunas de horário
	// Locais pendentes de confirmação (card), para quem tem a Confirmação de
	// carga (o PCP): os da unidade do perfil (o administrador vê todos).
	VePend    bool
	Pendentes int
	// Abas: quantas cargas em andamento em cada uma (na unidade do filtro).
	NEmbarques, NRecebimentos int
}

// pendenteParaFoco: a carga tem local esperando a confirmação da unidade do
// filtro (em Todas, da unidade do perfil; o administrador, de qualquer uma).
func pendenteParaFoco(ls []wms.Local, unidadeTela string, rg *ops.Regras) bool {
	alvo := unidadeTela
	if alvo == "" || alvo == "*" {
		alvo = rg.UnidadePendentes()
	}
	for _, l := range ls {
		if l.Pendente() && (alvo == "" || strings.EqualFold(l.Unidade, alvo)) {
			return true
		}
	}
	return false
}

// passaFiltro: a carga atende aos filtros de status, foco e busca da tela
// (a unidade já vem filtrada da consulta).
func passaFiltro(c *wms.Carga, ls []wms.Local, e Estado, busca string, rg *ops.Regras) bool {
	st := c.Status()
	if e.Status > 0 && st.Codigo != e.Status {
		return false
	}
	switch e.Foco {
	case "patio":
		if !c.NoPatio() {
			return false
		}
	case "meta":
		ev := c.Avaliar(rg.Cfg.Metas, rg.Agora)
		if !ev.Permanencia && !ev.PermanenciaParcial {
			return false
		}
	case "doc":
		if st.Codigo < 8 || st.Codigo > 10 {
			return false
		}
	case "pend":
		if !pendenteParaFoco(ls, e.Unidade, rg) {
			return false
		}
	}
	return busca == "" || strings.Contains(c.TextoBusca(), busca) || strings.Contains(wms.TextoBuscaLocais(ls), busca)
}

// naUnidade: a carga carrega na unidade (a inicial ou um local complementar).
func naUnidade(c *wms.Carga, ls []wms.Local, unidade string) bool {
	if unidade == "*" || unidade == "" || strings.EqualFold(c.V["unidade"], unidade) {
		return true
	}
	for _, l := range ls {
		if strings.EqualFold(l.Unidade, unidade) {
			return true
		}
	}
	return false
}

func idsDe(cs []*wms.Carga) []int64 {
	ids := make([]int64, len(cs))
	for i, c := range cs {
		ids[i] = c.ID
	}
	return ids
}

func (m *Modulo) montarTela(q *req) (*Tela, error) { return m.montar(q, true) }

// recorte: as cargas da tela, com os filtros dela (unidade, aba, etapa,
// foco e busca), sem a paginação; a tela e a impressão usam o mesmo.
type recorte struct {
	E          Estado
	Rg         *ops.Regras
	Ativos     map[string][]string
	Aba        []*wms.Carga // as cargas em andamento da aba (os indicadores)
	Filtradas  []*wms.Carga
	Locais     map[int64][]wms.Local
	NEmb, NRec int
}

func (m *Modulo) recortar(q *req) (*recorte, error) {
	ctx := q.r.Context()
	rg, err := m.svc.Regras(ctx, q.p)
	if err != nil {
		return nil, err
	}
	e := lerEstado(q.r, q.p)
	unidade := e.Unidade
	if unidade == "*" {
		unidade = ""
	}
	// Só as cargas em andamento: com a Saída registrada, a carga sai da tela.
	todas, err := m.svc.B.EmAndamento(ctx, unidade)
	if err != nil {
		return nil, err
	}
	// Abas: os Embarques (as cargas da unidade) e os Recebimentos (as
	// transferências que chegam a ela); indicadores e tabela são da aba.
	var cargas, recebimentos []*wms.Carga
	for _, c := range todas {
		if c.EhRecebimento() {
			recebimentos = append(recebimentos, c)
		} else {
			cargas = append(cargas, c)
		}
	}
	r := &recorte{E: e, Rg: rg, NEmb: len(cargas), NRec: len(recebimentos)}
	if e.Aba == AbaRecebimentos {
		cargas = recebimentos
	}
	r.Aba = cargas
	if r.Ativos, err = m.svc.B.Ativos(ctx); err != nil {
		return nil, err
	}
	if r.Locais, err = m.svc.B.LocaisDe(ctx, idsDe(cargas)); err != nil {
		return nil, err
	}
	// Filtros que não mudam os indicadores: foco, status e busca.
	busca := wms.NormalizarBusca(e.Q)
	for _, c := range cargas {
		if passaFiltro(c, r.Locais[c.ID], e, busca, rg) {
			r.Filtradas = append(r.Filtradas, c)
		}
	}
	return r, nil
}

// montar monta a tela; sem linhas, só os indicadores (recarga do resumo).
func (m *Modulo) montar(q *req, comLinhas bool) (*Tela, error) {
	ctx := q.r.Context()
	r, err := m.recortar(q)
	if err != nil {
		return nil, err
	}
	e, rg, ativos, locais, filtradas := r.E, r.Rg, r.Ativos, r.Locais, r.Filtradas
	t := &Tela{E: e, Query: e.Query(), Perfil: q.p, Metas: rg.Cfg.Metas, Unidades: ativos[wms.ListaUnidades],
		Manut: rg.Cfg.Manutencao, ManutAtiva: rg.Cfg.Manutencao.Vigente(rg.Agora), Intervalo: rg.Cfg.IntervaloVerificacao,
		Agora: rg.Agora.Format("15:04"), AgoraMs: rg.Agora.UnixMilli()}
	t.PodeCriar = rg.PodeCriar().Pode
	t.NEmbarques, t.NRecebimentos = r.NEmb, r.NRec
	if t.VePend = rg.VePendentes(); t.VePend {
		if t.Pendentes, err = m.svc.B.PendentesDe(ctx, rg.UnidadePendentes()); err != nil {
			return nil, err
		}
	}
	t.Horas = wms.HorasNaTela()
	t.Ind = wms.Calcular(r.Aba, rg.Cfg.Metas, rg.Agora)
	t.Total = len(filtradas)
	if !comLinhas {
		return t, nil
	}
	pags := (t.Total + porPagina - 1) / porPagina
	if pags < 1 {
		pags = 1
	}
	if e.Pagina > pags {
		e.Pagina = pags
		t.E.Pagina = pags
	}
	for i := 1; i <= pags; i++ {
		t.Paginas = append(t.Paginas, i)
	}
	ini := (e.Pagina - 1) * porPagina
	fim := ini + porPagina
	if fim > len(filtradas) {
		fim = len(filtradas)
	}
	pagina := filtradas[ini:fim]
	porCarga := m.notasDasCargas(ctx, pagina)
	obs, err := m.svc.B.ObservacoesDe(ctx, idsDe(pagina))
	if err != nil {
		return nil, err
	}
	for _, c := range pagina {
		t.Linhas = append(t.Linhas, montarLinha(c, rg, ativos, porCarga, locais[c.ID], obs[c.ID], e.Unidade))
	}
	if t.Total == 0 {
		switch {
		case e.Q != "" || e.Status > 0 || e.Foco != "":
			t.Vazio = "Nenhuma carga com esses filtros."
		default:
			t.Vazio = "Nenhuma carga em andamento."
		}
	}
	return t, nil
}

func montarLinha(c *wms.Carga, rg *ops.Regras, ativos map[string][]string, porCarga map[int64][]store.DescargaNF, ls []wms.Local,
	obs []wms.Observacao, unidade string) Linha {
	l := Linha{C: c, St: c.Status(), Est: c.Avaliar(rg.Cfg.Metas, rg.Agora), Alterado: c.AlteradoPor, Retro: rg.Retroativa(c),
		Campos: map[string]CampoTela{}, Notas: montarNotas(c, porCarga, rg.Perfil), NLocais: len(ls)}
	if len(ls) > 0 {
		l.Fim = wms.UnidadeFinal(c, ls)
		l.TotalPedido, l.TotalMaximo = pesoTotal(c, ls, wms.CampoPesoPedido), pesoTotal(c, ls, wms.CampoPesoMaximo)
	}
	if unidade != "*" && unidade != "" && !strings.EqualFold(c.V["unidade"], unidade) {
		for i := range ls {
			if strings.EqualFold(ls[i].Unidade, unidade) {
				l.Parte = &ls[i]
			}
		}
	}
	l.Obs = montarObs(c, ls, obs, l.Parte, rg)
	for _, x := range ls {
		if x.Pendente() {
			l.NPendentes++
		}
	}
	if l.Parte != nil && l.Parte.Pendente() {
		l.ParteConfirmar = rg.PodeConfirmarLocal(c, *l.Parte).Pode
	}
	for _, k := range colunasLinha {
		cp, _ := wms.CampoPorChave(k)
		l.Campos[k] = campoTela(c, cp, rg, ativos)
		if l.Campos[k].Pode && ehTransporte(k) {
			l.Transporte = true
		}
	}
	if d := c.Data("data_carregamento"); d != nil {
		l.DataCarr = d.Format("02/01")
	}
	if h, ok := c.Permanencia(); ok {
		l.Perm = domain.FormatNumberBR(h, 2)
		l.PermAlta = l.Est.Permanencia
	} else if h, ok := c.PermanenciaAteAgora(rg.Agora); ok {
		l.PermAgora = domain.FormatNumberBR(h, 2)
		l.PermAlta = l.Est.PermanenciaParcial
		l.ChegadaMs = c.Hora("h_chegada").UnixMilli()
	}
	if !c.AlteradoEm.IsZero() {
		l.Alterado += " · " + c.AlteradoEm.Format("02/01 15:04")
	}
	ch := c.Hora("h_chegada")
	for _, cp := range wms.HorasNaTela() {
		cel := CelHora{Chave: cp.Chave, Rotulo: cp.Rotulo, Curto: cp.Curto, Secao: string(cp.Secao)}
		if t := c.Hora(cp.Chave); t != nil {
			cel.Hora = t.Format("15:04")
			cel.Completo = t.Format("02/01/2006 15:04")
			cel.Orig, cel.Editar = c.V[cp.Chave], cel.Completo
			d := rg.Campo(c, cp.Chave)
			cel.Correcao = d.Pode && d.Correcao
			if ch != nil && (t.YearDay() != ch.YearDay() || t.Year() != ch.Year()) {
				cel.Dia = t.Format("02/01")
			}
		} else {
			d := rg.Campo(c, cp.Chave)
			cel.Apontar = d.Pode && d.Carimbo
			cel.Bloqueio = d.Motivo
		}
		l.Horas = append(l.Horas, cel)
	}
	return l
}

func (m *Modulo) tela(q *req) {
	t, err := m.montarTela(q)
	if err != nil {
		m.falha(q, err)
		return
	}
	m.pagina(q, "wms", "WMS Expedição", t)
}

// tabela: indicadores + tabela (recarga pelo htmx, filtros e tempo real).
func (m *Modulo) tabela(q *req) {
	t, err := m.montarTela(q)
	if err != nil {
		m.falha(q, err)
		return
	}
	q.w.Header().Set("HX-Replace-Url", "/wms?"+t.Query+pagQuery(t.E.Pagina))
	m.fragmento(q, "wms_corpo", t)
}

func pagQuery(p int) string {
	if p <= 1 {
		return ""
	}
	return "&p=" + strconv.Itoa(p)
}

// linha: uma linha avulsa da tabela, depois de uma gravação feita nela.
// Com a Saída registrada a carga sai da tela: a resposta vazia remove a linha.
func (m *Modulo) linha(q *req, c *wms.Carga) {
	if !c.EmAndamento() {
		q.w.Header().Set("Content-Type", "text/html; charset=utf-8")
		q.w.WriteHeader(http.StatusOK)
		return
	}
	ctx := q.r.Context()
	rg, err := m.svc.Regras(ctx, q.p)
	if err != nil {
		m.falha(q, err)
		return
	}
	ativos, err := m.svc.B.Ativos(ctx)
	if err != nil {
		m.falha(q, err)
		return
	}
	locais, err := m.svc.B.LocaisDe(ctx, []int64{c.ID})
	if err != nil {
		m.falha(q, err)
		return
	}
	e := lerEstado(q.r, q.p)
	if !q.r.URL.Query().Has("u") {
		// Gravação feita na própria linha: a unidade do filtro vem no
		// formulário (hx-vals da tabela), para a linha mostrar a mesma parte.
		e.Unidade = "*"
		if u := q.r.PostFormValue("u"); u != "" {
			e.Unidade = u
		}
	}
	obs, err := m.svc.B.ObservacoesDe(ctx, []int64{c.ID})
	if err != nil {
		m.falha(q, err)
		return
	}
	l := montarLinha(c, rg, ativos, m.notasDasCargas(ctx, []*wms.Carga{c}), locais[c.ID], obs[c.ID], e.Unidade)
	// Atualização pelo tempo real: a linha fica no lugar, marcada, se deixou
	// de atender aos filtros (sai na próxima recarga da lista).
	if q.r.URL.Query().Has("u") {
		l.Fora = !naUnidade(c, locais[c.ID], e.Unidade) || !passaFiltro(c, locais[c.ID], e, wms.NormalizarBusca(e.Q), rg)
	}
	m.fragmento(q, "wms_linha", l)
}

// linhaAtual: GET de uma linha para o tempo real (alteração de outra
// pessoa). Carga excluída ou que já saiu: resposta vazia (a linha sai).
func (m *Modulo) linhaAtual(q *req) {
	id, ok := idDe(q)
	if !ok {
		m.falha(q, banco.ErrNaoEncontrado)
		return
	}
	c, err := m.svc.B.Carga(q.r.Context(), id)
	if errors.Is(err, banco.ErrNaoEncontrado) {
		q.w.Header().Set("Content-Type", "text/html; charset=utf-8")
		q.w.WriteHeader(http.StatusOK)
		return
	}
	if err != nil {
		m.falha(q, err)
		return
	}
	m.linha(q, c)
}

// resumo: só os indicadores, a contagem e o horário (sem trocar a tabela).
func (m *Modulo) resumo(q *req) {
	t, err := m.montar(q, false)
	if err != nil {
		m.falha(q, err)
		return
	}
	m.fragmento(q, "wms_resumo_parcial", t)
}

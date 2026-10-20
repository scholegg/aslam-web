package webui

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"aslam/internal/domain"
	"aslam/internal/wms"
	"aslam/internal/wms/banco"
	"aslam/internal/wms/ops"
)

const porPagina = 40

// Estado: filtros da tela (vão na URL, para recarregar igual).
type Estado struct {
	Periodo string // hoje, 7d, 30d, todos, periodo
	De, Ate string // dd/mm/aaaa (período personalizado)
	Unidade string // "*" = todas
	Status  int    // 0 = todos
	Foco    string // patio, meta, doc
	Q       string
	Pagina  int
}

// Query: o estado como parâmetros de URL.
func (e Estado) Query() string {
	v := url.Values{}
	v.Set("per", e.Periodo)
	if e.Periodo == "periodo" {
		v.Set("de", e.De)
		v.Set("ate", e.Ate)
	}
	v.Set("u", e.Unidade)
	if e.Status > 0 {
		v.Set("st", strconv.Itoa(e.Status))
	}
	if e.Foco != "" {
		v.Set("f", e.Foco)
	}
	if e.Q != "" {
		v.Set("q", e.Q)
	}
	return v.Encode()
}

func dataBR(s string) (time.Time, bool) {
	t, err := time.ParseInLocation("02/01/2006", strings.TrimSpace(s), domain.Loc)
	return t, err == nil
}

func lerEstado(r *http.Request, p *wms.Perfil) Estado {
	q := r.URL.Query()
	e := Estado{Periodo: q.Get("per"), De: q.Get("de"), Ate: q.Get("ate"), Unidade: q.Get("u"), Foco: q.Get("f"),
		Q: strings.TrimSpace(q.Get("q"))}
	switch e.Periodo {
	case "hoje", "7d", "30d", "todos", "periodo":
	default:
		e.Periodo = "hoje"
	}
	if e.Periodo == "periodo" {
		if _, ok := dataBR(e.De); !ok {
			e.De = domain.Now().Format("02/01/2006")
		}
		if _, ok := dataBR(e.Ate); !ok {
			e.Ate = e.De
		}
	}
	if !q.Has("u") {
		e.Unidade = p.Unidade
		if e.Unidade == "" {
			e.Unidade = "*"
		}
	}
	if e.Unidade == "" {
		e.Unidade = "*"
	}
	e.Status, _ = strconv.Atoi(q.Get("st"))
	if wms.InfoStatus(e.Status).Codigo == 0 {
		e.Status = 0
	}
	switch e.Foco {
	case "patio", "meta", "doc":
	default:
		e.Foco = ""
	}
	e.Pagina, _ = strconv.Atoi(q.Get("p"))
	if e.Pagina < 1 {
		e.Pagina = 1
	}
	return e
}

// intervalo: datas de carregamento do período.
func (e Estado) intervalo(agora time.Time) (de, ate time.Time, rotulo string) {
	hoje := time.Date(agora.Year(), agora.Month(), agora.Day(), 0, 0, 0, 0, domain.Loc)
	switch e.Periodo {
	case "7d":
		return hoje.AddDate(0, 0, -6), hoje, "Últimos 7 dias"
	case "30d":
		return hoje.AddDate(0, 0, -29), hoje, "Últimos 30 dias"
	case "todos":
		return time.Time{}, time.Time{}, "Todas as datas"
	case "periodo":
		d, _ := dataBR(e.De)
		a, _ := dataBR(e.Ate)
		if a.Before(d) {
			d, a = a, d
		}
		if d.Equal(a) {
			return d, a, d.Format("02/01/2006")
		}
		return d, a, d.Format("02/01/2006") + " a " + a.Format("02/01/2006")
	}
	return hoje, hoje, "Hoje, " + hoje.Format("02/01/2006")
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
	C         *wms.Carga
	St        wms.Status
	Horas     []CelHora
	Perm      string // permanência final (h)
	PermAgora string // no pátio: tempo até agora
	PermAlta  bool
	Est       wms.Estouros
	DataCarr  string
	Alterado  string
	Retro     bool
	Campos    map[string]CampoTela // campos editáveis na linha
}

// colunasLinha: campos que a tabela mostra e edita na própria linha
// (além dos 12 horários).
var colunasLinha = []string{"data_carregamento", "placa_cavalo", "placa_carreta", "motorista", "unidade", "romaneio",
	"container", "transportador", "data_entrega", "nota_fiscal", "numero_cte", "numero_ae"}

// Tela: o painel do WMS.
type Tela struct {
	E          Estado
	Query      string
	Rotulo     string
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
	Vazio      string
	Horas      []wms.Campo // cabeçalho das 12 colunas de horário
}

func (m *Modulo) montarTela(q *req) (*Tela, error) {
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
	de, ate, rotulo := e.intervalo(rg.Agora)
	cargas, err := m.svc.B.Cargas(ctx, banco.Filtro{De: de, Ate: ate, Unidade: unidade})
	if err != nil {
		return nil, err
	}
	patio, err := m.svc.B.NoPatio(ctx, unidade)
	if err != nil {
		return nil, err
	}
	ativos, err := m.svc.B.Ativos(ctx)
	if err != nil {
		return nil, err
	}
	t := &Tela{E: e, Query: e.Query(), Rotulo: rotulo, Perfil: q.p, Metas: rg.Cfg.Metas, Unidades: ativos[wms.ListaUnidades],
		Manut: rg.Cfg.Manutencao, ManutAtiva: rg.Cfg.Manutencao.Vigente(rg.Agora), Intervalo: rg.Cfg.IntervaloVerificacao,
		Agora: rg.Agora.Format("15:04")}
	t.PodeCriar = rg.PodeCriar().Pode
	t.Horas = wms.Horas()
	t.Ind = wms.Calcular(cargas, patio, rg.Cfg.Metas, rg.Agora)

	// Filtros que não mudam os indicadores: foco, status e busca.
	lista := cargas
	if e.Foco == "patio" {
		lista = patio
		rotulo = "No pátio agora"
	}
	busca := wms.NormalizarBusca(e.Q)
	var filtradas []*wms.Carga
	for _, c := range lista {
		st := c.Status()
		if e.Status > 0 && st.Codigo != e.Status {
			continue
		}
		switch e.Foco {
		case "meta":
			ev := c.Avaliar(rg.Cfg.Metas, rg.Agora)
			if !ev.Permanencia && !ev.PermanenciaParcial {
				continue
			}
		case "doc":
			if st.Codigo < 8 || st.Codigo > 10 {
				continue
			}
		}
		if busca != "" && !strings.Contains(c.TextoBusca(), busca) {
			continue
		}
		filtradas = append(filtradas, c)
	}
	t.Total = len(filtradas)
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
	for _, c := range filtradas[ini:fim] {
		t.Linhas = append(t.Linhas, montarLinha(c, rg, ativos))
	}
	if t.Total == 0 {
		switch {
		case e.Q != "" || e.Status > 0 || e.Foco != "":
			t.Vazio = "Nenhuma carga com esses filtros."
		default:
			t.Vazio = "Nenhuma carga em " + strings.ToLower(rotulo) + "."
		}
	}
	return t, nil
}

func montarLinha(c *wms.Carga, rg *ops.Regras, ativos map[string][]string) Linha {
	l := Linha{C: c, St: c.Status(), Est: c.Avaliar(rg.Cfg.Metas, rg.Agora), Alterado: c.AlteradoPor, Retro: rg.Retroativa(c),
		Campos: map[string]CampoTela{}}
	for _, k := range colunasLinha {
		cp, _ := wms.CampoPorChave(k)
		l.Campos[k] = campoTela(c, cp, rg, ativos)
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
	}
	if !c.AlteradoEm.IsZero() {
		l.Alterado += " · " + c.AlteradoEm.Format("02/01 15:04")
	}
	ch := c.Hora("h_chegada")
	for _, cp := range wms.Horas() {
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
func (m *Modulo) linha(q *req, c *wms.Carga) {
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
	m.fragmento(q, "wms_linha", montarLinha(c, rg, ativos))
}

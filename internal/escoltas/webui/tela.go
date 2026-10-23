package webui

import (
	"errors"
	"strconv"
	"strings"

	"aslam/internal/domain"
	"aslam/internal/escoltas"
	"aslam/internal/store"
	"aslam/internal/web"
)

// docPainel: uma linha do painel (documento) da viagem.
type docPainel struct {
	Documento, Destinatario, Cidade, Prev, Chegada, Saida, Situacao string
}

func docDoPainel(t *domain.Trip) docPainel {
	return docPainel{Documento: strings.TrimSpace(t.Documento), Destinatario: t.Destinatario, Cidade: domain.CidadeUF(t),
		Prev: domain.FmtDate(t.PrevisaoEntrega), Chegada: domain.FmtDate(t.ChegadaCliente), Saida: domain.FmtDate(t.SaidaCliente),
		Situacao: t.Situacao}
}

// docLinha: o documento com o "Entregue" desta escolta.
type docLinha struct {
	docPainel
	Entregue bool
	Quando   string // "dd/mm hh:mm por Fulano"
}

// linha: uma escolta na tabela.
type linha struct {
	E         *escoltas.Escolta
	Campos    map[string]string // texto de cada campo editável
	Docs      []docLinha
	Entregues int
	SemLinhas bool // viagem informada, mas sem linhas no painel
	Repetido  bool // nº SLC em mais de uma escolta
	Pode      bool // edita a linha
}

type card struct {
	Sit, Nome, Tom, Icone string
	N                     int
	On                    bool
}

type mesOpt struct {
	Valor, Rotulo string
	Qtd           int
	On            bool
}

// telaView: a tela inteira (ou só o corpo, nas recargas).
type telaView struct {
	Meses        []mesOpt
	Comp         string // "2026-10"
	CompRotulo   string // "OUTUBRO/2026"
	Q, S         string
	Cards        []card
	ValorMes     string
	Total        int // escoltas do mês
	Linhas       []linha
	PodeEditar   bool
	PodeReservar bool
	Situacoes    []escoltas.Situacao
	Unidades     []string
}

var icones = map[escoltas.Situacao]string{
	escoltas.EmTransito: "caminhao", escoltas.NoCliente: "local", escoltas.Estacionamento: "relogio",
	escoltas.Finalizada: "entregue", escoltas.Reservada: "lista", escoltas.Cancelada: "x",
}

// competencia lida de "2026-10"; ok=false quando vazia ou inválida.
func competencia(s string) (ano, mes int, ok bool) {
	a, m, achou := strings.Cut(strings.TrimSpace(s), "-")
	if !achou {
		return 0, 0, false
	}
	ano, e1 := strconv.Atoi(a)
	mes, e2 := strconv.Atoi(m)
	return ano, mes, e1 == nil && e2 == nil && mes >= 1 && mes <= 12 && ano >= 2000 && ano <= 2100
}

func (m *Modulo) montar(q *req) (*telaView, error) {
	ctx := q.r.Context()
	m.sincronizar(ctx)
	meses, err := m.b.Meses(ctx)
	if err != nil {
		return nil, err
	}
	v := &telaView{Q: strings.TrimSpace(q.r.FormValue("q")), S: q.r.FormValue("s"), PodeEditar: q.nivel >= store.Edicao,
		PodeReservar: q.nivel >= store.AcessoTotal, Situacoes: escoltas.Situacoes, Unidades: escoltas.Unidades}
	if !escoltas.Situacao(v.S).Valida() {
		v.S = ""
	}
	// Mês: o pedido; senão o atual (se tem escoltas); senão o último.
	ano, mes, ok := competencia(q.r.FormValue("c"))
	if !ok {
		agora := domain.Now()
		ano, mes = agora.Year(), int(agora.Month())
		tem := false
		for _, x := range meses {
			tem = tem || (x.Ano == ano && x.Mes == mes)
		}
		if !tem && len(meses) > 0 {
			ano, mes = meses[len(meses)-1].Ano, meses[len(meses)-1].Mes
		}
	}
	v.Comp = strconv.Itoa(ano) + "-" + pad2(mes)
	v.CompRotulo = strings.ToUpper(domain.MonthName(mes)) + "/" + strconv.Itoa(ano)
	for i := len(meses) - 1; i >= 0; i-- {
		x := meses[i]
		v.Meses = append(v.Meses, mesOpt{Valor: strconv.Itoa(x.Ano) + "-" + pad2(x.Mes), Rotulo: domain.MonthName(x.Mes) + "/" + strconv.Itoa(x.Ano),
			Qtd: x.Qtd, On: x.Ano == ano && x.Mes == mes})
	}
	es, err := m.b.DoMes(ctx, ano, mes)
	if err != nil {
		return nil, err
	}
	v.Total = len(es)
	v.Cards, v.ValorMes = cards(es, v.S)
	// Filtro de situação e busca (todos os termos).
	termos := strings.Fields(escoltas.ChaveBusca(v.Q))
	var visiveis []*escoltas.Escolta
	for _, e := range es {
		if v.S != "" && string(e.Situacao) != v.S {
			continue
		}
		b := e.Busca()
		bate := true
		for _, t := range termos {
			bate = bate && strings.Contains(b, t)
		}
		if bate {
			visiveis = append(visiveis, e)
		}
	}
	v.Linhas, err = m.linhas(q, visiveis)
	return v, err
}

func cards(es []*escoltas.Escolta, filtro string) ([]card, string) {
	n := map[escoltas.Situacao]int{}
	soma := 0.0
	for _, e := range es {
		n[e.Situacao]++
		if e.Valor != nil {
			soma += *e.Valor
		}
	}
	var out []card
	for _, s := range escoltas.Situacoes {
		nome := s.Nome()
		if s == escoltas.Finalizada || s == escoltas.Reservada || s == escoltas.Cancelada {
			nome += "s"
		}
		out = append(out, card{Sit: string(s), Nome: nome, Tom: s.Tom(), Icone: icones[s], N: n[s], On: filtro == string(s)})
	}
	return out, domain.FmtCurrency(soma)
}

// linhas: as escoltas com os documentos da viagem (do painel) e o que já
// foi entregue de cada um.
func (m *Modulo) linhas(q *req, es []*escoltas.Escolta) ([]linha, error) {
	ctx := q.r.Context()
	var viagens []string
	var ids []int64
	for _, e := range es {
		ids = append(ids, e.ID)
		if e.Viagem != "" {
			viagens = append(viagens, e.Viagem)
		}
	}
	docs, err := m.documentosDe(ctx, viagens)
	if err != nil {
		return nil, err
	}
	entregues, err := m.b.Entregues(ctx, ids)
	if err != nil {
		return nil, err
	}
	repetidos, err := m.b.SLCsRepetidos(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]linha, 0, len(es))
	for _, e := range es {
		l := linha{E: e, Campos: map[string]string{}, Pode: q.nivel >= store.Edicao}
		for _, c := range escoltas.Campos {
			l.Campos[c.Chave] = e.Texto(c.Chave)
		}
		if e.SLC != nil {
			l.Repetido = repetidos[*e.SLC] > 1
		}
		if e.Viagem != "" {
			ds := docs[domain.AeKey(e.Viagem)]
			l.SemLinhas = len(ds) == 0
			for _, d := range ds {
				dl := docLinha{docPainel: d}
				if en, ok := entregues[e.ID][d.Documento]; ok {
					dl.Entregue = true
					dl.Quando = domain.FmtDate(&en.Em) + " por " + en.Por
					l.Entregues++
				}
				l.Docs = append(l.Docs, dl)
			}
		}
		out = append(out, l)
	}
	return out, nil
}

func pad2(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

// ── Telas ──

func (m *Modulo) tela(q *req) {
	v, err := m.montar(q)
	if err != nil {
		m.falha(q, err)
		return
	}
	m.pagina(q, "escoltas", "Controle de Escoltas", v)
}

func (m *Modulo) tabela(q *req) {
	v, err := m.montar(q)
	if err != nil {
		m.falha(q, err)
		return
	}
	m.fragmento(q, "esc_tabela_resposta", v)
}

// item responde a uma gravação: a escolta (tbody) atualizada e os cards do
// mês (fora da posição). msg: aviso de erro (o campo volta ao valor gravado).
func (m *Modulo) item(q *req, id int64, msg string) {
	e, err := m.b.Escolta(q.r.Context(), id)
	if err != nil {
		m.falha(q, err)
		return
	}
	ls, err := m.linhas(q, []*escoltas.Escolta{e})
	if err != nil {
		m.falha(q, err)
		return
	}
	es, err := m.b.DoMes(q.r.Context(), e.Ano, e.Mes)
	if err != nil {
		m.falha(q, err)
		return
	}
	v := &telaView{S: q.r.FormValue("s"), Linhas: ls, PodeEditar: q.nivel >= store.Edicao, Situacoes: escoltas.Situacoes, Unidades: escoltas.Unidades}
	v.Cards, v.ValorMes = cards(es, v.S)
	if msg != "" {
		m.host.Avisos(q.w, map[string]any{"toast": web.Toast(msg, "danger")})
	}
	m.fragmento(q, "esc_item_resposta", v)
}

// gravou: erro de validação ou conflito volta a linha com o aviso.
func (m *Modulo) gravou(q *req, id int64, err error) {
	var e *escoltas.Erro
	switch {
	case err == nil:
		m.item(q, id, "")
	case errors.As(err, &e):
		m.item(q, id, e.Msg)
	default:
		m.falha(q, err)
	}
}

func (m *Modulo) campo(q *req) {
	id, ok := idDaRota(q)
	if !ok {
		m.falha(q, escoltas.ErrNaoEncontrada)
		return
	}
	_, err := m.b.GravarCampo(q.r.Context(), q.autor(), id, q.r.FormValue("campo"), q.r.FormValue("valor"), q.r.FormValue("orig"))
	m.gravou(q, id, err)
}

func (m *Modulo) situacao(q *req) {
	id, ok := idDaRota(q)
	if !ok {
		m.falha(q, escoltas.ErrNaoEncontrada)
		return
	}
	_, err := m.b.MudarSituacao(q.r.Context(), q.autor(), id, escoltas.Situacao(q.r.FormValue("situacao")), q.r.FormValue("orig"))
	m.gravou(q, id, err)
}

func (m *Modulo) entregue(q *req) {
	id, ok := idDaRota(q)
	if !ok {
		m.falha(q, escoltas.ErrNaoEncontrada)
		return
	}
	e, err := m.b.Escolta(q.r.Context(), id)
	if err != nil {
		m.falha(q, err)
		return
	}
	docs, err := m.documentosDe(q.r.Context(), []string{e.Viagem})
	if err != nil {
		m.falha(q, err)
		return
	}
	var lista []string
	for _, d := range docs[domain.AeKey(e.Viagem)] {
		lista = append(lista, d.Documento)
	}
	_, err = m.b.MarcarEntregue(q.r.Context(), q.autor(), id, q.r.FormValue("documento"), q.r.FormValue("entregue") == "1", lista)
	m.gravou(q, id, err)
}

func (m *Modulo) reservar(q *req) {
	ano, mes, ok := competencia(q.r.FormValue("c"))
	if !ok {
		agora := domain.Now()
		ano, mes = agora.Year(), int(agora.Month())
	}
	n, _ := strconv.Atoi(q.r.FormValue("n"))
	slcs, err := m.b.Reservar(q.r.Context(), q.autor(), ano, mes, n)
	var e *escoltas.Erro
	if errors.As(err, &e) {
		m.host.Avisos(q.w, map[string]any{"toast": web.Toast(e.Msg, "danger")})
		q.w.WriteHeader(204)
		return
	}
	if err != nil {
		m.falha(q, err)
		return
	}
	msg := "Nº SLC " + strconv.FormatInt(slcs[0], 10) + " reservado."
	if len(slcs) > 1 {
		msg = "Nº SLC " + strconv.FormatInt(slcs[0], 10) + " a " + strconv.FormatInt(slcs[len(slcs)-1], 10) + " reservados."
	}
	m.host.Avisos(q.w, map[string]any{"toast": web.Toast(msg, "success"), "esc-recarregar": true})
	q.w.WriteHeader(204)
}

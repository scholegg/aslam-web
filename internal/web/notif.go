package web

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"time"

	"aslam/internal/domain"
	"aslam/internal/store"
)

// ─────────────────────────────────────────────────────────────
//  NOTIFICAÇÕES: dois sinos com a lista acumulada dos últimos 5 dias, como
//  numa rede social; o número conta as que a pessoa ainda não viu (por
//  pessoa, gravado no servidor) e zera quando ela abre o sino.
//   - Painel (acesso total): cada consulta à OpenTech que incluiu ou
//     atualizou registros (ou em que a sincronização falhou); o clique abre
//     os registros daquela consulta (pela auditoria).
//   - Mapa de Entregas (item "Notificações de chegada"): cada nota que chegou
//     ao cliente; o clique destaca a viagem no mapa.
//  Os dois voltam a ser lidos no fim de cada consulta (tempo real).
// ─────────────────────────────────────────────────────────────

// diasNotificacao: por quanto tempo a notificação fica no sino.
const diasNotificacao = 5

// maxNotificacoes: as mais recentes que o sino mostra.
const maxNotificacoes = 100

type notifItem struct {
	ID      int64
	Nova    bool   // a pessoa ainda não tinha visto
	Quando  string // "31/10 13:03"
	Titulo  string
	Texto   string
	Erro    bool
	Abrir   string // painel: a janela dos registros
	AE, Doc string // mapa: a viagem a destacar
}

type notifView struct {
	DomID, URL, Vistas string // o sino, onde ele se relê e onde marca as vistas
	Rotulo, Vazio      string
	Itens              []notifItem
	NaoLidas           int
	Ultima             int64 // a mais recente da lista
}

func desdeNotificacoes() time.Time { return domain.Now().AddDate(0, 0, -diasNotificacao) }

// handleNotifConsulta: o sino do painel (vazio sem o rastreio ligado: some
// da tela).
func (s *Server) handleNotifConsulta(w http.ResponseWriter, r *http.Request) {
	if s.ras == nil {
		return
	}
	ctx := r.Context()
	cs, err := s.ras.NotificacoesPainel(ctx, desdeNotificacoes())
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	vista, err := s.st.UltimaVista(ctx, userOf(r).ID, store.CanalPainel)
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	v := &notifView{DomID: "notifConsulta", URL: "/painel/consulta", Vistas: "/painel/consulta/vistas",
		Rotulo: "Consultas à OpenTech", Vazio: "Nenhuma consulta incluiu ou atualizou registros nos últimos 5 dias."}
	for _, c := range cs[:min(len(cs), maxNotificacoes)] {
		it := notifItem{ID: c.ID, Nova: c.ID > vista, Quando: domain.FmtDate(&c.Em)}
		if c.Erro != "" {
			it.Erro, it.Titulo, it.Texto = true, "O painel não foi atualizado", c.Erro
		} else {
			it.Titulo = resumoConsulta(c.Novas, c.Alteradas)
			it.Texto, it.Abrir = "Consulta à OpenTech · clique para ver os registros", "/painel/consulta/"+strconv.FormatInt(c.ID, 10)
		}
		v.add(it)
	}
	s.fragment(w, r, "notif_sino", v)
}

func (v *notifView) add(it notifItem) {
	if it.Nova {
		v.NaoLidas++
	}
	if it.ID > v.Ultima {
		v.Ultima = it.ID
	}
	v.Itens = append(v.Itens, it)
}

// resumoConsulta: "3 registros novos incluídos", "1 registro atualizado" ou
// "2 registros novos · 5 atualizados".
func resumoConsulta(novas, alteradas int) string {
	switch {
	case novas > 0 && alteradas > 0:
		return qtd(novas, "registro novo", "registros novos") + " · " + qtd(alteradas, "atualizado", "atualizados")
	case novas > 0:
		return qtd(novas, "registro novo incluído", "registros novos incluídos")
	}
	return qtd(alteradas, "registro atualizado", "registros atualizados")
}

func qtd(n int, um, varios string) string {
	if n == 1 {
		return "1 " + um
	}
	return strconv.Itoa(n) + " " + varios
}

// handleNotifVistas: a pessoa abriu o sino; as notificações até "ate"
// deixam de contar.
func (s *Server) handleNotifVistas(canal string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ate, err := strconv.ParseInt(r.FormValue("ate"), 10, 64)
		if err != nil || ate < 0 {
			s.fail(w, r, &userMsg{"Notificação inválida."}, http.StatusBadRequest)
			return
		}
		if err := s.st.MarcarVistas(r.Context(), userOf(r).ID, canal, ate); err != nil {
			s.fail(w, r, err, http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// ── Os registros de uma consulta (o clique na notificação do painel) ──

type consultaLinha struct {
	T      *domain.Trip
	Comp   string // "2026-10": o mês do registro no painel
	Mes    string // "OUTUBRO/2026"
	Nova   bool
	Campos string // o que mudou ("Situação, Chegada no Cliente")
}

type consultaView struct {
	Quando, Resumo string
	Linhas         []consultaLinha
}

func (s *Server) handleConsultaRegistros(w http.ResponseWriter, r *http.Request) {
	if s.ras == nil {
		s.fail(w, r, &userMsg{"O rastreio não está ligado neste servidor."}, http.StatusNotFound)
		return
	}
	ctx := r.Context()
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	c, err := s.ras.ConsultaDoPainel(ctx, id)
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	if c == nil {
		s.fail(w, r, &userMsg{"Consulta não encontrada."}, http.StatusNotFound)
		return
	}
	v, err := s.montarConsulta(ctx, c.Inicio, c.Em)
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	v.Quando = domain.FmtDate(&c.Em)
	v.Resumo = resumoConsulta(c.Novas, c.Alteradas)
	s.fragment(w, r, "modal_consulta", v)
}

// montarConsulta: os registros que a sincronização gravou entre desde e ate,
// pela auditoria (novo: o registro foi criado; senão, as colunas mudadas).
func (s *Server) montarConsulta(ctx context.Context, desde, ate time.Time) (*consultaView, error) {
	es, err := s.st.AlteracoesDaSincronia(ctx, desde, ate)
	if err != nil {
		return nil, err
	}
	type acum struct {
		nova   bool
		campos []string
		visto  map[string]bool
	}
	por := map[int64]*acum{}
	var ids []int64
	for _, e := range es {
		a := por[e.ViagemID]
		if a == nil {
			a = &acum{visto: map[string]bool{}}
			por[e.ViagemID] = a
			ids = append(ids, e.ViagemID)
		}
		if e.Detalhe == "documento criado" {
			a.nova = true
		}
		if e.Campo != "" && !a.visto[e.Campo] {
			a.visto[e.Campo] = true
			a.campos = append(a.campos, domain.RotuloCampo(e.Campo))
		}
	}
	trips, err := s.st.TripsPorID(ctx, ids)
	if err != nil {
		return nil, err
	}
	v := &consultaView{}
	for _, id := range ids {
		t := trips[id]
		if t == nil {
			continue // excluído depois
		}
		a := por[id]
		l := consultaLinha{T: t, Comp: fmt.Sprintf("%04d-%02d", t.Ano, t.Mes), Mes: store.Comp{Ano: t.Ano, Mes: t.Mes}.Label(), Nova: a.nova}
		if !a.nova {
			l.Campos = joinComVirgula(a.campos)
		}
		v.Linhas = append(v.Linhas, l)
	}
	sort.SliceStable(v.Linhas, func(i, j int) bool {
		if v.Linhas[i].Nova != v.Linhas[j].Nova {
			return v.Linhas[i].Nova
		}
		return v.Linhas[i].T.AutEmbarque < v.Linhas[j].T.AutEmbarque
	})
	return v, nil
}

func joinComVirgula(xs []string) string {
	out := ""
	for i, x := range xs {
		if i > 0 {
			out += ", "
		}
		out += x
	}
	return out
}

// ── Chegadas ao cliente (o sino do Mapa de Entregas) ──

// handleNotifChegadas: o sino de chegadas do mapa, só com o item
// "Notificações de chegada" e só dos mercados que a pessoa vê.
func (s *Server) handleNotifChegadas(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	if !u.Pode("mapa_chegadas", store.Visualizacao) {
		s.fail(w, r, &userMsg{"Sem acesso às notificações de chegada."}, http.StatusForbidden)
		return
	}
	ctx := r.Context()
	cs, err := s.st.Chegadas(ctx, desdeNotificacoes())
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	ids := make([]int64, 0, len(cs))
	for _, c := range cs {
		ids = append(ids, c.ViagemID)
	}
	trips, err := s.st.TripsPorID(ctx, ids)
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	vista, err := s.st.UltimaVista(ctx, u.ID, store.CanalChegadas)
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	mi, me := u.Pode("mapa_mi", store.Visualizacao), u.Pode("mapa_me", store.Visualizacao)
	v := &notifView{DomID: "notifChegadas", URL: "/mapa/chegadas", Vistas: "/mapa/chegadas/vistas",
		Rotulo: "Chegadas ao cliente", Vazio: "Nenhuma nota chegou ao cliente nos últimos 5 dias."}
	for _, c := range cs {
		t := trips[c.ViagemID]
		if t == nil {
			continue
		}
		if ext := domain.IsMercadoExterno(t); (mi && !me && ext) || (me && !mi && !ext) {
			continue // mercado que a pessoa não vê no mapa
		}
		local := t.CidadeDestinatario
		if t.EstadoDestinatario != "" {
			local += "/" + t.EstadoDestinatario
		}
		it := notifItem{ID: c.ID, Nova: c.ID > vista, Quando: domain.FmtDate(t.ChegadaCliente), AE: domain.AeKey(t.AutEmbarque), Doc: t.Documento,
			Titulo: "Nota " + orDashStr(t.Documento) + " chegou ao cliente",
			Texto:  orDashStr(t.Destinatario) + " · " + orDashStr(local) + " · AE " + orDashStr(t.AutEmbarque)}
		v.add(it)
		if len(v.Itens) == maxNotificacoes {
			break
		}
	}
	s.fragment(w, r, "notif_sino", v)
}

// semChegadas: só com o item "Notificações de chegada".
func (s *Server) semChegadas(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !userOf(r).Pode("mapa_chegadas", store.Visualizacao) {
			s.fail(w, r, &userMsg{"Sem acesso às notificações de chegada."}, http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

func orDashStr(s string) string {
	if s == "" || s == "/" {
		return "—"
	}
	return s
}

package web

import (
	"net/http"

	"aslam/internal/domain"
)

// ─────────────────────────────────────────────────────────────
//  NOTIFICAÇÃO DA CONSULTA NO PAINEL: o sino no cabeçalho do painel, só
//  para quem tem acesso total, com quantos registros a última consulta à
//  OpenTech incluiu e atualizou. Volta a ser lido no fim de cada consulta
//  (evento de tempo real "consulta"); o número no sino some depois que a
//  pessoa abre (por navegador).
// ─────────────────────────────────────────────────────────────

type notifConsultaView struct {
	Tem                     bool // já houve consulta que sincronizou o painel
	ID                      int64
	Em                      string // "31/10 05:00"
	Novas, Alteradas, Total int
	Erro                    string // a sincronização do painel falhou
}

// handleNotifConsulta: o sino (vazio sem o rastreio ligado: some da tela).
func (s *Server) handleNotifConsulta(w http.ResponseWriter, r *http.Request) {
	if s.ras == nil {
		return
	}
	p, err := s.ras.UltimoPainel(r.Context())
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	v := &notifConsultaView{}
	if p != nil {
		v = &notifConsultaView{Tem: true, ID: p.ID, Em: domain.FmtDate(&p.Em), Novas: p.Novas, Alteradas: p.Alteradas, Erro: p.Erro}
		if p.Erro == "" {
			v.Total = p.Novas + p.Alteradas
		}
	}
	s.fragment(w, r, "painel_consulta", v)
}

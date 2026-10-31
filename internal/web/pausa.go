package web

import (
	"context"
	"net/http"

	"aslam/internal/domain"
	"aslam/internal/rastreio"
	"aslam/internal/store"
)

// ─────────────────────────────────────────────────────────────
//  PAUSA DAS CONSULTAS À OPENTECH: o seletor (como o de voltagem de um
//  aparelho) em Administração → Dados completos e Dados Fiscais. Pausado,
//  nenhuma consulta agendada roda, mesmo no horário dela; ao voltar, a que
//  ficou pendente roda na hora. Só os administradores do sistema mudam;
//  quem abre as telas vê o estado.
// ─────────────────────────────────────────────────────────────

// ControlePausa: o coletor do rastreio.
type ControlePausa interface {
	Pausa(ctx context.Context) (rastreio.Pausa, error)
	Pausar(ctx context.Context, por string) error
	Retomar(ctx context.Context) (bool, error)
}

// UsarPausa liga o seletor ao coletor (sem ele, a consulta está desligada).
func (s *Server) UsarPausa(p ControlePausa) { s.pausa = p }

// AcaoPausa: a ação da auditoria de cada mudança do seletor.
const AcaoPausa = "pausa_opentech"

type pausaView struct {
	Ligada     bool // consulta à OpenTech ligada neste servidor
	Pausada    bool
	Desde, Por string
	Pendente   bool
	PodeMudar  bool
	Aviso      string // o resultado da mudança
}

func (s *Server) montarPausa(ctx context.Context, u *store.User) (*pausaView, error) {
	v := &pausaView{Ligada: s.pausa != nil, PodeMudar: u.IsAdmin()}
	if s.pausa == nil {
		return v, nil
	}
	p, err := s.pausa.Pausa(ctx)
	if err != nil {
		return nil, err
	}
	v.Pausada, v.Por, v.Pendente = p.Pausada, p.Por, p.Pendente
	if p.Pausada {
		v.Desde = domain.FmtDate(&p.Desde)
	}
	return v, nil
}

// vePausa: quem abre Dados completos ou Dados Fiscais vê o seletor.
func vePausa(u *store.User) bool {
	return u.Pode("admin_dados", store.Visualizacao) || u.Pode("admin_fiscais", store.Visualizacao)
}

func (s *Server) handlePausa(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	if !vePausa(u) {
		s.fail(w, r, &userMsg{"Sem acesso a esta tela."}, http.StatusForbidden)
		return
	}
	v, err := s.montarPausa(r.Context(), u)
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	s.fragment(w, r, "pausa_opentech", v)
}

func (s *Server) handlePausaSalvar(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	if !vePausa(u) || !u.IsAdmin() {
		s.fail(w, r, &userMsg{"Só os administradores do sistema pausam as consultas à OpenTech."}, http.StatusForbidden)
		return
	}
	if s.pausa == nil {
		s.fail(w, r, &userMsg{"A consulta à OpenTech não está ligada neste servidor."}, http.StatusConflict)
		return
	}
	ctx := r.Context()
	aviso, detalhe := "", ""
	if r.FormValue("pausar") == "1" {
		if err := s.pausa.Pausar(ctx, u.Nome); err != nil {
			s.fail(w, r, err, http.StatusInternalServerError)
			return
		}
		detalhe = "Consultas à OpenTech pausadas"
	} else {
		pendente, err := s.pausa.Retomar(ctx)
		if err != nil {
			s.fail(w, r, err, http.StatusInternalServerError)
			return
		}
		aviso, detalhe = "Consultas retomadas.", "Consultas à OpenTech retomadas"
		if pendente {
			aviso, detalhe = "Consultas retomadas: a consulta pendente começou agora.", detalhe+" (a pendente rodou na hora)"
		}
	}
	if err := s.st.Write(ctx, actorOf(r), func(tx *store.Tx) error {
		return tx.Audit(store.AuditEntry{Acao: AcaoPausa, Detalhe: detalhe})
	}); err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	v, err := s.montarPausa(ctx, u)
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	v.Aviso = aviso
	s.fragment(w, r, "pausa_opentech", v)
}

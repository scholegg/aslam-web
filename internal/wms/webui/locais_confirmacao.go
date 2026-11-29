package webui

import (
	"net/http"
	"strconv"

	"aslam/internal/wms"
	"aslam/internal/wms/banco"
)

// ─────────────────────────────────────────────────────────────
//  CONFIRMAÇÃO DOS LOCAIS (29/11/2026): quem abre a carga só indica as
//  unidades adicionais; a parte de cada uma fica pendente até os usuários
//  daquela unidade (que editam o Romaneio) preencherem os dados de
//  carregamento (romaneio, pedidos, pesos e observação) e confirmarem.
// ─────────────────────────────────────────────────────────────

// ConfirmarTela: a janela de confirmação da parte de um local.
type ConfirmarTela struct {
	C *wms.Carga
	L wms.Local
}

// localPendente lê a carga e o local (seq) para a confirmação, conferindo
// se ele está pendente e se o perfil o confirma.
func (m *Modulo) localPendente(q *req) (*wms.Carga, wms.Local, bool) {
	id, ok := idDe(q)
	if !ok {
		m.falha(q, banco.ErrNaoEncontrado)
		return nil, wms.Local{}, false
	}
	ctx := q.r.Context()
	c, err := m.svc.B.Carga(ctx, id)
	if err != nil {
		m.falha(q, err)
		return nil, wms.Local{}, false
	}
	locais, err := m.svc.B.LocaisDe(ctx, []int64{id})
	if err != nil {
		m.falha(q, err)
		return nil, wms.Local{}, false
	}
	seq, _ := strconv.Atoi(q.r.PathValue("seq"))
	for _, l := range locais[id] {
		if l.Seq != seq {
			continue
		}
		if !l.Pendente() {
			m.falha(q, wms.Errof("A parte de %s já foi confirmada por %s em %s.", l.Unidade, l.ConfirmadoPor, l.ConfirmadoEm.Format("02/01 15:04")))
			return nil, wms.Local{}, false
		}
		rg, err := m.svc.Regras(ctx, q.p)
		if err != nil {
			m.falha(q, err)
			return nil, wms.Local{}, false
		}
		if d := rg.PodeConfirmarLocal(c, l); !d.Pode {
			m.falha(q, &wms.Erro{Msg: d.Motivo})
			return nil, wms.Local{}, false
		}
		return c, l, true
	}
	m.falha(q, &wms.Erro{Msg: "Local de carregamento não encontrado: reabra a carga."})
	return nil, wms.Local{}, false
}

// localConfirmarForm: GET /wms/cargas/{id}/locais/{seq}/confirmar.
func (m *Modulo) localConfirmarForm(q *req) {
	c, l, ok := m.localPendente(q)
	if !ok {
		return
	}
	m.fragmento(q, "wms_local_confirmar", ConfirmarTela{C: c, L: l})
}

// localConfirmar: POST /wms/cargas/{id}/locais/{seq}/confirmar, com os dados
// de carregamento da parte da unidade e o local como a janela viu (orig_).
func (m *Modulo) localConfirmar(q *req) {
	id, ok := idDe(q)
	if !ok {
		m.falha(q, banco.ErrNaoEncontrado)
		return
	}
	q.r.Body = http.MaxBytesReader(q.w, q.r.Body, 64<<10)
	if err := q.r.ParseForm(); err != nil {
		m.falha(q, err)
		return
	}
	seq, _ := strconv.Atoi(q.r.PathValue("seq"))
	dados := localDoForm(q, "")
	dados.Obs = q.r.PostForm.Get("obs")
	_, ls, err := m.svc.ConfirmarLocal(q.r.Context(), q.quem(), id, seq, dados, localDoForm(q, "orig_"))
	if err != nil {
		m.falha(q, err)
		return
	}
	unidade := ""
	for _, l := range ls {
		if l.Seq == seq {
			unidade = l.Unidade
		}
	}
	q.w.Header().Set("HX-Reswap", "none")
	m.aviso(q, "Parte de "+unidade+" confirmada na carga "+strconv.FormatInt(id, 10)+".", "success",
		map[string]any{"modal-fechar": "wmsLocalConfirmar", "wms-carga": id, "wms-resumo": true})
	q.w.WriteHeader(http.StatusOK)
}

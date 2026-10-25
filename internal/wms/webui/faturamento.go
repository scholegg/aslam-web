package webui

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"aslam/internal/domain"
	aslamops "aslam/internal/ops"
	"aslam/internal/web"
	"aslam/internal/wms"
	"aslam/internal/wms/banco"
)

// ─────────────────────────────────────────────────────────────
//  FATURAMENTO COM AS NOTAS FISCAIS: o relógio do Faturamento (coluna P)
//  pede as DANFEs da carga. Com ao menos uma nota lida, o horário é
//  carimbado; as notas vão para o painel (autorização, peso e pedido) e a
//  descarga de cada uma é calculada pelo Aslam (web.Host). A resposta é a
//  tabela CALCULO DESCARGA, para copiar.
// ─────────────────────────────────────────────────────────────

const campoFaturamento = "h_faturamento"

// LinhaDescarga: uma nota na tabela, já formatada.
type LinhaDescarga struct {
	Numero, Peso, Ton, Valor string
	Aviso                    string // sem valor: o porquê
	SemTon                   bool
	NoPainel                 bool
}

// TabelaDescarga: a janela CALCULO DESCARGA.
type TabelaDescarga struct {
	CargaID               int64
	AE, Hora, Sub         string
	Linhas                []LinhaDescarga
	TotalPeso, TotalValor string
	SemTon                bool
	MsgSemTon             string
	ForaDoPainel          string // "90795, 90796"
	Ilegiveis             int
}

func montarTabelaDescarga(c *wms.Carga, f *aslamops.Faturamento) TabelaDescarga {
	t := TabelaDescarga{CargaID: c.ID, AE: strings.TrimSpace(c.V["numero_ae"]), MsgSemTon: aslamops.MsgSemTon,
		TotalPeso: domain.FormatNumberBR(f.TotalPeso, 2), TotalValor: "R$ " + domain.FormatNumberBR(f.TotalValor, 2),
		SemTon: len(f.SemTon) > 0, ForaDoPainel: strings.Join(f.ForaDoPainel, ", "), Ilegiveis: f.ArquivosIlegiveis}
	if h := c.Hora(campoFaturamento); h != nil {
		t.Hora = h.Format("15:04")
	}
	t.Sub = fmt.Sprintf("Carga %d", c.ID)
	if t.AE != "" {
		t.Sub += " · AE " + t.AE
	}
	t.Sub += " · Faturamento registrado às " + t.Hora
	for _, n := range f.Notas {
		l := LinhaDescarga{Numero: n.Numero, SemTon: n.SemTon, NoPainel: n.NoPainel}
		if n.Peso != nil {
			l.Peso = domain.FormatNumberBR(*n.Peso, 2)
		}
		if n.Ton != nil {
			l.Ton = domain.FormatNumberBR(*n.Ton, 3)
		}
		switch {
		case n.Valor != nil:
			l.Valor = "R$ " + domain.FormatNumberBR(*n.Valor, 2)
		case n.SemTon:
			l.Aviso = aslamops.MsgSemTon
		case n.Fora != "":
			l.Aviso = "Não se aplica: " + n.Fora + "."
		default:
			l.Aviso = "Sem o peso bruto na DANFE."
		}
		t.Linhas = append(t.Linhas, l)
	}
	return t
}

// faturamento: POST /wms/faturamento?carga=ID com as DANFEs (campo
// "arquivos"). Só para quem pode carimbar o Faturamento da carga, ainda
// vazio.
func (m *Modulo) faturamento(q *req) {
	id, err := strconv.ParseInt(q.r.URL.Query().Get("carga"), 10, 64)
	if err != nil || id <= 0 {
		m.falha(q, banco.ErrNaoEncontrado)
		return
	}
	ctx := q.r.Context()
	c, err := m.svc.B.Carga(ctx, id)
	if err != nil {
		m.falha(q, err)
		return
	}
	rg, err := m.svc.Regras(ctx, q.p)
	if err != nil {
		m.falha(q, err)
		return
	}
	if !c.Vazio(campoFaturamento) {
		m.falha(q, wms.Errof("O Faturamento da carga %d já foi registrado.", id))
		return
	}
	if d := rg.Campo(c, campoFaturamento); !d.Pode || !d.Carimbo {
		motivo := d.Motivo
		if motivo == "" {
			motivo = "Você não pode registrar o Faturamento desta carga."
		}
		m.falha(q, &wms.Erro{Msg: motivo})
		return
	}
	f, err := m.host.ImportarNotasFaturamento(q.w, q.r, strings.TrimSpace(c.V["numero_ae"]))
	if err != nil {
		m.host.Falha(q.w, q.r, err, http.StatusUnprocessableEntity)
		return
	}
	c, err = m.svc.Apontar(ctx, q.quem(), id, campoFaturamento)
	if err != nil {
		// As notas já estão no painel: só o horário ficou de fora.
		msg := "o horário não pôde ser gravado."
		var e *wms.Erro
		if errors.As(err, &e) {
			msg = e.Msg
		}
		m.host.Falha(q.w, q.r, web.MsgUsuario("As notas fiscais foram importadas, mas o Faturamento não foi registrado: "+msg), http.StatusUnprocessableEntity)
		return
	}
	c = m.concluirSeCompleta(ctx, q.quem().Autor(), c)
	t := montarTabelaDescarga(c, f)
	msg := fmt.Sprintf("Faturamento registrado às %s · %d nota(s) fiscal(is) importada(s).", t.Hora, len(f.Notas))
	tipo := "success"
	if t.SemTon {
		msg += " " + aslamops.MsgSemTon
		tipo = "warning"
	}
	m.aviso(q, msg, tipo, map[string]any{"wms-recarregar": true, "modal-fechar": "wmsCarga"})
	m.fragmento(q, "wms_descarga", t)
}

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

// LinhaDescarga: uma nota com valor de descarga na tabela, já formatada
// (o valor sem o "R$", que a tabela põe à esquerda da célula).
type LinhaDescarga struct {
	Numero, Peso, Ton, Valor string
	NoPainel                 bool
}

// TabelaDescarga: a janela CALCULO DESCARGA (ou a espera pelo cadastro).
type TabelaDescarga struct {
	CargaID               int64
	AE, Hora, Sub         string
	Linhas                []LinhaDescarga
	TotalPeso, TotalValor string
	SemValor              bool     // algum cliente com R$/t 0
	MsgSemValor           string   // "Sem Valor de Descarga!"
	Espera                []string // esperando o cadastro: os CNPJs
	ForaDoPainel          string   // das linhas: "90795, 90796"
	Ilegiveis             int
}

// montarTabelaDescarga: só as notas com valor de descarga viram linha; a
// de exportação, a que não é venda, a venda com remessa e a do cliente com
// R$/t 0 ficam de fora (o 0 vira o aviso "Sem Valor de Descarga!").
func montarTabelaDescarga(c *wms.Carga, f *aslamops.Faturamento) TabelaDescarga {
	t := TabelaDescarga{CargaID: c.ID, AE: strings.TrimSpace(c.V["numero_ae"]), MsgSemValor: aslamops.MsgSemValor,
		TotalPeso: domain.FormatNumberBR(f.TotalPeso, 2), TotalValor: "R$ " + domain.FormatNumberBR(f.TotalValor, 2),
		SemValor: len(f.Zerados) > 0, Ilegiveis: f.ArquivosIlegiveis}
	for _, cnpj := range f.SemTon {
		t.Espera = append(t.Espera, domain.FmtCNPJ(cnpj))
	}
	t.Sub = fmt.Sprintf("Carga %d", c.ID)
	if t.AE != "" {
		t.Sub += " · AE " + t.AE
	}
	if h := c.Hora(campoFaturamento); h != nil {
		t.Hora = h.Format("15:04")
		t.Sub += " · Faturamento registrado às " + t.Hora
	}
	var fora []string
	for _, n := range f.Notas {
		if !n.ComDescarga() {
			continue
		}
		l := LinhaDescarga{Numero: n.Numero, Valor: domain.FormatNumberBR(*n.Valor, 2), NoPainel: n.NoPainel}
		if n.Peso != nil {
			l.Peso = domain.FormatNumberBR(*n.Peso, 2)
		}
		if n.Ton != nil {
			l.Ton = domain.FormatNumberBR(*n.Ton, 3)
		}
		if !n.NoPainel {
			fora = append(fora, n.Numero)
		}
		t.Linhas = append(t.Linhas, l)
	}
	t.ForaDoPainel = strings.Join(fora, ", ")
	return t
}

// responderDescarga: a tabela, ou, com cliente sem R$/t, a espera pelo
// cadastro (a janela consulta sozinha até o administrador cadastrar).
func (m *Modulo) responderDescarga(q *req, t TabelaDescarga, extra map[string]any, msg string) {
	tipo := "success"
	switch {
	case len(t.Espera) > 0:
		msg = strings.TrimSpace(msg + " Aguardando o cadastro do Valor de Descarga.")
		tipo = "warning"
	case t.SemValor:
		msg = strings.TrimSpace(msg + " " + t.MsgSemValor)
		tipo = "warning"
	}
	if msg != "" {
		m.aviso(q, msg, tipo, extra)
	}
	if len(t.Espera) > 0 {
		m.fragmento(q, "wms_descarga_espera", t)
		return
	}
	m.fragmento(q, "wms_descarga", t)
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
	f, err := m.host.ImportarNotasFaturamento(q.w, q.r, strings.TrimSpace(c.V["numero_ae"]), id)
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
	if len(f.VendasAOrdem) > 0 {
		msg += " NF " + strings.Join(f.VendasAOrdem, ", ") + ": venda à ordem (CFOP 6118), não registrada; vale a remessa (6923)."
	}
	m.responderDescarga(q, t, map[string]any{"wms-recarregar": true, "modal-fechar": "wmsCarga"}, msg)
}

// faturamentoResultado: GET /wms/faturamento/resultado?carga=ID, o
// resultado do Faturamento da carga como está agora: só as notas
// importadas com o registro atual do horário. espera=1 é a consulta da
// janela de espera: enquanto o cadastro não chega, nada muda na tela.
func (m *Modulo) faturamentoResultado(q *req) {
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
	var f *aslamops.Faturamento
	if !c.Vazio(campoFaturamento) {
		if f, err = m.host.FaturamentoDaCarga(ctx, id); err != nil {
			m.host.Falha(q.w, q.r, err, http.StatusInternalServerError)
			return
		}
	}
	if f == nil {
		msg := fmt.Sprintf("Nenhuma nota fiscal foi importada no Faturamento da carga %d.", id)
		if c.Vazio(campoFaturamento) {
			msg = fmt.Sprintf("O Faturamento da carga %d não está registrado.", id)
		}
		if q.r.URL.Query().Get("espera") == "1" {
			// O Faturamento foi apagado durante a espera: a janela fecha.
			q.w.Header().Set("HX-Reswap", "none")
			m.aviso(q, msg+" O cálculo da descarga foi cancelado.", "warning", map[string]any{"modal-fechar": "wmsDescarga"})
			q.w.WriteHeader(http.StatusOK)
			return
		}
		m.falha(q, &wms.Erro{Msg: msg})
		return
	}
	if q.r.URL.Query().Get("espera") == "1" && f.Esperando() {
		q.w.Header().Set("HX-Reswap", "none")
		q.w.WriteHeader(http.StatusOK)
		return
	}
	msg := ""
	if q.r.URL.Query().Get("espera") == "1" {
		msg = "Valor de Descarga cadastrado: cálculo da descarga pronto."
	}
	m.responderDescarga(q, montarTabelaDescarga(c, f), nil, msg)
}

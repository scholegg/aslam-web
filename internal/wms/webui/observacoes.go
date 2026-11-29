package webui

import (
	"net/http"
	"strconv"
	"strings"

	"aslam/internal/wms"
	"aslam/internal/wms/banco"
	"aslam/internal/wms/ops"
)

// ─────────────────────────────────────────────────────────────
//  OBSERVAÇÕES POR FILIAL (26/11/2026): comentários da unidade inicial e
//  de cada local de carregamento, gravados um a um (quem e quando), nunca
//  sobrescritos. A linha mostra a mais recente e um balão com todas; com o
//  filtro na unidade de um local complementar, só as daquela filial.
// ─────────────────────────────────────────────────────────────

// GrupoObs: as observações de uma filial da carga, da mais nova à mais antiga.
type GrupoObs struct {
	Unidade string
	Rotulo  string // "Sinop - MT · início", "Matupá - MT · local 2"
	Itens   []wms.Observacao
	Pode    bool // grava uma nova nesta filial
}

// ObsTela: as observações de uma carga, como a linha e o painel mostram.
type ObsTela struct {
	Grupos  []GrupoObs
	Total   int
	Ultima  *wms.Observacao
	Unidade string // a filial em que a linha grava a nova
	Pode    bool
}

// montarObs agrupa as observações por filial: a unidade inicial, os locais
// complementares e, por último, as de unidade que não carrega mais nesta
// carga (local removido ou trocado). parte: só a filial do local. Cada
// unidade vê e escreve só as suas (29/11/2026): com unidade no cadastro (e
// não administrador), só o grupo dela.
func montarObs(c *wms.Carga, ls []wms.Local, todas []wms.Observacao, parte *wms.Local, rg *ops.Regras) ObsTela {
	ini := c.V["unidade"]
	vis := rg.UnidadeObservacoes()
	pode := func(unidade string, d ops.Decisao) bool { return d.Pode && rg.ObservacaoDeOutraUnidade(unidade) == "" }
	grupos := []GrupoObs{{Unidade: ini, Rotulo: ini + " · início", Pode: pode(ini, rg.Campo(c, wms.CampoObservacoes))}}
	dl := rg.PodeLocais(c)
	for _, l := range ls {
		grupos = append(grupos, GrupoObs{Unidade: l.Unidade, Rotulo: l.Unidade + " · local " + strconv.Itoa(l.Seq), Pode: pode(l.Unidade, dl)})
	}
	idx := func(u string) int {
		for i, g := range grupos {
			if strings.EqualFold(g.Unidade, u) {
				return i
			}
		}
		return -1
	}
	for i := len(todas) - 1; i >= 0; i-- { // da mais nova para a mais antiga
		o := todas[i]
		k := idx(o.Unidade)
		if k < 0 {
			grupos = append(grupos, GrupoObs{Unidade: o.Unidade, Rotulo: o.Unidade + " · fora dos locais atuais"})
			k = len(grupos) - 1
		}
		grupos[k].Itens = append(grupos[k].Itens, o)
	}
	t := ObsTela{Unidade: ini, Pode: grupos[0].Pode}
	so := ""
	switch {
	case vis != "":
		so = vis // a unidade de quem vê (mesmo em Todas e no painel)
	case parte != nil:
		so = parte.Unidade // no filtro de um local, só a parte dele
	}
	if so != "" {
		t.Unidade, t.Pode = "", false
		var ficam []GrupoObs
		if k := idx(so); k >= 0 && (parte == nil || strings.EqualFold(parte.Unidade, so)) {
			ficam = grupos[k : k+1]
			t.Unidade, t.Pode = ficam[0].Unidade, ficam[0].Pode
		}
		grupos = ficam
	}
	for i := range grupos {
		t.Total += len(grupos[i].Itens)
		if len(grupos[i].Itens) > 0 && (t.Ultima == nil || grupos[i].Itens[0].ID > t.Ultima.ID) {
			t.Ultima = &grupos[i].Itens[0]
		}
	}
	t.Grupos = grupos
	return t
}

// observacaoSalvar: POST /wms/cargas/{id}/observacoes, uma observação nova
// de uma filial (unidade; vazia: a inicial). origem=linha devolve a linha;
// senão, o painel da carga.
func (m *Modulo) observacaoSalvar(q *req) {
	id, ok := idDe(q)
	if !ok {
		m.falha(q, banco.ErrNaoEncontrado)
		return
	}
	q.r.Body = http.MaxBytesReader(q.w, q.r.Body, 16<<10)
	if err := q.r.ParseForm(); err != nil {
		m.falha(q, err)
		return
	}
	unidade := q.r.PostForm.Get("unidade")
	c, err := m.svc.Comentar(q.r.Context(), q.quem(), id, unidade, q.r.PostForm.Get("texto"))
	if err != nil {
		m.falha(q, err)
		return
	}
	if unidade == "" {
		unidade = c.V["unidade"]
	}
	msg := "Observação gravada · carga " + strconv.FormatInt(id, 10) + " · " + unidade + "."
	if q.r.PostForm.Get("origem") == "linha" {
		m.aviso(q, msg, "success", nil)
		m.linha(q, c)
		return
	}
	d, err := m.montarDetalhe(q, id)
	if err != nil {
		m.falha(q, err)
		return
	}
	m.aviso(q, msg, "success", map[string]any{"wms-recarregar": true})
	m.fragmento(q, "wms_detalhe", d)
}

// semObservacoesDeOutras: o histórico da carga sem as linhas de observação
// de outras unidades (cada unidade vê só as suas). A linha "Observações"
// sem unidade é do campo de antes da migração 010: da unidade inicial.
func semObservacoesDeOutras(ls []banco.LinhaLog, inicial, unidade string) []banco.LinhaLog {
	cp, _ := wms.CampoPorChave(wms.CampoObservacoes)
	out := ls[:0:0]
	for _, l := range ls {
		if l.Coluna == cp.Coluna && strings.HasPrefix(l.Campo, cp.Rotulo) {
			de := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(l.Campo, cp.Rotulo), " · "))
			if de == "" {
				de = inicial
			}
			if !strings.EqualFold(de, unidade) {
				continue
			}
		}
		out = append(out, l)
	}
	return out
}

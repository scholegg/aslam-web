package webui

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"aslam/internal/domain"
	aslamops "aslam/internal/ops"
	"aslam/internal/store"
	"aslam/internal/web"
	"aslam/internal/wms"
	"aslam/internal/wms/banco"
)

// ─────────────────────────────────────────────────────────────
//  NOTAS DA AE: as colunas X (Nota Fiscal) e Y (Número CTe) vêm do banco
//  fiscal do Aslam, pelas linhas do painel com a mesma AE da carga
//  (Número AE). O CTe do frete de cada nota é digitado na janela de CTe,
//  por quem o administrador habilitou.
// ─────────────────────────────────────────────────────────────

// NotasAE: as notas da AE de uma carga.
type NotasAE struct {
	AE      string
	Notas   []store.NotaDaLinha
	ComCTe  int
	Resumo  string // "88607, 88608 +2"
	Lista   string // todas (dica)
	CTes    string // CTes digitados (dica)
	PodeCTe bool   // o usuário pode abrir a janela de CTe
	SemAE   bool
}

// maxNotasResumo: notas mostradas na célula antes do "+N".
const maxNotasResumo = 2

func montarNotas(c *wms.Carga, porAE map[string][]store.NotaDaLinha, p *wms.Perfil) NotasAE {
	n := NotasAE{AE: strings.TrimSpace(c.V["numero_ae"])}
	if n.AE == "" {
		n.SemAE = true
		return n
	}
	n.Notas = porAE[domain.AeKey(n.AE)]
	n.PodeCTe = p.PodeInserirCTe() && len(n.Notas) > 0
	var nums, ctes []string
	for _, x := range n.Notas {
		nums = append(nums, x.Numero)
		if x.CteFrete != "" {
			n.ComCTe++
			ctes = append(ctes, x.Numero+": "+x.CteFrete)
		}
	}
	n.Lista = strings.Join(nums, ", ")
	n.CTes = strings.Join(ctes, " · ")
	if len(nums) > maxNotasResumo {
		n.Resumo = strings.Join(nums[:maxNotasResumo], ", ") + " +" + strconv.Itoa(len(nums)-maxNotasResumo)
	} else {
		n.Resumo = n.Lista
	}
	return n
}

// notasDasCargas: as notas das AEs das cargas, numa consulta só. Uma falha
// no banco fiscal não derruba a tela do WMS: as colunas ficam vazias.
func (m *Modulo) notasDasCargas(ctx context.Context, cargas []*wms.Carga) map[string][]store.NotaDaLinha {
	var aes []string
	for _, c := range cargas {
		if ae := strings.TrimSpace(c.V["numero_ae"]); ae != "" {
			aes = append(aes, ae)
		}
	}
	if len(aes) == 0 {
		return nil
	}
	ns, err := m.aslam.NotasDasAEs(ctx, aes)
	if err != nil {
		m.host.Logf("WMS: notas das AEs: %v", err)
		return nil
	}
	return ns
}

// TelaCTe: a janela de CTe do frete de uma carga.
type TelaCTe struct {
	C     *wms.Carga
	N     NotasAE
	Linha bool // aberta pela tabela (a resposta troca a linha)
}

func (m *Modulo) cargaComNotas(q *req) (*wms.Carga, NotasAE, error) {
	id, ok := idDe(q)
	if !ok {
		return nil, NotasAE{}, banco.ErrNaoEncontrado
	}
	// Modo manutenção: somente leitura para todos menos o ADMIN, como os campos.
	rg, err := m.svc.Regras(q.r.Context(), q.p)
	if err != nil {
		return nil, NotasAE{}, err
	}
	if rg.EmManutencao() {
		return nil, NotasAE{}, wms.Errof("Modo manutenção ativo: somente leitura até o administrador liberar.")
	}
	c, err := m.svc.B.Carga(q.r.Context(), id)
	if err != nil {
		return nil, NotasAE{}, err
	}
	n := montarNotas(c, m.notasDasCargas(q.r.Context(), []*wms.Carga{c}), q.p)
	return c, n, nil
}

// cteForm: GET /wms/cargas/{id}/cte, a janela com as notas da AE.
func (m *Modulo) cteForm(q *req) {
	if !q.p.PodeInserirCTe() {
		m.falha(q, wms.Errof("Inserir o CTe do frete depende de liberação do administrador do WMS."))
		return
	}
	c, n, err := m.cargaComNotas(q)
	if err != nil {
		m.falha(q, err)
		return
	}
	switch {
	case n.SemAE:
		m.falha(q, wms.Errof("Informe o Número AE da carga: as notas vêm das linhas do painel com essa AE."))
		return
	case len(n.Notas) == 0:
		m.falha(q, wms.Errof("Nenhuma nota no painel com a AE %s.", n.AE))
		return
	}
	m.fragmento(q, "wms_cte", TelaCTe{C: c, N: n, Linha: q.r.URL.Query().Get("origem") == "linha"})
}

// cteSalvar: POST /wms/cargas/{id}/cte, com cte_<id da nota> e o valor que
// a janela mostrava (orig_<id>) para apontar quem alterou no meio tempo.
func (m *Modulo) cteSalvar(q *req) {
	if !q.p.PodeInserirCTe() {
		m.negarCTe(q)
		return
	}
	q.r.Body = http.MaxBytesReader(q.w, q.r.Body, 64<<10)
	if err := q.r.ParseForm(); err != nil {
		m.falha(q, err)
		return
	}
	c, n, err := m.cargaComNotas(q)
	if err != nil {
		m.falha(q, err)
		return
	}
	atual := map[int64]store.NotaDaLinha{}
	for _, x := range n.Notas {
		atual[x.ID] = x
	}
	ctes := map[int64]string{}
	var mudancas []banco.LinhaLog
	for k, vs := range q.r.PostForm {
		if !strings.HasPrefix(k, "cte_") || len(vs) == 0 {
			continue
		}
		id, err := strconv.ParseInt(strings.TrimPrefix(k, "cte_"), 10, 64)
		if err != nil {
			continue
		}
		x, ok := atual[id]
		if !ok {
			m.falha(q, wms.Errof("Uma das notas não é mais desta AE. Feche a janela e abra de novo."))
			return
		}
		novo := strings.TrimSpace(vs[0])
		if novo == x.CteFrete {
			continue
		}
		if orig := strings.TrimSpace(q.r.PostForm.Get("orig_" + strconv.FormatInt(id, 10))); orig != x.CteFrete {
			m.falha(q, wms.Errof("O CTe da nota %s foi alterado por %s para \"%s\" depois que a janela abriu. Feche e abra de novo.",
				x.Numero, x.AlteradoPor, x.CteFrete))
			return
		}
		ctes[id] = novo
		mudancas = append(mudancas, banco.LinhaLog{CargaID: c.ID, Coluna: "Y", Campo: "CTe do frete · nota " + x.Numero,
			Anterior: x.CteFrete, Novo: novo, Resultado: banco.ResAutorizado, Detalhe: "AE " + n.AE})
	}
	if len(ctes) == 0 {
		m.aviso(q, "Nenhum CTe alterado.", "", map[string]any{"modal-fechar": "wmsCte"})
		q.w.Header().Set("HX-Reswap", "none")
		q.w.WriteHeader(http.StatusOK)
		return
	}
	u := m.host.Usuario(q.r)
	ator := store.Actor{UserID: u.ID, Nome: u.Nome, ClientID: m.host.ClientID(q.r)}
	if _, err := aslamops.GravarCTesFrete(q.r.Context(), m.aslam, ator, []string{n.AE}, ctes, "wms_cte"); err != nil {
		var me *store.MsgErro
		if aslamops.IsUserError(err) || errors.As(err, &me) {
			m.falha(q, wms.Errof("%s", err.Error()))
			return
		}
		m.falha(q, err)
		return
	}
	// O log do WMS também mostra (Log e histórico da carga); o tempo real das
	// outras cargas da AE vem do evento do banco fiscal.
	sort.Slice(mudancas, func(i, j int) bool { return mudancas[i].Campo < mudancas[j].Campo })
	if err := m.svc.B.Escrever(q.r.Context(), q.quem().Autor(), func(tx *banco.Tx) error {
		for _, l := range mudancas {
			if err := tx.Registrar(l); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		m.host.Logf("WMS: log do CTe da carga %d: %v", c.ID, err)
	}
	msg := strconv.Itoa(len(ctes)) + " CTe(s) do frete gravado(s) · AE " + n.AE + "."
	m.aviso(q, msg, "success", map[string]any{"modal-fechar": "wmsCte", "wms-cte": c.ID})
	q.w.Header().Set("HX-Reswap", "none")
	q.w.WriteHeader(http.StatusOK)
}

// negarCTe: tentativa sem a liberação, registrada no log como NEGADO.
func (m *Modulo) negarCTe(q *req) {
	id, _ := idDe(q)
	_ = m.svc.B.Escrever(q.r.Context(), q.quem().Autor(), func(tx *banco.Tx) error {
		return tx.Registrar(banco.LinhaLog{CargaID: id, Coluna: "Y", Campo: "CTe do frete", Resultado: banco.ResNegado,
			Detalhe: "sem liberação para inserir CTe"})
	})
	m.host.Falha(q.w, q.r, web.MsgUsuario("Inserir o CTe do frete depende de liberação do administrador do WMS."), http.StatusForbidden)
}

// notasMudaram: alteração no banco fiscal ou nas linhas do painel (CTe,
// DANFE, CSV, Dados Fiscais): as cargas em andamento das AEs afetadas
// trocam de linha nas telas abertas.
func (m *Modulo) notasMudaram(ev store.ChangeEvent) {
	if len(ev.TripIDs) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	aes, err := m.aslam.AEsDasViagens(ctx, ev.TripIDs)
	if err != nil || len(aes) == 0 {
		return
	}
	afetadas := map[string]bool{}
	for _, ae := range aes {
		afetadas[ae] = true
	}
	cargas, err := m.svc.B.EmAndamento(ctx, "")
	if err != nil {
		return
	}
	var ids []int64
	for _, c := range cargas {
		if afetadas[domain.AeKey(c.V["numero_ae"])] {
			ids = append(ids, c.ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	m.hub.publicar(banco.Evento{Tipo: "notas", Cargas: ids, Por: ev.By, Em: ev.At, Origem: ev.Origin})
}

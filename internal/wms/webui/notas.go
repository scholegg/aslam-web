package webui

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	aslamops "aslam/internal/ops"
	"aslam/internal/store"
	"aslam/internal/web"
	"aslam/internal/wms"
	"aslam/internal/wms/banco"
)

// ─────────────────────────────────────────────────────────────
//  NOTAS DA CARGA: a coluna X (Nota Fiscal) mostra as notas importadas no
//  Faturamento da carga (o relógio do Faturamento, banco fiscal), e a Y
//  (Número CTe), o CTe do frete de cada uma, importado do DACTE em PDF por
//  quem o administrador habilitou. Desde 26/11/2026 nada disso vem mais
//  das linhas do painel pela AE.
// ─────────────────────────────────────────────────────────────

// NotasCarga: as notas do Faturamento de uma carga e o CTe delas.
type NotasCarga struct {
	Notas      []store.DescargaNF
	Completa   bool // há notas e todas têm o CTe do frete
	ComCTe     int
	Faltam     int    // notas sem CTe
	Resumo     string // "88607, 88608 +2"
	Lista      string // todas (dica)
	CTes       []string
	CTesResumo string // "1234, 1235 +1"
	CTesDica   string // "88607: 1234 · 88608: 1235"
	PodeCTe    bool   // pode importar o DACTE (faltam CTes, carga em andamento)
}

// maxNotasResumo: notas (ou CTes) mostradas na célula antes do "+N".
const maxNotasResumo = 2

func resumir(xs []string) string {
	if len(xs) > maxNotasResumo {
		return strings.Join(xs[:maxNotasResumo], ", ") + " +" + strconv.Itoa(len(xs)-maxNotasResumo)
	}
	return strings.Join(xs, ", ")
}

func montarNotas(c *wms.Carga, porCarga map[int64][]store.DescargaNF, p *wms.Perfil) NotasCarga {
	n := NotasCarga{Notas: porCarga[c.ID]}
	var nums, dicas []string
	vistos := map[string]bool{}
	for _, x := range n.Notas {
		nums = append(nums, x.Numero)
		if x.CteFrete == "" {
			n.Faltam++
			continue
		}
		n.ComCTe++
		dicas = append(dicas, x.Numero+": "+x.CteFrete)
		if !vistos[x.CteFrete] {
			vistos[x.CteFrete] = true
			n.CTes = append(n.CTes, x.CteFrete)
		}
	}
	n.Completa = len(n.Notas) > 0 && n.Faltam == 0
	n.PodeCTe = p.PodeInserirCTe() && len(n.Notas) > 0 && !n.Completa && !c.Concluida()
	n.Lista, n.Resumo = strings.Join(nums, ", "), resumir(nums)
	n.CTesResumo, n.CTesDica = resumir(n.CTes), strings.Join(dicas, " · ")
	return n
}

// notasDasCargas: as notas do Faturamento das cargas, numa consulta só. Uma
// falha no banco fiscal não derruba a tela do WMS: as colunas ficam vazias.
func (m *Modulo) notasDasCargas(ctx context.Context, cargas []*wms.Carga) map[int64][]store.DescargaNF {
	if len(cargas) == 0 {
		return nil
	}
	ids := make([]int64, len(cargas))
	for i, c := range cargas {
		ids[i] = c.ID
	}
	ns, err := m.aslam.DescargasDasCargas(ctx, ids)
	if err != nil {
		m.host.Logf("WMS: notas das cargas: %v", err)
		return nil
	}
	return ns
}

// cte: POST /wms/cte?carga=ID com os DACTEs em PDF (campo "arquivos"): o
// botão da coluna Número CTe. O CTe vai para as notas do Faturamento da
// carga que ele cita; o que não cita nenhuma é conferido e avisado, sem
// gravar. O botão some quando todas as notas têm CTe.
func (m *Modulo) cte(q *req) {
	if !q.p.PodeInserirCTe() {
		m.negarCTe(q)
		return
	}
	id, err := strconv.ParseInt(q.r.URL.Query().Get("carga"), 10, 64)
	if err != nil || id <= 0 {
		m.falha(q, banco.ErrNaoEncontrado)
		return
	}
	ctx := q.r.Context()
	rg, err := m.svc.Regras(ctx, q.p)
	if err != nil {
		m.falha(q, err)
		return
	}
	// Modo manutenção: somente leitura para todos menos o ADMIN, como os campos.
	if rg.EmManutencao() {
		m.falha(q, wms.Errof("Modo manutenção ativo: somente leitura até o administrador liberar."))
		return
	}
	c, err := m.svc.B.Carga(ctx, id)
	if err != nil {
		m.falha(q, err)
		return
	}
	if c.Concluida() {
		m.falha(q, wms.Errof("Carga concluída: o CTe se corrige em Administração → Dados Fiscais."))
		return
	}
	res, err := m.host.ImportarCTesFrete(q.w, q.r, id)
	if err != nil {
		m.host.Falha(q.w, q.r, err, http.StatusUnprocessableEntity)
		return
	}
	// O log do WMS também mostra (Log e histórico da carga).
	if len(res.Mudou) > 0 {
		porNota := map[string]string{}
		for _, g := range res.Gravados {
			for _, nf := range g.Notas {
				porNota[nf] = g.Numero + "|" + g.Arquivo
			}
		}
		if err := m.svc.B.Escrever(ctx, q.quem().Autor(), func(tx *banco.Tx) error {
			for _, nf := range res.Mudou {
				num, arq, _ := strings.Cut(porNota[nf], "|")
				if err := tx.Registrar(banco.LinhaLog{CargaID: id, Coluna: "Y", Campo: "CTe do frete · nota " + nf, Novo: num,
					Resultado: banco.ResAutorizado, Detalhe: "DACTE " + arq}); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			m.host.Logf("WMS: log do CTe da carga %d: %v", id, err)
		}
		// As outras abas trocam a linha (as notas ficam no banco fiscal, fora
		// do evento do wms.db).
		m.hub.publicar(banco.Evento{Tipo: "notas", Cargas: []int64{id}, Por: q.p.Nome, Em: rg.Agora, Origem: q.cid})
	}
	msg, tipo := mensagemCTe(id, res)
	m.aviso(q, msg, tipo, map[string]any{"wms-cte": id})
	q.w.Header().Set("HX-Reswap", "none")
	q.w.WriteHeader(http.StatusOK)
}

// mensagemCTe: o resumo da importação, com o aviso do que não foi gravado.
func mensagemCTe(id int64, r *aslamops.ResultadoCTe) (string, string) {
	var nums []string
	for _, g := range r.Gravados {
		nums = append(nums, g.Numero)
	}
	var partes []string
	switch len(nums) {
	case 0:
	case 1:
		partes = append(partes, "CTe "+nums[0]+" importado na carga "+strconv.FormatInt(id, 10)+".")
	default:
		partes = append(partes, fmt.Sprintf("%d CTes importados na carga %d (%s).", len(nums), id, strings.Join(nums, ", ")))
	}
	tipo := "success"
	if len(r.SemNota) > 0 {
		tipo = "warning"
		partes = append(partes, "Atenção: "+strings.Join(r.SemNota, ", ")+" não cita nenhuma nota fiscal desta carga e não foi gravado.")
	}
	if len(r.Trocados) > 0 {
		partes = append(partes, "CTe trocado na nota "+strings.Join(r.Trocados, "; ")+".")
	}
	if len(r.SemCTe) > 0 {
		tipo = "warning"
		partes = append(partes, "Sem CT-e no(s) arquivo(s) "+strings.Join(r.SemCTe, ", ")+".")
	}
	if len(r.ArquivosIlegiveis) > 0 {
		tipo = "warning"
		partes = append(partes, "Não foi possível ler: "+strings.Join(r.ArquivosIlegiveis, ", ")+".")
	}
	if r.Completa() {
		partes = append(partes, fmt.Sprintf("Todas as %d nota(s) têm CTe.", r.Notas))
	} else {
		if tipo == "success" {
			tipo = "warning"
		}
		partes = append(partes, fmt.Sprintf("%d de %d nota(s) com CTe; falta para a(s) nota(s) %s.", r.ComCTe, r.Notas, strings.Join(r.Faltam, ", ")))
	}
	return strings.Join(partes, " "), tipo
}

// negarCTe: tentativa sem a liberação, registrada no log como NEGADO.
func (m *Modulo) negarCTe(q *req) {
	id, _ := strconv.ParseInt(q.r.URL.Query().Get("carga"), 10, 64)
	_ = m.svc.B.Escrever(q.r.Context(), q.quem().Autor(), func(tx *banco.Tx) error {
		return tx.Registrar(banco.LinhaLog{CargaID: id, Coluna: "Y", Campo: "CTe do frete", Resultado: banco.ResNegado,
			Detalhe: "sem liberação para importar o CTe"})
	})
	m.host.Falha(q.w, q.r, web.MsgUsuario("Importar o CTe do frete depende de liberação do administrador do WMS."), http.StatusForbidden)
}

// ─────────────────────────────────────────────────────────────
//  CONCLUSÃO: a carga sairia da tela do WMS com a Saída registrada e todas
//  as notas com CTe. Suspensa desde 26/11/2026: falta definir como saber
//  que o veículo iniciou a viagem e saiu do raio da planta, que passam a
//  fazer parte da regra. Até lá, nenhuma carga é concluída sozinha.
// ─────────────────────────────────────────────────────────────

// autorSistema: gravações que não vêm de uma ação na tela.
var autorSistema = banco.Autor{Login: "sistema", Nome: "sistema"}

// conclusaoAutomatica: desligada até a regra da viagem e do raio da planta.
const conclusaoAutomatica = false

// concluirSeCompleta conclui a carga quando ela atende à regra; devolve a
// carga relida (concluída ou não).
func (m *Modulo) concluirSeCompleta(ctx context.Context, autor banco.Autor, c *wms.Carga) *wms.Carga {
	if !conclusaoAutomatica || c == nil || c.Concluida() || c.Vazio("h_saida") {
		return c
	}
	n := montarNotas(c, m.notasDasCargas(ctx, []*wms.Carga{c}), nil)
	if !n.Completa {
		return c
	}
	detalhe := "Saída registrada e CTe nas " + strconv.Itoa(len(n.Notas)) + " nota(s) do Faturamento"
	if err := m.svc.B.Escrever(ctx, autor, func(tx *banco.Tx) error {
		_, err := tx.ConcluirCarga(c.ID, detalhe)
		return err
	}); err != nil {
		m.host.Logf("WMS: concluir a carga %d: %v", c.ID, err)
		return c
	}
	if nova, err := m.svc.B.Carga(ctx, c.ID); err == nil {
		return nova
	}
	return c
}

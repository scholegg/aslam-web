package web

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"aslam/internal/domain"
	"aslam/internal/ops"
)

// Motivos de descarga oferecidos no painel.
var motivosDescarga = []string{"Descarga Comercial", "Remanejo de Pallets"}

type modalView struct {
	T        *domain.Trip
	Comp     string
	Orig     map[string]string
	Edit     bool
	Editable bool

	// descarga
	Motivos    []string
	MotivoLeg  bool // motivo antigo fora da lista, preservado como opção
	HasValue   bool
	ValorInput string

	// datas
	SemanaEmb, SemanaEnt string
	Peso, Valor, RsTon   string
	PesoAviso            string // soma parcial: nem todas as notas da linha têm peso
	RsTonEmpty           bool
	PrevIso              string

	// calculadora
	PesoNum, ValorNum string
	PesoTon           string

	// devolução
	Caso int
}

func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, errNotFound
	}
	return id, nil
}

func (s *Server) loadModal(w http.ResponseWriter, r *http.Request, keys ...string) (*modalView, bool) {
	id, err := pathID(r)
	if err != nil {
		s.fail(w, r, err, http.StatusNotFound)
		return nil, false
	}
	t, err := s.st.Trip(r.Context(), id)
	if err != nil {
		s.fail(w, r, err, http.StatusNotFound)
		return nil, false
	}
	v := &modalView{T: t, Comp: domain.MonthName(t.Mes) + "/" + strconv.Itoa(t.Ano), Orig: map[string]string{}}
	for _, k := range keys {
		v.Orig[k] = t.Get(k).Raw()
	}
	return v, true
}

func expected(r *http.Request, keys ...string) map[string]string {
	m := map[string]string{}
	for _, k := range keys {
		if v, ok := r.Form["orig_"+k]; ok && len(v) > 0 {
			m[k] = v[0]
		}
	}
	return m
}

// saveFields grava pelo UPDATE e responde com aviso e eventos.
func (s *Server) saveFields(w http.ResponseWriter, r *http.Request, fields map[string]string, keepSheet bool, modal, okMsg string) bool {
	id, err := pathID(r)
	if err != nil {
		s.fail(w, r, err, http.StatusNotFound)
		return false
	}
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	// Todo painel manda o valor que mostrou (orig_*): sem ele não há como
	// saber se outra pessoa alterou a linha depois.
	exp := expected(r, keys...)
	if len(exp) != len(keys) {
		s.fail(w, r, &userMsg{"O painel está desatualizado. Feche e abra de novo."}, http.StatusConflict)
		return false
	}
	_, err = ops.UpdateTrip(r.Context(), s.st, actorOf(r), ops.UpdateRequest{
		ID: id, Fields: fields, Expected: exp, KeepSheet: keepSheet,
	})
	if err != nil {
		s.fail(w, r, err, http.StatusUnprocessableEntity)
		return false
	}
	s.done(w, triggers{"toast": toastOK(okMsg), "modal-fechar": modal, "viagens-changed": id})
	return true
}

// ── Informações / Observações ─────────────────────────────

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	if v, ok := s.loadModal(w, r, "observacoes"); ok {
		s.fragment(w, r, "modal_info", v)
	}
}

func (s *Server) handleInfoSalvar(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	s.saveFields(w, r, map[string]string{"observacoes": strings.TrimSpace(r.FormValue("observacoes"))}, false,
		"infoOverlay", "Observações alteradas com sucesso.")
}

// ── Devoluções ────────────────────────────────────────────

func (s *Server) handleDevolucao(w http.ResponseWriter, r *http.Request) {
	if v, ok := s.loadModal(w, r, "obsDevolucao", "casoDevolucao"); ok {
		v.Caso = domain.CasoDevolucao(v.T)
		s.fragment(w, r, "modal_devolucao", v)
	}
}

func (s *Server) handleDevolucaoSalvar(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	// O caso gravado é o MAIOR marcado (3 > 2 > 1); nenhum marcado limpa.
	caso := ""
	for _, n := range []string{"3", "2", "1"} {
		if r.FormValue("caso"+n) != "" {
			caso = n
			break
		}
	}
	s.saveFields(w, r, map[string]string{
		"obsDevolucao":  strings.TrimSpace(r.FormValue("obsDevolucao")),
		"casoDevolucao": caso,
	}, false, "returnOverlay", "Devolução salva com sucesso.")
}

// ── Gastos com descarga (Ctrl+Alt+D) ─────────────────────

func hasDischargeValue(t *domain.Trip) bool {
	return t.GastosDescargas != nil && *t.GastosDescargas > 0
}

func (s *Server) handleDescarga(w http.ResponseWriter, r *http.Request) {
	v, ok := s.loadModal(w, r, "gastosDescargas", "motivoDescarga")
	if !ok {
		return
	}
	v.Motivos = motivosDescarga
	v.HasValue = hasDischargeValue(v.T)
	v.ValorInput = domain.FmtAmountInput(v.T.GastosDescargas)
	if m := v.T.MotivoDescarga; m != "" {
		v.MotivoLeg = true
		for _, x := range motivosDescarga {
			if x == m {
				v.MotivoLeg = false
			}
		}
	}
	s.fragment(w, r, "modal_descarga", v)
}

func (s *Server) handleDescargaSalvar(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	valor, st := domain.NormalizeCurrencyInput(r.FormValue("valor"))
	switch st {
	case domain.CurrencyInvalid:
		s.fail(w, r, &userMsg{"Informe um valor de descarga válido."}, http.StatusUnprocessableEntity)
		return
	case domain.CurrencyEmpty:
		s.fail(w, r, &userMsg{"Informe o valor da descarga."}, http.StatusUnprocessableEntity)
		return
	}
	msg := "Valor de descarga salvo com sucesso."
	if r.FormValue("modo") == "update" {
		msg = "Valor de descarga alterado com sucesso."
	}
	s.saveFields(w, r, map[string]string{
		"gastosDescargas": strconv.FormatFloat(valor, 'f', 2, 64),
		"motivoDescarga":  strings.TrimSpace(r.FormValue("motivo")),
	}, false, "dischargeOverlay", msg)
}

// ── Painel de datas do documento ─────────────────────────

func (s *Server) handleDatas(w http.ResponseWriter, r *http.Request) {
	v, ok := s.loadModal(w, r, "previsaoEntrega", "revisada")
	if !ok {
		return
	}
	t := v.T
	// Só linha pendente de conferência pode ter a previsão corrigida.
	v.Editable = domain.IsUnreviewed(t)
	if r.URL.Query().Get("edit") == "1" {
		if !v.Editable {
			s.fail(w, r, &userMsg{"Só registros com Revisada = 0 podem ter a Previsão de Entrega alterada."}, http.StatusUnprocessableEntity)
			return
		}
		v.Edit = true
	}
	dash := func(p *int) string {
		if p == nil {
			return "—"
		}
		return strconv.Itoa(*p)
	}
	v.SemanaEmb, v.SemanaEnt = dash(domain.RecordWeek(t)), dash(domain.RecordDeliveryWeek(t))
	v.Peso = domain.FmtPesoKg(t.Peso)
	v.PesoAviso = avisoPeso(t)
	v.Valor = domain.FmtCurrencyPtr(t.GastosDescargas)
	rs := domain.CalcRsPorTonelada(t.GastosDescargas, t.Peso)
	v.RsTonEmpty = rs == nil
	v.RsTon = domain.FmtRsTon(rs)
	v.PrevIso = domain.ToLocalIsoMinute(t.PrevisaoEntrega)
	s.fragment(w, r, "modal_datas", v)
}

func (s *Server) handleDatasSalvar(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	raw := strings.TrimSpace(r.FormValue("previsaoEntrega"))
	if raw == "" {
		s.fail(w, r, &userMsg{"Informe a nova Previsão de Entrega."}, http.StatusUnprocessableEntity)
		return
	}
	parsed, ok := domain.ParseDateLoose(raw)
	if !ok {
		s.fail(w, r, &userMsg{"Data de Previsão de Entrega inválida."}, http.StatusUnprocessableEntity)
		return
	}
	fields := map[string]string{"previsaoEntrega": parsed.Format(domain.DBTimeLayout)}
	msg := "Previsão de Entrega alterada com sucesso."
	if r.FormValue("revisada") != "" {
		fields["revisada"] = "1"
		msg = "Previsão de Entrega alterada e registro marcado como revisado."
	}
	// keepSheet: corrigir a previsão é conserto de digitação, não mudança
	// de competência.
	s.saveFields(w, r, fields, true, "docDateOverlay", msg)
}

// ── Calculadora R$/Tonelada ───────────────────────────────

func (s *Server) handleCalc(w http.ResponseWriter, r *http.Request) {
	v, ok := s.loadModal(w, r)
	if !ok {
		return
	}
	t := v.T
	if t.Peso != nil {
		v.PesoNum = strconv.FormatFloat(*t.Peso, 'f', -1, 64)
		v.PesoTon = domain.FormatNumberBR(*t.Peso/1000, 3) + " t"
	} else {
		v.PesoTon = "—"
	}
	if t.GastosDescargas != nil {
		v.ValorNum = strconv.FormatFloat(*t.GastosDescargas, 'f', -1, 64)
	}
	v.Peso = domain.OrDash(domain.FmtPesoKg(t.Peso))
	v.PesoAviso = avisoPeso(t)
	v.Valor = domain.OrDash(domain.FmtCurrencyPtr(t.GastosDescargas))
	v.RsTon = domain.FmtRsTon(domain.CalcRsPorTonelada(t.GastosDescargas, t.Peso))
	s.fragment(w, r, "modal_calc", v)
}

// avisoPeso: a linha tem várias notas e só parte delas tem peso (a soma é
// parcial até as DANFEs que faltam serem importadas).
func avisoPeso(t *domain.Trip) string {
	if !t.PesoParcial() {
		return ""
	}
	return fmt.Sprintf("%d de %d notas com peso: soma parcial", t.NotasComPeso, t.NotasTotal)
}

func (s *Server) handleCalcSalvar(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		s.fail(w, r, err, http.StatusNotFound)
		return
	}
	res, err := ops.SaveDischargeCalc(r.Context(), s.st, actorOf(r), id, r.FormValue("solicitado"), r.FormValue("obs"))
	if err != nil {
		s.fail(w, r, err, http.StatusUnprocessableEntity)
		return
	}
	t := triggers{"modal-fechar": "calcOverlay", "viagens-changed": id}
	obs := ""
	if strings.TrimSpace(r.FormValue("obs")) != "" {
		obs = " Obs. Valor Descarga gravada."
	}
	if res.ValorDifDescarga != nil {
		t["calc-gravado"] = id // a janela de datas aberta deixa o botão Calculadora verde
		t["toast"] = toastOK("Cálculo gravado. Valor Dif Descarga: " + domain.FmtCurrency(*res.ValorDifDescarga) + "." + obs)
	} else {
		t["toast"] = toastWarn("Cálculo gravado. Sem Valor Descarga na planilha, a diferença não foi gravada." + obs)
	}
	s.done(w, t)
}

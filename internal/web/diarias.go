package web

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"

	"aslam/internal/domain"
	"aslam/internal/ops"
	"aslam/internal/planilha"
	"aslam/internal/store"
)

// ─────────────────────────────────────────────────────────────
//  CÁLCULO DE DIÁRIAS (painel, Ctrl+Alt+H): as diárias do mês do painel
//  (linhas com mais de 0,1 hora na diária) e, na linha selecionada, os três
//  ajustes que valem só nela e em todo o sistema (o Valor Autorizado do
//  painel, dos Relatórios, do Mapa e da exportação):
//    - Início Diária (dias): no lugar da franquia geral (2 dias);
//    - Valor Hora Diária: no lugar da diária geral ÷ 24 (800 ÷ 24);
//    - Horas Diária (manual): no lugar das horas calculadas; o sistema não
//      as recalcula (a sincronização com a OpenTech não mexe nelas).
//  O botão Gerar, no topo, abre a planilha da linha: os cabeçalhos e os
//  dados do Exportar .xlsx de Dados completos, para copiar.
// ─────────────────────────────────────────────────────────────

// minHorasDiaria: a linha entra na lista com mais horas na diária que isto.
const minHorasDiaria = 0.1

// Limites dos ajustes digitados.
const (
	maxDiasInicioDiaria = 60
	maxValorHoraDiaria  = 100000
	maxHorasDiaria      = 10000
)

// camposDiaria: os ajustes da linha, na ordem dos campos da janela.
var camposDiaria = []string{"diariaInicioDias", "diariaValorHora", "diariaHoras"}

type diariaLinha struct {
	ID                                 int64
	Sel                                bool
	Documento, AE, Destinatario        string
	Chegada, Inicio, Saida             string
	Horas, ValorHora, Valor            string
	SemDiarias                         bool // ATRASADA: não gera valor
	Gerada                             bool // a planilha da linha já foi gerada (botão Gerar)
	Ajustada                           bool // tem algum ajuste só dela
	AjusteDias, AjusteValor, AjusteHrs bool
}

type diariaSel struct {
	ID                       int64
	Documento, Destinatario  string
	Orig                     map[string]string
	InicioDias, ValorHora    string // o ajuste gravado (vazio: o padrão)
	Horas                    string
	PadraoDias, PadraoValor  string // o que vale sem o ajuste
	HorasCalc                string
	Chegada, Inicio, Saida   string
	HorasFmt, ValorHoraFmt   string
	Valor                    string
	SemDiarias, Atrasada     bool
	SemChegada, SemSaida     bool
	Ajustada, ForaDaLista    bool
	ForaDoMes                bool
	CompDaLinha, MotivoSemDi string
}

type diariasView struct {
	Comp, CompNome string
	Linhas         []diariaLinha
	Qtd            int
	Total          string
	Sel            *diariaSel
}

func fmtAjuste(v *float64) string {
	if v == nil {
		return ""
	}
	return strings.Replace(strconv.FormatFloat(*v, 'f', -1, 64), ".", ",", 1)
}

func fmtDecimalCurto(v float64) string {
	return strings.Replace(strconv.FormatFloat(math.Round(v*100)/100, 'f', -1, 64), ".", ",", 1)
}

// decimalBR lê um número digitado ("1", "1,5", "62.5", "1.234,56").
func decimalBR(raw string) (float64, bool) {
	s := strings.ReplaceAll(strings.TrimSpace(raw), " ", "")
	s = strings.TrimPrefix(strings.TrimPrefix(s, "R$"), "r$")
	if s == "" {
		return 0, false
	}
	if strings.Contains(s, ",") {
		s = strings.Replace(strings.ReplaceAll(s, ".", ""), ",", ".", 1)
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func (s *Server) linhaDaDiaria(t *domain.Trip, sel int64) diariaLinha {
	l := diariaLinha{ID: t.ID, Sel: t.ID == sel, Documento: t.Documento, AE: strings.TrimSpace(t.AutEmbarque), Destinatario: t.Destinatario,
		Chegada: domain.FmtDateFull(t.ChegadaCliente), Inicio: domain.FmtDateFull(t.DataHoraInicio), Saida: domain.FmtDateFull(t.SaidaCliente),
		Horas: domain.FmtNumber2(*t.HorasNaDiaria), ValorHora: domain.FmtCurrency(domain.ValorHoraDiaria(t, s.st.Params)),
		SemDiarias: t.SemDiarias, AjusteDias: t.DiariaInicioDias != nil, AjusteValor: t.DiariaValorHora != nil, AjusteHrs: t.DiariaHoras != nil}
	l.Ajustada = l.AjusteDias || l.AjusteValor || l.AjusteHrs
	l.Valor = domain.SemDiariasText
	if t.ValorAutorizado != nil {
		l.Valor = domain.FmtCurrency(*t.ValorAutorizado)
	}
	return l
}

func (s *Server) selDaDiaria(t *domain.Trip, c store.Comp, naLista bool) *diariaSel {
	d := &diariaSel{ID: t.ID, Documento: t.Documento, Destinatario: t.Destinatario, Orig: map[string]string{},
		InicioDias: fmtAjuste(t.DiariaInicioDias), ValorHora: fmtAjuste(t.DiariaValorHora), Horas: fmtAjuste(t.DiariaHoras),
		Chegada: domain.FmtDateFull(t.ChegadaCliente), Inicio: domain.FmtDateFull(t.DataHoraInicio), Saida: domain.FmtDateFull(t.SaidaCliente),
		SemDiarias: t.SemDiarias, SemChegada: t.ChegadaCliente == nil, SemSaida: t.SaidaCliente == nil,
		Atrasada:    strings.EqualFold(strings.TrimSpace(t.SituacaoTempoEntregaTratativa), "ATRASADA"),
		Ajustada:    t.DiariaInicioDias != nil || t.DiariaValorHora != nil || t.DiariaHoras != nil,
		ForaDaLista: !naLista, ForaDoMes: t.Ano != c.Ano || t.Mes != c.Mes,
		CompDaLinha: domain.MonthName(t.Mes) + "/" + strconv.Itoa(t.Ano)}
	for _, k := range camposDiaria {
		d.Orig[k] = t.Get(k).Raw()
	}
	// O que vale sem os ajustes: a franquia e a diária gerais (da chegada) e
	// as horas da conta.
	padrao := *t
	padrao.DiariaInicioDias, padrao.DiariaValorHora = nil, nil
	d.PadraoDias = fmtDecimalCurto(domain.FranquiaHoras(&padrao, s.st.Params) / 24)
	d.PadraoValor = domain.FormatNumberBR(domain.ValorHoraDiaria(&padrao, s.st.Params), 2)
	conta := *t
	conta.DiariaHoras = nil
	domain.ComputeFormulas(&conta, s.st.Params)
	if conta.HorasNaDiaria != nil {
		d.HorasCalc = domain.FmtNumber2(*conta.HorasNaDiaria)
	}
	if t.HorasNaDiaria != nil {
		d.HorasFmt = domain.FmtNumber2(*t.HorasNaDiaria)
	}
	d.ValorHoraFmt = domain.FmtCurrency(domain.ValorHoraDiaria(t, s.st.Params))
	d.Valor = domain.SemDiariasText
	if t.ValorAutorizado != nil {
		d.Valor = domain.FmtCurrency(*t.ValorAutorizado)
	}
	switch {
	case d.Atrasada:
		d.MotivoSemDi = "Situação tempo ATRASADA não gera diária."
	case d.SemChegada && t.DiariaHoras == nil:
		d.MotivoSemDi = "Sem a Chegada no Cliente, não há diária a contar."
	case d.SemSaida && t.DiariaHoras == nil:
		d.MotivoSemDi = "Sem a Saída do Cliente, as horas ainda não fecharam."
	case d.SemDiarias:
		d.MotivoSemDi = "A saída foi antes do início da diária."
	}
	return d
}

// diariasDoMes monta a janela: as diárias do mês e a linha selecionada.
func (s *Server) diariasDoMes(r *http.Request, c store.Comp, sel int64) (*diariasView, error) {
	trips, err := s.st.Trips(r.Context(), c)
	if err != nil {
		return nil, err
	}
	v := &diariasView{Comp: c.String(), CompNome: domain.MonthName(c.Mes) + "/" + strconv.Itoa(c.Ano)}
	geradas, err := s.st.DiariasGeradas(r.Context(), c)
	if err != nil {
		return nil, err
	}
	total := 0.0
	naLista := false
	var escolhida *domain.Trip
	for _, t := range domain.OrdemDeEntrega(trips) {
		if t.ID == sel {
			escolhida = t
		}
		if t.HorasNaDiaria == nil || *t.HorasNaDiaria <= minHorasDiaria {
			continue
		}
		l := s.linhaDaDiaria(t, sel)
		l.Gerada = geradas[t.ID]
		v.Linhas = append(v.Linhas, l)
		if t.ID == sel {
			naLista = true
		}
		if t.ValorAutorizado != nil {
			total += *t.ValorAutorizado
		}
	}
	// A linha selecionada vai para o topo da lista (também depois de um clique
	// em outra linha, que reabre a janela com ela); as demais seguem a ordem
	// de entrega.
	for i, l := range v.Linhas {
		if l.Sel {
			copy(v.Linhas[1:i+1], v.Linhas[:i])
			v.Linhas[0] = l
			break
		}
	}
	v.Qtd = len(v.Linhas)
	v.Total = domain.FmtCurrency(total)
	if sel > 0 && escolhida == nil { // a linha selecionada no painel é de outro mês
		if t, err := s.st.Trip(r.Context(), sel); err == nil {
			escolhida = t
		} else if !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
	}
	if escolhida != nil {
		v.Sel = s.selDaDiaria(escolhida, c, naLista)
	}
	return v, nil
}

func (s *Server) handleDiarias(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	c, ok := store.ParseComp(q.Get("c"))
	if !ok {
		s.fail(w, r, &userMsg{"Escolha o mês no painel antes de abrir o cálculo de diárias."}, http.StatusUnprocessableEntity)
		return
	}
	sel, _ := strconv.ParseInt(q.Get("sel"), 10, 64)
	v, err := s.diariasDoMes(r, c, sel)
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	s.fragment(w, r, "modal_diarias", v)
}

// handleDiariasSalvar grava os ajustes da linha (vazio volta ao padrão) e
// devolve a janela de novo, já com o valor recalculado.
func (s *Server) handleDiariasSalvar(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		s.fail(w, r, err, http.StatusNotFound)
		return
	}
	r.ParseForm()
	c, ok := store.ParseComp(r.FormValue("c"))
	if !ok {
		s.fail(w, r, &userMsg{"A janela está desatualizada. Feche e abra de novo."}, http.StatusConflict)
		return
	}
	padrao := r.FormValue("padrao") != ""
	fields := map[string]string{}
	for _, x := range []struct {
		key, nome, rotulo string
		max               float64
		positivo          bool
	}{
		{"diariaInicioDias", "inicioDias", "O início da diária (dias)", maxDiasInicioDiaria, false},
		{"diariaValorHora", "valorHora", "O valor da hora", maxValorHoraDiaria, true},
		{"diariaHoras", "horas", "As horas na diária", maxHorasDiaria, false},
	} {
		raw := strings.TrimSpace(r.FormValue(x.nome))
		if padrao || raw == "" {
			fields[x.key] = ""
			continue
		}
		n, ok := decimalBR(raw)
		switch {
		case !ok:
			s.fail(w, r, &userMsg{x.rotulo + " precisa ser um número (por exemplo 1 ou 62,5)."}, http.StatusUnprocessableEntity)
			return
		case n < 0 || (x.positivo && n == 0):
			s.fail(w, r, &userMsg{x.rotulo + " precisa ser maior que zero."}, http.StatusUnprocessableEntity)
			return
		case n > x.max:
			s.fail(w, r, &userMsg{x.rotulo + " passa do limite (" + domain.FormatNumberBR(x.max, 0) + ")."}, http.StatusUnprocessableEntity)
			return
		}
		fields[x.key] = strconv.FormatFloat(n, 'f', -1, 64)
	}
	exp := expected(r, camposDiaria...)
	if len(exp) != len(camposDiaria) {
		s.fail(w, r, &userMsg{"A janela está desatualizada. Feche e abra de novo."}, http.StatusConflict)
		return
	}
	mudou := false
	for k, v := range fields {
		if num, ok := decimalBR(exp[k]); (v == "") != (exp[k] == "") || (v != "" && (!ok || strconv.FormatFloat(num, 'f', -1, 64) != v)) {
			mudou = true
		}
	}
	msg := "Nada a gravar: os ajustes já estavam assim."
	if mudou {
		if _, err := ops.UpdateTrip(r.Context(), s.st, actorOf(r), ops.UpdateRequest{ID: id, Fields: fields, Expected: exp, KeepSheet: true}); err != nil {
			s.fail(w, r, err, http.StatusUnprocessableEntity)
			return
		}
		msg = "Diária da linha recalculada."
		if padrao {
			msg = "A linha voltou ao cálculo padrão."
		}
	}
	v, err := s.diariasDoMes(r, c, id)
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	tr := triggers{"toast": toastOK(msg)}
	if mudou {
		tr["viagens-changed"] = id
	}
	trigger(w, tr)
	s.fragment(w, r, "modal_diarias", v)
}

// ── Planilha da linha (botão Gerar) ──

type planilhaCelula struct {
	Texto   string
	Num, Rs bool // alinhada à direita; valor em reais (o R$ à esquerda)
}

type planilhaView struct {
	Documento string
	Cabecalho []string
	Linha     []planilhaCelula
}

// planilhaDaLinha: os cabeçalhos e os dados da linha como no Exportar .xlsx
// de Administração → Dados completos (planilha.ColunasPainel), no formato
// que a planilha mostra: data com segundos, horas com duas casas e o Valor
// Autorizado em reais (ou "Sem diárias").
func planilhaDaLinha(t *domain.Trip) planilhaView {
	v := planilhaView{Documento: t.Documento}
	for _, k := range planilha.ColunasPainel {
		f := domain.FieldByKey(k)
		v.Cabecalho = append(v.Cabecalho, f.Header)
		val := t.Get(k)
		var c planilhaCelula
		switch f.Kind {
		case domain.KDate:
			c.Texto = domain.FmtDateOnly(val.T)
		case domain.KDateTime:
			c.Texto = domain.FmtDateFull(val.T)
		case domain.KNumber:
			c.Num = true
			switch {
			case val.N == nil:
				c.Texto, c.Num = val.S, val.S == "" // "Sem diárias"
			case domain.IsMoneyField(k):
				c.Texto, c.Rs = domain.FormatNumberBR(*val.N, 2), true
			default:
				c.Texto = domain.FormatNumberBR(*val.N, 2)
			}
		case domain.KInt:
			c.Num = true
			if val.I != nil {
				c.Texto = strconv.Itoa(*val.I)
			}
		default:
			c.Texto = val.S
		}
		v.Linha = append(v.Linha, c)
	}
	return v
}

func (s *Server) handleDiariasPlanilha(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		s.fail(w, r, err, http.StatusNotFound)
		return
	}
	t, err := s.st.Trip(r.Context(), id)
	if err != nil {
		s.fail(w, r, err, http.StatusNotFound)
		return
	}
	// A linha fica marcada como gerada (verde na lista do cálculo de diárias).
	if err := s.st.MarcarDiariaGerada(r.Context(), actorOf(r), t); err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	trigger(w, triggers{"diaria-gerada": t.ID})
	s.fragment(w, r, "modal_diarias_planilha", planilhaDaLinha(t))
}

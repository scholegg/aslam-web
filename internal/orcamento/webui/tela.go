package webui

import (
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"

	"aslam/internal/domain"
	"aslam/internal/orcamento"
	"aslam/internal/store"
	"aslam/internal/web"
)

var funcoes = template.FuncMap{
	"rs0": func(v float64) string {
		if math.Abs(v) < 0.5 {
			return "–"
		}
		return domain.FormatNumberBR(v, 0)
	},
	"rs2": domain.FmtCurrency,
	"add0": func(a ...float64) float64 {
		s := 0.0
		for _, x := range a {
			s += x
		}
		return s
	},
	"sub0":      func(a, b float64) float64 { return a - b },
	"dec1":      func(v float64) string { return domain.FormatNumberBR(v, 1) },
	"mesCurto":  func(m int) string { return orcamento.MesCurto((m+11)%12 + 1) },
	"nomeCorte": orcamento.NomeCorte,
	"nomeMes":   orcamento.NomeMes,
	"nomeAba": func(k string) string {
		for _, a := range orcamento.Abas {
			if a.Key == k {
				return a.Nome
			}
		}
		return k
	},
	"tomNivel": func(n string) string {
		switch n {
		case orcamento.NivelErro:
			return "crit"
		case orcamento.NivelAviso:
			return "warn"
		}
		return "info"
	},
	"nomeNivel": func(n string) string {
		switch n {
		case orcamento.NivelErro:
			return "Erro"
		case orcamento.NivelAviso:
			return "Aviso"
		}
		return "Para conferir"
	},
	"nomeAcao": func(a string) string {
		switch a {
		case "valor":
			return "Alteração"
		case "importar":
			return "Importação"
		case "criar":
			return "Criação"
		case "editar":
			return "Revisão"
		case "fechar":
			return "Fechamento"
		case "reabrir":
			return "Reabertura"
		case "excluir":
			return "Exclusão"
		}
		return a
	},
	"quando": func(s string) string {
		if t, ok := domain.ParseDateLoose(s); ok {
			return domain.FmtDateHM(t)
		}
		return s
	},
}

type abaView struct {
	Key, Nome, Badge, Tom string
	On                    bool
}

type opt struct {
	Valor  int
	Rotulo string
	On     bool
}

// telaView: a página inteira.
type telaView struct {
	Revs       []*orcamento.Revisao
	Rev        *orcamento.Revisao
	Aba        string
	Abas       []abaView
	PodeEditar bool // grava premissas (nível ≥ Edição e revisão em rascunho)
	Edicao     bool // nível ≥ Edição
	PodeTotal  bool
	Ok, Erro   string

	Resumo     *resumoView
	Grades     []*orcamento.Grade
	Checagens  []orcamento.Checagem
	NErros     int
	NAvisos    int
	Hist       []orcamento.EntradaHist
	HistTotal  int
	Cortes     []opt
	AnoNovo    int
	Importar   string
	Diferencas int
}

// ── Resumo ──

type celRes struct {
	M        int
	Valor    float64
	Real     bool
	ForaPer  bool // fora do período comparado
	Clicavel bool
}

type valores struct {
	Meses           []celRes
	Total, Ant, Dif float64
	DifPct          string
	TomDif          string
}

type unLinha struct {
	U orcamento.Unidade
	V valores
}

type contaLinha struct {
	C        orcamento.Conta
	V        valores
	Unidades []unLinha
}

type compLinha struct {
	Rotulo string
	PorU   []float64
	Total  float64
}

type mesCab struct {
	M       int
	Real    bool
	ForaPer bool
}

// grafico: o total de cada mês (barra) e o orçamento anterior (traço).
type grafico struct {
	Barras []barra
	Grade  []linhaY
	Base   float64
	TemAnt bool
}

type barra struct {
	M                  int
	X, W, Y, H         float64
	D                  string // contorno com o topo arredondado
	SlotX, SlotW, Meio float64
	Real, TemAnt       bool
	AntY               float64
	Total, Ant         float64
}

type linhaY struct {
	Y      float64
	Rotulo string
}

type resumoView struct {
	Periodo, PeriodoRotulo string
	TemCorte               bool
	De, Ate                int
	Meses                  []mesCab
	Contas                 []contaLinha
	Total                  valores
	Comp                   []compLinha
	Vol                    []compLinha
	Unidades               []orcamento.Unidade
	Grafico                grafico
	TemAnterior            bool
	Congelado              bool
}

func pctDif(dif, ant float64) (string, string) {
	tom := ""
	switch {
	case dif > 0.5:
		tom = "neg"
	case dif < -0.5:
		tom = "pos"
	}
	if ant == 0 {
		return "", tom
	}
	return domain.FormatNumberBR(dif/ant*100, 1) + "%", tom
}

func montarResumo(rev *orcamento.Revisao, d *orcamento.Dados, r *orcamento.Resultado, periodo string) *resumoView {
	v := &resumoView{Periodo: "ano", De: 1, Ate: 12, TemCorte: rev.MesCorte > 0, Unidades: orcamento.Unidades, Congelado: !rev.Aberta()}
	if rev.MesCorte > 0 && periodo != "ano" {
		v.Periodo, v.De = "calc", rev.MesCorte+1
	}
	v.PeriodoRotulo = orcamento.MesCurto(v.De) + "–dez"
	if v.De == 1 {
		v.PeriodoRotulo = "ano"
	}
	for m := 1; m <= 12; m++ {
		v.Meses = append(v.Meses, mesCab{M: m, Real: m <= rev.MesCorte, ForaPer: m < v.De})
	}
	for k := range d.V {
		if k.G == orcamento.GAnt {
			v.TemAnterior = true
			break
		}
	}
	tot := valores{Meses: make([]celRes, 12)}
	for _, c := range orcamento.Contas {
		cl := contaLinha{C: c, V: valores{Meses: make([]celRes, 12)}}
		for _, u := range orcamento.Unidades {
			ul := unLinha{U: u, V: valores{}}
			for m := 1; m <= 12; m++ {
				val := r.Valor(c.Cod, u.Cod, m)
				cel := celRes{M: m, Valor: val, Real: m <= rev.MesCorte, ForaPer: m < v.De, Clicavel: true}
				ul.V.Meses = append(ul.V.Meses, cel)
				cl.V.Meses[m-1].M, cl.V.Meses[m-1].Real, cl.V.Meses[m-1].ForaPer = m, cel.Real, cel.ForaPer
				cl.V.Meses[m-1].Valor += val
				tot.Meses[m-1].M, tot.Meses[m-1].Real, tot.Meses[m-1].ForaPer = m, cel.Real, cel.ForaPer
				tot.Meses[m-1].Valor += val
				if m >= v.De {
					ul.V.Total += val
					ul.V.Ant += d.Val(orcamento.GAnt, u.Cod, c.Cod, m)
				}
			}
			ul.V.Dif = ul.V.Total - ul.V.Ant
			ul.V.DifPct, ul.V.TomDif = pctDif(ul.V.Dif, ul.V.Ant)
			cl.V.Total += ul.V.Total
			cl.V.Ant += ul.V.Ant
			cl.Unidades = append(cl.Unidades, ul)
		}
		cl.V.Dif = cl.V.Total - cl.V.Ant
		cl.V.DifPct, cl.V.TomDif = pctDif(cl.V.Dif, cl.V.Ant)
		tot.Total += cl.V.Total
		tot.Ant += cl.V.Ant
		v.Contas = append(v.Contas, cl)
	}
	tot.Dif = tot.Total - tot.Ant
	tot.DifPct, tot.TomDif = pctDif(tot.Dif, tot.Ant)
	v.Total = tot

	// Frete de venda por componente e volumes do período.
	for _, cp := range orcamento.Componentes() {
		l := compLinha{Rotulo: cp[1]}
		for _, u := range orcamento.Unidades {
			s := 0.0
			for m := v.De; m <= v.Ate; m++ {
				if m > rev.MesCorte {
					s += r.Comp(u.Cod, cp[0], m)
				}
			}
			l.PorU = append(l.PorU, s)
			l.Total += s
		}
		v.Comp = append(v.Comp, l)
	}
	vols := []struct {
		nome string
		f    func(x orcamento.Volumes) float64
	}{
		{"t MI caixaria", func(x orcamento.Volumes) float64 { return x.TMI }},
		{"t carne c/osso", func(x orcamento.Volumes) float64 { return x.TCosso }},
		{"t ME", func(x orcamento.Volumes) float64 { return x.TME }},
		{"Carretas MI", func(x orcamento.Volumes) float64 { return x.CarretasMI }},
		{"Bitrucks", func(x orcamento.Volumes) float64 { return x.Bitrucks }},
		{"Containers", func(x orcamento.Volumes) float64 { return x.Containers }},
		{"Carretas de transferência", func(x orcamento.Volumes) float64 { return x.CarretasTransf }},
	}
	for _, vo := range vols {
		l := compLinha{Rotulo: vo.nome}
		for _, u := range orcamento.Unidades {
			s := 0.0
			for m := v.De; m <= v.Ate; m++ {
				s += vo.f(r.Vol[u.Cod][m])
			}
			l.PorU = append(l.PorU, s)
			l.Total += s
		}
		v.Vol = append(v.Vol, l)
	}

	v.Grafico = montarGrafico(rev, d, tot)
	return v
}

// montarGrafico: barras do total do mês (os meses realizados em cinza) e
// o anterior do mês como um traço sobre a barra. Escala de 0 ao maior
// valor; três linhas de grade.
func montarGrafico(rev *orcamento.Revisao, d *orcamento.Dados, tot valores) grafico {
	const x0, x1, topo, base = 56.0, 1092.0, 12.0, 172.0
	g := grafico{Base: base}
	ant := make([]float64, 13)
	maior := 0.0
	for m := 1; m <= 12; m++ {
		for _, c := range orcamento.Contas {
			for _, u := range orcamento.Unidades {
				ant[m] += d.Val(orcamento.GAnt, u.Cod, c.Cod, m)
			}
		}
		maior = math.Max(maior, math.Max(tot.Meses[m-1].Valor, ant[m]))
		g.TemAnt = g.TemAnt || ant[m] != 0
	}
	if maior <= 0 {
		maior = 1
	}
	// Topo da escala "redondo" (× 10^n), com a metade também redonda.
	pot := math.Pow(10, math.Floor(math.Log10(maior)))
	for _, f := range []float64{1, 1.2, 1.6, 2, 2.4, 3, 4, 5, 6, 8, 10} {
		if f*pot >= maior {
			maior = f * pot
			break
		}
	}
	y := func(v float64) float64 { return base - v/maior*(base-topo) }
	for i := 0; i <= 2; i++ {
		v := maior * float64(i) / 2
		g.Grade = append(g.Grade, linhaY{Y: y(v), Rotulo: rotuloEixo(v)})
	}
	slot := (x1 - x0) / 12
	for m := 1; m <= 12; m++ {
		b := barra{M: m, SlotX: x0 + slot*float64(m-1), SlotW: slot, W: math.Min(40, slot*0.5), Real: m <= rev.MesCorte,
			Total: tot.Meses[m-1].Valor, Ant: ant[m], TemAnt: ant[m] != 0}
		b.Meio = b.SlotX + slot/2
		b.X = b.Meio - b.W/2
		v := math.Max(0, b.Total)
		b.Y, b.H = y(v), base-y(v)
		if b.H > 0 {
			r := math.Min(4, math.Min(b.H, b.W/2))
			b.D = fmt.Sprintf("M%.1f %.1fV%.1fQ%.1f %.1f %.1f %.1fH%.1fQ%.1f %.1f %.1f %.1fV%.1fZ",
				b.X, base, b.Y+r, b.X, b.Y, b.X+r, b.Y, b.X+b.W-r, b.X+b.W, b.Y, b.X+b.W, b.Y+r, base)
		}
		b.AntY = y(b.Ant)
		g.Barras = append(g.Barras, b)
	}
	return g
}

// rotuloEixo: "R$ 12 mi", "R$ 800 mil".
func rotuloEixo(v float64) string {
	switch {
	case v == 0:
		return "0"
	case v >= 1e6:
		return domain.FormatNumberBR(v/1e6, casasEixo(v/1e6)) + " mi"
	case v >= 1e3:
		return domain.FormatNumberBR(v/1e3, casasEixo(v/1e3)) + " mil"
	}
	return domain.FormatNumberBR(v, 0)
}

func casasEixo(v float64) int {
	if v != math.Trunc(v) {
		return 1
	}
	return 0
}

// ── Tela ──

func (m *Modulo) inicio(q *req) {
	revs, err := m.b.Revisoes(q.r.Context())
	if err != nil {
		m.falha(q, err)
		return
	}
	if len(revs) > 0 {
		http.Redirect(q.w, q.r, "/orcamento/"+strconv.FormatInt(revs[0].ID, 10), http.StatusSeeOther)
		return
	}
	v := &telaView{PodeTotal: q.nivel >= store.AcessoTotal, AnoNovo: domain.Now().Year(), Cortes: cortes(0)}
	v.Ok, v.Erro = m.host.LerAviso(q.w, q.r)
	m.pagina(q, "orcamento", "Orçamento Logística", v)
}

func cortes(atual int) []opt {
	out := []opt{{0, "Nenhum (o ano todo calculado)", atual == 0}}
	for i := 1; i <= 11; i++ {
		out = append(out, opt{i, "Até " + orcamento.NomeMes(i), atual == i})
	}
	return out
}

// carregarRev: a revisão, as premissas e o cálculo (na fechada, com os
// valores do fechamento).
func (m *Modulo) carregarRev(q *req, id int64) (*orcamento.Revisao, *orcamento.Dados, *orcamento.Resultado, error) {
	ctx := q.r.Context()
	rev, err := m.b.Revisao(ctx, id)
	if err != nil {
		return nil, nil, nil, err
	}
	d, err := m.b.Dados(ctx, id)
	if err != nil {
		return nil, nil, nil, err
	}
	r := orcamento.Calcular(rev, d)
	orcamento.AplicarCongelado(r, rev.Resultado)
	return rev, d, r, nil
}

func (m *Modulo) tela(q *req) {
	id, ok := idDaRota(q)
	if !ok {
		m.falha(q, orcamento.ErrNaoEncontrada)
		return
	}
	ctx := q.r.Context()
	rev, d, r, err := m.carregarRev(q, id)
	if err != nil {
		m.falha(q, err)
		return
	}
	revs, err := m.b.Revisoes(ctx)
	if err != nil {
		m.falha(q, err)
		return
	}
	aba := q.r.URL.Query().Get("aba")
	if !orcamento.AbaValida(aba) {
		aba = "resumo"
	}
	v := &telaView{Revs: revs, Rev: rev, Aba: aba, Edicao: q.nivel >= store.Edicao, PodeTotal: q.nivel >= store.AcessoTotal,
		AnoNovo: rev.Ano, Cortes: cortes(rev.MesCorte), Importar: RotaImportar, Diferencas: r.Diferencas}
	v.PodeEditar = v.Edicao && rev.Aberta()
	v.Ok, v.Erro = m.host.LerAviso(q.w, q.r)
	v.Checagens = orcamento.Checar(rev, d, r)
	for _, c := range v.Checagens {
		switch c.Nivel {
		case orcamento.NivelErro:
			v.NErros++
		case orcamento.NivelAviso:
			v.NAvisos++
		}
	}
	for _, a := range orcamento.Abas {
		av := abaView{Key: a.Key, Nome: a.Nome, On: a.Key == aba}
		if a.Key == "checagens" {
			switch {
			case v.NErros > 0:
				av.Badge, av.Tom = strconv.Itoa(v.NErros+v.NAvisos), "crit"
			case v.NAvisos > 0:
				av.Badge, av.Tom = strconv.Itoa(v.NAvisos), "warn"
			}
		}
		v.Abas = append(v.Abas, av)
	}
	switch aba {
	case "resumo":
		v.Resumo = montarResumo(rev, d, r, q.r.URL.Query().Get("p"))
	case "checagens":
	case "historico":
		v.Hist, v.HistTotal, err = m.b.Historico(ctx, id, 500)
		if err != nil {
			m.falha(q, err)
			return
		}
	default:
		v.Grades = orcamento.Grades(aba, rev, d, r, v.PodeEditar)
	}
	m.pagina(q, "orcamento", "Orçamento Logística · "+rev.Rotulo(), v)
}

// ── Memória de cálculo ──

type parcelaView struct {
	Rotulo, Formula, Valor string
	Fora                   bool
}

type memoriaView struct {
	Conta     orcamento.Conta
	Unidade   orcamento.Unidade
	Mes       string
	Realizado bool
	Congelado bool
	Parcelas  []parcelaView
	Total     string
	Fora      string
	Anterior  string
	Vol       *orcamento.Volumes
}

func (m *Modulo) memoria(q *req) {
	id, ok := idDaRota(q)
	if !ok {
		m.falha(q, orcamento.ErrNaoEncontrada)
		return
	}
	qs := q.r.URL.Query()
	conta, ok1 := orcamento.ContaPorCod(qs.Get("c"))
	un, ok2 := orcamento.UnidadePorCod(qs.Get("u"))
	mes, err := strconv.Atoi(qs.Get("m"))
	if !ok1 || !ok2 || err != nil || mes < 1 || mes > 12 {
		m.host.Falha(q.w, q.r, web.MsgUsuario("Célula inválida."), http.StatusBadRequest)
		return
	}
	rev, d, r, err := m.carregarRev(q, id)
	if err != nil {
		m.falha(q, err)
		return
	}
	v := &memoriaView{Conta: conta, Unidade: un, Mes: orcamento.NomeMes(mes) + "/" + strconv.Itoa(rev.Ano), Congelado: !rev.Aberta(),
		Anterior: domain.FmtCurrency(d.Val(orcamento.GAnt, un.Cod, conta.Cod, mes))}
	fora := 0.0
	if c := r.Celula(conta.Cod, un.Cod, mes); c != nil {
		v.Realizado = c.Realizado
		v.Total = domain.FmtCurrency(c.Valor)
		for _, p := range c.Parcelas {
			v.Parcelas = append(v.Parcelas, parcelaView{p.Rotulo, p.Formula, domain.FmtCurrency(p.Valor), p.Fora})
			if p.Fora {
				fora += p.Valor
			}
		}
	} else {
		v.Total = domain.FmtCurrency(0)
	}
	if fora != 0 {
		v.Fora = domain.FmtCurrency(fora)
	}
	if !v.Realizado {
		vol := r.Vol[un.Cod][mes]
		v.Vol = &vol
	}
	m.fragmento(q, "orc_memoria", v)
}

// ── Gravações ──

type respGravar struct {
	Ok    bool                   `json:"ok"`
	N     int                    `json:"n,omitempty"`
	Msg   string                 `json:"msg,omitempty"`
	Erros []orcamento.ErroCelula `json:"erros,omitempty"`
}

func jsonResp(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func (m *Modulo) gravar(q *req) {
	id, ok := idDaRota(q)
	if !ok {
		jsonResp(q.w, http.StatusNotFound, respGravar{Msg: "Revisão não encontrada."})
		return
	}
	var corpo struct {
		Alteracoes []orcamento.Alteracao `json:"alteracoes"`
	}
	if err := json.NewDecoder(io.LimitReader(q.r.Body, 4<<20)).Decode(&corpo); err != nil {
		jsonResp(q.w, http.StatusBadRequest, respGravar{Msg: "Pedido inválido. Recarregue a página e tente de novo."})
		return
	}
	if len(corpo.Alteracoes) == 0 {
		jsonResp(q.w, http.StatusOK, respGravar{Ok: true})
		return
	}
	if len(corpo.Alteracoes) > 20000 {
		jsonResp(q.w, http.StatusBadRequest, respGravar{Msg: "Alterações demais numa gravação."})
		return
	}
	for i := range corpo.Alteracoes {
		corpo.Alteracoes[i].SemConferir = false
	}
	n, erros, err := m.b.Gravar(q.r.Context(), q.autor(), id, corpo.Alteracoes, "valor")
	var e *orcamento.Erro
	switch {
	case errors.As(err, &e):
		jsonResp(q.w, http.StatusConflict, respGravar{Msg: e.Msg})
	case errors.Is(err, orcamento.ErrNaoEncontrada):
		jsonResp(q.w, http.StatusNotFound, respGravar{Msg: "Revisão não encontrada."})
	case err != nil:
		m.host.Logf("orçamento: gravar: %v", err)
		jsonResp(q.w, http.StatusInternalServerError, respGravar{Msg: "Não foi possível gravar. Tente de novo; nada foi gravado."})
	case len(erros) > 0:
		jsonResp(q.w, http.StatusUnprocessableEntity, respGravar{Msg: fmt.Sprintf("Nada foi gravado: %d célula(s) com problema. Corrija as marcadas em vermelho.", len(erros)), Erros: erros})
	default:
		m.host.Avisar(q.w, fmt.Sprintf("%d célula(s) gravada(s).", n), "")
		jsonResp(q.w, http.StatusOK, respGravar{Ok: true, N: n})
	}
}

func versaoForm(q *req) int { v, _ := strconv.Atoi(q.r.FormValue("versao")); return v }

func (m *Modulo) nova(q *req) {
	ano, _ := strconv.Atoi(q.r.FormValue("ano"))
	corte, _ := strconv.Atoi(q.r.FormValue("corte"))
	origem, _ := strconv.ParseInt(q.r.FormValue("origem"), 10, 64)
	id, err := m.b.Criar(q.r.Context(), q.autor(), orcamento.NovaRevisao{Ano: ano, Nome: q.r.FormValue("nome"), MesCorte: corte,
		Observacao: q.r.FormValue("obs"), Origem: origem, AnteriorDaOrigem: origem > 0 && q.r.FormValue("anterior") == "1"})
	if err != nil {
		back, _ := strconv.ParseInt(q.r.FormValue("voltar"), 10, 64)
		m.voltar(q, back, "", err, "")
		return
	}
	m.voltar(q, id, "", nil, "Revisão criada. Confira as premissas e as checagens.")
}

func (m *Modulo) editarRev(q *req) {
	id, _ := idDaRota(q)
	corte, _ := strconv.Atoi(q.r.FormValue("corte"))
	err := m.b.Editar(q.r.Context(), q.autor(), id, versaoForm(q), q.r.FormValue("nome"), corte, q.r.FormValue("obs"))
	m.voltar(q, id, q.r.FormValue("aba"), err, "Revisão alterada.")
}

func (m *Modulo) fechar(q *req) {
	id, _ := idDaRota(q)
	err := m.b.FecharRevisao(q.r.Context(), q.autor(), id, versaoForm(q))
	m.voltar(q, id, "", err, "Revisão fechada: os valores ficaram congelados e as premissas, travadas.")
}

func (m *Modulo) reabrir(q *req) {
	id, _ := idDaRota(q)
	err := m.b.Reabrir(q.r.Context(), q.autor(), id, versaoForm(q))
	m.voltar(q, id, "", err, "Revisão reaberta para alteração.")
}

func (m *Modulo) excluir(q *req) {
	id, _ := idDaRota(q)
	err := m.b.Excluir(q.r.Context(), q.autor(), id, versaoForm(q))
	if err != nil {
		m.voltar(q, id, "", err, "")
		return
	}
	m.voltar(q, 0, "", nil, "Revisão excluída.")
}

func (m *Modulo) importar(q *req) {
	if err := q.r.ParseMultipartForm(16 << 20); err != nil {
		m.host.Falha(q.w, q.r, web.MsgUsuario("Envie a planilha .xlsx (até 16 MB)."), http.StatusBadRequest)
		return
	}
	id, _ := strconv.ParseInt(q.r.FormValue("rev"), 10, 64)
	f, _, err := q.r.FormFile("arquivo")
	if err != nil {
		m.voltar(q, id, "", &orcamento.Erro{Msg: "Escolha a planilha .xlsx para importar."}, "")
		return
	}
	defer f.Close()
	dados, err := io.ReadAll(io.LimitReader(f, 16<<20))
	if err != nil {
		m.falha(q, err)
		return
	}
	rev, d, r, err := m.carregarRev(q, id)
	if err != nil {
		m.voltar(q, id, "", err, "")
		return
	}
	if !rev.Aberta() {
		m.voltar(q, id, "", &orcamento.Erro{Msg: "A revisão " + rev.Rotulo() + " está fechada. Reabra para importar."}, "")
		return
	}
	alts, rel, err := orcamento.LerPlanilha(dados, rev, d, r)
	if err != nil {
		m.voltar(q, id, "", err, "")
		return
	}
	n, erros, err := m.b.Gravar(q.r.Context(), q.autor(), id, alts, "importar")
	if err != nil {
		m.voltar(q, id, "", err, "")
		return
	}
	if len(erros) > 0 {
		var partes []string
		for i, e := range erros {
			if i == 8 {
				partes = append(partes, fmt.Sprintf("e mais %d", len(erros)-8))
				break
			}
			a := alts[e.N]
			partes = append(partes, orcamento.Descrever(orcamento.Chave{G: a.G, U: a.U, I: a.I, M: a.M})+": "+e.Msg)
		}
		m.voltar(q, id, "", &orcamento.Erro{Msg: fmt.Sprintf("Nada foi importado: %d célula(s) com problema. %s.", len(erros), strings.Join(partes, "; "))}, "")
		return
	}
	msg := fmt.Sprintf("Planilha importada: %d célula(s) alterada(s), em %d aba(s) lida(s).", n, len(rel.Abas))
	if len(rel.Ignoradas) > 0 {
		ig := rel.Ignoradas
		extra := ""
		if len(ig) > 5 {
			ig, extra = ig[:5], fmt.Sprintf(" e mais %d", len(rel.Ignoradas)-5)
		}
		msg += " Ignorado: " + strings.Join(ig, "; ") + extra + "."
	}
	m.voltar(q, id, "", nil, msg)
}

// ── Saídas ──

func (m *Modulo) baixar(q *req, gerar func(rev *orcamento.Revisao, d *orcamento.Dados, r *orcamento.Resultado) ([]byte, error), sufixo string) {
	id, ok := idDaRota(q)
	if !ok {
		m.falha(q, orcamento.ErrNaoEncontrada)
		return
	}
	rev, d, r, err := m.carregarRev(q, id)
	if err != nil {
		m.falha(q, err)
		return
	}
	b, err := gerar(rev, d, r)
	if err != nil {
		m.falha(q, err)
		return
	}
	q.w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	q.w.Header().Set("Content-Disposition", `attachment; filename="`+orcamento.NomeArquivo(rev, sufixo)+`"`)
	q.w.Header().Set("Cache-Control", "no-store")
	q.w.Write(b)
}

func (m *Modulo) planilha(q *req) { m.baixar(q, orcamento.PlanilhaRevisao, "premissas") }

func (m *Modulo) erp(q *req) {
	m.baixar(q, func(rev *orcamento.Revisao, _ *orcamento.Dados, r *orcamento.Resultado) ([]byte, error) {
		return orcamento.CargaERP(rev, r)
	}, "carga-ERP")
}

func (m *Modulo) freteVenda(q *req) {
	m.baixar(q, func(rev *orcamento.Revisao, _ *orcamento.Dados, r *orcamento.Resultado) ([]byte, error) {
		return orcamento.BIFreteVenda(rev, r)
	}, "BI-frete-venda")
}

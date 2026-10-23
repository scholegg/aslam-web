package webui

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"aslam/internal/averbacao"
	"aslam/internal/domain"
	"aslam/internal/store"
	"aslam/internal/web"
)

type mesOpt struct {
	Valor, Rotulo string
	Dias          int
	On            bool
}

// card: um status com a quantidade de dias (unidade × dia) nele.
type card struct {
	S, Nome, Tom, Icone string
	N                   int
	On                  bool
}

// resumoUnidade: o mês de uma unidade (como o GRÁFICO FATURAMENTO).
type resumoUnidade struct {
	U                                        averbacao.Unidade
	Faturamento, Averbado, Diferenca, Ocorr  float64
	Dias, Lancados, Divergentes, Ocorrencias int
}

// linha: um dia de uma unidade na tabela.
type linha struct {
	D    *averbacao.Dia
	ID   string // avb-sinop-20261009
	Pode bool
}

// telaView: a tela inteira (ou só o corpo, nas recargas).
type telaView struct {
	Meses        []mesOpt
	Comp         string // "2026-10"
	CompRotulo   string // "OUTUBRO/2026"
	U, S         string
	Unidades     []averbacao.Unidade
	Cards        []card
	Faturamento  float64
	Averbado     float64
	Diferenca    float64
	APendente    float64 // faturamento dos dias sem averbado lançado
	Resumo       []resumoUnidade
	Linhas       []linha
	Total        int // dias (unidade × dia) do mês, na unidade escolhida
	PodeEditar   bool
	PodeImportar bool
	Motivos      []string
	Regra        string
	Importacao   *averbacao.Importacao
	Ok, Erro     string
}

var icones = map[averbacao.Status]string{
	averbacao.Averbado: "entregue", averbacao.Justificado: "lista", averbacao.Divergente: "alerta", averbacao.Pendente: "relogio",
}

// competencia lida de "2026-10"; ok=false quando vazia ou inválida.
func competencia(s string) (ano, mes int, ok bool) {
	a, m, achou := strings.Cut(strings.TrimSpace(s), "-")
	if !achou {
		return 0, 0, false
	}
	ano, e1 := strconv.Atoi(a)
	mes, e2 := strconv.Atoi(m)
	return ano, mes, e1 == nil && e2 == nil && mes >= 1 && mes <= 12 && ano >= 2000 && ano <= 2100
}

func pad2(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

func idLinha(d *averbacao.Dia) string {
	return "avb-" + d.Unidade.Key + "-" + strings.ReplaceAll(d.Data, "-", "")
}

var semana = []string{"dom", "seg", "ter", "qua", "qui", "sex", "sáb"}

func diaSemana(iso string) string {
	t, err := time.ParseInLocation("2006-01-02", iso, domain.Loc)
	if err != nil {
		return ""
	}
	return semana[t.Weekday()]
}

// montar: a competência pedida (c) ou, sem ela, a atual (se tem dados) ou a
// última; u filtra a unidade e s o status.
func (m *Modulo) montar(q *req, c string) (*telaView, error) {
	ctx := q.r.Context()
	meses, err := m.b.Meses(ctx)
	if err != nil {
		return nil, err
	}
	v := &telaView{U: q.r.FormValue("u"), S: q.r.FormValue("s"), Unidades: averbacao.Unidades, PodeEditar: q.nivel >= store.Edicao,
		PodeImportar: q.nivel >= store.AcessoTotal, Motivos: averbacao.Motivos,
		Regra: fmt.Sprintf("NF-e transmitidas das empresas %s, itens das categorias %s, com destino fora de %s (exportação entra).",
			empresas(), averbacao.CategoriasTexto(), averbacao.UFForaDaAverbacao)}
	if _, ok := averbacao.UnidadePorKey(v.U); !ok {
		v.U = ""
	}
	if !averbacao.Status(v.S).Valido() {
		v.S = ""
	}
	ano, mes, ok := competencia(c)
	if !ok {
		agora := domain.Now()
		ano, mes = agora.Year(), int(agora.Month())
		tem := false
		for _, x := range meses {
			tem = tem || (x.Ano == ano && x.Mes == mes)
		}
		if !tem && len(meses) > 0 {
			ano, mes = meses[len(meses)-1].Ano, meses[len(meses)-1].Mes
		}
	}
	v.Comp = strconv.Itoa(ano) + "-" + pad2(mes)
	v.CompRotulo = strings.ToUpper(domain.MonthName(mes)) + "/" + strconv.Itoa(ano)
	for i := len(meses) - 1; i >= 0; i-- {
		x := meses[i]
		v.Meses = append(v.Meses, mesOpt{Valor: strconv.Itoa(x.Ano) + "-" + pad2(x.Mes), Rotulo: domain.MonthName(x.Mes) + "/" + strconv.Itoa(x.Ano),
			Dias: x.Dias, On: x.Ano == ano && x.Mes == mes})
	}
	ds, err := m.b.DiasDoMes(ctx, ano, mes)
	if err != nil {
		return nil, err
	}
	n := map[averbacao.Status]int{}
	resumo := map[string]*resumoUnidade{}
	for _, u := range averbacao.Unidades {
		resumo[u.Key] = &resumoUnidade{U: u}
	}
	for _, d := range ds {
		r := resumo[d.Unidade.Key]
		r.Faturamento += d.Faturamento
		if d.Status != averbacao.SemMovimento {
			r.Dias++
		}
		if d.Averbado != nil {
			r.Averbado += *d.Averbado
			r.Diferenca += *d.Diferenca()
			r.Lancados++
		}
		if d.Status == averbacao.Divergente {
			r.Divergentes++
		}
		r.Ocorrencias += len(d.Ocorrencias)
		r.Ocorr += d.ValorOcorrencias()
		if v.U != "" && d.Unidade.Key != v.U {
			continue
		}
		v.Total++
		n[d.Status]++
		v.Faturamento += d.Faturamento
		if d.Averbado != nil {
			v.Averbado += *d.Averbado
			v.Diferenca += *d.Diferenca()
		} else {
			v.APendente += d.Faturamento
		}
		if v.S != "" && string(d.Status) != v.S {
			continue
		}
		v.Linhas = append(v.Linhas, linha{D: d, ID: idLinha(d), Pode: v.PodeEditar})
	}
	for _, s := range averbacao.StatusCards {
		v.Cards = append(v.Cards, card{S: string(s), Nome: s.Nome(), Tom: s.Tom(), Icone: icones[s], N: n[s], On: v.S == string(s)})
	}
	for _, u := range averbacao.Unidades {
		v.Resumo = append(v.Resumo, *resumo[u.Key])
	}
	v.Importacao, err = m.b.UltimaImportacao(ctx)
	return v, err
}

func empresas() string {
	var s []string
	for _, u := range averbacao.Unidades {
		s = append(s, fmt.Sprintf("%d (%s)", u.Empresa, u.Nome))
	}
	return strings.Join(s[:len(s)-1], ", ") + " e " + s[len(s)-1]
}

// ── Telas ──

func (m *Modulo) tela(q *req) {
	v, err := m.montar(q, q.r.FormValue("c"))
	if err != nil {
		m.falha(q, err)
		return
	}
	v.Ok, v.Erro = m.host.LerAviso(q.w, q.r)
	m.pagina(q, "averbacao", "Controle de Averbação", v)
}

func (m *Modulo) tabela(q *req) {
	v, err := m.montar(q, q.r.FormValue("c"))
	if err != nil {
		m.falha(q, err)
		return
	}
	m.fragmento(q, "avb_tabela_resposta", v)
}

// notas: as notas do faturamento do dia (abre na linha).
func (m *Modulo) notas(q *req) {
	unidade, data := q.r.FormValue("u"), q.r.FormValue("d")
	if _, ok := averbacao.UnidadePorKey(unidade); !ok {
		m.falha(q, fmt.Errorf("unidade inválida: %q", unidade))
		return
	}
	ns, err := m.b.NotasDoDia(q.r.Context(), unidade, data)
	if err != nil {
		m.falha(q, err)
		return
	}
	total := 0.0
	for _, n := range ns {
		total += n.Valor
	}
	m.fragmento(q, "avb_notas", map[string]any{"Notas": ns, "Total": total})
}

// item responde a uma gravação: o dia (tbody) atualizado, os indicadores e
// o resumo do mês (fora da posição). msg: aviso de erro (o campo volta ao
// valor gravado).
func (m *Modulo) item(q *req, unidade, data, msg string) {
	v, err := m.montar(q, data[:min(7, len(data))])
	if err != nil {
		m.falha(q, err)
		return
	}
	d, err := m.b.Dia(q.r.Context(), unidade, data)
	if err != nil {
		m.falha(q, err)
		return
	}
	v.Linhas = []linha{{D: d, ID: idLinha(d), Pode: v.PodeEditar}}
	if msg != "" {
		m.host.Avisos(q.w, map[string]any{"toast": web.Toast(msg, "danger")})
	}
	m.fragmento(q, "avb_item_resposta", v)
}

// gravou: erro de validação ou conflito volta o dia com o aviso.
func (m *Modulo) gravou(q *req, unidade, data string, err error) {
	var e *averbacao.Erro
	switch {
	case err == nil:
		m.item(q, unidade, data, "")
	case errors.As(err, &e) && unidade != "" && len(data) == 10:
		m.item(q, unidade, data, e.Msg)
	default:
		m.falha(q, err)
	}
}

func (m *Modulo) dia(q *req) {
	unidade, data := q.r.FormValue("unidade"), q.r.FormValue("data")
	err := m.b.GravarDia(q.r.Context(), q.autor(), unidade, data, q.r.FormValue("campo"), q.r.FormValue("valor"), q.r.FormValue("orig"))
	if err != nil && !diaOk(unidade, data) {
		m.falha(q, err)
		return
	}
	m.gravou(q, unidade, data, err)
}

func diaOk(unidade, data string) bool {
	_, ok := averbacao.UnidadePorKey(unidade)
	_, err := time.Parse("2006-01-02", data)
	return ok && err == nil
}

func (m *Modulo) incluirOcorrencia(q *req) {
	unidade, data := q.r.FormValue("unidade"), q.r.FormValue("data")
	campos := map[string]string{}
	for _, c := range averbacao.CamposOcorrencia {
		campos[c.Chave] = q.r.FormValue(c.Chave)
	}
	_, err := m.b.IncluirOcorrencia(q.r.Context(), q.autor(), unidade, data, campos)
	if err != nil && !diaOk(unidade, data) {
		m.falha(q, err)
		return
	}
	m.gravou(q, unidade, data, err)
}

func (m *Modulo) campoOcorrencia(q *req) {
	id, ok := idDaRota(q)
	if !ok {
		m.falha(q, averbacao.ErrNaoEncontrada)
		return
	}
	o, err := m.b.Ocorrencia(q.r.Context(), id)
	if err != nil {
		m.falha(q, err)
		return
	}
	_, err = m.b.GravarOcorrencia(q.r.Context(), q.autor(), id, q.r.FormValue("campo"), q.r.FormValue("valor"), q.r.FormValue("orig"))
	m.gravou(q, o.Unidade, o.Data, err)
}

func (m *Modulo) excluirOcorrencia(q *req) {
	id, ok := idDaRota(q)
	if !ok {
		m.falha(q, averbacao.ErrNaoEncontrada)
		return
	}
	o, err := m.b.ExcluirOcorrencia(q.r.Context(), q.autor(), id)
	if err != nil {
		m.falha(q, err)
		return
	}
	m.item(q, o.Unidade, o.Data, "")
}

// importar: o relatório de notas do ERP (acesso total). Volta para a tela
// do mês importado, com o resumo.
func (m *Modulo) importar(q *req) {
	destino := "/averbacao"
	if c := q.r.URL.Query().Get("c"); c != "" {
		if _, _, ok := competencia(c); ok {
			destino += "?c=" + c
		}
	}
	q.r.Body = http.MaxBytesReader(q.w, q.r.Body, 40<<20)
	if err := q.r.ParseMultipartForm(8 << 20); err != nil {
		m.voltar(q, destino, "", &averbacao.Erro{Msg: "Arquivo grande demais (máximo 40 MB) ou envio interrompido."})
		return
	}
	file, hdr, err := q.r.FormFile("arquivo")
	if err != nil {
		m.voltar(q, destino, "", &averbacao.Erro{Msg: "Escolha o relatório .xlsx."})
		return
	}
	defer file.Close()
	rel, err := averbacao.Importar(q.r.Context(), m.b, q.autor(), file, filepath.Base(hdr.Filename), q.r.FormValue("controle") == "1", false)
	if err != nil {
		m.voltar(q, destino, "", err)
		return
	}
	msg := fmt.Sprintf("Relatório importado: %d nota(s) das unidades, emitidas de %s a %s (%d nova(s), %d atualizada(s)).",
		rel.Notas, averbacao.FmtData(rel.De), averbacao.FmtData(rel.Ate), rel.NotasNovas, rel.NotasAtualizadas)
	if rel.NotasEmDobro > 0 {
		msg += fmt.Sprintf(" %d nota(s) estavam coladas em dobro e contaram uma vez.", rel.NotasEmDobro)
	}
	if q.r.FormValue("controle") == "1" {
		msg += fmt.Sprintf(" Controle da planilha: %d dia(s) com averbado ou casco e %d ocorrência(s) gravados", rel.DiasControle, rel.OcorrenciasControle)
		if rel.DiasJaLancados > 0 {
			msg += fmt.Sprintf("; %d dia(s) já lançados ficaram como estavam", rel.DiasJaLancados)
		}
		msg += "."
		if len(rel.Diferencas) > 0 {
			msg += fmt.Sprintf(" Em %d dia(s) o faturamento da planilha não bate com o das notas: confira na tabela.", len(rel.Diferencas))
		}
	}
	if len(rel.De) >= 7 {
		destino = "/averbacao?c=" + rel.Ate[:7]
	}
	m.voltar(q, destino, msg, nil)
}

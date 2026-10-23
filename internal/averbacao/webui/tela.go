package webui

import (
	"fmt"
	"io"
	"math"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"aslam/internal/averbacao"
	"aslam/internal/domain"
	"aslam/internal/web"
)

// barra: uma barra dos gráficos (largura em % do maior valor).
type barra struct {
	Rotulo string
	Valor  float64
	Pct    float64
	Notas  int
}

// grupo: faturamento × averbado de uma unidade.
type grupo struct {
	U        averbacao.Unidade
	Fat, Av  barra
	Dif      float64
	DifTom   string // zero, falta, sobra
	SemAverb float64
	SemConta bool // nenhum dia da unidade com averbado: não há diferença a mostrar
}

// sit: um filtro de situação com a quantidade de dias nela.
type sit struct {
	S, Nome, Tom string
	N            int
}

// telaView: a página (sem conferência) ou o resultado de uma.
type telaView struct {
	Sits     []sit
	C        *averbacao.Conferencia
	Dados    string            // o arquivo lido, assinado (vai e volta)
	Valores  map[string]string // averbado digitado, por "unidade|data"
	Erros    map[string]string // averbado inválido, por "unidade|data"
	Grupos   []grupo
	Motivos  []barra
	Regra    string
	Unidades []averbacao.Unidade
}

var semana = []string{"dom", "seg", "ter", "qua", "qui", "sex", "sáb"}

func diaSemana(iso string) string {
	t, err := time.ParseInLocation("2006-01-02", iso, domain.Loc)
	if err != nil {
		return ""
	}
	return semana[t.Weekday()]
}

func tomDif(v float64) string {
	switch c := math.Round(v * 100); {
	case c == 0:
		return "zero"
	case c < 0:
		return "falta"
	}
	return "sobra"
}

func pct(v, max float64) float64 {
	if max <= 0 || v <= 0 {
		return 0
	}
	return math.Max(0.6, math.Round(v/max*1000)/10)
}

// montar: a página com a conferência c (nil: só o envio).
func montar(c *averbacao.Conferencia, dados string, valores, erros map[string]string) *telaView {
	v := &telaView{C: c, Dados: dados, Valores: valores, Erros: erros, Regra: averbacao.RegraTexto(), Unidades: averbacao.Unidades}
	if c == nil {
		return v
	}
	for _, s := range averbacao.Situacoes {
		v.Sits = append(v.Sits, sit{S: string(s), Nome: s.Nome(), Tom: s.Tom(), N: c.Contagem[s]})
	}
	max := 0.0
	for _, t := range c.PorUnidade {
		max = math.Max(max, math.Max(t.Faturamento, t.Averbado))
	}
	for _, t := range c.PorUnidade {
		v.Grupos = append(v.Grupos, grupo{U: t.U, Fat: barra{Valor: t.Faturamento, Pct: pct(t.Faturamento, max)},
			Av: barra{Valor: t.Averbado, Pct: pct(t.Averbado, max)}, Dif: t.Diferenca, DifTom: tomDif(t.Diferenca), SemAverb: t.SemAverbado,
			SemConta: t.Faturamento == 0 && t.Averbado == 0 && t.SemAverbado > 0})
	}
	maxM := 0.0
	for _, b := range c.PorMotivo {
		maxM = math.Max(maxM, b.Valor)
	}
	for _, b := range c.PorMotivo {
		v.Motivos = append(v.Motivos, barra{Rotulo: b.Rotulo, Valor: b.Valor, Pct: pct(b.Valor, maxM), Notas: b.Notas})
	}
	return v
}

// ── Telas ──

func (m *Modulo) tela(q *req) {
	m.pagina(q, "averbacao", "Conferência da Averbação", montar(nil, "", nil, nil))
}

// maxArquivos: o relatório do ERP e os do ATM (um por unidade) de uma vez.
const maxArquivos = 10

// conferir: os relatórios enviados (notas do ERP e, se houver, os do ATM),
// conferidos na hora (nada é gravado).
func (m *Modulo) conferir(q *req) {
	q.r.Body = http.MaxBytesReader(q.w, q.r.Body, 40<<20)
	if err := q.r.ParseMultipartForm(8 << 20); err != nil {
		m.falha(q, &averbacao.Erro{Msg: "Arquivos grandes demais (máximo 40 MB juntos) ou envio interrompido."})
		return
	}
	defer q.r.MultipartForm.RemoveAll()
	var es []averbacao.Entrada
	for _, campo := range []string{"arquivo", "atm"} {
		for _, fh := range q.r.MultipartForm.File[campo] {
			if len(es) == maxArquivos {
				m.falha(q, &averbacao.Erro{Msg: fmt.Sprintf("Envie no máximo %d arquivos de uma vez.", maxArquivos)})
				return
			}
			f, err := fh.Open()
			if err != nil {
				m.falha(q, err)
				return
			}
			b, err := io.ReadAll(f)
			f.Close()
			if err != nil {
				m.falha(q, err)
				return
			}
			es = append(es, averbacao.Entrada{Nome: filepath.Base(fh.Filename), Dados: b})
		}
	}
	if len(es) == 0 {
		m.falha(q, &averbacao.Erro{Msg: "Escolha o relatório de notas do ERP (.xlsx)."})
		return
	}
	a, err := averbacao.LerArquivos(es)
	if err != nil {
		m.falha(q, err)
		return
	}
	dados, err := a.Codificar(m.segredo)
	if err != nil {
		m.falha(q, err)
		return
	}
	valores := map[string]string{}
	for k, v := range a.Averbados {
		valores[k] = domain.FormatNumberBR(v, 2)
	}
	c := averbacao.Conferir(a, a.Averbados)
	msg := fmt.Sprintf("Relatório conferido: %d nota(s) de %s a %s.", len(a.Notas), averbacao.FmtData(a.De), averbacao.FmtData(a.Ate))
	for _, r := range a.ATM {
		msg += fmt.Sprintf(" ATM de %s: %d averbação(ões).", r.NomesUnidades(), r.Lidas)
	}
	if len(a.Averbados) > 0 {
		msg += fmt.Sprintf(" O averbado de %d dia(s) veio da aba de controle.", len(a.Averbados))
	}
	m.host.Avisos(q.w, map[string]any{"toast": web.Toast(msg, "success")})
	m.fragmento(q, "avb_resultado", montar(c, dados, valores, nil))
}

// lerAverbados: os campos "av:unidade|data" do formulário.
func lerAverbados(r *http.Request) (map[string]float64, map[string]string, map[string]string) {
	av, valores, erros := map[string]float64{}, map[string]string{}, map[string]string{}
	for k, vs := range r.PostForm {
		chave, ok := strings.CutPrefix(k, "av:")
		if !ok || len(vs) == 0 {
			continue
		}
		valores[chave] = strings.TrimSpace(vs[0])
		v, err := averbacao.LerDinheiro("Averbado", vs[0])
		switch {
		case err != nil:
			erros[chave] = err.Error()
		case v != nil:
			av[chave] = *v
		}
	}
	return av, valores, erros
}

// dadosDoFormulario: o arquivo assinado e os averbados digitados.
func (m *Modulo) dadosDoFormulario(q *req) (*averbacao.Conferencia, map[string]string, map[string]string, error) {
	if err := q.r.ParseForm(); err != nil {
		return nil, nil, nil, &averbacao.Erro{Msg: "Formulário inválido. Envie o relatório de novo."}
	}
	a, err := averbacao.Decodificar(q.r.PostFormValue("dados"), m.segredo)
	if err != nil {
		return nil, nil, nil, err
	}
	av, valores, erros := lerAverbados(q.r)
	return averbacao.Conferir(a, av), valores, erros, nil
}

// recalcular: a conferência de novo, com os averbados como estão na tela.
func (m *Modulo) recalcular(q *req) {
	c, valores, erros, err := m.dadosDoFormulario(q)
	if err != nil {
		m.falha(q, err)
		return
	}
	if len(erros) > 0 {
		var ks []string
		for k := range erros {
			ks = append(ks, k)
		}
		sort.Strings(ks)
		unidade, data, _ := strings.Cut(ks[0], "|")
		u, _ := averbacao.UnidadePorKey(unidade)
		m.host.Avisos(q.w, map[string]any{"toast": web.Toast(fmt.Sprintf("%s de %s em %s: digite um valor em reais (ex.: 1.234.567,89).",
			"Averbado", u.Nome, averbacao.FmtData(data)), "danger")})
	}
	m.fragmento(q, "avb_resultado", montar(c, q.r.PostFormValue("dados"), valores, erros))
}

// pdf: o relatório da conferência para baixar.
func (m *Modulo) pdf(q *req) {
	c, _, _, err := m.dadosDoFormulario(q)
	if err != nil {
		m.host.Falha(q.w, q.r, web.MsgUsuario(err.Error()), http.StatusUnprocessableEntity)
		return
	}
	b := c.PDF(q.u.Nome, domain.Now())
	nome := fmt.Sprintf("conferencia-averbacao-%s-a-%s.pdf", c.Arquivo.De, c.Arquivo.Ate)
	q.w.Header().Set("Content-Type", "application/pdf")
	q.w.Header().Set("Content-Disposition", `attachment; filename="`+nome+`"`)
	q.w.Header().Set("Cache-Control", "no-store")
	q.w.Write(b)
}

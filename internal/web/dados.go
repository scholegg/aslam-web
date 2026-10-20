package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"aslam/internal/domain"
	"aslam/internal/ops"
	"aslam/internal/store"
)

// ─────────────────────────────────────────────────────────────
//  ADMINISTRAÇÃO → DADOS COMPLETOS: as 44 colunas de um mês, com edição
// ─────────────────────────────────────────────────────────────

type dadosMes struct {
	Comp  store.Comp
	Nome  string
	Docs  int
	Atual bool
}

type dadosAno struct {
	Ano   int
	Meses []dadosMes
}

type dadosColuna struct {
	Key, Header, Letra, Dica string
	Tipo                     string // data, num ou texto: ordem dos valores no filtro
	Calc                     bool
	Largura                  int // px
}

type dadosLinha struct {
	ID, Versao int64
	N          int
	Celulas    []string
	Bloq       []string // por célula: motivo de não editar aqui (vazio = editável)
}

type dadosView struct {
	Anos    []dadosAno
	Comp    store.Comp
	Colunas []dadosColuna
	Linhas  []dadosLinha
	Largura int // da tabela inteira, em px
	Editar  bool
	Ok      string
}

// letraColuna: 1 → A, 27 → AA (como no Excel).
func letraColuna(n int) string {
	s := ""
	for n > 0 {
		n--
		s = string(rune('A'+n%26)) + s
		n /= 26
	}
	return s
}

func dicaColuna(f domain.Field) string {
	switch f.Kind {
	case domain.KDate:
		return "dd/mm/aaaa"
	case domain.KDateTime:
		return "dd/mm/aaaa hh:mm:ss"
	case domain.KNumber:
		return "ex.: 1234,56"
	case domain.KInt:
		return "número inteiro"
	}
	return ""
}

func dadosColunas() ([]dadosColuna, int) {
	cols := make([]dadosColuna, 0, len(domain.Fields))
	total := 56 // coluna do número da linha
	for _, f := range domain.Fields {
		w := int(f.Width*7) + 18
		if w < 70 {
			w = 70
		}
		if w > 320 {
			w = 320
		}
		tipo := "texto"
		switch f.Kind {
		case domain.KDate, domain.KDateTime:
			tipo = "data"
		case domain.KNumber, domain.KInt:
			tipo = "num"
		}
		cols = append(cols, dadosColuna{Key: f.Key, Header: f.Header, Letra: letraColuna(f.Col), Dica: dicaColuna(f), Tipo: tipo, Calc: f.Formula, Largura: w})
		total += w
	}
	return cols, total
}

func (s *Server) handleDados(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	v := dadosView{Editar: q.Get("editar") == "1", Ok: s.lerAviso(w, r).Ok}
	comps, err := s.st.Competencias(ctx)
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	pedido, _ := store.ParseComp(q.Get("c"))
	for _, ci := range comps {
		if len(v.Anos) == 0 || v.Anos[len(v.Anos)-1].Ano != ci.Ano {
			v.Anos = append(v.Anos, dadosAno{Ano: ci.Ano})
		}
		a := &v.Anos[len(v.Anos)-1]
		a.Meses = append(a.Meses, dadosMes{Comp: ci.Comp, Nome: domain.MonthName(ci.Mes), Docs: ci.Docs, Atual: ci.Comp == pedido})
		if ci.Comp == pedido {
			v.Comp = pedido
		}
	}
	if v.Comp.Valid() {
		trips, err := s.st.Trips(ctx, v.Comp)
		if err != nil {
			s.fail(w, r, err, http.StatusInternalServerError)
			return
		}
		v.Colunas, v.Largura = dadosColunas()
		v.Linhas = make([]dadosLinha, len(trips))
		for i, t := range trips {
			cel := make([]string, len(domain.Fields))
			for j, f := range domain.Fields {
				cel[j] = ops.TextoCelula(f, t)
			}
			v.Linhas[i] = dadosLinha{ID: t.ID, Versao: t.Versao, N: i + 1, Celulas: cel, Bloq: bloqueiosDaLinha(t)}
		}
	}
	s.page(w, r, "admin_dados", "Dados completos", v)
}

// bloqueiosDaLinha: peso e autorização ficam na nota; numa linha com várias
// notas (ou sem Documento) eles se editam em Dados Fiscais.
func bloqueiosDaLinha(t *domain.Trip) []string {
	if t.NotasTotal == 1 {
		return nil
	}
	motivo := fmt.Sprintf("Esta linha tem %d notas: edite nota a nota em Administração → Dados Fiscais.", t.NotasTotal)
	if t.NotasTotal == 0 {
		motivo = "A linha não tem Documento (número da nota): informe o Documento primeiro."
	}
	out := make([]string, len(domain.Fields))
	for j, f := range domain.Fields {
		if domain.CamposDaNota[f.Key] {
			out[j] = motivo
		}
	}
	return out
}

// Corpo do POST /admin/dados/gravar (JSON enviado pela tela).
type dadosGravarReq struct {
	Comp    string `json:"comp"`
	Edicoes []struct {
		ID    int64  `json:"id"`
		Campo string `json:"campo"`
		Valor string `json:"valor"`
		Orig  string `json:"orig"`
	} `json:"edicoes"`
	Novas []struct {
		Tmp     string            `json:"tmp"`
		Apos    int64             `json:"apos"`
		Origem  int64             `json:"origem"`
		Valores map[string]string `json:"valores"`
	} `json:"novas"`
	Exclusoes []struct {
		ID     int64 `json:"id"`
		Versao int64 `json:"versao"`
	} `json:"exclusoes"`
}

type dadosGravarResp struct {
	Ok    bool             `json:"ok"`
	Msg   string           `json:"msg"`
	Erros []ops.TabelaErro `json:"erros,omitempty"`
}

func (s *Server) handleDadosGravar(w http.ResponseWriter, r *http.Request) {
	responder := func(status int, resp dadosGravarResp) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(resp)
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<20)
	var req dadosGravarReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		responder(http.StatusBadRequest, dadosGravarResp{Msg: "Não foi possível ler as alterações enviadas. Recarregue a página."})
		return
	}
	comp, ok := store.ParseComp(req.Comp)
	if !ok || !comp.Valid() {
		responder(http.StatusBadRequest, dadosGravarResp{Msg: "Competência inválida."})
		return
	}
	g := ops.TabelaGravacao{Comp: comp}
	for _, e := range req.Edicoes {
		g.Edicoes = append(g.Edicoes, ops.TabelaEdicao{ID: e.ID, Campo: e.Campo, Valor: e.Valor, Orig: e.Orig})
	}
	for _, n := range req.Novas {
		g.Novas = append(g.Novas, ops.TabelaNova{Tmp: n.Tmp, Apos: n.Apos, Origem: n.Origem, Valores: n.Valores})
	}
	for _, x := range req.Exclusoes {
		g.Exclusoes = append(g.Exclusoes, ops.TabelaExclusao{ID: x.ID, Versao: x.Versao})
	}
	res, err := ops.GravarTabela(r.Context(), s.st, actorOf(r), g)
	var erros ops.ErrosTabela
	switch {
	case errors.As(err, &erros):
		responder(http.StatusUnprocessableEntity, dadosGravarResp{Msg: "Nada foi gravado: corrija as células marcadas e grave de novo.", Erros: erros})
	case err != nil && ops.IsUserError(err):
		responder(http.StatusUnprocessableEntity, dadosGravarResp{Msg: err.Error()})
	case err != nil:
		code := errorCode()
		s.logf("ERRO [%s] gravar tabela %s: %v", code, comp, err)
		responder(http.StatusInternalServerError, dadosGravarResp{Msg: "Erro interno ao gravar (código " + code + "). Nada foi gravado."})
	default:
		msg := strings.TrimSpace(res.Mensagem())
		s.avisar(w, msg, "") // a página recarregada mostra o aviso
		responder(http.StatusOK, dadosGravarResp{Ok: true, Msg: msg})
	}
}

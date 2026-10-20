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
//  ADMINISTRAÇÃO → DADOS FISCAIS: o banco fiscal de um mês, na mesma
//  tabela de Dados completos. Duas visões: uma linha por NOTA (unidade,
//  chave, peso, autorização, CTe do frete) ou por ENTREGA (descarga,
//  diferença, CTe das diárias e da devolução).
// ─────────────────────────────────────────────────────────────

type fiscaisView struct {
	Anos     []dadosAno
	Comp     store.Comp
	Visao    string
	Colunas  []dadosColuna
	Linhas   []fiscalLinha
	Largura  int
	Editar   bool
	Ok       string
	Unidades string

	// Resumo do mês.
	Notas, NotasComPeso, NotasComCTe, NotasSemUnidade int
	LinhasParciais                                     int
}

type fiscalLinha struct {
	ID      int64
	N       int
	Celulas []string
}

// fcol: coluna da tela; ro = informativa (vem do painel ou é calculada).
func fcol(key, header, dica, tipo string, largura int, ro bool) dadosColuna {
	return dadosColuna{Key: key, Header: header, Dica: dica, Tipo: tipo, Largura: largura, Calc: ro}
}

var colunasNotas = []dadosColuna{
	fcol("ae", "Aut. de embarque", "", "texto", 130, true),
	fcol("documento", "Documento (linha)", "", "texto", 150, true),
	fcol("numero", "Nota", "", "num", 90, true),
	fcol("destinatario", "Destinatário", "", "texto", 220, true),
	fcol("cidadeOrigem", "Cidade origem", "", "texto", 120, true),
	fcol("placa", "Placa", "", "texto", 90, true),
	fcol(ops.NotaUnidade, "Unidade emitente", "Matupá, Nova Canaã do Norte ou Sinop", "texto", 160, false),
	fcol(ops.NotaChave, "Chave de acesso", "44 dígitos", "texto", 330, false),
	fcol(ops.NotaPeso, "Peso (kg)", "ex.: 1234,567", "num", 110, false),
	fcol(ops.NotaAutorizacao, "Autorização NF-e", "dd/mm/aaaa hh:mm:ss", "data", 160, false),
	fcol(ops.NotaCteFrete, "CTe do frete", "número do CT-e", "texto", 130, false),
	fcol("alterado", "Última alteração", "", "texto", 190, true),
}

var colunasEntregas = []dadosColuna{
	fcol("ae", "Aut. de embarque", "", "texto", 130, true),
	fcol("documento", "Documento", "", "texto", 150, true),
	fcol("destinatario", "Destinatário", "", "texto", 220, true),
	fcol("notas", "Notas", "", "texto", 150, true),
	fcol("peso", "Peso (soma, kg)", "", "num", 120, true),
	fcol("gastosDescargas", "Valor Descarga", "ex.: 1234,56", "num", 130, false),
	fcol("valorDifDescarga", "Valor Dif Descarga", "ex.: -20,00", "num", 140, false),
	fcol("cteDiarias", "CTe Diárias", "", "texto", 130, false),
	fcol("cteFreteDevolucao", "CTe Frete Devolução", "", "texto", 150, false),
}

func larguraTotal(cols []dadosColuna) int {
	total := 56
	for _, c := range cols {
		total += c.Largura
	}
	return total
}

func (s *Server) handleFiscais(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	v := fiscaisView{Editar: q.Get("editar") == "1", Ok: s.lerAviso(w, r).Ok, Visao: ops.VisaoNotas,
		Unidades: strings.Join(domain.UnidadesEmitentes, ", ")}
	if q.Get("v") == ops.VisaoEntregas {
		v.Visao = ops.VisaoEntregas
	}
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
		notas, err := s.st.NotasDaCompetencia(ctx, v.Comp)
		if err != nil {
			s.fail(w, r, err, http.StatusInternalServerError)
			return
		}
		for _, n := range notas {
			v.Notas++
			if n.Peso != nil {
				v.NotasComPeso++
			}
			if n.CteFrete != "" {
				v.NotasComCTe++
			}
			if n.Unidade == "" {
				v.NotasSemUnidade++
			}
		}
		if v.Visao == ops.VisaoEntregas {
			trips, err := s.st.Trips(ctx, v.Comp)
			if err != nil {
				s.fail(w, r, err, http.StatusInternalServerError)
				return
			}
			v.Colunas = colunasEntregas
			for i, t := range trips {
				if t.PesoParcial() {
					v.LinhasParciais++
				}
				cel := make([]string, len(v.Colunas))
				for j, c := range v.Colunas {
					switch c.Key {
					case "ae":
						cel[j] = t.AutEmbarque
					case "documento":
						cel[j] = t.Documento
					case "destinatario":
						cel[j] = t.Destinatario
					case "notas":
						cel[j] = resumoNotas(t)
					default:
						cel[j] = ops.TextoCelula(*domain.FieldByKey(c.Key), t)
					}
				}
				v.Linhas = append(v.Linhas, fiscalLinha{ID: t.ID, N: i + 1, Celulas: cel})
			}
		} else {
			v.Colunas = colunasNotas
			for i, n := range notas {
				cel := make([]string, len(v.Colunas))
				for j, c := range v.Colunas {
					switch c.Key {
					case "ae":
						cel[j] = n.AE
					case "documento":
						cel[j] = n.Documento
					case "numero":
						cel[j] = n.Numero
					case "destinatario":
						cel[j] = n.Destinatario
					case "cidadeOrigem":
						cel[j] = n.CidadeOrigem
					case "placa":
						cel[j] = n.Placa
					case "alterado":
						if n.AlteradoPor != "" && !n.AlteradoEm.IsZero() {
							cel[j] = n.AlteradoPor + " · " + n.AlteradoEm.In(domain.Loc).Format("02/01/2006 15:04")
						}
					default:
						cel[j] = ops.TextoNota(c.Key, n.Nota)
					}
				}
				v.Linhas = append(v.Linhas, fiscalLinha{ID: n.ID, N: i + 1, Celulas: cel})
			}
		}
		v.Largura = larguraTotal(v.Colunas)
	}
	s.page(w, r, "admin_fiscais", "Dados Fiscais", v)
}

// resumoNotas: "2 notas · 1 com peso" (ou "1 nota").
func resumoNotas(t *domain.Trip) string {
	switch {
	case t.NotasTotal == 0:
		return "sem nota"
	case t.NotasTotal == 1:
		return "1 nota"
	case t.NotasComPeso == t.NotasTotal:
		return fmt.Sprintf("%d notas", t.NotasTotal)
	}
	return fmt.Sprintf("%d notas · %d com peso", t.NotasTotal, t.NotasComPeso)
}

// Corpo do POST /admin/fiscais/gravar (o mesmo JSON de Dados completos,
// com a visão; linhas novas e exclusões não existem aqui).
type fiscaisGravarReq struct {
	Comp    string `json:"comp"`
	Visao   string `json:"visao"`
	Edicoes []struct {
		ID    int64  `json:"id"`
		Campo string `json:"campo"`
		Valor string `json:"valor"`
		Orig  string `json:"orig"`
	} `json:"edicoes"`
}

func (s *Server) handleFiscaisGravar(w http.ResponseWriter, r *http.Request) {
	responder := func(status int, resp dadosGravarResp) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(resp)
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<20)
	var req fiscaisGravarReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		responder(http.StatusBadRequest, dadosGravarResp{Msg: "Não foi possível ler as alterações enviadas. Recarregue a página."})
		return
	}
	comp, ok := store.ParseComp(req.Comp)
	if !ok {
		responder(http.StatusBadRequest, dadosGravarResp{Msg: "Competência inválida."})
		return
	}
	if req.Visao != ops.VisaoNotas && req.Visao != ops.VisaoEntregas {
		responder(http.StatusBadRequest, dadosGravarResp{Msg: "Visão inválida. Recarregue a página."})
		return
	}
	var eds []ops.TabelaEdicao
	for _, e := range req.Edicoes {
		eds = append(eds, ops.TabelaEdicao{ID: e.ID, Campo: e.Campo, Valor: e.Valor, Orig: e.Orig})
	}
	res, err := ops.GravarFiscais(r.Context(), s.st, actorOf(r), comp, req.Visao, eds)
	var erros ops.ErrosTabela
	switch {
	case errors.As(err, &erros):
		responder(http.StatusUnprocessableEntity, dadosGravarResp{Msg: "Nada foi gravado: corrija as células marcadas e grave de novo.", Erros: erros})
	case err != nil && ops.IsUserError(err):
		responder(http.StatusUnprocessableEntity, dadosGravarResp{Msg: err.Error()})
	case errors.As(err, new(*store.MsgErro)):
		responder(http.StatusUnprocessableEntity, dadosGravarResp{Msg: err.Error()})
	case err != nil:
		code := errorCode()
		s.logf("ERRO [%s] gravar dados fiscais %s: %v", code, comp, err)
		responder(http.StatusInternalServerError, dadosGravarResp{Msg: "Erro interno ao gravar (código " + code + "). Nada foi gravado."})
	default:
		msg := strings.TrimSpace(res.Mensagem())
		s.avisar(w, msg, "") // a página recarregada mostra o aviso
		responder(http.StatusOK, dadosGravarResp{Ok: true, Msg: msg})
	}
}

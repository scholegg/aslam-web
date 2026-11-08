package web

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"aslam/internal/domain"
	"aslam/internal/ops"
	"aslam/internal/store"
)

// ─────────────────────────────────────────────────────────────
//  JANELA DE EDIÇÃO DA LINHA (painel, Ctrl+Alt+E): os campos de Dados
//  completos e as notas de Dados Fiscais da linha selecionada, no estilo da
//  Nova carga do WMS. Cada campo se edita com a permissão da tela de onde
//  vem (Edição em Dados completos ou em Dados Fiscais); sem ela, aparece
//  só para leitura. A Previsão de Início se edita aqui (leva a linha para
//  o mês dela). O seletor das consultas à OpenTech fica no rodapé.
// ─────────────────────────────────────────────────────────────

// secoesLinha: os campos do painel na janela, por assunto (ordem da
// planilha dentro de cada um).
var secoesLinha = []struct {
	Titulo string
	Secao  string // cor do marcador (classes s-* da Nova carga do WMS)
	Campos []string
}{
	{"Viagem", "logistica", []string{"cidadeOrigem", "autEmbarque", "situacao", "situacaoTempoEntregaTratativa", "documento", "destinatario",
		"cidadeDestinatario", "estadoDestinatario", "motorista", "placaVeiculo", "placaCarreta", "transportadora"}},
	{"Datas", "patio", []string{"dataPedido", "previsaoInicio", "inicioViagem", "previsaoEntrega", "chegadaCliente", "dataHoraInicio",
		"saidaCliente", "semanaEmbarque", "semanaEntrega", "revisada"}},
	{"Diárias e descarga", "fiscal", []string{"horasNaDiaria", "valorAutorizado", "cteDiarias", "valorDifDescarga",
		"obsValorDescarga", "local", "areaResponsavel", "motivo", "temDiarias", "temDescarga", "mesCompetencia"}},
	{"Comercial", "embarque", []string{"comercial", "pedido"}},
	{"Frete da devolução", "sanitaria", []string{"valorFreteDevolucao", "cteFreteDevolucao"}},
}

// secoesLinha não tem os campos com botão na linha do painel
// (ops.ComBotaoNaLinha: Observações, Devolução e Descarga).

// camposLargos: textos longos, em duas colunas da janela.
var camposLargos = map[string]bool{"destinatario": true, "transportadora": true, "obsValorDescarga": true}

type linhaCampo struct {
	Key, Rotulo, Letra string
	Valor, Orig        string // o que vai no campo e o que a janela mostrou ao abrir
	Dica, Mascara      string
	Opcoes             []string // lista fechada (Situação tempo entrega/tratativa)
	Pode               bool
	Motivo             string // por que não se edita
	Erro               string
	Largo              bool // duas colunas
}

type linhaSecao struct {
	Titulo, Secao string
	Campos        []linhaCampo
}

type linhaNota struct {
	ID     int64
	Numero string
	Campos []linhaCampo
}

type linhaView struct {
	T                     *domain.Trip
	Comp                  string
	Secoes                []linhaSecao
	Notas                 []linhaNota
	PesoTotal, Autorizada string // da linha (soma e a mais recente das notas)
	PodeCampos, PodeNotas bool
	Erro                  string // aviso geral da gravação recusada
	Pausa                 bool   // o seletor das consultas à OpenTech
}

// podeEditarLinha: Edição em Dados completos e em Dados Fiscais.
func podeEditarLinha(u *store.User) (campos, notas bool) {
	return u.Pode("admin_dados", store.Edicao), u.Pode("admin_fiscais", store.Edicao)
}

func mascaraDe(f *domain.Field) string {
	switch f.Kind {
	case domain.KDateTime:
		return "datahora"
	case domain.KDate:
		return "data"
	}
	return ""
}

// montarLinha: a janela com os valores do banco; digitado (nome do campo →
// valor) e erros (campo ou nota|campo → mensagem) refazem a janela depois
// de uma gravação recusada, com o que a pessoa digitou.
func (s *Server) montarLinha(t *domain.Trip, notas []store.Nota, u *store.User, digitado map[string]string, orig map[string]string, erros map[string]string) *linhaView {
	podeCampos, podeNotas := podeEditarLinha(u)
	v := &linhaView{T: t, Comp: domain.MonthName(t.Mes) + "/" + strconv.Itoa(t.Ano), PodeCampos: podeCampos, PodeNotas: podeNotas,
		PesoTotal: domain.FmtPesoKg(t.Peso), Autorizada: domain.FmtDateFull(t.DataHoraNfe), Pausa: s.pausa != nil}
	for _, sec := range secoesLinha {
		ls := linhaSecao{Titulo: sec.Titulo, Secao: sec.Secao}
		for _, key := range sec.Campos {
			f := domain.FieldByKey(key)
			if f == nil {
				continue
			}
			c := linhaCampo{Key: key, Rotulo: f.Header, Letra: letraColuna(f.Col), Dica: dicaColuna(*f), Mascara: mascaraDe(f),
				Largo: camposLargos[key]}
			c.Orig = ops.TextoCelula(*f, t)
			if o, ok := orig[key]; ok {
				c.Orig = o
			}
			c.Valor = c.Orig
			if d, ok := digitado[key]; ok {
				c.Valor = d
			}
			if _, motivo := ops.CampoLinha(key); motivo != "" {
				c.Motivo = motivo
			} else {
				c.Pode = podeCampos || (domain.CamposDaEntrega[key] && podeNotas)
				if !c.Pode {
					c.Motivo = "Edita quem tem Edição em Dados completos."
				}
			}
			if key == "situacaoTempoEntregaTratativa" {
				c.Opcoes = ops.SituacoesTempoNaLinha
			}
			c.Erro = erros[key]
			ls.Campos = append(ls.Campos, c)
		}
		v.Secoes = append(v.Secoes, ls)
	}
	for _, n := range notas {
		ln := linhaNota{ID: n.ID, Numero: n.Numero}
		for _, k := range ops.CamposNota {
			nome := "nota_" + strconv.FormatInt(n.ID, 10) + "_" + k
			c := linhaCampo{Key: nome, Rotulo: rotuloCampoNota(k), Orig: ops.TextoNota(k, n), Pode: podeNotas}
			if o, ok := orig[nome]; ok {
				c.Orig = o
			}
			c.Valor = c.Orig
			if d, ok := digitado[nome]; ok {
				c.Valor = d
			}
			switch k {
			case ops.NotaUnidade:
				// Só leitura: vem da DANFE (Dados Fiscais corrige).
				c.Pode, c.Motivo = false, ops.MsgUnidadeNaLinha
			case ops.NotaPeso:
				c.Dica = "kg, ex.: 1234,567"
			case ops.NotaAutorizacao:
				c.Dica, c.Mascara = "dd/mm/aaaa hh:mm:ss", "datahora"
			case ops.NotaCteFrete:
				c.Dica = "número do CT-e"
			}
			if !podeNotas && c.Motivo == "" {
				c.Motivo = "Edita quem tem Edição em Dados Fiscais."
			}
			c.Erro = erros[nome]
			ln.Campos = append(ln.Campos, c)
		}
		v.Notas = append(v.Notas, ln)
	}
	return v
}

func rotuloCampoNota(k string) string {
	switch k {
	case ops.NotaUnidade:
		return "Unidade emitente"
	case ops.NotaPeso:
		return "Peso"
	case ops.NotaAutorizacao:
		return "Autorização NF-e"
	case ops.NotaCteFrete:
		return "CTe do frete"
	}
	return k
}

// GET /viagens/{id}/dados: a janela, para quem edita Dados completos ou
// Dados Fiscais.
func (s *Server) handleLinha(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	if c, n := podeEditarLinha(u); !c && !n {
		s.fail(w, r, &userMsg{"A edição da linha é para quem tem Edição em Dados completos ou em Dados Fiscais."}, http.StatusForbidden)
		return
	}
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
	ns, err := s.st.NotasDe(r.Context(), []int64{id})
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	s.fragment(w, r, "modal_linha", s.montarLinha(t, ns[id], u, nil, nil, nil))
}

// POST /viagens/{id}/dados: só os campos que mudaram vão para a gravação
// (com o valor que a janela mostrou, para apontar quem alterou depois).
// Recusada, a janela volta com o que foi digitado e o erro em cada campo.
func (s *Server) handleLinhaSalvar(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	podeCampos, podeNotas := podeEditarLinha(u)
	if !podeCampos && !podeNotas {
		s.fail(w, r, &userMsg{"A edição da linha é para quem tem Edição em Dados completos ou em Dados Fiscais."}, http.StatusForbidden)
		return
	}
	id, err := pathID(r)
	if err != nil {
		s.fail(w, r, err, http.StatusNotFound)
		return
	}
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, &userMsg{"Não foi possível ler o formulário."}, http.StatusBadRequest)
		return
	}
	g := ops.LinhaGravacao{ID: id, PodeCampos: podeCampos, PodeNotas: podeNotas}
	digitado, orig := map[string]string{}, map[string]string{}
	for nome, vals := range r.PostForm {
		if !strings.HasPrefix(nome, "v_") || len(vals) == 0 {
			continue
		}
		campo := strings.TrimPrefix(nome, "v_")
		valor, o := vals[0], r.PostForm.Get("o_"+campo)
		digitado[campo], orig[campo] = valor, o
		norm := func(x string) string { return strings.TrimSpace(strings.ReplaceAll(x, "\r\n", "\n")) }
		if norm(valor) == norm(o) {
			continue // não mexeu
		}
		if rest, ok := strings.CutPrefix(campo, "nota_"); ok {
			idNota, chave, ok := strings.Cut(rest, "_")
			nid, err := strconv.ParseInt(idNota, 10, 64)
			if !ok || err != nil {
				continue
			}
			g.Notas = append(g.Notas, ops.TabelaEdicao{ID: nid, Campo: chave, Valor: valor, Orig: o})
			continue
		}
		g.Campos = append(g.Campos, ops.TabelaEdicao{ID: id, Campo: campo, Valor: valor, Orig: o})
	}
	res, err := ops.GravarLinha(r.Context(), s.st, actorOf(r), g)
	var erros ops.ErrosTabela
	if errors.As(err, &erros) {
		t, errT := s.st.Trip(r.Context(), id)
		ns, errN := s.st.NotasDe(r.Context(), []int64{id})
		if errT != nil || errN != nil {
			s.fail(w, r, err, http.StatusUnprocessableEntity)
			return
		}
		porCampo := map[string]string{}
		for _, e := range erros {
			k := e.Campo
			if e.ID != 0 { // erro de nota (os campos da linha vêm sem ID)
				k = "nota_" + strconv.FormatInt(e.ID, 10) + "_" + e.Campo
			}
			porCampo[k] = e.Msg
		}
		v := s.montarLinha(t, ns[id], u, digitado, orig, porCampo)
		v.Erro = "Nada foi gravado: corrija os campos marcados e grave de novo."
		s.fragment(w, r, "modal_linha", v)
		return
	}
	if err != nil {
		s.fail(w, r, err, http.StatusUnprocessableEntity)
		return
	}
	s.done(w, triggers{"toast": toastOK(res.Mensagem()), "modal-fechar": "linhaOverlay", "viagens-changed": id})
}

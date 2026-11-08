package ops

import (
	"context"
	"fmt"
	"strings"

	"aslam/internal/domain"
	"aslam/internal/store"
)

// ─────────────────────────────────────────────────────────────
//  JANELA DE EDIÇÃO DA LINHA (painel, Ctrl+Alt+E): as colunas de Dados
//  completos e as notas de Dados Fiscais de uma linha, numa gravação só.
//  Diferente da tabela de Dados completos, aqui a Previsão de Início se
//  edita, e a linha vai para o mês da nova previsão.
// ─────────────────────────────────────────────────────────────

// AcaoEditarLinha: a ação da auditoria das gravações desta janela (conta
// como edição à mão: a sincronização com a OpenTech não sobrescreve).
const AcaoEditarLinha = "editar_linha"

// EditavelNaLinha: campos que a janela edita além dos de Dados completos.
var EditavelNaLinha = map[string]bool{"previsaoInicio": true}

// SituacoesTempoNaLinha: a lista da Situação tempo entrega/tratativa na
// janela (como a sincronização com a OpenTech grava). Outro valor que a
// linha já tenha (ADIANTADA, vazio) fica como está, se não for trocado.
var SituacoesTempoNaLinha = []string{"NO PRAZO", "ATRASADA", "POSSÍVEL ATRASO"}

// situacaoTempoDaLista: o valor da lista, como gravado (sem acento e em
// minúsculas também vale); ok false fora da lista.
func situacaoTempoDaLista(v string) (string, bool) {
	n := domain.NormalizeStatus(v)
	for _, s := range SituacoesTempoNaLinha {
		if domain.NormalizeStatus(s) == n {
			return s, true
		}
	}
	return "", false
}

// MsgUnidadeNaLinha: a Unidade emitente vem da DANFE e não se edita na
// janela da linha (Administração → Dados Fiscais corrige).
const MsgUnidadeNaLinha = "A Unidade emitente vem da DANFE e não se edita aqui."

// ComBotaoNaLinha: campos que já têm botão na linha do painel (Observações,
// Devolução e Descarga): ficam fora da janela.
var ComBotaoNaLinha = map[string]bool{"observacoes": true, "casoDevolucao": true, "obsDevolucao": true, "gastosDescargas": true, "motivoDescarga": true}

// CampoLinha: o campo do painel que a janela edita (nil e o motivo quando
// não edita). Peso e autorização vão nota a nota, na seção das notas.
func CampoLinha(key string) (*domain.Field, string) {
	f := domain.FieldByKey(key)
	switch {
	case f == nil:
		return nil, "Campo desconhecido: " + key + "."
	case f.Formula:
		return nil, f.Header + " é calculado."
	case ComBotaoNaLinha[key]:
		return nil, f.Header + " se edita pelo botão da linha no painel."
	case domain.CamposDaNota[key]:
		return nil, f.Header + " é informado nota a nota, nas notas fiscais da linha."
	case domain.SoLeituraNaTabela[key] && !EditavelNaLinha[key]:
		return nil, f.Header + " vem da OpenTech e não se edita."
	}
	return f, ""
}

// LinhaGravacao: o que a janela mandou. Campos: as colunas do painel (ID
// ignorado); Notas: os campos das notas (ID = nota). PodeCampos: Edição em
// Dados completos; PodeNotas: Edição em Dados Fiscais (os campos da entrega,
// como a descarga, valem com qualquer um dos dois).
type LinhaGravacao struct {
	ID         int64
	Campos     []TabelaEdicao
	Notas      []TabelaEdicao
	PodeCampos bool
	PodeNotas  bool
}

// LinhaResultado: o que foi gravado e, se a Previsão de Início mudou de mês,
// para onde a linha foi.
type LinhaResultado struct {
	TabelaResultado
	MovidaPara *store.Comp
}

// Mensagem para a tela.
func (r *LinhaResultado) Mensagem() string {
	if r.Celulas == 0 {
		return "Nada mudou: os valores digitados são iguais aos do banco."
	}
	m := fmt.Sprintf("Gravado: %d campo(s) alterado(s).", r.Celulas)
	if r.MovidaPara != nil {
		m += fmt.Sprintf(" A linha foi para %s/%d, o mês da nova Previsão de Início.", strings.ToLower(domain.MonthName(r.MovidaPara.Mes)), r.MovidaPara.Ano)
	}
	return m
}

// GravarLinha valida tudo (permissões, valores e conflitos com quem alterou
// depois que a janela abriu) e, sem problema nenhum, grava numa transação:
// as notas, a linha (com a ação editar_linha) e as semanas da AE.
func GravarLinha(ctx context.Context, s *store.Store, actor store.Actor, g LinhaGravacao) (*LinhaResultado, error) {
	res := &LinhaResultado{}
	err := s.Write(ctx, actor, func(tx *store.Tx) error {
		tx.SetKind("viagens")
		t, err := tx.TripForUpdate(g.ID)
		if err == store.ErrNotFound {
			return Userf("Esta linha não existe mais (foi excluída por outra pessoa). Feche a janela e recarregue o painel.")
		}
		if err != nil {
			return err
		}
		var erros ErrosTabela
		depois := t.Clone()
		mudou := false
		explicitas := map[string]domain.Value{} // semanas digitadas: valem sobre o recálculo
		recalcular := false
		for _, ed := range g.Campos {
			f, msg := CampoLinha(ed.Campo)
			if f == nil {
				erros = append(erros, TabelaErro{Campo: ed.Campo, Msg: msg})
				continue
			}
			pode := g.PodeCampos || (domain.CamposDaEntrega[f.Key] && g.PodeNotas)
			if !pode {
				erros = append(erros, TabelaErro{Campo: ed.Campo, Msg: "Você não tem Edição em Dados completos para alterar " + f.Header + "."})
				continue
			}
			if atual := TextoCelula(*f, t); atual != strings.ReplaceAll(ed.Orig, "\r\n", "\n") {
				erros = append(erros, TabelaErro{Campo: ed.Campo, Msg: fmt.Sprintf("%s foi alterado por %s às %s para \"%s\", depois que você abriu a janela.",
					f.Header, t.AtualizadoPor, t.AtualizadoEm.In(domain.Loc).Format("15:04"), atual)})
				continue
			}
			if f.Key == "situacaoTempoEntregaTratativa" {
				s, ok := situacaoTempoDaLista(ed.Valor)
				if !ok {
					erros = append(erros, TabelaErro{Campo: ed.Campo, Msg: "Escolha " + strings.Join(SituacoesTempoNaLinha, ", ") + "."})
					continue
				}
				ed.Valor = s
			}
			v, err := valorCelula(f, ed.Valor)
			if err != nil {
				erros = append(erros, TabelaErro{Campo: ed.Campo, Msg: err.Error()})
				continue
			}
			if f.Key == "semanaEmbarque" || f.Key == "semanaEntrega" {
				explicitas[f.Key] = v
			}
			if mesmoValor(f, v, t.Get(f.Key)) {
				continue
			}
			_ = depois.Set(f.Key, v)
			mudou = true
			if afetamSemanas[f.Key] {
				recalcular = true
			}
		}

		notas, err := tx.NotasDaViagem(t.ID)
		if err != nil {
			return err
		}
		porID := make(map[int64]store.Nota, len(notas))
		for _, n := range notas {
			porID[n.ID] = n
		}
		type alt struct{ antes, depois store.Nota }
		alts := map[int64]*alt{}
		var ordem []int64
		for _, ed := range g.Notas {
			n, ok := porID[ed.ID]
			if !ok {
				erros = append(erros, TabelaErro{ID: ed.ID, Campo: ed.Campo, Msg: "Esta nota não é mais da linha (o Documento mudou). Feche a janela e abra de novo."})
				continue
			}
			if !g.PodeNotas {
				erros = append(erros, TabelaErro{ID: ed.ID, Campo: ed.Campo, Msg: "Você não tem Edição em Dados Fiscais para alterar as notas."})
				continue
			}
			if ed.Campo == NotaUnidade {
				erros = append(erros, TabelaErro{ID: ed.ID, Campo: ed.Campo, Msg: MsgUnidadeNaLinha})
				continue
			}
			a := alts[ed.ID]
			if a == nil {
				a = &alt{antes: n, depois: n}
				alts[ed.ID] = a
				ordem = append(ordem, ed.ID)
			}
			if atual := TextoNota(ed.Campo, a.antes); atual != strings.TrimSpace(ed.Orig) {
				erros = append(erros, TabelaErro{ID: ed.ID, Campo: ed.Campo, Msg: fmt.Sprintf("%s da nota %s foi alterado por %s para \"%s\", depois que você abriu a janela.",
					rotuloNota(ed.Campo), n.Numero, a.antes.AlteradoPor, atual)})
				continue
			}
			if err := AplicarCampoNota(ed.Campo, ed.Valor, &a.depois); err != nil {
				erros = append(erros, TabelaErro{ID: ed.ID, Campo: ed.Campo, Msg: err.Error()})
			}
		}
		if len(erros) > 0 {
			return erros
		}

		// ── Notas (antes da linha: um Documento novo pode tirar notas) ──
		for _, id := range ordem {
			a := alts[id]
			n := 0
			for _, k := range CamposNota {
				if TextoNota(k, a.antes) != TextoNota(k, a.depois) {
					n++
				}
			}
			if n == 0 {
				continue
			}
			if err := tx.AlterarNota(a.antes, a.depois, AcaoEditarLinha); err != nil {
				return err
			}
			res.Celulas += n
		}

		// ── A linha; com a Previsão de Início em outro mês, ela vai junto ──
		orig := store.Comp{Ano: t.Ano, Mes: t.Mes}
		alvo := orig
		if mudou {
			normalizeDevolucao(depois)
			if p := depois.PrevisaoInicio; p != nil && (t.PrevisaoInicio == nil || !p.Equal(*t.PrevisaoInicio)) {
				alvo = store.CompOf(p.In(domain.Loc))
			}
			if alvo != orig {
				if err := tx.EnsureComp(alvo); err != nil {
					return err
				}
				o, err := tx.NextOrdem(alvo)
				if err != nil {
					return err
				}
				depois.Ano, depois.Mes, depois.Ordem = alvo.Ano, alvo.Mes, o
				res.MovidaPara = &alvo
			}
			changes, err := tx.UpdateTrip(t, depois, AcaoEditarLinha)
			if err != nil {
				return err
			}
			res.Celulas += len(changes)
		}
		if res.Celulas > 0 {
			res.Linhas = 1
		}

		// ── Semanas da AE, como em Dados completos; a digitada prevalece ──
		if recalcular || alvo != orig || len(explicitas) > 0 {
			comps := []store.Comp{alvo}
			if alvo != orig {
				comps = append(comps, orig)
			}
			for _, c := range comps {
				trips, err := tx.TripsForUpdate(c)
				if err != nil {
					return err
				}
				mudaram := domain.RefreshWeeks(trips)
				if c == alvo && len(explicitas) > 0 {
					for _, x := range trips {
						if x.ID == t.ID {
							for k, v := range explicitas {
								_ = x.Set(k, v)
							}
							mudaram = append(mudaram, x)
						}
					}
				}
				if err := tx.SaveWeeks(mudaram); err != nil {
					return err
				}
				tx.Touch(c)
			}
		}
		tx.Touch(orig)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

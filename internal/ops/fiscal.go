package ops

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"aslam/internal/domain"
	"aslam/internal/store"
)

// ─────────────────────────────────────────────────────────────
//  DADOS FISCAIS: edição das notas e das entregas no banco fiscal
//  (Administração → Dados Fiscais) e CTe do frete nota a nota (WMS).
// ─────────────────────────────────────────────────────────────

// Campos editáveis de uma nota (chaves usadas pela tela e pela auditoria).
const (
	NotaUnidade     = "unidade"
	NotaChave       = "chave"
	NotaPeso        = "peso"
	NotaAutorizacao = "autorizacao"
	NotaCteFrete    = "cteFrete"
)

// CamposNota: os campos editáveis da nota, na ordem da tela.
var CamposNota = []string{NotaUnidade, NotaChave, NotaPeso, NotaAutorizacao, NotaCteFrete}

// TextoNota: o campo da nota como a tela mostra (e como volta digitado).
func TextoNota(campo string, n store.Nota) string {
	switch campo {
	case NotaUnidade:
		return n.Unidade
	case NotaChave:
		return n.Chave
	case NotaCteFrete:
		return n.CteFrete
	case NotaPeso:
		if n.Peso == nil {
			return ""
		}
		return strings.Replace(strconv.FormatFloat(*n.Peso, 'f', -1, 64), ".", ",", 1)
	case NotaAutorizacao:
		if n.Autorizacao == nil {
			return ""
		}
		return n.Autorizacao.In(domain.Loc).Format("02/01/2006 15:04:05")
	}
	return ""
}

// AplicarCampoNota lê o texto digitado e o põe na nota.
func AplicarCampoNota(campo, raw string, n *store.Nota) error {
	raw = strings.TrimSpace(raw)
	switch campo {
	case NotaUnidade:
		u, ok := domain.NormalizarUnidade(raw)
		if !ok {
			return Userf("Unidade emitente inválida: use %s.", strings.Join(domain.UnidadesEmitentes, ", "))
		}
		n.Unidade = u
	case NotaChave:
		k, ok := domain.NormalizarChave(raw)
		if !ok {
			return Userf("A chave de acesso tem 44 dígitos.")
		}
		if k != "" && domain.NotaDaChave(k) != n.Numero {
			return Userf("Esta chave é da nota %s, não da %s.", domain.NotaDaChave(k), n.Numero)
		}
		n.Chave = k
	case NotaCteFrete:
		c, ok := domain.NormalizarCTe(raw)
		if !ok {
			return Userf("CTe inválido: use até 30 caracteres entre números, letras e . - /")
		}
		n.CteFrete = c
	case NotaPeso:
		v, err := valorCelula(domain.FieldByKey("peso"), raw)
		if err != nil {
			return err
		}
		n.Peso = v.N
	case NotaAutorizacao:
		v, err := valorCelula(domain.FieldByKey("dataHoraNfe"), raw)
		if err != nil {
			return err
		}
		n.Autorizacao = v.T
	default:
		return Userf("Campo desconhecido: %s.", campo)
	}
	return nil
}

// Visões da tela Dados Fiscais.
const (
	VisaoNotas    = "notas"
	VisaoEntregas = "entregas"
)

// GravarFiscais aplica, numa transação, as células alteradas na tela Dados
// Fiscais de um mês: notas (unidade, chave, peso, autorização, CTe do
// frete) ou entregas (descarga, diferença, CTe das diárias e da
// devolução). Como em Dados completos, valida tudo antes e aponta conflito
// com quem alterou depois que a tela foi aberta.
func GravarFiscais(ctx context.Context, s *store.Store, actor store.Actor, c store.Comp, visao string, eds []TabelaEdicao) (*TabelaResultado, error) {
	if !c.Valid() {
		return nil, Userf("Competência inválida.")
	}
	res := &TabelaResultado{}
	err := s.Write(ctx, actor, func(tx *store.Tx) error {
		trips, err := tx.TripsForUpdate(c)
		if err != nil {
			return err
		}
		porID := make(map[int64]*domain.Trip, len(trips))
		for _, t := range trips {
			porID[t.ID] = t
		}
		var erros ErrosTabela
		semLinha := func(id int64) {
			erros = append(erros, TabelaErro{ID: id, Msg: "Esta linha não existe mais neste mês. Recarregue a tabela."})
		}
		conflito := func(id int64, campo, rotulo, atual, por string) {
			erros = append(erros, TabelaErro{ID: id, Campo: campo, Msg: fmt.Sprintf("%s foi alterada por %s para \"%s\", depois que você abriu a tabela.", rotulo, por, atual)})
		}

		if visao == VisaoEntregas {
			type alt struct{ antes, depois *domain.Trip }
			alts := map[int64]*alt{}
			var ordem []int64
			for _, ed := range eds {
				t, ok := porID[ed.ID]
				if !ok {
					semLinha(ed.ID)
					continue
				}
				f := domain.FieldByKey(ed.Campo)
				if f == nil || !domain.CamposDaEntrega[f.Key] {
					erros = append(erros, TabelaErro{ID: ed.ID, Campo: ed.Campo, Msg: "Coluna não editável aqui."})
					continue
				}
				if atual := TextoCelula(*f, t); atual != strings.ReplaceAll(ed.Orig, "\r\n", "\n") {
					conflito(ed.ID, ed.Campo, f.Header, atual, t.AtualizadoPor)
					continue
				}
				v, err := valorCelula(f, ed.Valor)
				if err != nil {
					erros = append(erros, TabelaErro{ID: ed.ID, Campo: ed.Campo, Msg: err.Error()})
					continue
				}
				a := alts[ed.ID]
				if a == nil {
					a = &alt{antes: t, depois: t.Clone()}
					alts[ed.ID] = a
					ordem = append(ordem, ed.ID)
				}
				_ = a.depois.Set(f.Key, v)
			}
			if len(erros) > 0 {
				return erros
			}
			for _, id := range ordem {
				changes, err := tx.UpdateTrip(alts[id].antes, alts[id].depois, "editar_fiscal")
				if err != nil {
					return err
				}
				if len(changes) > 0 {
					res.Celulas += len(changes)
					res.Linhas++
				}
			}
			return nil
		}

		// Notas.
		type alt struct{ antes, depois store.Nota }
		alts := map[int64]*alt{}
		var ordem []int64
		for _, ed := range eds {
			a := alts[ed.ID]
			if a == nil {
				n, err := tx.NotaForUpdate(ed.ID)
				if err == store.ErrNotFound {
					erros = append(erros, TabelaErro{ID: ed.ID, Msg: "Esta nota não existe mais (o Documento da linha mudou). Recarregue a tabela."})
					continue
				}
				if err != nil {
					return err
				}
				if _, ok := porID[n.ViagemID]; !ok {
					semLinha(ed.ID)
					continue
				}
				a = &alt{antes: n, depois: n}
				alts[ed.ID] = a
				ordem = append(ordem, ed.ID)
			}
			if atual := TextoNota(ed.Campo, a.antes); atual != strings.TrimSpace(ed.Orig) {
				conflito(ed.ID, ed.Campo, rotuloNota(ed.Campo), atual, a.antes.AlteradoPor)
				continue
			}
			if err := AplicarCampoNota(ed.Campo, ed.Valor, &a.depois); err != nil {
				erros = append(erros, TabelaErro{ID: ed.ID, Campo: ed.Campo, Msg: err.Error()})
			}
		}
		if len(erros) > 0 {
			return erros
		}
		for _, id := range ordem {
			a := alts[id]
			antes := len(CamposNota)
			for _, k := range CamposNota {
				if TextoNota(k, a.antes) == TextoNota(k, a.depois) {
					antes--
				}
			}
			if antes == 0 {
				continue
			}
			if err := tx.AlterarNota(a.antes, a.depois, "editar_fiscal"); err != nil {
				return err
			}
			res.Celulas += antes
			res.Linhas++
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

func rotuloNota(campo string) string {
	switch campo {
	case NotaUnidade:
		return "Unidade emitente"
	case NotaChave:
		return "Chave de acesso"
	case NotaPeso:
		return "Peso"
	case NotaAutorizacao:
		return "Autorização NF-e"
	case NotaCteFrete:
		return "CTe do frete"
	}
	return campo
}

// GravarCTesFrete grava o CTe do frete de cada nota (id → CTe digitado),
// como a janela do WMS manda. Só aceita notas das AEs informadas (as da
// carga aberta na tela). acao vai para a auditoria.
func GravarCTesFrete(ctx context.Context, s *store.Store, actor store.Actor, aes []string, ctes map[int64]string, acao string) (int, error) {
	if len(ctes) == 0 {
		return 0, nil
	}
	doAE, err := s.NotasDasAEs(ctx, aes)
	if err != nil {
		return 0, err
	}
	permitidas := map[int64]bool{}
	for _, ns := range doAE {
		for _, n := range ns {
			permitidas[n.ID] = true
		}
	}
	valores := map[int64]string{}
	for id, raw := range ctes {
		if !permitidas[id] {
			return 0, Userf("Uma das notas não é mais desta AE. Feche a janela e abra de novo.")
		}
		c, ok := domain.NormalizarCTe(raw)
		if !ok {
			return 0, Userf("CTe inválido: use até 30 caracteres entre números, letras e . - /")
		}
		valores[id] = c
	}
	n := 0
	err = s.Write(ctx, actor, func(tx *store.Tx) error {
		for id, c := range valores {
			antes, err := tx.NotaForUpdate(id)
			if err != nil {
				return err
			}
			if antes.CteFrete == c {
				continue
			}
			depois := antes
			depois.CteFrete = c
			if err := tx.AlterarNota(antes, depois, acao); err != nil {
				return err
			}
			n++
		}
		return nil
	})
	return n, err
}

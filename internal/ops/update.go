// Package ops reúne as operações de negócio que gravam dados: edição pelo
// painel, calculadora de descarga e importações. Cada uma é uma transação.
package ops

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"time"
	"unicode/utf8"

	"aslam/internal/domain"
	"aslam/internal/store"
)

// UserError é uma mensagem escrita para o operador (ValidationException do
// C#): pode ir inteira para a tela. Outros erros viram mensagem genérica.
type UserError struct{ Msg string }

func (e *UserError) Error() string { return e.Msg }

// Userf cria um UserError formatado.
func Userf(format string, a ...any) error { return &UserError{Msg: fmt.Sprintf(format, a...)} }

// ConflictError: o registro mudou desde que o painel foi aberto.
type ConflictError struct {
	By string
	At time.Time
}

func (e *ConflictError) Error() string {
	return fmt.Sprintf("Este registro foi alterado por %s às %s, depois que você abriu o painel. Feche e abra de novo para ver a versão atual.",
		e.By, e.At.Format("15:04"))
}

// IsUserError informa se a mensagem pode ir para a tela.
func IsUserError(err error) bool {
	var ue *UserError
	var ce *ConflictError
	return errors.As(err, &ue) || errors.As(err, &ce)
}

const (
	minValidYear = 2000
	maxValidYear = 2100

	// MaxTextoCampo: texto livre digitado numa célula (observações, motivo).
	// Sem teto, um texto de megabytes ia para o cache, a auditoria e cada
	// painel que mostra a linha.
	MaxTextoCampo = 2000
	// maxNumeroCampo: peso, valores e semanas reais ficam muito abaixo; o
	// teto evita +Inf no banco e estouro na conversão para inteiro.
	maxNumeroCampo = 1e12
)

// UpdateRequest é a edição de um documento pelo painel.
type UpdateRequest struct {
	ID int64
	// Campos e valores como chegam do formulário. Vazio = limpar a célula.
	Fields map[string]string
	// Valor de cada campo editado quando o painel foi aberto; se o banco já
	// estiver diferente, a gravação é recusada (outro usuário alterou).
	Expected map[string]string
	// KeepSheet: a correção de previsão é conserto de digitação, não mudança
	// de competência; sem a flag, a linha iria para o mês da nova data.
	KeepSheet bool
}

// parseFieldValue valida e converte um valor do painel (ValidateFieldValues).
func parseFieldValue(f *domain.Field, raw string) (domain.Value, error) {
	v := domain.Value{Kind: f.Kind}
	if domain.IsBlank(raw) {
		return v, nil
	}
	switch f.Kind {
	case domain.KText:
		if utf8.RuneCountInString(raw) > MaxTextoCampo {
			return v, Userf("O campo %s passa de %d caracteres.", f.Header, MaxTextoCampo)
		}
		v.S = raw
	case domain.KNumber, domain.KInt:
		n, ok := domain.ParseNumberCS(raw)
		if !ok || math.IsInf(n, 0) || math.IsNaN(n) {
			return v, Userf("Número inválido para o campo %s: \"%s\".", f.Header, raw)
		}
		if math.Abs(n) > maxNumeroCampo {
			return v, Userf("Número fora do intervalo permitido no campo %s.", f.Header)
		}
		// Valor Dif Descarga é Solicitado − Planilha: pode ser negativo.
		if n < 0 && f.Key != "valorDifDescarga" {
			return v, Userf("Valor negativo não é permitido no campo %s.", f.Header)
		}
		if f.Key == "revisada" && n != 0 && n != 1 {
			return v, Userf("O campo %s aceita somente 0 (pendente) ou 1 (revisada).", f.Header)
		}
		if (f.Key == "semanaEmbarque" || f.Key == "semanaEntrega") && (n < 1 || n > 53) {
			return v, Userf("O campo %s aceita somente semanas ISO de 1 a 53.", f.Header)
		}
		if f.Kind == domain.KInt {
			i := int(math.Floor(n))
			v.I = &i
		} else {
			v.N = &n
		}
	case domain.KDate, domain.KDateTime:
		t, ok := domain.ParseDateToken(raw)
		if !ok {
			return v, Userf("Data inválida para o campo %s: \"%s\".", f.Header, raw)
		}
		if t.Year() < minValidYear || t.Year() > maxValidYear {
			return v, Userf("Data fora do intervalo permitido (%d–%d) no campo %s: \"%s\".", minValidYear, maxValidYear, f.Header, raw)
		}
		v.T = &t
	}
	return v, nil
}

// normalizeDevolucao: vazio ou ≤ 0 = sem devolução; teto em 3.
func normalizeDevolucao(t *domain.Trip) {
	if t.CasoDevolucao == nil {
		return
	}
	n := *t.CasoDevolucao
	switch {
	case n <= 0:
		t.CasoDevolucao = nil
	case n > 3:
		t.CasoDevolucao = domain.IntPtr(3)
	}
}

// UpdateTrip replica a ação UPDATE do FormAslam.cs.
func UpdateTrip(ctx context.Context, s *store.Store, actor store.Actor, req UpdateRequest) (*domain.Trip, error) {
	if len(req.Fields) == 0 {
		return nil, Userf("Nenhum campo informado para alterar.")
	}
	vals := map[string]domain.Value{}
	keys := make([]string, 0, len(req.Fields))
	for k := range req.Fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !domain.PanelEditable[k] {
			return nil, Userf("Campo não editável pelo painel: %s", k)
		}
		f := domain.FieldByKey(k)
		if f == nil {
			return nil, Userf("Campo não reconhecido no UPDATE: %s", k)
		}
		if f.Formula {
			return nil, Userf("Campo calculado não pode ser alterado pelo painel: %s", f.Header)
		}
		v, err := parseFieldValue(f, req.Fields[k])
		if err != nil {
			return nil, err
		}
		vals[k] = v
	}

	var result *domain.Trip
	err := s.Write(ctx, actor, func(tx *store.Tx) error {
		before, err := tx.TripForUpdate(req.ID)
		if errors.Is(err, store.ErrNotFound) {
			return Userf("O documento não foi encontrado. A base pode ter sido alterada. Recarregue o painel e tente novamente.")
		}
		if err != nil {
			return err
		}
		for k, exp := range req.Expected {
			if before.Get(k).Raw() != exp {
				return &ConflictError{By: before.AtualizadoPor, At: before.AtualizadoEm}
			}
		}
		// A regra vale na gravação, não só na tela: um POST direto não corrige
		// a previsão de linha já revisada.
		if _, ok := vals["previsaoEntrega"]; ok && !domain.IsUnreviewed(before) {
			return Userf("Só registros com Revisada = 0 podem ter a Previsão de Entrega alterada.")
		}

		after := before.Clone()
		for _, k := range keys {
			_ = after.Set(k, vals[k])
		}
		normalizeDevolucao(after)

		orig := store.Comp{Ano: before.Ano, Mes: before.Mes}
		target := orig
		if !req.KeepSheet {
			// Só datas EDITADAS roteiam: nunca as que já estavam na linha.
			for _, k := range []string{"previsaoEntrega", "previsaoInicio", "inicioViagem", "chegadaCliente", "saidaCliente"} {
				if v, ok := vals[k]; ok && v.T != nil {
					target = store.CompOf(*v.T)
					break
				}
			}
		}
		if target != orig {
			if err := tx.EnsureComp(target); err != nil {
				return err
			}
			ordem, err := tx.NextOrdem(target)
			if err != nil {
				return err
			}
			after.Ano, after.Mes, after.Ordem = target.Ano, target.Mes, ordem
		}

		if _, err := tx.UpdateTrip(before, after, "editar"); err != nil {
			return err
		}

		_, semanaMudou := vals["previsaoEntrega"]
		if _, ok := vals["previsaoInicio"]; ok {
			semanaMudou = true
		}
		if target != orig {
			if err := tx.RefreshWeeks(target); err != nil {
				return err
			}
			if err := tx.RefreshWeeks(orig); err != nil {
				return err
			}
		} else if semanaMudou {
			if err := tx.RefreshWeeks(orig); err != nil {
				return err
			}
		}

		result, err = tx.TripForUpdate(req.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	domain.ComputeFormulas(result, s.Params)
	return result, nil
}

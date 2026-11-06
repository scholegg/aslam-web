package ops

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"aslam/internal/domain"
	"aslam/internal/store"
)

// CalcResult é o que a calculadora devolve à tela.
type CalcResult struct {
	RsTon            *float64
	RsTonSolicitado  float64
	ValorDifDescarga *float64 // nil: sem Valor Descarga na linha, nada gravado
}

// MaxObsValorDescarga limita a observação pedida ao salvar o cálculo
// (obrigatória: vazia ou só com espaços, o cálculo não é gravado).
const MaxObsValorDescarga = 500

// SaveDischargeCalc replica SAVE_DISCHARGE_CALC: grava o cálculo no
// histórico e, havendo Valor Descarga, a diferença (Solicitado − Planilha)
// na coluna Valor Dif Descarga da viagem. O R$/t é RECALCULADO aqui com os
// valores do banco, nunca copiado da tela. A observação informada na
// confirmação vai para a coluna Obs. Valor Descarga, na mesma transação.
func SaveDischargeCalc(ctx context.Context, s *store.Store, actor store.Actor, tripID int64, solicitadoRaw, obsRaw string) (*CalcResult, error) {
	solicitado, st := domain.NormalizeCurrencyInput(solicitadoRaw)
	switch st {
	case domain.CurrencyInvalid:
		return nil, Userf("Valor solicitado inválido.")
	case domain.CurrencyEmpty:
		return nil, Userf("Informe o valor solicitado pelo cliente.")
	}
	obs := strings.TrimSpace(obsRaw)
	if obs == "" {
		return nil, Userf("Informe a Obs. Valor Descarga: ela é gravada junto com o cálculo.")
	}
	if utf8.RuneCountInString(obs) > MaxObsValorDescarga {
		return nil, Userf("A Obs. Valor Descarga passa de %d caracteres.", MaxObsValorDescarga)
	}

	var res CalcResult
	err := s.Write(ctx, actor, func(tx *store.Tx) error {
		tx.SetKind("calculos")
		before, err := tx.TripForUpdate(tripID)
		if errors.Is(err, store.ErrNotFound) {
			return Userf("O documento não foi encontrado. Recarregue o painel e tente novamente.")
		}
		if err != nil {
			return err
		}
		documento := strings.TrimSpace(before.Documento)
		if documento == "" {
			return Userf("Cálculo sem documento não pode ser gravado.")
		}
		if before.Peso == nil || !(*before.Peso > 0) {
			return Userf("Sem Peso na linha não há R$/Tonelada para gravar.")
		}
		peso := *before.Peso
		ton := peso / 1000

		var valorDescarga *float64
		if before.GastosDescargas != nil {
			v := domain.Round2(*before.GastosDescargas)
			valorDescarga = &v
		}
		res.RsTonSolicitado = solicitado / ton
		if valorDescarga != nil {
			r := *valorDescarga / ton
			res.RsTon = &r
		}

		comp := store.Comp{Ano: before.Ano, Mes: before.Mes}
		after := before.Clone()
		if valorDescarga != nil {
			dif := domain.Round2(solicitado - *valorDescarga)
			res.ValorDifDescarga = &dif
			after.ValorDifDescarga = &dif
		}
		after.ObsValorDescarga = obs
		if _, err := tx.UpdateTrip(before, after, "calculo_descarga"); err != nil {
			return err
		}
		tx.Touch(comp)
		return tx.InsertCalc(&store.Calc{
			CriadoEm:        tx.Now(),
			Comp:            comp,
			MesNome:         domain.MonthName(comp.Mes),
			Cliente:         before.Destinatario,
			Documento:       documento,
			Peso:            peso,
			ValorDescarga:   valorDescarga,
			RsTon:           res.RsTon,
			ValorSolicitado: solicitado,
			RsTonSolicitado: res.RsTonSolicitado,
			ViagemID:        before.ID,
			Usuario:         actor.Nome,
		})
	})
	if err != nil {
		return nil, err
	}
	return &res, nil
}

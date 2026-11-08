package ops

import (
	"context"
	"errors"

	"aslam/internal/domain"
	"aslam/internal/store"
)

// ExcluirLinha apaga uma linha do painel pelo id (aslam viagem excluir),
// para corrigir uma linha duplicada sem abrir a tela. A AE informada tem de
// ser a da linha (confere que é a linha certa). Como a exclusão em
// Administração → Dados completos: a auditoria guarda todos os valores da
// linha (ação excluir_tabela, que a sincronização respeita: a nota não
// volta) e as semanas da competência são recalculadas.
func ExcluirLinha(ctx context.Context, s *store.Store, actor store.Actor, id int64, ae string) (*domain.Trip, error) {
	var apagada *domain.Trip
	err := s.Write(ctx, actor, func(tx *store.Tx) error {
		t, err := tx.TripForUpdate(id)
		if errors.Is(err, store.ErrNotFound) {
			return Userf("Linha %d não encontrada.", id)
		}
		if err != nil {
			return err
		}
		if domain.AeKey(ae) == "" || domain.AeKey(t.AutEmbarque) != domain.AeKey(ae) {
			return Userf("A linha %d é da AE %s, não da AE %s: nada foi excluído.", id, domain.OrDash(t.AutEmbarque), domain.OrDash(ae))
		}
		if err := tx.DeleteTrip(t, "excluir_tabela"); err != nil {
			return err
		}
		apagada = t
		return tx.RefreshWeeks(store.Comp{Ano: t.Ano, Mes: t.Mes})
	})
	if err != nil {
		return nil, err
	}
	return apagada, nil
}

// AcaoCanceladaOpenTech: a auditoria da linha que saiu do painel porque a
// AE foi cancelada na OpenTech. Não é exclusão à mão (excluir_tabela): a
// nota volta ao painel pela AE que substitui a cancelada.
const AcaoCanceladaOpenTech = "cancelada_opentech"

// ExcluirAEsCanceladas tira do painel as linhas das AEs canceladas na
// OpenTech, em qualquer mês (a auditoria guarda todos os valores de cada
// linha), e recalcula as semanas dos meses mexidos. Devolve quantas linhas
// saíram de cada AE.
func ExcluirAEsCanceladas(ctx context.Context, s *store.Store, actor store.Actor, aes []string) (map[string]int, error) {
	if len(aes) == 0 {
		return nil, nil
	}
	saidas := map[string]int{}
	err := s.Write(ctx, actor, func(tx *store.Tx) error {
		ts, err := tx.TripsDasAEs(aes)
		if err != nil || len(ts) == 0 {
			return err
		}
		comps := map[store.Comp]bool{}
		for _, t := range ts {
			if err := tx.DeleteTrip(t, AcaoCanceladaOpenTech); err != nil {
				return err
			}
			saidas[domain.AeKey(t.AutEmbarque)]++
			comps[store.Comp{Ano: t.Ano, Mes: t.Mes}] = true
		}
		for c := range comps {
			if err := tx.RefreshWeeks(c); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return saidas, nil
}

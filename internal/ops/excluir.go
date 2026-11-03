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

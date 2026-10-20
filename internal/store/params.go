package store

import (
	"context"
	"fmt"
	"time"

	"aslam/internal/domain"
)

// ParamRow é uma vigência gravada.
type ParamRow struct {
	ID         int64
	Chave      string
	Valor      float64
	Desde      time.Time
	Observacao string
	CriadoPor  string
	CriadoEm   time.Time
}

// ParamRows lista todas as vigências, mais recentes primeiro por chave.
func (s *Store) ParamRows(ctx context.Context) ([]ParamRow, error) {
	rows, err := s.r.QueryContext(ctx, `SELECT id, chave, valor, vigente_desde, observacao, criado_por, criado_em
		FROM parametros ORDER BY chave, vigente_desde DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ParamRow
	for rows.Next() {
		var p ParamRow
		var desde, em string
		if err := rows.Scan(&p.ID, &p.Chave, &p.Valor, &desde, &p.Observacao, &p.CriadoPor, &em); err != nil {
			return nil, err
		}
		p.Desde, _ = domain.ParseDBTime(desde)
		p.CriadoEm, _ = domain.ParseDBTime(em)
		out = append(out, p)
	}
	return out, rows.Err()
}

// ReloadParams carrega as vigências para a memória.
func (s *Store) ReloadParams(ctx context.Context) error {
	rows, err := s.w.QueryContext(ctx, "SELECT chave, valor, vigente_desde FROM parametros")
	if err != nil {
		return err
	}
	defer rows.Close()
	var vs []domain.ParamVersion
	for rows.Next() {
		var v domain.ParamVersion
		var desde string
		if err := rows.Scan(&v.Key, &v.Valor, &desde); err != nil {
			return err
		}
		v.Desde, _ = domain.ParseDBTime(desde)
		vs = append(vs, v)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	s.Params.Replace(vs)
	return nil
}

// AddParam grava uma nova vigência (ou corrige a da mesma data) e
// recalcula todas as fórmulas em cache.
func (s *Store) AddParam(ctx context.Context, actor Actor, chave string, valor float64, desde time.Time, obs string) error {
	if _, ok := domain.ParamDefaults[chave]; !ok {
		return msgErro("parâmetro desconhecido: %s", chave)
	}
	err := s.Write(ctx, actor, func(tx *Tx) error {
		tx.SetKind("parametros")
		tx.params = true
		d := desde.Format("2006-01-02")
		var antes string
		_ = tx.QueryRowContext(ctx, "SELECT CAST(valor AS TEXT) FROM parametros WHERE chave = ? AND vigente_desde = ?", chave, d).Scan(&antes)
		if _, err := tx.ExecContext(ctx, `INSERT INTO parametros (chave, valor, vigente_desde, observacao, criado_por, criado_em)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (chave, vigente_desde) DO UPDATE SET valor = excluded.valor, observacao = excluded.observacao,
				criado_por = excluded.criado_por, criado_em = excluded.criado_em`,
			chave, valor, d, obs, actor.Nome, fmtTime(tx.now)); err != nil {
			return err
		}
		return tx.Audit(AuditEntry{Acao: "parametro", Campo: chave, Antes: antes,
			Depois: fmt.Sprintf("%v a partir de %s", valor, desde.Format("02/01/2006")), Detalhe: obs})
	})
	if err != nil {
		return err
	}
	return s.recarregarParams(ctx)
}

// DeleteParam remove uma vigência (a mais antiga de cada chave é mantida).
func (s *Store) DeleteParam(ctx context.Context, actor Actor, id int64) error {
	err := s.Write(ctx, actor, func(tx *Tx) error {
		tx.SetKind("parametros")
		tx.params = true
		var chave, desde string
		var valor float64
		if err := tx.QueryRowContext(ctx, "SELECT chave, valor, vigente_desde FROM parametros WHERE id = ?", id).Scan(&chave, &valor, &desde); err != nil {
			return ErrNotFound
		}
		var n int
		_ = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM parametros WHERE chave = ?", chave).Scan(&n)
		if n <= 1 {
			return msgErro("a única vigência de %s não pode ser removida", chave)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM parametros WHERE id = ?", id); err != nil {
			return err
		}
		return tx.Audit(AuditEntry{Acao: "parametro", Campo: chave, Antes: fmt.Sprintf("%v a partir de %s", valor, desde), Depois: "(removido)"})
	})
	if err != nil {
		return err
	}
	return s.recarregarParams(ctx)
}

// recarregarParams lê as vigências novas e esvazia o cache de novo: uma
// leitura entre o commit e a recarga teria guardado viagens calculadas com
// os parâmetros antigos.
func (s *Store) recarregarParams(ctx context.Context) error {
	err := s.ReloadParams(ctx)
	s.invalidarTudo()
	return err
}

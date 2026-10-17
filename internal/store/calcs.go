package store

import (
	"context"
	"database/sql"
	"time"

	"aslam/internal/domain"
)

// Calc é um registro da calculadora R$/Tonelada.
type Calc struct {
	ID              int64
	CriadoEm        time.Time
	Comp            Comp
	MesNome         string
	Cliente         string
	Documento       string
	Peso            float64
	ValorDescarga   *float64
	RsTon           *float64
	ValorSolicitado float64
	RsTonSolicitado float64
	ViagemID        int64
	Usuario         string
}

func nullFloat(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

// InsertCalc grava um cálculo no histórico.
func (tx *Tx) InsertCalc(c *Calc) error {
	var viagem any
	if c.ViagemID > 0 {
		viagem = c.ViagemID
	}
	res, err := tx.ExecContext(tx.ctx, `INSERT INTO calculos_descarga
		(criado_em, ano, mes, mes_nome, cliente, documento, peso, valor_descarga, rs_ton, valor_solicitado, rs_ton_solicitado, viagem_id, usuario)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		fmtTime(c.CriadoEm), c.Comp.Ano, c.Comp.Mes, c.MesNome, c.Cliente, c.Documento, c.Peso,
		nullFloat(c.ValorDescarga), nullFloat(c.RsTon), c.ValorSolicitado, c.RsTonSolicitado, viagem, c.Usuario)
	if err != nil {
		return err
	}
	c.ID, _ = res.LastInsertId()
	return nil
}

// Calcs lista os cálculos de uma competência (ou de um ano, com Mes = 0).
func (s *Store) Calcs(ctx context.Context, c Comp) ([]Calc, error) {
	q := `SELECT id, criado_em, ano, mes, mes_nome, cliente, documento, peso, valor_descarga, rs_ton,
		valor_solicitado, rs_ton_solicitado, COALESCE(viagem_id, 0), usuario FROM calculos_descarga WHERE ano = ?`
	args := []any{c.Ano}
	if c.Mes > 0 {
		q += " AND mes = ?"
		args = append(args, c.Mes)
	}
	rows, err := s.r.QueryContext(ctx, q+" ORDER BY criado_em, id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Calc
	for rows.Next() {
		var k Calc
		var em string
		var vd, rt sql.NullFloat64
		if err := rows.Scan(&k.ID, &em, &k.Comp.Ano, &k.Comp.Mes, &k.MesNome, &k.Cliente, &k.Documento, &k.Peso,
			&vd, &rt, &k.ValorSolicitado, &k.RsTonSolicitado, &k.ViagemID, &k.Usuario); err != nil {
			return nil, err
		}
		k.CriadoEm, _ = domain.ParseDBTime(em)
		if vd.Valid {
			k.ValorDescarga = &vd.Float64
		}
		if rt.Valid {
			k.RsTon = &rt.Float64
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

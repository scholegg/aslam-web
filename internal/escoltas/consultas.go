package escoltas

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"aslam/internal/domain"
)

const colunas = `id, ano, mes, slc, situacao, viagem, data_solicitacao, motorista, placas, cliente, ponto_encontro, unidade,
	data_agendamento, hora, qtd_entregas, entregas_feitas, valor, data_finalizacao, qtd_acl, observacao, versao, atualizado_em, atualizado_por`

type leitor interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func ler(ctx context.Context, db leitor, onde string, args ...any) ([]*Escolta, error) {
	rows, err := db.QueryContext(ctx, "SELECT "+colunas+" FROM escoltas "+onde, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Escolta
	for rows.Next() {
		e := &Escolta{}
		var slc, qtd, feitas, acl sql.NullInt64
		var valor sql.NullFloat64
		var dSol, dAg, dFim sql.NullString
		var situacao, em string
		if err := rows.Scan(&e.ID, &e.Ano, &e.Mes, &slc, &situacao, &e.Viagem, &dSol, &e.Motorista, &e.Placas, &e.Cliente, &e.PontoEncontro,
			&e.Unidade, &dAg, &e.Hora, &qtd, &feitas, &valor, &dFim, &acl, &e.Observacao, &e.Versao, &em, &e.AtualizadoPor); err != nil {
			return nil, err
		}
		e.Situacao = Situacao(situacao)
		e.SLC, e.QtdEntregas, e.EntregasFeitas, e.QtdACL = intPtr(slc), intPtr(qtd), intPtr(feitas), intPtr(acl)
		if valor.Valid {
			v := valor.Float64
			e.Valor = &v
		}
		e.DataSolicitacao, e.DataAgendamento, e.DataFinalizacao = dataPtr(dSol), dataPtr(dAg), dataPtr(dFim)
		e.AtualizadoEm, _ = domain.ParseDBTime(em)
		out = append(out, e)
	}
	return out, rows.Err()
}

func intPtr(n sql.NullInt64) *int64 {
	if !n.Valid {
		return nil
	}
	v := n.Int64
	return &v
}

func dataPtr(s sql.NullString) *time.Time {
	if !s.Valid || s.String == "" {
		return nil
	}
	t, err := time.ParseInLocation("2006-01-02", s.String, domain.Loc)
	if err != nil {
		return nil
	}
	return &t
}

// Mes: uma competência com escoltas.
type Mes struct {
	Ano, Mes, Qtd int
}

// Meses: as competências com escoltas, da mais antiga à mais nova.
func (b *Banco) Meses(ctx context.Context) ([]Mes, error) {
	rows, err := b.r.QueryContext(ctx, "SELECT ano, mes, COUNT(*) FROM escoltas GROUP BY ano, mes ORDER BY ano, mes")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Mes
	for rows.Next() {
		var m Mes
		if err := rows.Scan(&m.Ano, &m.Mes, &m.Qtd); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// DoMes: as escoltas da competência, pelo nº SLC (as sem número no fim).
func (b *Banco) DoMes(ctx context.Context, ano, mes int) ([]*Escolta, error) {
	return ler(ctx, b.r, "WHERE ano = ? AND mes = ? ORDER BY slc IS NULL, slc, id", ano, mes)
}

// Escolta pelo id.
func (b *Banco) Escolta(ctx context.Context, id int64) (*Escolta, error) {
	es, err := ler(ctx, b.r, "WHERE id = ?", id)
	if err != nil {
		return nil, err
	}
	if len(es) == 0 {
		return nil, ErrNaoEncontrada
	}
	return es[0], nil
}

// Total de escoltas no banco.
func (b *Banco) Total(ctx context.Context) (int, error) {
	var n int
	err := b.r.QueryRowContext(ctx, "SELECT COUNT(*) FROM escoltas").Scan(&n)
	return n, err
}

// Entrega: um documento marcado como entregue.
type Entrega struct {
	Em  time.Time
	Por string
}

// Entregues: os documentos entregues de cada escolta.
func (b *Banco) Entregues(ctx context.Context, ids []int64) (map[int64]map[string]Entrega, error) {
	out := map[int64]map[string]Entrega{}
	for len(ids) > 0 {
		lote := ids[:min(len(ids), 500)]
		ids = ids[len(lote):]
		args := make([]any, len(lote))
		for i, id := range lote {
			args[i] = id
		}
		rows, err := b.r.QueryContext(ctx, "SELECT escolta_id, documento, entregue_em, entregue_por FROM documentos_entregues WHERE escolta_id IN ("+
			strings.TrimSuffix(strings.Repeat("?,", len(lote)), ",")+")", args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			var doc, em, por string
			if err := rows.Scan(&id, &doc, &em, &por); err != nil {
				rows.Close()
				return nil, err
			}
			if out[id] == nil {
				out[id] = map[string]Entrega{}
			}
			t, _ := domain.ParseDBTime(em)
			out[id][doc] = Entrega{Em: t, Por: por}
		}
		rows.Close()
	}
	return out, nil
}

// ProximoSLC: o nº SLC seguinte ao maior já usado.
func (b *Banco) ProximoSLC(ctx context.Context) (int64, error) {
	var n sql.NullInt64
	if err := b.r.QueryRowContext(ctx, "SELECT MAX(slc) FROM escoltas").Scan(&n); err != nil {
		return 0, err
	}
	return n.Int64 + 1, nil
}

// SLCsRepetidos: os nº SLC que aparecem em mais de uma escolta.
func (b *Banco) SLCsRepetidos(ctx context.Context) (map[int64]int, error) {
	rows, err := b.r.QueryContext(ctx, "SELECT slc, COUNT(*) FROM escoltas WHERE slc IS NOT NULL GROUP BY slc HAVING COUNT(*) > 1")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var slc int64
		var n int
		if err := rows.Scan(&slc, &n); err != nil {
			return nil, err
		}
		out[slc] = n
	}
	return out, rows.Err()
}

package banco

import (
	"context"
	"database/sql"
	"strings"

	"aslam/internal/domain"
	"aslam/internal/wms"
)

// Locais de carregamento complementares das cargas (migração 006).

func lerLocais(rows *sql.Rows, err error) (map[int64][]wms.Local, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]wms.Local{}
	for rows.Next() {
		var id int64
		var l wms.Local
		var conf string
		if err := rows.Scan(&id, &l.Seq, &l.Unidade, &l.Romaneio, &l.Pedidos, &l.PesoPedido, &l.PesoMaximo, &conf, &l.ConfirmadoPor); err != nil {
			return nil, err
		}
		l.ConfirmadoEm, _ = domain.ParseDBTime(conf)
		out[id] = append(out[id], l)
	}
	return out, rows.Err()
}

const selectLocais = "SELECT carga_id, seq, unidade, romaneio, pedidos, peso_pedido, peso_maximo, confirmado_em, confirmado_por FROM locais"

// LocaisDe: os locais complementares de cada carga, em ordem.
func (b *Banco) LocaisDe(ctx context.Context, ids []int64) (map[int64][]wms.Local, error) {
	out := map[int64][]wms.Local{}
	for len(ids) > 0 {
		lote := ids[:min(len(ids), 500)]
		ids = ids[len(lote):]
		args := make([]any, len(lote))
		for i, id := range lote {
			args[i] = id
		}
		m, err := lerLocais(b.r.QueryContext(ctx, selectLocais+" WHERE carga_id IN ("+
			strings.TrimSuffix(strings.Repeat("?,", len(lote)), ",")+") ORDER BY carga_id, seq", args...))
		if err != nil {
			return nil, err
		}
		for k, v := range m {
			out[k] = v
		}
	}
	return out, nil
}

// PendentesDe: quantos locais de cargas em andamento esperam a confirmação
// da unidade (vazia: de todas as unidades).
func (b *Banco) PendentesDe(ctx context.Context, unidade string) (int, error) {
	var n int
	err := b.r.QueryRowContext(ctx, `SELECT COUNT(*) FROM locais l JOIN cargas c ON c.id = l.carga_id
		WHERE c.concluida_em = '' AND l.confirmado_em = '' AND (? = '' OR l.unidade = ?)`, unidade, unidade).Scan(&n)
	return n, err
}

// Locais: os locais complementares da carga, dentro da transação.
func (tx *Tx) Locais(id int64) ([]wms.Local, error) {
	m, err := lerLocais(tx.QueryContext(tx.ctx, selectLocais+" WHERE carga_id = ? ORDER BY seq", id))
	if err != nil {
		return nil, err
	}
	return m[id], nil
}

// GravarLocais troca os locais complementares da carga pela lista dada
// (numerados de novo: 2, 3), sobe a versão da carga e carimba Alterado
// Por / Em, para o tempo real e para o conflito entre duas telas.
func (tx *Tx) GravarLocais(c *wms.Carga, ls []wms.Local) error {
	if len(ls) > wms.MaxLocais {
		return wms.Errof("A carga tem no máximo %d locais de carregamento além do inicial.", wms.MaxLocais)
	}
	if _, err := tx.ExecContext(tx.ctx, "DELETE FROM locais WHERE carga_id = ?", c.ID); err != nil {
		return err
	}
	for i, l := range ls {
		conf := ""
		if !l.ConfirmadoEm.IsZero() {
			conf = fmtHora(l.ConfirmadoEm)
		}
		if _, err := tx.ExecContext(tx.ctx, "INSERT INTO locais (carga_id, seq, unidade, romaneio, pedidos, peso_pedido, peso_maximo, confirmado_em, confirmado_por) "+
			"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)", c.ID, i+2, l.Unidade, l.Romaneio, l.Pedidos, l.PesoPedido, l.PesoMaximo, conf, l.ConfirmadoPor); err != nil {
			return err
		}
	}
	res, err := tx.ExecContext(tx.ctx, "UPDATE cargas SET versao = versao + 1, alterado_por = ?, alterado_em = ? WHERE id = ? AND versao = ?",
		tx.autor.Login, fmtHora(tx.agora), c.ID, c.Versao)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return wms.Errof("A carga %d foi alterada por outra pessoa agora há pouco. Reabra a carga e tente de novo.", c.ID)
	}
	c.Versao++
	c.AlteradoPor, c.AlteradoEm = tx.autor.Login, tx.agora
	tx.marcar("cargas", c.ID)
	return nil
}

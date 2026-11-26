package banco

import (
	"context"
	"database/sql"
	"strings"

	"aslam/internal/domain"
	"aslam/internal/wms"
)

// Observações por filial da carga (migração 010): comentários gravados à
// parte, um por vez, nunca sobrescritos.

func lerObservacoes(rows *sql.Rows, err error) (map[int64][]wms.Observacao, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]wms.Observacao{}
	for rows.Next() {
		var o wms.Observacao
		var em string
		if err := rows.Scan(&o.ID, &o.CargaID, &o.Unidade, &o.Texto, &o.Login, &o.Nome, &em); err != nil {
			return nil, err
		}
		o.Em, _ = domain.ParseDBTime(em)
		out[o.CargaID] = append(out[o.CargaID], o)
	}
	return out, rows.Err()
}

const selectObservacoes = "SELECT id, carga_id, unidade, texto, login, nome, em FROM observacoes"

// ObservacoesDe: as observações de cada carga, da mais antiga à mais nova.
func (b *Banco) ObservacoesDe(ctx context.Context, ids []int64) (map[int64][]wms.Observacao, error) {
	out := map[int64][]wms.Observacao{}
	for len(ids) > 0 {
		lote := ids[:min(len(ids), 500)]
		ids = ids[len(lote):]
		args := make([]any, len(lote))
		for i, id := range lote {
			args[i] = id
		}
		m, err := lerObservacoes(b.r.QueryContext(ctx, selectObservacoes+" WHERE carga_id IN ("+
			strings.TrimSuffix(strings.Repeat("?,", len(lote)), ",")+") ORDER BY carga_id, id", args...))
		if err != nil {
			return nil, err
		}
		for k, v := range m {
			out[k] = v
		}
	}
	return out, nil
}

// IncluirObservacao grava um comentário de uma filial da carga, em nome de
// quem grava a transação, e avisa o tempo real da carga.
func (tx *Tx) IncluirObservacao(cargaID int64, unidade, texto string) (wms.Observacao, error) {
	o := wms.Observacao{CargaID: cargaID, Unidade: unidade, Texto: texto, Login: tx.autor.Login, Nome: tx.autor.Nome, Em: tx.agora}
	res, err := tx.ExecContext(tx.ctx, "INSERT INTO observacoes (carga_id, unidade, texto, login, nome, em) VALUES (?, ?, ?, ?, ?, ?)",
		cargaID, unidade, texto, o.Login, o.Nome, fmtHora(tx.agora))
	if err != nil {
		return o, err
	}
	o.ID, _ = res.LastInsertId()
	tx.marcar("cargas", cargaID)
	return o, nil
}

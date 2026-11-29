package banco

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"aslam/internal/wms"
)

// colunas gravadas, na ordem do catálogo (B..Z sem os calculados).
var colunas = func() []string {
	var out []string
	for _, c := range wms.Gravaveis() {
		out = append(out, c.Chave)
	}
	return out
}()

var selectCarga = "SELECT id, versao, criado_por, criado_em, alterado_por, alterado_em, concluida_em, tipo, unidade_destino, carga_origem, unidade_origem, " +
	strings.Join(colunas, ", ") + " FROM cargas"

type scanner interface{ Scan(dest ...any) error }

func lerCarga(s scanner) (*wms.Carga, error) {
	c := wms.NovaCarga()
	vals := make([]string, len(colunas))
	var criadoEm, alteradoEm, concluidaEm string
	dest := []any{&c.ID, &c.Versao, &c.CriadoPor, &criadoEm, &c.AlteradoPor, &alteradoEm, &concluidaEm, &c.Tipo, &c.UnidadeDestino, &c.CargaOrigem, &c.UnidadeOrigem}
	for i := range vals {
		dest = append(dest, &vals[i])
	}
	if err := s.Scan(dest...); err != nil {
		return nil, err
	}
	for i, k := range colunas {
		if vals[i] != "" {
			c.V[k] = vals[i]
		}
	}
	c.CriadoEm, c.AlteradoEm, c.ConcluidaEm = lerHora(criadoEm), lerHora(alteradoEm), lerHora(concluidaEm)
	return c, nil
}

func lerCargas(rows *sql.Rows, err error) ([]*wms.Carga, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*wms.Carga
	for rows.Next() {
		c, err := lerCarga(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Filtro de leitura das cargas.
type Filtro struct {
	De, Ate time.Time // Data Carregamento (inclusive); zero = sem limite
	Unidade string    // vazio = todas
}

// Cargas: as cargas do período, mais recentes primeiro.
func (b *Banco) Cargas(ctx context.Context, f Filtro) ([]*wms.Carga, error) {
	q := selectCarga + " WHERE 1=1"
	var args []any
	if !f.De.IsZero() {
		q += " AND data_carregamento >= ?"
		args = append(args, f.De.Format(wms.LayoutData))
	}
	if !f.Ate.IsZero() {
		q += " AND data_carregamento <= ? AND data_carregamento <> ''"
		args = append(args, f.Ate.Format(wms.LayoutData))
	}
	if f.Unidade != "" {
		q += " AND unidade = ?"
		args = append(args, f.Unidade)
	}
	q += " ORDER BY data_carregamento DESC, id DESC"
	return lerCargas(b.r.QueryContext(ctx, q, args...))
}

// NoPatio: cargas que chegaram e não saíram, de qualquer data.
func (b *Banco) NoPatio(ctx context.Context, unidade string) ([]*wms.Carga, error) {
	q := selectCarga + " WHERE h_chegada <> '' AND h_saida = ''"
	var args []any
	if unidade != "" {
		q += " AND unidade = ?"
		args = append(args, unidade)
	}
	return lerCargas(b.r.QueryContext(ctx, q+" ORDER BY h_chegada", args...))
}

// EmAndamento: cargas sem Saída registrada, de qualquer data — o que o
// painel do WMS mostra. As que estão no pátio há mais tempo vêm primeiro;
// as que ainda não chegaram, por data de carregamento.
//
// Com a unidade, também as cargas que complementam o carregamento nela
// (locais de carregamento): cada unidade vê a sua parte.
func (b *Banco) EmAndamento(ctx context.Context, unidade string) ([]*wms.Carga, error) {
	q := selectCarga + " WHERE concluida_em = ''"
	var args []any
	if unidade != "" {
		q += " AND (unidade = ? OR id IN (SELECT carga_id FROM locais WHERE unidade = ?))"
		args = append(args, unidade, unidade)
	}
	q += " ORDER BY h_chegada = '', h_chegada, data_carregamento, id"
	return lerCargas(b.r.QueryContext(ctx, q, args...))
}

// CargasPorAE: as cargas (em andamento ou concluídas) de cada AE, pela AE
// normalizada (maiúsculas, sem espaços nas pontas), em ordem de abertura.
func (b *Banco) CargasPorAE(ctx context.Context, aes []string) (map[string][]*wms.Carga, error) {
	out := map[string][]*wms.Carga{}
	vistas := map[string]bool{}
	var chaves []any
	for _, ae := range aes {
		if k := strings.ToUpper(strings.TrimSpace(ae)); k != "" && !vistas[k] {
			vistas[k] = true
			chaves = append(chaves, k)
		}
	}
	for len(chaves) > 0 {
		lote := chaves[:min(len(chaves), 500)]
		chaves = chaves[len(lote):]
		cs, err := lerCargas(b.r.QueryContext(ctx, selectCarga+" WHERE UPPER(TRIM(numero_ae)) IN ("+
			strings.TrimSuffix(strings.Repeat("?,", len(lote)), ",")+") ORDER BY id", lote...))
		if err != nil {
			return nil, err
		}
		for _, c := range cs {
			k := strings.ToUpper(strings.TrimSpace(c.V["numero_ae"]))
			out[k] = append(out[k], c)
		}
	}
	return out, nil
}

// RecebimentoDe: o Recebimento criado pela transferência da carga (nil:
// não há).
func (b *Banco) RecebimentoDe(ctx context.Context, origem int64) (*wms.Carga, error) {
	c, err := lerCarga(b.r.QueryRowContext(ctx, selectCarga+" WHERE carga_origem = ? AND tipo = ? ORDER BY id LIMIT 1", origem, wms.TipoRecebimento))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return c, err
}

// Todas: a tabela inteira (exportação).
func (b *Banco) Todas(ctx context.Context) ([]*wms.Carga, error) {
	return lerCargas(b.r.QueryContext(ctx, selectCarga+" ORDER BY id"))
}

// Carga lê uma carga.
func (b *Banco) Carga(ctx context.Context, id int64) (*wms.Carga, error) {
	c, err := lerCarga(b.r.QueryRowContext(ctx, selectCarga+" WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNaoEncontrado
	}
	return c, err
}

// Carga lê dentro da transação (estado atual, para comparar e alterar).
func (tx *Tx) Carga(id int64) (*wms.Carga, error) {
	c, err := lerCarga(tx.QueryRowContext(tx.ctx, selectCarga+" WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNaoEncontrado
	}
	return c, err
}

// InserirCarga grava uma carga nova e devolve o ID.
func (tx *Tx) InserirCarga(c *wms.Carga) (int64, error) {
	// As Observações viram o 1º comentário da unidade inicial (migração
	// 010): a coluna AE da carga fica vazia.
	obs := strings.TrimSpace(c.V["observacoes"])
	c.V["observacoes"] = ""
	cols := append([]string{"versao", "criado_por", "criado_em", "alterado_por", "alterado_em", "tipo", "unidade_destino", "carga_origem", "unidade_origem"}, colunas...)
	agora := fmtHora(tx.agora)
	args := []any{1, tx.autor.Login, agora, tx.autor.Login, agora, c.Tipo, c.UnidadeDestino, c.CargaOrigem, c.UnidadeOrigem}
	for _, k := range colunas {
		args = append(args, c.V[k])
	}
	ph := strings.TrimSuffix(strings.Repeat("?, ", len(cols)), ", ")
	res, err := tx.ExecContext(tx.ctx, "INSERT INTO cargas ("+strings.Join(cols, ", ")+") VALUES ("+ph+")", args...)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	c.ID, c.Versao = id, 1
	c.CriadoPor, c.AlteradoPor = tx.autor.Login, tx.autor.Login
	c.CriadoEm, c.AlteradoEm = tx.agora, tx.agora
	tx.marcar("cargas", id)
	if obs != "" {
		if _, err := tx.IncluirObservacao(id, c.V["unidade"], obs); err != nil {
			return 0, err
		}
	}
	return id, nil
}

// AtualizarCarga grava os campos que mudaram de antes para depois, sobe a
// versão e carimba Alterado Por / Em (colunas AB e AC).
func (tx *Tx) AtualizarCarga(antes, depois *wms.Carga) error {
	var sets []string
	var args []any
	for _, k := range colunas {
		if antes.V[k] != depois.V[k] {
			sets = append(sets, k+" = ?")
			args = append(args, depois.V[k])
		}
	}
	if len(sets) == 0 {
		return nil
	}
	sets = append(sets, "versao = versao + 1", "alterado_por = ?", "alterado_em = ?")
	args = append(args, tx.autor.Login, fmtHora(tx.agora), antes.ID, antes.Versao)
	res, err := tx.ExecContext(tx.ctx, "UPDATE cargas SET "+strings.Join(sets, ", ")+" WHERE id = ? AND versao = ?", args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return wms.Errof("A carga %d foi alterada por outra pessoa agora há pouco. Reabra a carga e tente de novo.", antes.ID)
	}
	depois.Versao = antes.Versao + 1
	depois.AlteradoPor, depois.AlteradoEm = tx.autor.Login, tx.agora
	tx.marcar("cargas", antes.ID)
	return nil
}

// ConcluirCarga tira a carga da tela do WMS (Saída registrada e todas as
// notas da AE com CTe), com uma linha no log. Já concluída: nada muda.
func (tx *Tx) ConcluirCarga(id int64, detalhe string) (bool, error) {
	res, err := tx.ExecContext(tx.ctx, "UPDATE cargas SET concluida_em = ? WHERE id = ? AND concluida_em = '' AND h_saida <> ''", fmtHora(tx.agora), id)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return false, nil
	}
	tx.marcar("cargas", id)
	return true, tx.Registrar(LinhaLog{CargaID: id, Campo: "Carga", Novo: "concluída (sai do WMS)", Resultado: ResAutorizado, Detalhe: detalhe})
}

// ExcluirCarga apaga a carga (o log dela fica).
func (tx *Tx) ExcluirCarga(id int64) error {
	if _, err := tx.ExecContext(tx.ctx, "DELETE FROM locais WHERE carga_id = ?", id); err != nil {
		return err
	}
	res, err := tx.ExecContext(tx.ctx, "DELETE FROM cargas WHERE id = ?", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrNaoEncontrado
	}
	tx.marcar("cargas", id)
	return nil
}

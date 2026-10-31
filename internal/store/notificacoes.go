package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"aslam/internal/domain"
)

// ─────────────────────────────────────────────────────────────
//  NOTIFICAÇÕES: o que cada usuário já viu em cada sino (painel e Mapa de
//  Entregas) e as alterações da sincronização com a OpenTech que viram
//  notificação (os registros de uma consulta e as chegadas ao cliente).
// ─────────────────────────────────────────────────────────────

// Canais das notificações.
const (
	CanalPainel   = "painel"   // consultas à OpenTech (id da consulta no rastreio.db)
	CanalChegadas = "chegadas" // notas que chegaram ao cliente (id da auditoria)
)

// origemSincronia: a ação da auditoria das alterações da sincronização com
// a OpenTech (internal/sincronia.Origem).
const origemSincronia = "sincronizar_opentech"

// UltimaVista: a notificação mais recente que o usuário já viu no canal (0:
// nenhuma).
func (s *Store) UltimaVista(ctx context.Context, usuario int64, canal string) (int64, error) {
	var id int64
	err := s.r.QueryRowContext(ctx, "SELECT ultima FROM notificacoes_vistas WHERE usuario_id = ? AND canal = ?", usuario, canal).Scan(&id)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return id, err
}

// MarcarVistas: o usuário viu as notificações do canal até id (nunca volta
// para trás).
func (s *Store) MarcarVistas(ctx context.Context, usuario int64, canal string, id int64) error {
	_, err := s.w.ExecContext(ctx, `INSERT INTO notificacoes_vistas (usuario_id, canal, ultima) VALUES (?, ?, ?)
		ON CONFLICT (usuario_id, canal) DO UPDATE SET ultima = MAX(ultima, excluded.ultima)`, usuario, canal, id)
	return err
}

// AlteracoesDaSincronia: as linhas da auditoria que a sincronização com a
// OpenTech gravou nas viagens entre desde e ate (uma consulta), em ordem.
func (s *Store) AlteracoesDaSincronia(ctx context.Context, desde, ate time.Time) ([]AuditEntry, error) {
	rows, err := s.r.QueryContext(ctx, `SELECT id, em, viagem_id, COALESCE(ano, 0), COALESCE(mes, 0), documento, campo, antes, depois, detalhe
		FROM auditoria WHERE acao = ? AND viagem_id IS NOT NULL AND em >= ? AND em <= ? ORDER BY id`, origemSincronia, fmtTime(desde), fmtTime(ate))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		var e AuditEntry
		var em string
		if err := rows.Scan(&e.ID, &em, &e.ViagemID, &e.Comp.Ano, &e.Comp.Mes, &e.Documento, &e.Campo, &e.Antes, &e.Depois, &e.Detalhe); err != nil {
			return nil, err
		}
		e.Em, _ = domain.ParseDBTime(em)
		e.Acao = origemSincronia
		out = append(out, e)
	}
	return out, rows.Err()
}

// Chegada: uma nota que chegou ao cliente, pela sincronização com a
// OpenTech (a chegada preenchida, ou a nota nova que já veio com ela).
type Chegada struct {
	ID       int64     // da auditoria
	Em       time.Time // quando a sincronização gravou
	ViagemID int64
}

// Chegadas: as chegadas ao cliente gravadas pela sincronização desde a data,
// da mais recente para a mais antiga (uma por nota).
func (s *Store) Chegadas(ctx context.Context, desde time.Time) ([]Chegada, error) {
	rows, err := s.r.QueryContext(ctx, `SELECT a.id, a.em, a.viagem_id FROM auditoria a JOIN viagens v ON v.id = a.viagem_id
		WHERE a.acao = ? AND a.em >= ? AND v.chegada_cliente IS NOT NULL AND v.chegada_cliente <> ''
		  AND ((a.campo = 'chegadaCliente' AND a.antes = '' AND a.depois <> '') OR (a.campo = '' AND a.detalhe = 'documento criado'))
		ORDER BY a.id DESC`, origemSincronia, fmtTime(desde))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Chegada
	vistas := map[int64]bool{}
	for rows.Next() {
		var c Chegada
		var em string
		if err := rows.Scan(&c.ID, &em, &c.ViagemID); err != nil {
			return nil, err
		}
		if vistas[c.ViagemID] {
			continue
		}
		vistas[c.ViagemID] = true
		c.Em, _ = domain.ParseDBTime(em)
		out = append(out, c)
	}
	return out, rows.Err()
}

// TripsPorID: as viagens pedidas (as que não existem mais ficam de fora).
func (s *Store) TripsPorID(ctx context.Context, ids []int64) (map[int64]*domain.Trip, error) {
	out := map[int64]*domain.Trip{}
	for len(ids) > 0 {
		lote := ids[:min(len(ids), 500)]
		ids = ids[len(lote):]
		args := make([]any, len(lote))
		for i, id := range lote {
			args[i] = id
		}
		ts, err := s.queryTrips(ctx, s.r, "WHERE id IN ("+strings.TrimSuffix(strings.Repeat("?,", len(lote)), ",")+")", args...)
		if err != nil {
			return nil, err
		}
		for _, t := range ts {
			domain.ComputeFormulas(t, s.Params)
			out[t.ID] = t
		}
	}
	return out, nil
}

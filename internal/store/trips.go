package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"aslam/internal/domain"
)

// tripColumns: os campos fiscais vêm do banco fiscal (exprFiscal); as
// colunas antigas deles em viagens ficaram congeladas e não são lidas.
var tripColumns = func() []string {
	cols := []string{"id", "ano", "mes", "ordem"}
	for _, f := range domain.StoredFields {
		if e, ok := exprFiscal[f.Key]; ok {
			cols = append(cols, e)
			continue
		}
		cols = append(cols, f.DB)
	}
	return append(cols, "versao", "criado_em", "atualizado_em", "atualizado_por", colunasContagemNotas)
}()

var selectTrips = "SELECT " + strings.Join(tripColumns, ", ") + " FROM viagens"

type rowScanner interface{ Scan(dest ...any) error }

func scanTrip(sc rowScanner) (*domain.Trip, error) {
	t := &domain.Trip{}
	n := len(domain.StoredFields)
	vals := make([]any, n)
	for i, f := range domain.StoredFields {
		switch f.Kind {
		case domain.KText:
			vals[i] = new(string)
		case domain.KDate, domain.KDateTime:
			vals[i] = new(sql.NullString)
		case domain.KNumber:
			vals[i] = new(sql.NullFloat64)
		case domain.KInt:
			vals[i] = new(sql.NullInt64)
		}
	}
	var criado, atualizado string
	dest := append([]any{&t.ID, &t.Ano, &t.Mes, &t.Ordem}, vals...)
	dest = append(dest, &t.Versao, &criado, &atualizado, &t.AtualizadoPor, &t.NotasTotal, &t.NotasComPeso)
	if err := sc.Scan(dest...); err != nil {
		return nil, err
	}
	for i, f := range domain.StoredFields {
		v := domain.Value{Kind: f.Kind}
		switch p := vals[i].(type) {
		case *string:
			v.S = *p
		case *sql.NullString:
			if p.Valid {
				if tt, ok := domain.ParseDBTime(p.String); ok {
					v.T = &tt
				}
			}
		case *sql.NullFloat64:
			if p.Valid {
				x := p.Float64
				v.N = &x
			}
		case *sql.NullInt64:
			if p.Valid {
				x := int(p.Int64)
				v.I = &x
			}
		}
		_ = t.Set(f.Key, v)
	}
	t.CriadoEm, _ = domain.ParseDBTime(criado)
	t.AtualizadoEm, _ = domain.ParseDBTime(atualizado)
	return t, nil
}

// dbValue converte o campo para o tipo do SQLite.
func dbValue(f domain.Field, v domain.Value) any {
	switch f.Kind {
	case domain.KText:
		return v.S
	case domain.KDate:
		if v.T == nil {
			return nil
		}
		return v.T.Format("2006-01-02")
	case domain.KDateTime:
		if v.T == nil {
			return nil
		}
		return v.T.Format(domain.DBTimeLayout)
	case domain.KNumber:
		if v.N == nil {
			return nil
		}
		return *v.N
	case domain.KInt:
		if v.I == nil {
			return nil
		}
		return *v.I
	}
	return nil
}

// ─────────────────────────────────────────────────────────────
//  LEITURA (com cache)
// ─────────────────────────────────────────────────────────────

// Trips devolve os documentos da competência na ordem da planilha, com as
// fórmulas calculadas. O slice e os registros são COMPARTILHADOS pelo
// cache: quem lê não altera.
func (s *Store) Trips(ctx context.Context, c Comp) ([]*domain.Trip, error) {
	s.mu.Lock()
	if e, ok := s.cache[c]; ok {
		s.mu.Unlock()
		return e.trips, nil
	}
	gen, genTudo := s.gen[c], s.genTudo
	s.mu.Unlock()

	trips, err := s.queryTrips(ctx, s.r, "WHERE ano = ? AND mes = ? ORDER BY ordem, id", c.Ano, c.Mes)
	if err != nil {
		return nil, err
	}
	for _, t := range trips {
		domain.ComputeFormulas(t, s.Params)
		t.SearchText = domain.BuildSearchText(t)
	}

	s.mu.Lock()
	if s.gen[c] == gen && s.genTudo == genTudo {
		s.cache[c] = &compEntry{trips: trips}
	}
	s.mu.Unlock()
	return trips, nil
}

// TripsOf junta várias competências, em ordem cronológica.
func (s *Store) TripsOf(ctx context.Context, comps []Comp) ([]*domain.Trip, error) {
	var all []*domain.Trip
	for _, c := range comps {
		ts, err := s.Trips(ctx, c)
		if err != nil {
			return nil, err
		}
		all = append(all, ts...)
	}
	return all, nil
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func (s *Store) queryTrips(ctx context.Context, q querier, where string, args ...any) ([]*domain.Trip, error) {
	rows, err := q.QueryContext(ctx, selectTrips+" "+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*domain.Trip
	for rows.Next() {
		t, err := scanTrip(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Trip lê um documento direto do banco (fora do cache).
func (s *Store) Trip(ctx context.Context, id int64) (*domain.Trip, error) {
	ts, err := s.queryTrips(ctx, s.r, "WHERE id = ?", id)
	if err != nil {
		return nil, err
	}
	if len(ts) == 0 {
		return nil, ErrNotFound
	}
	domain.ComputeFormulas(ts[0], s.Params)
	return ts[0], nil
}

// CompInfo descreve uma competência existente.
type CompInfo struct {
	Comp
	Docs int
}

// Competencias lista as competências existentes, em ordem cronológica.
func (s *Store) Competencias(ctx context.Context) ([]CompInfo, error) {
	rows, err := s.r.QueryContext(ctx, `
		SELECT c.ano, c.mes, COUNT(v.id)
		FROM competencias c LEFT JOIN viagens v ON v.ano = c.ano AND v.mes = c.mes
		GROUP BY c.ano, c.mes ORDER BY c.ano, c.mes`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CompInfo
	for rows.Next() {
		var ci CompInfo
		if err := rows.Scan(&ci.Ano, &ci.Mes, &ci.Docs); err != nil {
			return nil, err
		}
		out = append(out, ci)
	}
	return out, rows.Err()
}

// CompExists: a competência existe (mesmo sem documentos).
func (s *Store) CompExists(ctx context.Context, c Comp) (bool, error) {
	var n int
	err := s.r.QueryRowContext(ctx, "SELECT COUNT(*) FROM competencias WHERE ano = ? AND mes = ?", c.Ano, c.Mes).Scan(&n)
	return n > 0, err
}

// ─────────────────────────────────────────────────────────────
//  ESCRITA (dentro de Tx)
// ─────────────────────────────────────────────────────────────

// EnsureComp cria a competência se não existir (como GetOrCreateMonthSheet).
func (tx *Tx) EnsureComp(c Comp) error {
	_, err := tx.ExecContext(tx.ctx,
		"INSERT INTO competencias (ano, mes, criada_em) VALUES (?, ?, ?) ON CONFLICT DO NOTHING",
		c.Ano, c.Mes, fmtTime(tx.now))
	tx.Touch(c)
	return err
}

// TripsForUpdate lê a competência dentro da transação (dado mais recente).
func (tx *Tx) TripsForUpdate(c Comp) ([]*domain.Trip, error) {
	var out []*domain.Trip
	rows, err := tx.QueryContext(tx.ctx, selectTrips+" WHERE ano = ? AND mes = ? ORDER BY ordem, id", c.Ano, c.Mes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		t, err := scanTrip(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// TripForUpdate lê um documento dentro da transação.
func (tx *Tx) TripForUpdate(id int64) (*domain.Trip, error) {
	row := tx.QueryRowContext(tx.ctx, selectTrips+" WHERE id = ?", id)
	t, err := scanTrip(row)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	return t, err
}

// TripsDasAEs: as linhas do painel destas AEs, em qualquer competência
// (dentro da transação).
func (tx *Tx) TripsDasAEs(aes []string) ([]*domain.Trip, error) {
	if len(aes) == 0 {
		return nil, nil
	}
	args := make([]any, len(aes))
	marcas := make([]string, len(aes))
	for i, ae := range aes {
		args[i], marcas[i] = domain.AeKey(ae), "?"
	}
	rows, err := tx.QueryContext(tx.ctx, selectTrips+" WHERE UPPER(TRIM(aut_embarque)) IN ("+strings.Join(marcas, ",")+") ORDER BY ano, mes, ordem, id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*domain.Trip
	for rows.Next() {
		t, err := scanTrip(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// NotaEmOutroMes: o documento (chave normalizada) da mesma AE gravado numa
// competência diferente de c, ou nil. A importação confere antes de criar
// uma nota: a linha pode ter mudado de mês (Previsão de Início editada)
// depois que a sincronização leu o painel.
func (tx *Tx) NotaEmOutroMes(chave, ae string, c Comp) (*domain.Trip, error) {
	row := tx.QueryRowContext(tx.ctx, selectTrips+" WHERE documento_chave = ? AND UPPER(TRIM(aut_embarque)) = ? AND NOT (ano = ? AND mes = ?) ORDER BY id LIMIT 1",
		chave, domain.AeKey(ae), c.Ano, c.Mes)
	t, err := scanTrip(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return t, err
}

// AllTripsForUpdate: todas as competências (importação de DANFE).
func (tx *Tx) AllTripsForUpdate() ([]*domain.Trip, error) {
	rows, err := tx.QueryContext(tx.ctx, selectTrips+" ORDER BY ano, mes, ordem, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*domain.Trip
	for rows.Next() {
		t, err := scanTrip(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// NextOrdem: próxima posição no fim da competência.
func (tx *Tx) NextOrdem(c Comp) (int64, error) {
	var n sql.NullInt64
	err := tx.QueryRowContext(tx.ctx, "SELECT MAX(ordem) FROM viagens WHERE ano = ? AND mes = ?", c.Ano, c.Mes).Scan(&n)
	if !n.Valid {
		return 1, err
	}
	return n.Int64 + 1, err
}

// OrdemDe: posição atual do documento na competência.
func (tx *Tx) OrdemDe(id int64) (int64, error) {
	var o int64
	err := tx.QueryRowContext(tx.ctx, "SELECT ordem FROM viagens WHERE id = ?", id).Scan(&o)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return o, err
}

// AbrirOrdem empurra n posições para baixo tudo o que está depois de
// depoisDe, para encaixar linhas novas no meio da competência.
func (tx *Tx) AbrirOrdem(c Comp, depoisDe int64, n int) error {
	if n <= 0 {
		return nil
	}
	_, err := tx.ExecContext(tx.ctx, "UPDATE viagens SET ordem = ordem + ? WHERE ano = ? AND mes = ? AND ordem > ?", n, c.Ano, c.Mes, depoisDe)
	tx.Touch(c)
	return err
}

// DeleteTrip apaga o documento. A auditoria guarda todos os valores dele,
// para que a exclusão possa ser conferida (e refeita à mão) depois.
func (tx *Tx) DeleteTrip(t *domain.Trip, acao string) error {
	vals := map[string]string{}
	for _, f := range domain.StoredFields {
		if r := t.Get(f.Key).Raw(); r != "" {
			vals[f.Header] = r
		}
	}
	notas, err := tx.NotasDaViagem(t.ID)
	if err != nil {
		return err
	}
	for _, n := range notas {
		if n.TemDados() {
			vals["Nota "+n.Numero] = n.resumo()
		}
	}
	dump, err := json.Marshal(vals)
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(tx.ctx, "DELETE FROM viagens WHERE id = ?", t.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if err := tx.apagarFiscalDaLinha(t.ID); err != nil {
		return err
	}
	c := Comp{t.Ano, t.Mes}
	tx.Touch(c)
	tx.mexeuLinha = true
	tx.tripIDs = append(tx.tripIDs, t.ID)
	return tx.Audit(AuditEntry{Acao: acao, ViagemID: t.ID, Comp: c, Documento: t.Documento,
		Detalhe: "linha excluída; valores: " + string(dump)})
}

// InsertTrip grava um documento novo (ID e versão preenchidos no retorno).
// Os campos fiscais vão para o banco fiscal; peso e autorização de uma
// linha com várias notas não têm nota onde ficar e são contados em
// FiscalSemNota (esperam a DANFE).
func (tx *Tx) InsertTrip(t *domain.Trip, acao string) error {
	cols := []string{"ano", "mes", "ordem", "documento_chave"}
	args := []any{t.Ano, t.Mes, t.Ordem, domain.NormalizeDocumentKey(t.Documento)}
	for _, f := range domain.StoredFields {
		if domain.CampoFiscal(f.Key) {
			continue
		}
		cols = append(cols, f.DB)
		args = append(args, dbValue(f, t.Get(f.Key)))
	}
	now := fmtTime(tx.now)
	cols = append(cols, "versao", "criado_em", "atualizado_em", "atualizado_por")
	args = append(args, 1, now, now, tx.actor.Nome)

	q := fmt.Sprintf("INSERT INTO viagens (%s) VALUES (%s)", strings.Join(cols, ", "),
		strings.TrimSuffix(strings.Repeat("?, ", len(cols)), ", "))
	res, err := tx.ExecContext(tx.ctx, q, args...)
	if err != nil {
		return err
	}
	t.ID, _ = res.LastInsertId()
	t.Versao = 1
	t.CriadoEm, t.AtualizadoEm, t.AtualizadoPor = tx.now, tx.now, tx.actor.Nome
	gravou, err := tx.fiscalDaNovaLinha(t, acao)
	if err != nil {
		return err
	}
	if !gravou {
		tx.fiscalSemNota++
	}
	tx.mexeuLinha = true
	tx.Touch(Comp{t.Ano, t.Mes})
	tx.tripIDs = append(tx.tripIDs, t.ID)
	return tx.Audit(AuditEntry{Acao: acao, ViagemID: t.ID, Comp: Comp{t.Ano, t.Mes}, Documento: t.Documento, Detalhe: "documento criado"})
}

// Change é uma diferença de campo, para a auditoria.
type Change struct {
	Key, Antes, Depois string
}

// UpdateTrip grava os campos que mudaram entre before e after, sobe a
// versão e audita cada campo. Sem diferença, não grava nada.
func (tx *Tx) UpdateTrip(before, after *domain.Trip, acao string) ([]Change, error) {
	var sets []string
	var args []any
	var changes []Change
	var daNota []string
	docMudou, entregaMudou := false, false
	for _, f := range domain.StoredFields {
		va, vb := before.Get(f.Key), after.Get(f.Key)
		if va.Raw() == vb.Raw() {
			continue
		}
		changes = append(changes, Change{Key: f.Key, Antes: va.Raw(), Depois: vb.Raw()})
		switch {
		case domain.CamposDaNota[f.Key]:
			daNota = append(daNota, f.Key)
			continue
		case domain.CamposDaEntrega[f.Key]:
			entregaMudou = true
			continue
		}
		sets = append(sets, f.DB+" = ?")
		args = append(args, dbValue(f, vb))
		if f.Key == "documento" {
			sets = append(sets, "documento_chave = ?")
			args = append(args, domain.NormalizeDocumentKey(after.Documento))
			docMudou = true
		}
	}
	moved := before.Ano != after.Ano || before.Mes != after.Mes
	if moved {
		sets = append(sets, "ano = ?", "mes = ?", "ordem = ?")
		args = append(args, after.Ano, after.Mes, after.Ordem)
	}
	if len(changes) == 0 && !moved {
		return nil, nil
	}
	// Banco fiscal: primeiro as notas seguem o Documento; depois o peso ou a
	// autorização vão para a nota, e a descarga e os CTe para a entrega.
	if docMudou {
		if err := tx.sincronizarNotas(after, acao); err != nil {
			return nil, err
		}
	}
	for _, k := range daNota {
		if err := tx.gravarCampoDaNota(after, k); err != nil {
			return nil, err
		}
	}
	if entregaMudou {
		if err := tx.gravarEntrega(after); err != nil {
			return nil, err
		}
	}
	sets = append(sets, "versao = versao + 1", "atualizado_em = ?", "atualizado_por = ?")
	args = append(args, fmtTime(tx.now), tx.actor.Nome, after.ID)
	if _, err := tx.ExecContext(tx.ctx, "UPDATE viagens SET "+strings.Join(sets, ", ")+" WHERE id = ?", args...); err != nil {
		return nil, err
	}
	after.Versao = before.Versao + 1
	after.AtualizadoEm, after.AtualizadoPor = tx.now, tx.actor.Nome
	tx.mexeuLinha = true
	tx.Touch(Comp{before.Ano, before.Mes})
	tx.Touch(Comp{after.Ano, after.Mes})
	tx.tripIDs = append(tx.tripIDs, after.ID)

	comp := Comp{after.Ano, after.Mes}
	for _, ch := range changes {
		if err := tx.Audit(AuditEntry{Acao: acao, ViagemID: after.ID, Comp: comp, Documento: after.Documento,
			Campo: ch.Key, Antes: ch.Antes, Depois: ch.Depois}); err != nil {
			return nil, err
		}
	}
	if moved {
		if err := tx.Audit(AuditEntry{Acao: acao, ViagemID: after.ID, Comp: comp, Documento: after.Documento,
			Campo: "competencia", Antes: Comp{before.Ano, before.Mes}.String(), Depois: comp.String()}); err != nil {
			return nil, err
		}
	}
	return changes, nil
}

// SaveWeeks grava só as semanas recalculadas, sem auditoria por linha (é
// derivação automática, não decisão de ninguém).
func (tx *Tx) SaveWeeks(trips []*domain.Trip) error {
	if len(trips) == 0 {
		return nil
	}
	stmt, err := tx.PrepareContext(tx.ctx, "UPDATE viagens SET semana_embarque = ?, semana_entrega = ? WHERE id = ?")
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, t := range trips {
		if _, err := stmt.ExecContext(tx.ctx, intOrNil(t.SemanaEmbarque), intOrNil(t.SemanaEntrega), t.ID); err != nil {
			return err
		}
		tx.Touch(Comp{t.Ano, t.Mes})
	}
	return nil
}

func intOrNil(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

// RefreshWeeks recalcula as duas semanas da competência inteira.
func (tx *Tx) RefreshWeeks(c Comp) error {
	trips, err := tx.TripsForUpdate(c)
	if err != nil {
		return err
	}
	return tx.SaveWeeks(domain.RefreshWeeks(trips))
}

// TouchedComps: competências alteradas até agora.
func (tx *Tx) TouchedComps() []Comp {
	out := make([]Comp, 0, len(tx.touched))
	for c := range tx.touched {
		out = append(out, c)
	}
	return out
}

// ─────────────────────────────────────────────────────────────
//  AUDITORIA
// ─────────────────────────────────────────────────────────────

// AuditEntry é uma linha do histórico.
type AuditEntry struct {
	ID          int64
	Em          time.Time
	UsuarioNome string
	Acao        string
	ViagemID    int64
	Comp        Comp
	Documento   string
	Campo       string
	Antes       string
	Depois      string
	Detalhe     string
}

// Audit grava uma linha de auditoria com o autor da transação.
func (tx *Tx) Audit(e AuditEntry) error {
	var viagem, ano, mes any
	if e.ViagemID > 0 {
		viagem = e.ViagemID
	}
	if e.Comp.Valid() {
		ano, mes = e.Comp.Ano, e.Comp.Mes
	}
	var uid any
	if tx.actor.UserID > 0 {
		uid = tx.actor.UserID
	}
	_, err := tx.ExecContext(tx.ctx, `INSERT INTO auditoria
		(em, usuario_id, usuario_nome, acao, viagem_id, ano, mes, documento, campo, antes, depois, detalhe)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		fmtTime(tx.now), uid, tx.actor.Nome, e.Acao, viagem, ano, mes, e.Documento, e.Campo, e.Antes, e.Depois, e.Detalhe)
	return err
}

// AcaoDiariaGerada: a auditoria do botão Gerar do cálculo de diárias (a
// planilha da linha foi gerada para copiar).
const AcaoDiariaGerada = "gerar_diaria"

// MarcarDiariaGerada registra que a planilha da linha foi gerada.
func (s *Store) MarcarDiariaGerada(ctx context.Context, actor Actor, t *domain.Trip) error {
	return s.Write(ctx, actor, func(tx *Tx) error {
		return tx.Audit(AuditEntry{Acao: AcaoDiariaGerada, ViagemID: t.ID, Comp: Comp{t.Ano, t.Mes}, Documento: t.Documento,
			Detalhe: "planilha da diária gerada"})
	})
}

// DiariasGeradas: as linhas do mês com a planilha da diária já gerada.
func (s *Store) DiariasGeradas(ctx context.Context, c Comp) (map[int64]bool, error) {
	rows, err := s.r.QueryContext(ctx, "SELECT DISTINCT viagem_id FROM auditoria WHERE acao = ? AND viagem_id IS NOT NULL", AcaoDiariaGerada)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// UltimasAlteracoes: a linha mais recente da auditoria de cada usuário
// (usuario_id → linha), para a tela de acessos da administração.
func (s *Store) UltimasAlteracoes(ctx context.Context) (map[int64]AuditEntry, error) {
	rows, err := s.r.QueryContext(ctx, `SELECT a.usuario_id, a.id, a.em, a.acao, COALESCE(a.viagem_id, 0), a.documento, a.campo, a.detalhe
		FROM auditoria a JOIN (SELECT MAX(id) AS id FROM auditoria WHERE usuario_id IS NOT NULL GROUP BY usuario_id) u ON u.id = a.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]AuditEntry{}
	for rows.Next() {
		var uid int64
		var e AuditEntry
		var em string
		if err := rows.Scan(&uid, &e.ID, &em, &e.Acao, &e.ViagemID, &e.Documento, &e.Campo, &e.Detalhe); err != nil {
			return nil, err
		}
		e.Em, _ = domain.ParseDBTime(em)
		out[uid] = e
	}
	return out, rows.Err()
}

// Manuais: o que os usuários fizeram à mão nas viagens (no painel ou em
// Dados completos), pela auditoria: os campos alterados de cada viagem e
// as notas excluídas. A sincronização com a OpenTech não sobrescreve esses
// campos nem inclui de novo essas notas.
type Manuais struct {
	Campos map[int64]map[string]bool // viagem_id → campos
	// excluidos: AE|documento (chaves normalizadas) das linhas excluídas à
	// mão; a linha sem AE fica como "|documento" e vale para qualquer AE.
	excluidos map[string]bool
}

// Excluido: a nota (chave normalizada do documento) da AE foi excluída à
// mão. O mesmo número em outra AE não conta: cada unidade numera as notas
// à parte.
func (m *Manuais) Excluido(chave, ae string) bool {
	return m.excluidos[domain.AeKey(ae)+"|"+chave] || m.excluidos["|"+chave]
}

// aeExcluida: a AE da linha excluída, pelos valores que a auditoria guarda
// (DeleteTrip: "linha excluída; valores: {...}"); vazia se não há.
func aeExcluida(detalhe string) string {
	i := strings.Index(detalhe, "{")
	if i < 0 {
		return ""
	}
	var vals map[string]string
	if json.Unmarshal([]byte(detalhe[i:]), &vals) != nil {
		return ""
	}
	return domain.AeKey(vals[domain.FieldByKey("autEmbarque").Header])
}

// EdicoesManuais lê da auditoria as alterações e exclusões feitas à mão.
func (s *Store) EdicoesManuais(ctx context.Context) (*Manuais, error) {
	rows, err := s.r.QueryContext(ctx, `SELECT acao, COALESCE(viagem_id, 0), documento, campo,
		CASE WHEN acao = 'excluir_tabela' THEN detalhe ELSE '' END FROM auditoria
		WHERE acao IN ('editar', 'editar_tabela', 'editar_linha', 'excluir_tabela')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := &Manuais{Campos: map[int64]map[string]bool{}, excluidos: map[string]bool{}}
	for rows.Next() {
		var acao, doc, campo, detalhe string
		var id int64
		if err := rows.Scan(&acao, &id, &doc, &campo, &detalhe); err != nil {
			return nil, err
		}
		if acao == "excluir_tabela" {
			if k := domain.NormalizeDocumentKey(doc); k != "" {
				m.excluidos[aeExcluida(detalhe)+"|"+k] = true
			}
			continue
		}
		if id != 0 && campo != "" {
			if m.Campos[id] == nil {
				m.Campos[id] = map[string]bool{}
			}
			m.Campos[id][campo] = true
		}
	}
	return m, rows.Err()
}

// AuditFilter filtra a consulta do histórico.
type AuditFilter struct {
	Texto    string // documento, usuário ou campo
	ViagemID int64
	Limit    int
	Offset   int
}

// AuditLog consulta o histórico, mais recente primeiro.
func (s *Store) AuditLog(ctx context.Context, f AuditFilter) ([]AuditEntry, int, error) {
	where := []string{"1=1"}
	var args []any
	if f.ViagemID > 0 {
		where = append(where, "viagem_id = ?")
		args = append(args, f.ViagemID)
	}
	if t := strings.TrimSpace(f.Texto); t != "" {
		where = append(where, "(documento LIKE ? OR usuario_nome LIKE ? OR campo LIKE ? OR acao LIKE ?)")
		like := "%" + t + "%"
		args = append(args, like, like, like, like)
	}
	w := strings.Join(where, " AND ")
	var total int
	if err := s.r.QueryRowContext(ctx, "SELECT COUNT(*) FROM auditoria WHERE "+w, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if f.Limit <= 0 {
		f.Limit = 50
	}
	rows, err := s.r.QueryContext(ctx, `SELECT id, em, usuario_nome, acao, COALESCE(viagem_id, 0), COALESCE(ano, 0), COALESCE(mes, 0),
		documento, campo, antes, depois, detalhe FROM auditoria WHERE `+w+` ORDER BY id DESC LIMIT ? OFFSET ?`,
		append(args, f.Limit, f.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		var e AuditEntry
		var em string
		if err := rows.Scan(&e.ID, &em, &e.UsuarioNome, &e.Acao, &e.ViagemID, &e.Comp.Ano, &e.Comp.Mes,
			&e.Documento, &e.Campo, &e.Antes, &e.Depois, &e.Detalhe); err != nil {
			return nil, 0, err
		}
		e.Em, _ = domain.ParseDBTime(em)
		out = append(out, e)
	}
	return out, total, rows.Err()
}

// LastChange: última alteração de um documento (aviso "alterado por").
func (s *Store) LastChange(ctx context.Context, id int64) (string, time.Time, error) {
	var nome, em string
	err := s.r.QueryRowContext(ctx, "SELECT atualizado_por, atualizado_em FROM viagens WHERE id = ?", id).Scan(&nome, &em)
	if err == sql.ErrNoRows {
		return "", time.Time{}, ErrNotFound
	}
	t, _ := domain.ParseDBTime(em)
	return nome, t, err
}

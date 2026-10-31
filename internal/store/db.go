// Package store é a camada de persistência (SQLite em modo WAL).
//
// Desempenho: um único escritor (o SQLite serializa escritas de qualquer
// forma; assim nunca há SQLITE_BUSY entre conexões do próprio processo) e
// um pool de leitores concorrentes. As competências lidas ficam em cache
// na memória e são invalidadas no commit de qualquer escrita que as toque.
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"aslam/internal/domain"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// Comp identifica uma competência (antiga aba mensal).
type Comp struct {
	Ano int
	Mes int
}

func (c Comp) String() string { return fmt.Sprintf("%04d-%02d", c.Ano, c.Mes) }

// Label: "JUNHO/2026".
func (c Comp) Label() string { return domain.MonthName(c.Mes) + "/" + strconv.Itoa(c.Ano) }

// Valid: mês 1..12 e ano plausível.
func (c Comp) Valid() bool { return c.Mes >= 1 && c.Mes <= 12 && c.Ano >= 2000 && c.Ano <= 2100 }

// Before ordena cronologicamente.
func (c Comp) Before(o Comp) bool { return c.Ano < o.Ano || c.Ano == o.Ano && c.Mes < o.Mes }

// Prev: mês anterior do calendário.
func (c Comp) Prev() Comp {
	if c.Mes == 1 {
		return Comp{c.Ano - 1, 12}
	}
	return Comp{c.Ano, c.Mes - 1}
}

// Next: mês seguinte do calendário.
func (c Comp) Next() Comp {
	if c.Mes == 12 {
		return Comp{c.Ano + 1, 1}
	}
	return Comp{c.Ano, c.Mes + 1}
}

// ParseComp lê "2026-06".
func ParseComp(s string) (Comp, bool) {
	parts := strings.SplitN(strings.TrimSpace(s), "-", 2)
	if len(parts) != 2 {
		return Comp{}, false
	}
	a, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	c := Comp{a, m}
	return c, err1 == nil && err2 == nil && c.Valid()
}

// CompOf: competência de uma data.
func CompOf(t time.Time) Comp { return Comp{t.Year(), int(t.Month())} }

// ChangeEvent é publicado após o commit de uma escrita (tempo real).
type ChangeEvent struct {
	Kind    string // "viagens", "parametros", "calculos"
	Comps   []Comp
	TripIDs []int64
	By      string
	At      time.Time
	Origin  string // ClientID de quem alterou
}

// Store é o acesso ao banco.
type Store struct {
	w      *sql.DB
	r      *sql.DB
	fiscal string // arquivo do banco fiscal, anexado às conexões
	Params *domain.Params

	mu    sync.Mutex
	cache map[Comp]*compEntry
	gen   map[Comp]uint64
	// genTudo muda a cada limpeza geral (parâmetros): vale também para as
	// competências que estavam sendo lidas e ainda não tinham entrada.
	genTudo uint64

	subMu sync.RWMutex
	subs  []func(ChangeEvent)
}

type compEntry struct {
	trips []*domain.Trip
}

func dsn(path string, write bool) string {
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(10000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(NORMAL)")
	q.Add("_pragma", "foreign_keys(ON)")
	q.Add("_pragma", "temp_store(MEMORY)")
	q.Add("_pragma", "cache_size(-32000)")
	q.Add("_pragma", "mmap_size(268435456)")
	if write {
		q.Add("_txlock", "immediate")
	} else {
		q.Add("_pragma", "query_only(ON)")
	}
	return "file:" + path + "?" + q.Encode()
}

// Open abre (e cria, se preciso) o banco e o banco fiscal (fiscal.db na
// mesma pasta) e aplica as migrações.
func Open(path string) (*Store, error) { return OpenCom(path, Opcoes{}) }

// OpenCom: Open com o arquivo do banco fiscal e as opções informados.
func OpenCom(path string, op Opcoes) (*Store, error) {
	fiscal := op.Fiscal
	if fiscal == "" {
		fiscal = CaminhoFiscal(path)
	}
	if a, err1 := filepath.Abs(path); err1 == nil {
		if b, err2 := filepath.Abs(fiscal); err2 == nil && a == b {
			return nil, errors.New("o banco fiscal precisa ser outro arquivo, não o próprio banco")
		}
	}
	w := abrirComFiscal(dsn(path, true), fiscal, true)
	w.SetMaxOpenConns(1)
	w.SetMaxIdleConns(1)
	w.SetConnMaxLifetime(0)

	if err := migrate(w); err != nil {
		w.Close()
		return nil, fmt.Errorf("migração do banco: %w", err)
	}
	if err := migrarFiscal(w, op.RecopiarFiscal); err != nil {
		w.Close()
		return nil, fmt.Errorf("banco fiscal (%s): %w", fiscal, err)
	}

	r := abrirComFiscal(dsn(path, false), fiscal, false)
	n := runtime.NumCPU()
	if n < 4 {
		n = 4
	}
	r.SetMaxOpenConns(n)
	r.SetMaxIdleConns(n)

	s := &Store{w: w, r: r, fiscal: fiscal, cache: map[Comp]*compEntry{}, gen: map[Comp]uint64{}}
	s.Params = domain.NewParams(nil)
	if err := s.ReloadParams(context.Background()); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// Close fecha as conexões (faz checkpoint do WAL). O checkpoint é PASSIVE
// porque o Litestream mantém uma leitura aberta: TRUNCATE esperaria por ela
// até o busy_timeout e reiniciaria o WAL antes de ele ser replicado.
func (s *Store) Close() error {
	if s.r != nil {
		s.r.Close()
	}
	if s.w != nil {
		s.w.Exec("PRAGMA wal_checkpoint(PASSIVE)")
		return s.w.Close()
	}
	return nil
}

func migrate(db *sql.DB) error {
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		return err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	for _, name := range names {
		n, err := strconv.Atoi(strings.SplitN(name, "_", 2)[0])
		if err != nil || n <= version {
			continue
		}
		body, err := migrationsFS.ReadFile("migrations/" + name)
		if err != nil {
			return err
		}
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(string(body)); err != nil {
			tx.Rollback()
			return fmt.Errorf("%s: %w", name, err)
		}
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", n)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// Subscribe registra quem recebe os eventos de alteração.
func (s *Store) Subscribe(fn func(ChangeEvent)) {
	s.subMu.Lock()
	s.subs = append(s.subs, fn)
	s.subMu.Unlock()
}

func (s *Store) publish(ev ChangeEvent) {
	s.subMu.RLock()
	subs := append([]func(ChangeEvent){}, s.subs...)
	s.subMu.RUnlock()
	for _, fn := range subs {
		fn(ev)
	}
}

// ─────────────────────────────────────────────────────────────
//  TRANSAÇÕES DE ESCRITA
// ─────────────────────────────────────────────────────────────

// Actor é quem faz a alteração (vai para a auditoria).
type Actor struct {
	UserID   int64
	Nome     string
	ClientID string // aba do navegador que originou a alteração (não é gravado)
}

// Tx é uma transação de escrita com auditoria e eventos.
type Tx struct {
	*sql.Tx
	ctx     context.Context
	actor   Actor
	now     time.Time
	touched map[Comp]bool
	tripIDs []int64
	kind    string
	params  bool
	// fiscalSemNota: linhas novas com várias notas que vieram com peso ou
	// autorização (sem nota onde ficar).
	fiscalSemNota int
	// soNotas: a transação só mexeu em dados das notas que o painel não
	// mostra (CTe do frete, unidade): o evento sai como "notas", e a
	// tela do painel não recarrega por isso.
	soNotas, mexeuLinha bool
}

// FiscalSemNota: linhas criadas nesta transação cujo peso ou autorização
// não foram gravados por a linha ter várias notas (esperam a DANFE).
func (tx *Tx) FiscalSemNota() int { return tx.fiscalSemNota }

// Write executa fn numa transação. No commit, invalida o cache das
// competências tocadas e publica o evento de tempo real.
func (s *Store) Write(ctx context.Context, actor Actor, fn func(tx *Tx) error) error {
	sqlTx, err := s.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	tx := &Tx{Tx: sqlTx, ctx: ctx, actor: actor, now: domain.Now(), touched: map[Comp]bool{}, kind: "viagens"}
	if err := fn(tx); err != nil {
		sqlTx.Rollback()
		return err
	}
	if err := sqlTx.Commit(); err != nil {
		return err
	}

	comps := make([]Comp, 0, len(tx.touched))
	for c := range tx.touched {
		comps = append(comps, c)
	}
	if tx.params {
		s.invalidarTudo()
	} else {
		s.invalidate(comps...)
	}
	if len(comps) > 0 || tx.params {
		kind := tx.kind
		if kind == "viagens" && tx.soNotas && !tx.mexeuLinha {
			kind = "notas"
		}
		s.publish(ChangeEvent{Kind: kind, Comps: comps, TripIDs: tx.tripIDs, By: actor.Nome, At: tx.now, Origin: actor.ClientID})
	}
	return nil
}

// Now: horário da transação (o mesmo em todas as linhas gravadas).
func (tx *Tx) Now() time.Time { return tx.now }

// Actor: autor da transação.
func (tx *Tx) Actor() Actor { return tx.actor }

// Touch marca uma competência como alterada.
func (tx *Tx) Touch(c Comp) { tx.touched[c] = true }

// SetKind define o tipo do evento publicado.
func (tx *Tx) SetKind(k string) { tx.kind = k }

// invalidarTudo esvazia o cache de todas as competências.
func (s *Store) invalidarTudo() {
	s.mu.Lock()
	for c := range s.cache {
		s.gen[c]++
	}
	s.cache = map[Comp]*compEntry{}
	s.genTudo++
	s.mu.Unlock()
}

func (s *Store) invalidate(comps ...Comp) {
	s.mu.Lock()
	for _, c := range comps {
		delete(s.cache, c)
		s.gen[c]++
	}
	s.mu.Unlock()
}

func fmtTime(t time.Time) string { return t.In(domain.Loc).Format(domain.DBTimeLayout) }

// MsgErro: erro de validação com o texto pronto para a tela. Qualquer
// outro erro do store (SQLite, disco) vira mensagem genérica com código.
type MsgErro struct{ Msg string }

func (e *MsgErro) Error() string { return e.Msg }

func msgErro(format string, a ...any) error { return &MsgErro{Msg: fmt.Sprintf(format, a...)} }

// ErrNotFound: registro inexistente.
var ErrNotFound = errors.New("registro não encontrado")

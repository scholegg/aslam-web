// Package banco é a persistência do WMS: um arquivo SQLite próprio
// (wms.db), separado do banco do controle de viagens. Mesmo desenho do
// store do Aslam: um escritor, leitores concorrentes, migrações por
// user_version e evento de tempo real depois de cada commit.
package banco

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"aslam/internal/domain"

	_ "modernc.org/sqlite"
)

//go:embed migracoes/*.sql
var migracoesFS embed.FS

// ErrNaoEncontrado: registro inexistente.
var ErrNaoEncontrado = errors.New("registro não encontrado")

// Evento é publicado depois do commit de uma gravação.
type Evento struct {
	Tipo   string  // cargas, config, cadastros
	Cargas []int64 // cargas alteradas (vazio = recarregar tudo)
	Por    string
	Em     time.Time
	Origem string // aba do navegador que alterou
}

// Autor de uma alteração (vai para o log).
type Autor struct {
	Login    string
	Nome     string
	Grupo    string
	ClientID string
}

// Banco é o acesso ao wms.db.
type Banco struct {
	w, r *sql.DB

	subMu sync.RWMutex
	subs  []func(Evento)

	negMu    sync.Mutex
	negados  map[string]int // tentativas negadas gravadas por usuário na janela atual
	negJanel time.Time      // início da janela
}

func dsn(path string, escrita bool) string {
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(10000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(NORMAL)")
	q.Add("_pragma", "foreign_keys(ON)")
	q.Add("_pragma", "temp_store(MEMORY)")
	if escrita {
		q.Add("_txlock", "immediate")
	} else {
		q.Add("_pragma", "query_only(ON)")
	}
	return "file:" + path + "?" + q.Encode()
}

// Abrir abre (e cria, se preciso) o wms.db e aplica as migrações.
func Abrir(path string) (*Banco, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, err
	}
	w, err := sql.Open("sqlite", dsn(path, true))
	if err != nil {
		return nil, err
	}
	w.SetMaxOpenConns(1)
	w.SetMaxIdleConns(1)
	w.SetConnMaxLifetime(0)
	if err := migrar(w); err != nil {
		w.Close()
		return nil, fmt.Errorf("migração do banco do WMS: %w", err)
	}
	r, err := sql.Open("sqlite", dsn(path, false))
	if err != nil {
		w.Close()
		return nil, err
	}
	n := runtime.NumCPU()
	if n < 4 {
		n = 4
	}
	r.SetMaxOpenConns(n)
	r.SetMaxIdleConns(n)
	return &Banco{w: w, r: r}, nil
}

// Fechar fecha as conexões (checkpoint PASSIVE, por causa do Litestream).
func (b *Banco) Fechar() error {
	if b.r != nil {
		b.r.Close()
	}
	if b.w != nil {
		b.w.Exec("PRAGMA wal_checkpoint(PASSIVE)")
		return b.w.Close()
	}
	return nil
}

func migrar(db *sql.DB) error {
	var versao int
	if err := db.QueryRow("PRAGMA user_version").Scan(&versao); err != nil {
		return err
	}
	entradas, err := fs.ReadDir(migracoesFS, "migracoes")
	if err != nil {
		return err
	}
	var nomes []string
	for _, e := range entradas {
		nomes = append(nomes, e.Name())
	}
	sort.Strings(nomes)
	for _, nome := range nomes {
		n, err := strconv.Atoi(strings.SplitN(nome, "_", 2)[0])
		if err != nil || n <= versao {
			continue
		}
		corpo, err := migracoesFS.ReadFile("migracoes/" + nome)
		if err != nil {
			return err
		}
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(string(corpo)); err != nil {
			tx.Rollback()
			return fmt.Errorf("%s: %w", nome, err)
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

// VersaoEstrutura: número da última migração aplicada ("Versão do arquivo").
func (b *Banco) VersaoEstrutura(ctx context.Context) int {
	var v int
	_ = b.r.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v)
	return v
}

// Assinar registra quem recebe os eventos de alteração.
func (b *Banco) Assinar(fn func(Evento)) {
	b.subMu.Lock()
	b.subs = append(b.subs, fn)
	b.subMu.Unlock()
}

func (b *Banco) publicar(ev Evento) {
	b.subMu.RLock()
	subs := append([]func(Evento){}, b.subs...)
	b.subMu.RUnlock()
	for _, fn := range subs {
		fn(ev)
	}
}

// Tx é uma transação de escrita.
type Tx struct {
	*sql.Tx
	ctx    context.Context
	autor  Autor
	agora  time.Time
	tipo   string
	cargas []int64
	mudou  bool
}

// Agora: horário da transação (o mesmo em tudo o que ela grava).
func (tx *Tx) Agora() time.Time { return tx.agora }

// Autor da transação.
func (tx *Tx) Autor() Autor { return tx.autor }

// Escrever executa fn numa transação; no commit, publica o evento.
func (b *Banco) Escrever(ctx context.Context, autor Autor, fn func(tx *Tx) error) error {
	sqlTx, err := b.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	tx := &Tx{Tx: sqlTx, ctx: ctx, autor: autor, agora: domain.Now(), tipo: "cargas"}
	if err := fn(tx); err != nil {
		sqlTx.Rollback()
		return err
	}
	if err := sqlTx.Commit(); err != nil {
		return err
	}
	if tx.mudou {
		b.publicar(Evento{Tipo: tx.tipo, Cargas: tx.cargas, Por: autor.Nome, Em: tx.agora, Origem: autor.ClientID})
	}
	return nil
}

// marcar registra o que mudou, para o evento de tempo real.
func (tx *Tx) marcar(tipo string, ids ...int64) {
	tx.mudou = true
	if tipo != "cargas" || tx.tipo != "cargas" {
		tx.tipo = tipo
	}
	tx.cargas = append(tx.cargas, ids...)
}

func fmtHora(t time.Time) string { return t.In(domain.Loc).Format(domain.DBTimeLayout) }

func lerHora(s string) time.Time {
	t, err := time.ParseInLocation(domain.DBTimeLayout, s, domain.Loc)
	if err != nil {
		return time.Time{}
	}
	return t
}

// Backup: cópia consistente (VACUUM INTO), com o sistema em uso.
func (b *Banco) Backup(ctx context.Context, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	_ = os.Remove(path)
	_, err := b.w.ExecContext(ctx, "VACUUM INTO ?", path)
	return err
}

// BackupRotativo grava wms-AAAAMMDD-HHMMSS.db em dir e mantém os keep mais recentes.
func (b *Banco) BackupRotativo(ctx context.Context, dir string, keep int) (string, error) {
	path := filepath.Join(dir, fmt.Sprintf("wms-%s.db", domain.Now().Format("20060102-150405")))
	if err := b.Backup(ctx, path); err != nil {
		return "", err
	}
	entradas, err := os.ReadDir(dir)
	if err != nil {
		return path, nil
	}
	var antigos []string
	for _, e := range entradas {
		if strings.HasPrefix(e.Name(), "wms-") && strings.HasSuffix(e.Name(), ".db") {
			antigos = append(antigos, e.Name())
		}
	}
	sort.Strings(antigos)
	for len(antigos) > keep && keep > 0 {
		_ = os.Remove(filepath.Join(dir, antigos[0]))
		antigos = antigos[1:]
	}
	return path, nil
}

// AgendarBackups: um backup por dia, na hora informada (horário local).
func (b *Banco) AgendarBackups(ctx context.Context, dir string, keep, hora int, logf func(string, ...any)) {
	go func() {
		for {
			agora := domain.Now()
			prox := time.Date(agora.Year(), agora.Month(), agora.Day(), hora, 5, 0, 0, domain.Loc)
			if !prox.After(agora) {
				prox = prox.AddDate(0, 0, 1)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Until(prox)):
			}
			if p, err := b.BackupRotativo(ctx, dir, keep); err != nil {
				logf("backup diário do WMS falhou: %v", err)
			} else {
				logf("backup diário do WMS gravado em %s", p)
			}
		}
	}()
}

// Context da transação.
func (tx *Tx) Context() context.Context { return tx.ctx }

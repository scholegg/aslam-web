// Package averbacao é o Controle de Averbação: o faturamento de cada unidade
// por dia (notas fiscais de saída do relatório do ERP) conferido com o que
// foi averbado no seguro de transporte, num banco próprio (averbacao.db),
// separado do painel. Mesmo desenho dos outros bancos: um escritor,
// leitores concorrentes e migrações por user_version.
package averbacao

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
	"time"

	"aslam/internal/domain"

	_ "modernc.org/sqlite"
)

//go:embed migracoes/*.sql
var migracoesFS embed.FS

// ErrNaoEncontrada: ocorrência inexistente.
var ErrNaoEncontrada = errors.New("ocorrência não encontrada")

// Erro: mensagem pronta para a tela (validação, conflito).
type Erro struct{ Msg string }

func (e *Erro) Error() string { return e.Msg }

func erro(format string, a ...any) error { return &Erro{fmt.Sprintf(format, a...)} }

// Autor de uma alteração (vai para o histórico).
type Autor struct{ Login, Nome string }

// Banco é o acesso ao averbacao.db.
type Banco struct{ w, r *sql.DB }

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

// Abrir abre (e cria, se preciso) o averbacao.db e aplica as migrações.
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
		return nil, fmt.Errorf("migração do banco da averbação: %w", err)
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

// Tx: uma gravação, com o autor e o horário para o histórico.
type Tx struct {
	*sql.Tx
	ctx   context.Context
	autor Autor
	agora time.Time
}

// Escrever roda fn numa transação de escrita.
func (b *Banco) Escrever(ctx context.Context, autor Autor, fn func(tx *Tx) error) error {
	t, err := b.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	tx := &Tx{Tx: t, ctx: ctx, autor: autor, agora: domain.Now()}
	if err := fn(tx); err != nil {
		t.Rollback()
		return err
	}
	return t.Commit()
}

// Historico grava uma alteração (campo, antes e depois) do dia da unidade.
func (tx *Tx) Historico(unidade, data, campo, antes, depois string) error {
	_, err := tx.ExecContext(tx.ctx, "INSERT INTO historico (em, usuario, unidade, data, campo, antes, depois) VALUES (?, ?, ?, ?, ?, ?, ?)",
		fmtHora(tx.agora), tx.autor.Nome, unidade, data, campo, antes, depois)
	return err
}

// Backup grava uma cópia consistente do banco em path.
func (b *Banco) Backup(ctx context.Context, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	_ = os.Remove(path)
	_, err := b.w.ExecContext(ctx, "VACUUM INTO ?", path)
	return err
}

// BackupRotativo grava averbacao-AAAAMMDD-HHMMSS.db em dir e mantém os keep
// mais recentes.
func (b *Banco) BackupRotativo(ctx context.Context, dir string, keep int) (string, error) {
	path := filepath.Join(dir, fmt.Sprintf("averbacao-%s.db", domain.Now().Format("20060102-150405")))
	if err := b.Backup(ctx, path); err != nil {
		return "", err
	}
	entradas, err := os.ReadDir(dir)
	if err != nil {
		return path, nil
	}
	var antigos []string
	for _, e := range entradas {
		if strings.HasPrefix(e.Name(), "averbacao-") && strings.HasSuffix(e.Name(), ".db") {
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
			prox := time.Date(agora.Year(), agora.Month(), agora.Day(), hora, 15, 0, 0, domain.Loc)
			if !prox.After(agora) {
				prox = prox.AddDate(0, 0, 1)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Until(prox)):
			}
			if p, err := b.BackupRotativo(ctx, dir, keep); err != nil {
				logf("backup diário da averbação falhou: %v", err)
			} else {
				logf("backup diário da averbação gravado em %s", p)
			}
		}
	}()
}

func fmtHora(t time.Time) string { return t.In(domain.Loc).Format(domain.DBTimeLayout) }

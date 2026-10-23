// Package clientes é o cadastro de clientes de vendas do mercado interno
// (Administração → Clientes), num banco próprio (clientes.db): cada CNPJ,
// sem o nome, com o vendedor, o representante e o valor da descarga por
// tonelada. Os CNPJs vêm das DANFEs importadas na tela. Mesmo desenho dos
// outros bancos: um escritor, leitores concorrentes e migrações por
// user_version.
package clientes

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
	"unicode"
	"unicode/utf8"

	"aslam/internal/domain"

	_ "modernc.org/sqlite"
)

//go:embed migracoes/*.sql
var migracoesFS embed.FS

// ErrNaoEncontrado: CNPJ fora do cadastro.
var ErrNaoEncontrado = errors.New("cliente não encontrado")

// Erro: mensagem pronta para a tela (validação).
type Erro struct{ Msg string }

func (e *Erro) Error() string { return e.Msg }

func erro(format string, a ...any) error { return &Erro{fmt.Sprintf(format, a...)} }

// Autor de uma alteração (vai para o histórico).
type Autor struct{ Login, Nome string }

// Cliente: um CNPJ do cadastro.
type Cliente struct {
	CNPJ          string // 14 algarismos
	Vendedor      string
	Representante string
	DescargaTon   *float64 // R$ por tonelada
	CriadoEm      time.Time
	CriadoPor     string
	AtualizadoEm  time.Time
	AtualizadoPor string
}

// CNPJFmt: "06.088.741/0005-86".
func (c *Cliente) CNPJFmt() string { return domain.FmtCNPJ(c.CNPJ) }

// DescargaTexto: "12,50" (vazio sem valor).
func (c *Cliente) DescargaTexto() string { return FmtDescarga(c.DescargaTon) }

// Pendente: falta vendedor, representante ou descarga.
func (c *Cliente) Pendente() bool {
	return c.Vendedor == "" || c.Representante == "" || c.DescargaTon == nil
}

// Banco é o acesso ao clientes.db.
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

// Abrir abre (e cria, se preciso) o clientes.db e aplica as migrações.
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
		return nil, fmt.Errorf("migração do banco de clientes: %w", err)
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

func (tx *Tx) historico(cnpj, campo, antes, depois string) error {
	_, err := tx.ExecContext(tx.ctx, "INSERT INTO historico (em, usuario, cnpj, campo, antes, depois) VALUES (?, ?, ?, ?, ?, ?)",
		fmtHora(tx.agora), tx.autor.Nome, cnpj, campo, antes, depois)
	return err
}

// ─────────────────────────────────────────────────────────────
//  CONSULTAS E GRAVAÇÕES
// ─────────────────────────────────────────────────────────────

const colunas = "cnpj, vendedor, representante, descarga_ton, criado_em, criado_por, atualizado_em, atualizado_por"

type consultor interface {
	QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error)
}

func ler(ctx context.Context, db consultor, onde string, args ...any) ([]*Cliente, error) {
	rows, err := db.QueryContext(ctx, "SELECT "+colunas+" FROM clientes "+onde, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Cliente
	for rows.Next() {
		c := &Cliente{}
		var desc sql.NullFloat64
		var criado, atualizado string
		if err := rows.Scan(&c.CNPJ, &c.Vendedor, &c.Representante, &desc, &criado, &c.CriadoPor, &atualizado, &c.AtualizadoPor); err != nil {
			return nil, err
		}
		if desc.Valid {
			v := desc.Float64
			c.DescargaTon = &v
		}
		c.CriadoEm, _ = domain.ParseDBTime(criado)
		c.AtualizadoEm, _ = domain.ParseDBTime(atualizado)
		out = append(out, c)
	}
	return out, rows.Err()
}

// Lista: o cadastro inteiro, os incluídos por último primeiro.
func (b *Banco) Lista(ctx context.Context) ([]*Cliente, error) {
	return ler(ctx, b.r, "ORDER BY criado_em DESC, cnpj")
}

// PorCNPJ: os clientes dos CNPJs pedidos que estão no cadastro.
func (b *Banco) PorCNPJ(ctx context.Context, cnpjs []string) (map[string]*Cliente, error) {
	out := map[string]*Cliente{}
	for i := 0; i < len(cnpjs); i += 500 {
		lote := cnpjs[i:min(i+500, len(cnpjs))]
		args := make([]any, len(lote))
		for k, c := range lote {
			args[k] = c
		}
		cs, err := ler(ctx, b.r, "WHERE cnpj IN ("+strings.TrimSuffix(strings.Repeat("?,", len(lote)), ",")+")", args...)
		if err != nil {
			return nil, err
		}
		for _, c := range cs {
			out[c.CNPJ] = c
		}
	}
	return out, nil
}

// Incluir grava os CNPJs que ainda não estão no cadastro (sem vendedor,
// representante nem descarga) e devolve os novos, na ordem recebida.
func (b *Banco) Incluir(ctx context.Context, autor Autor, cnpjs []string, origem string) ([]string, error) {
	var novos []string
	err := b.Escrever(ctx, autor, func(tx *Tx) error {
		novos = novos[:0]
		agora := fmtHora(tx.agora)
		for _, c := range cnpjs {
			if !domain.CNPJValido(c) {
				return erro("CNPJ inválido: %s.", domain.FmtCNPJ(c))
			}
			res, err := tx.ExecContext(tx.ctx, `INSERT INTO clientes (cnpj, criado_em, criado_por, atualizado_em, atualizado_por)
				VALUES (?, ?, ?, ?, ?) ON CONFLICT (cnpj) DO NOTHING`, c, agora, autor.Nome, agora, autor.Nome)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				continue
			}
			if err := tx.historico(c, "incluir", "", origem); err != nil {
				return err
			}
			novos = append(novos, c)
		}
		return nil
	})
	return novos, err
}

// Alteracao: o que a janela de cadastro manda de um CNPJ.
type Alteracao struct {
	CNPJ, Vendedor, Representante, Descarga string
}

// Limites dos campos.
const (
	maxTexto    = 120
	maxDescarga = 100000 // R$ por tonelada
)

// texto: sem espaços repetidos; recusa caractere de controle ou invisível
// e texto longo demais.
func texto(rotulo, s string) (string, error) {
	s = strings.Join(strings.Fields(s), " ")
	for _, r := range s {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
			return "", erro("%s: o texto tem um caractere inválido.", rotulo)
		}
	}
	if utf8.RuneCountInString(s) > maxTexto {
		return "", erro("%s: no máximo %d caracteres.", rotulo, maxTexto)
	}
	return s, nil
}

// LerDescarga: "12,50", "R$ 1.234,56"; vazio = nil.
func LerDescarga(s string) (*float64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	v, st := domain.NormalizeCurrencyInput(s)
	if st != domain.CurrencyOK || v < 0 || v > maxDescarga {
		return nil, erro("Valor da descarga por tonelada: digite um valor em reais (ex.: 12,50).")
	}
	v = float64(int64(v*100+0.5)) / 100
	return &v, nil
}

// FmtDescarga: "12,50" (vazio para nil).
func FmtDescarga(v *float64) string {
	if v == nil {
		return ""
	}
	return domain.FormatNumberBR(*v, 2)
}

// Gravar grava vendedor, representante e descarga de cada CNPJ (todos ou
// nenhum: um valor inválido devolve o erro e nada é gravado).
func (b *Banco) Gravar(ctx context.Context, autor Autor, alts []Alteracao) (int, error) {
	type nova struct {
		cnpj, vendedor, representante string
		descarga                      *float64
	}
	var ns []nova
	for _, a := range alts {
		c := domain.SoDigitos(a.CNPJ)
		var n nova
		var err error
		n.cnpj = c
		if n.vendedor, err = texto("Vendedor", a.Vendedor); err != nil {
			return 0, prefixo(c, err)
		}
		if n.representante, err = texto("Representante", a.Representante); err != nil {
			return 0, prefixo(c, err)
		}
		if n.descarga, err = LerDescarga(a.Descarga); err != nil {
			return 0, prefixo(c, err)
		}
		ns = append(ns, n)
	}
	mudou := 0
	err := b.Escrever(ctx, autor, func(tx *Tx) error {
		mudou = 0
		for _, n := range ns {
			cs, err := ler(tx.ctx, tx, "WHERE cnpj = ?", n.cnpj)
			if err != nil {
				return err
			}
			if len(cs) == 0 {
				return prefixo(n.cnpj, &Erro{"não está no cadastro (recarregue a tela)."})
			}
			c := cs[0]
			campos := []struct{ nome, antes, depois string }{
				{"vendedor", c.Vendedor, n.vendedor},
				{"representante", c.Representante, n.representante},
				{"descarga_ton", FmtDescarga(c.DescargaTon), FmtDescarga(n.descarga)},
			}
			alterou := false
			for _, f := range campos {
				if f.antes == f.depois {
					continue
				}
				alterou = true
				if err := tx.historico(n.cnpj, f.nome, f.antes, f.depois); err != nil {
					return err
				}
			}
			if !alterou {
				continue
			}
			var desc any
			if n.descarga != nil {
				desc = *n.descarga
			}
			if _, err := tx.ExecContext(tx.ctx, "UPDATE clientes SET vendedor = ?, representante = ?, descarga_ton = ?, atualizado_em = ?, atualizado_por = ? WHERE cnpj = ?",
				n.vendedor, n.representante, desc, fmtHora(tx.agora), autor.Nome, n.cnpj); err != nil {
				return err
			}
			mudou++
		}
		return nil
	})
	return mudou, err
}

// prefixo: "CNPJ 06.088.741/0005-86: ...".
func prefixo(cnpj string, err error) error {
	var e *Erro
	if errors.As(err, &e) {
		return &Erro{"CNPJ " + domain.FmtCNPJ(cnpj) + ": " + e.Msg}
	}
	return err
}

// ─────────────────────────────────────────────────────────────
//  BACKUP
// ─────────────────────────────────────────────────────────────

// Backup grava uma cópia consistente do banco em path.
func (b *Banco) Backup(ctx context.Context, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	_ = os.Remove(path)
	_, err := b.w.ExecContext(ctx, "VACUUM INTO ?", path)
	return err
}

// BackupRotativo grava clientes-AAAAMMDD-HHMMSS.db em dir e mantém os keep
// mais recentes.
func (b *Banco) BackupRotativo(ctx context.Context, dir string, keep int) (string, error) {
	path := filepath.Join(dir, fmt.Sprintf("clientes-%s.db", domain.Now().Format("20060102-150405")))
	if err := b.Backup(ctx, path); err != nil {
		return "", err
	}
	entradas, err := os.ReadDir(dir)
	if err != nil {
		return path, nil
	}
	var antigos []string
	for _, e := range entradas {
		if strings.HasPrefix(e.Name(), "clientes-") && strings.HasSuffix(e.Name(), ".db") {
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
				logf("backup diário dos clientes falhou: %v", err)
			} else {
				logf("backup diário dos clientes gravado em %s", p)
			}
		}
	}()
}

func fmtHora(t time.Time) string { return t.In(domain.Loc).Format(domain.DBTimeLayout) }

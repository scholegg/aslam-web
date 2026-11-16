// Package rastreio guarda, num banco próprio (rastreio.db), o km de cada
// viagem (AE) a cada consulta à OpenTech: o km percorrido que a OpenTech
// informa, o calculado (o percorrido desde a 1ª leitura do dia) e o que
// falta até a próxima entrega, com a posição do caminhão.
// Mesmo desenho dos outros bancos: um escritor, leitores concorrentes e
// migrações por user_version.
package rastreio

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"aslam/internal/domain"
	"aslam/internal/opentech"

	_ "modernc.org/sqlite"
)

//go:embed migracoes/*.sql
var migracoesFS embed.FS

// Banco é o acesso ao rastreio.db.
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

// Abrir abre (e cria, se preciso) o rastreio.db e aplica as migrações.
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
		return nil, fmt.Errorf("migração do banco de rastreio: %w", err)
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

// ─────────────────────────────────────────────────────────────
//  CONSULTAS, LEITURAS E ESTADO DE CADA AE
// ─────────────────────────────────────────────────────────────

// Leitura: o km de uma AE numa consulta.
type Leitura struct {
	AE, Placa    string
	KmPercorrido *float64 // o km da viagem que a OpenTech informa (nil: não informou)
	KmCalculado  *float64 // o percorrido desde a 1ª leitura do dia da AE (Gravar calcula; zera a cada dia)
	KmRestante   *float64 // até a próxima entrega (nil: a OpenTech não informou)
	Lat, Lng     *float64
	PosicaoEm    *time.Time
	Referencia   string
	Velocidade   *float64 // km/h da posição mais recente da trilha
	LidaEm       time.Time
	Erro         string

	// Última posição do veículo segundo a OpenTech, e se o horário dela é o
	// mesmo da leitura anterior da AE (gravado por Gravar).
	UltimaEm             *time.Time
	UltimaLat, UltimaLng *float64
	UltimaParada         bool
}

// Viagem: o estado da leitura de uma AE (o último ponto da trilha, de onde a
// próxima consulta continua).
type Viagem struct {
	AE, Placa string
	Pontos    int
	Desde     *time.Time
	Ultimo    *Ponto
	Encerrada bool
}

// IniciarConsulta grava o início de uma consulta e devolve o id.
func (b *Banco) IniciarConsulta(ctx context.Context, em time.Time) (int64, error) {
	r, err := b.w.ExecContext(ctx, "INSERT INTO consultas (iniciada_em) VALUES (?)", fmtHora(em))
	if err != nil {
		return 0, err
	}
	return r.LastInsertId()
}

// TerminarConsulta grava o fim, quantas AEs foram lidas e o erro geral.
func (b *Banco) TerminarConsulta(ctx context.Context, id int64, em time.Time, aes int, erro string) error {
	_, err := b.w.ExecContext(ctx, "UPDATE consultas SET terminada_em = ?, aes = ?, erro = ? WHERE id = ?", fmtHora(em), aes, erro, id)
	return err
}

// Pausa: as consultas à OpenTech pausadas (Administração). Pendente: um
// horário da grade passou, ou a consulta foi interrompida, com a pausa
// ligada; ao retomar, a consulta roda na hora.
type Pausa struct {
	Pausada  bool
	Desde    time.Time
	Por      string
	Pendente bool
}

// LerPausa devolve o estado da pausa.
func (b *Banco) LerPausa(ctx context.Context) (Pausa, error) {
	var (
		p             Pausa
		pausada, pend int
		desde         string
	)
	err := b.w.QueryRowContext(ctx, "SELECT pausada, desde, por, pendente FROM pausa WHERE id = 1").Scan(&pausada, &desde, &p.Por, &pend)
	if err != nil {
		return p, err
	}
	p.Pausada, p.Pendente = pausada == 1, pend == 1
	p.Desde, _ = parseHora(desde)
	return p, nil
}

// GravarPausa grava o estado da pausa.
func (b *Banco) GravarPausa(ctx context.Context, p Pausa) error {
	bit := func(v bool) int {
		if v {
			return 1
		}
		return 0
	}
	desde := ""
	if !p.Desde.IsZero() {
		desde = fmtHora(p.Desde)
	}
	_, err := b.w.ExecContext(ctx, "UPDATE pausa SET pausada = ?, desde = ?, por = ?, pendente = ? WHERE id = 1", bit(p.Pausada), desde, p.Por, bit(p.Pendente))
	return err
}

// ConsultaPainel: o resultado da sincronização do painel numa consulta.
type ConsultaPainel struct {
	ID               int64
	Em               time.Time // início da consulta (depois da sincronização)
	Inicio           time.Time // início da sincronização (antes da migração 009: o início da consulta anterior)
	Novas, Alteradas int
	Erro             string // a sincronização falhou
}

// GravarPainel grava o resultado da sincronização do painel na consulta e
// quando ela começou.
func (b *Banco) GravarPainel(ctx context.Context, id int64, p ResumoPainel, erro string, inicio time.Time) error {
	_, err := b.w.ExecContext(ctx, "UPDATE consultas SET painel_novas = ?, painel_alteradas = ?, painel_erro = ?, painel_inicio = ? WHERE id = ?",
		p.Novas, p.Alteradas, erro, fmtHora(inicio), id)
	return err
}

// UltimoPainelSemErro: quando começou a última sincronização do painel que
// terminou sem erro (a primeira do dia é a conferência completa).
func (b *Banco) UltimoPainelSemErro(ctx context.Context) (time.Time, bool, error) {
	var em string
	err := b.r.QueryRowContext(ctx, "SELECT painel_inicio FROM consultas WHERE painel_inicio <> '' AND painel_erro = '' ORDER BY id DESC LIMIT 1").Scan(&em)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	t, ok := parseHora(em)
	return t, ok, nil
}

// NotificacoesPainel: as consultas desde a data que mudaram o painel
// (incluíram ou atualizaram registros) ou em que a sincronização falhou, da
// mais recente para a mais antiga.
func (b *Banco) NotificacoesPainel(ctx context.Context, desde time.Time) ([]ConsultaPainel, error) {
	rows, err := b.r.QueryContext(ctx, `SELECT c.id, c.iniciada_em, c.painel_novas, c.painel_alteradas, c.painel_erro,
			COALESCE(NULLIF(c.painel_inicio, ''), (SELECT MAX(p.iniciada_em) FROM consultas p WHERE p.id < c.id), '')
		FROM consultas c WHERE c.iniciada_em >= ? AND (c.painel_novas + c.painel_alteradas > 0 OR c.painel_erro <> '')
		ORDER BY c.id DESC`, fmtHora(desde))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ConsultaPainel
	for rows.Next() {
		var (
			c        ConsultaPainel
			em, ini  string
			nov, alt sql.NullInt64
		)
		if err := rows.Scan(&c.ID, &em, &nov, &alt, &c.Erro, &ini); err != nil {
			return nil, err
		}
		c.Em, _ = parseHora(em)
		c.Inicio, _ = parseHora(ini)
		c.Novas, c.Alteradas = int(nov.Int64), int(alt.Int64)
		out = append(out, c)
	}
	return out, rows.Err()
}

// ConsultaDoPainel: uma consulta pelo id (nil se não existe ou não
// sincronizou o painel).
func (b *Banco) ConsultaDoPainel(ctx context.Context, id int64) (*ConsultaPainel, error) {
	var (
		c        ConsultaPainel
		em, ini  string
		nov, alt sql.NullInt64
	)
	err := b.r.QueryRowContext(ctx, `SELECT c.id, c.iniciada_em, c.painel_novas, c.painel_alteradas, c.painel_erro,
			COALESCE(NULLIF(c.painel_inicio, ''), (SELECT MAX(p.iniciada_em) FROM consultas p WHERE p.id < c.id), '')
		FROM consultas c WHERE c.id = ? AND (c.painel_novas IS NOT NULL OR c.painel_erro <> '')`, id).Scan(&c.ID, &em, &nov, &alt, &c.Erro, &ini)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	c.Em, _ = parseHora(em)
	c.Inicio, _ = parseHora(ini)
	c.Novas, c.Alteradas = int(nov.Int64), int(alt.Int64)
	return &c, nil
}

// UltimoPainel: a consulta mais recente que sincronizou o painel (nil se
// nenhuma).
func (b *Banco) UltimoPainel(ctx context.Context) (*ConsultaPainel, error) {
	var (
		c        ConsultaPainel
		em       string
		nov, alt sql.NullInt64
	)
	err := b.r.QueryRowContext(ctx, `SELECT id, iniciada_em, painel_novas, painel_alteradas, painel_erro FROM consultas
		WHERE painel_novas IS NOT NULL OR painel_erro <> '' ORDER BY id DESC LIMIT 1`).Scan(&c.ID, &em, &nov, &alt, &c.Erro)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	c.Em, _ = parseHora(em)
	c.Novas, c.Alteradas = int(nov.Int64), int(alt.Int64)
	return &c, nil
}

// UltimaConsulta: o início da consulta mais recente (zero se nunca houve).
func (b *Banco) UltimaConsulta(ctx context.Context) (time.Time, error) {
	var s sql.NullString
	if err := b.r.QueryRowContext(ctx, "SELECT MAX(iniciada_em) FROM consultas").Scan(&s); err != nil {
		return time.Time{}, err
	}
	t, _ := parseHora(s.String)
	return t, nil
}

// Viagem devolve o estado do cálculo da AE (nil se a AE ainda não foi lida).
func (b *Banco) Viagem(ctx context.Context, ae string) (*Viagem, error) {
	var (
		v            Viagem
		desde, ultEm string
		lat, lng     sql.NullFloat64
		encerrada    string
	)
	err := b.w.QueryRowContext(ctx, `SELECT ae, placa, pontos, desde, ult_lat, ult_lng, ult_posicao_em, encerrada_em
		FROM viagens WHERE ae = ?`, ae).Scan(&v.AE, &v.Placa, &v.Pontos, &desde, &lat, &lng, &ultEm, &encerrada)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if t, ok := parseHora(desde); ok {
		v.Desde = &t
	}
	if t, ok := parseHora(ultEm); ok && lat.Valid && lng.Valid {
		v.Ultimo = &Ponto{Lat: lat.Float64, Lng: lng.Float64, Em: t}
	}
	v.Encerrada = encerrada != ""
	return &v, nil
}

// Gravar grava a leitura da consulta e o novo estado da AE, juntos; parada:
// a Última posição tem o mesmo horário da leitura anterior da AE. O km
// calculado é o percorrido menos o da 1ª leitura do dia da AE que o teve
// (na 1ª, zero).
func (b *Banco) Gravar(ctx context.Context, consulta int64, l Leitura, v Viagem) (bool, error) {
	tx, err := b.w.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	agora := fmtHora(l.LidaEm)
	// Última posição: parada quando o horário é o mesmo da leitura anterior.
	ultimaEm, parada := horaOuVazio(l.UltimaEm), 0
	if ultimaEm != "" {
		var antes string
		err := tx.QueryRowContext(ctx, "SELECT ultima_posicao_em FROM leituras WHERE ae = ? AND consulta_id <> ? ORDER BY id DESC LIMIT 1",
			l.AE, consulta).Scan(&antes)
		if err != nil && err != sql.ErrNoRows {
			return false, err
		}
		if antes == ultimaEm {
			parada = 1
		}
	}
	var calculado *float64
	if l.KmPercorrido != nil {
		var base sql.NullFloat64
		err := tx.QueryRowContext(ctx, `SELECT km_percorrido FROM leituras WHERE ae = ? AND consulta_id <> ? AND km_percorrido IS NOT NULL
			AND substr(lida_em, 1, 10) = ? ORDER BY id LIMIT 1`, l.AE, consulta, agora[:10]).Scan(&base)
		if err != nil && err != sql.ErrNoRows {
			return false, err
		}
		c := 0.0
		if base.Valid {
			c = *l.KmPercorrido - base.Float64
		}
		calculado = &c
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO leituras (consulta_id, ae, placa, km_percorrido, km_calculado, km_restante, lat, lng, posicao_em, referencia, lida_em, erro,
			ultima_posicao_em, ultima_lat, ultima_lng, ultima_parada, velocidade)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (consulta_id, ae) DO UPDATE SET placa = excluded.placa, km_percorrido = excluded.km_percorrido, km_calculado = excluded.km_calculado,
			km_restante = excluded.km_restante, lat = excluded.lat, lng = excluded.lng, posicao_em = excluded.posicao_em,
			referencia = excluded.referencia, lida_em = excluded.lida_em, erro = excluded.erro, ultima_posicao_em = excluded.ultima_posicao_em,
			ultima_lat = excluded.ultima_lat, ultima_lng = excluded.ultima_lng, ultima_parada = excluded.ultima_parada, velocidade = excluded.velocidade`,
		consulta, l.AE, l.Placa, kmOuNulo(l.KmPercorrido), kmOuNulo(calculado), kmOuNulo(l.KmRestante), ptrOuNulo(l.Lat), ptrOuNulo(l.Lng),
		horaOuVazio(l.PosicaoEm), l.Referencia, agora, l.Erro, ultimaEm, ptrOuNulo(l.UltimaLat), ptrOuNulo(l.UltimaLng), parada, ptrOuNulo(l.Velocidade)); err != nil {
		return false, err
	}
	var lat, lng any
	ultEm := ""
	if v.Ultimo != nil {
		lat, lng, ultEm = v.Ultimo.Lat, v.Ultimo.Lng, fmtHora(v.Ultimo.Em)
	}
	encerrada := ""
	if v.Encerrada {
		encerrada = agora
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO viagens (ae, placa, pontos, desde, ult_lat, ult_lng, ult_posicao_em, encerrada_em, criada_em, alterada_em)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (ae) DO UPDATE SET placa = excluded.placa, pontos = excluded.pontos,
			desde = excluded.desde, ult_lat = excluded.ult_lat, ult_lng = excluded.ult_lng, ult_posicao_em = excluded.ult_posicao_em,
			encerrada_em = excluded.encerrada_em, alterada_em = excluded.alterada_em`,
		v.AE, v.Placa, v.Pontos, horaOuVazio(v.Desde), lat, lng, ultEm, encerrada, agora, agora); err != nil {
		return false, err
	}
	return parada == 1, tx.Commit()
}

// UltimasLeituras: a leitura mais recente de cada AE pedida (sem o km
// percorrido nela, vale o da última leitura que o teve; o calculado, o da
// última do mesmo dia).
func (b *Banco) UltimasLeituras(ctx context.Context, aes []string) (map[string]Leitura, error) {
	out := map[string]Leitura{}
	for len(aes) > 0 {
		lote := aes[:min(len(aes), 500)]
		aes = aes[len(lote):]
		marcas := strings.TrimSuffix(strings.Repeat("?,", len(lote)), ",")
		args := make([]any, len(lote))
		for i, ae := range lote {
			args[i] = ae
		}
		rows, err := b.r.QueryContext(ctx, `SELECT l.ae, l.placa,
				COALESCE(l.km_percorrido, (SELECT k.km_percorrido FROM leituras k WHERE k.ae = l.ae AND k.km_percorrido IS NOT NULL ORDER BY k.id DESC LIMIT 1)),
				COALESCE(l.km_calculado, (SELECT k.km_calculado FROM leituras k WHERE k.ae = l.ae AND k.km_calculado IS NOT NULL
					AND substr(k.lida_em, 1, 10) = substr(l.lida_em, 1, 10) ORDER BY k.id DESC LIMIT 1)),
				l.km_restante, l.lat, l.lng, l.posicao_em, l.referencia, l.lida_em, l.erro,
				l.ultima_posicao_em, l.ultima_lat, l.ultima_lng, l.ultima_parada, l.velocidade
			FROM leituras l WHERE l.id IN (SELECT MAX(id) FROM leituras WHERE ae IN (`+marcas+`) GROUP BY ae)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			l, err := scanLeitura(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			out[l.AE] = l
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// PosicaoAE: a última posição conhecida do caminhão da AE.
type PosicaoAE struct {
	Lat, Lng float64
	Em       time.Time
	Cidade   string // cidade de referência ("AMPERE/PR"), ou o texto sem cidade ("MINERVA S.A"); vazio: sem texto
}

// UltimasPosicoes: para cada AE pedida, a posição da leitura mais recente
// que teve posição (a Última posição da OpenTech ou o último ponto da
// trilha, o que for mais recente) e a cidade de referência do último texto
// de posição gravado (a consulta sem ponto novo não traz texto); texto sem
// cidade vai inteiro. AE sem nenhuma posição fica de fora.
func (b *Banco) UltimasPosicoes(ctx context.Context, aes []string) (map[string]PosicaoAE, error) {
	out := map[string]PosicaoAE{}
	for len(aes) > 0 {
		lote := aes[:min(len(aes), 500)]
		aes = aes[len(lote):]
		marcas := strings.TrimSuffix(strings.Repeat("?,", len(lote)), ",")
		args := make([]any, len(lote))
		for i, ae := range lote {
			args[i] = ae
		}
		rows, err := b.r.QueryContext(ctx, `SELECT ae, ultima_lat, ultima_lng, ultima_posicao_em, lat, lng, posicao_em,
				COALESCE((SELECT r.referencia FROM leituras r WHERE r.ae = l.ae AND r.referencia <> '' ORDER BY r.id DESC LIMIT 1), '')
			FROM leituras l
			WHERE id IN (SELECT MAX(id) FROM leituras WHERE ae IN (`+marcas+`) AND (ultima_lat IS NOT NULL OR lat IS NOT NULL) GROUP BY ae)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var (
				ae, uEm, pEm, ref    string
				uLat, uLng, lat, lng sql.NullFloat64
			)
			if err := rows.Scan(&ae, &uLat, &uLng, &uEm, &lat, &lng, &pEm, &ref); err != nil {
				rows.Close()
				return nil, err
			}
			var p *PosicaoAE
			if uLat.Valid && uLng.Valid {
				t, _ := parseHora(uEm)
				p = &PosicaoAE{Lat: uLat.Float64, Lng: uLng.Float64, Em: t}
			}
			if lat.Valid && lng.Valid {
				t, _ := parseHora(pEm)
				if p == nil || t.After(p.Em) {
					p = &PosicaoAE{Lat: lat.Float64, Lng: lng.Float64, Em: t}
				}
			}
			if p != nil {
				// Texto sem cidade (só o nome do cliente, que pode ser o da
				// entrega): vai inteiro.
				if p.Cidade = opentech.CidadeReferencia(ref); p.Cidade == "" {
					p.Cidade = strings.Join(strings.Fields(ref), " ")
				}
				out[ae] = *p
			}
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Leituras: as leituras de uma AE, da mais recente para a mais antiga.
func (b *Banco) Leituras(ctx context.Context, ae string, limite int) ([]Leitura, error) {
	rows, err := b.r.QueryContext(ctx, `SELECT ae, placa, km_percorrido, km_calculado, km_restante, lat, lng, posicao_em, referencia, lida_em, erro,
			ultima_posicao_em, ultima_lat, ultima_lng, ultima_parada, velocidade
		FROM leituras WHERE ae = ? ORDER BY id DESC LIMIT ?`, ae, limite)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Leitura
	for rows.Next() {
		l, err := scanLeitura(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func scanLeitura(rows *sql.Rows) (Leitura, error) {
	var (
		l                                        Leitura
		kmP, kmC, kmR, lat, lng, uLat, uLng, vel sql.NullFloat64
		posEm, lidaEm, uEm                       string
	)
	if err := rows.Scan(&l.AE, &l.Placa, &kmP, &kmC, &kmR, &lat, &lng, &posEm, &l.Referencia, &lidaEm, &l.Erro,
		&uEm, &uLat, &uLng, &l.UltimaParada, &vel); err != nil {
		return l, err
	}
	l.KmPercorrido, l.KmCalculado, l.KmRestante = nulo(kmP), nulo(kmC), nulo(kmR)
	l.Lat, l.Lng, l.Velocidade = nulo(lat), nulo(lng), nulo(vel)
	l.UltimaLat, l.UltimaLng = nulo(uLat), nulo(uLng)
	if t, ok := parseHora(posEm); ok {
		l.PosicaoEm = &t
	}
	if t, ok := parseHora(uEm); ok {
		l.UltimaEm = &t
	}
	l.LidaEm, _ = parseHora(lidaEm)
	return l, nil
}

func nulo(n sql.NullFloat64) *float64 {
	if !n.Valid {
		return nil
	}
	v := n.Float64
	return &v
}

// Situacao: a AE do painel concluída ou cancelada na OpenTech (deixou de
// ser lida).
type Situacao struct {
	Codigo    int    // opentech.AEEncerrada ou opentech.AECancelada
	Descricao string // "CONCLUÍDA", "CANCELADA"
	Fim       *time.Time
	Em        time.Time // quando foi conferida
}

// Concluida: a viagem terminou na OpenTech.
func (s Situacao) Concluida() bool { return s.Codigo == opentech.AEEncerrada }

// Cancelada: a viagem foi cancelada na OpenTech.
func (s Situacao) Cancelada() bool { return s.Codigo == opentech.AECancelada }

// GravarSituacao guarda a AE concluída ou cancelada.
func (b *Banco) GravarSituacao(ctx context.Context, ae string, s Situacao) error {
	_, err := b.w.ExecContext(ctx, `INSERT INTO situacoes (ae, codigo, descricao, fim, conferida_em) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (ae) DO UPDATE SET codigo = excluded.codigo, descricao = excluded.descricao, fim = excluded.fim, conferida_em = excluded.conferida_em`,
		ae, s.Codigo, s.Descricao, horaOuVazio(s.Fim), fmtHora(s.Em))
	return err
}

// ApagarSituacao: a AE voltou a andar na OpenTech.
func (b *Banco) ApagarSituacao(ctx context.Context, ae string) error {
	_, err := b.w.ExecContext(ctx, "DELETE FROM situacoes WHERE ae = ?", ae)
	return err
}

// Situacoes: as AEs pedidas que estão gravadas como concluídas ou canceladas.
func (b *Banco) Situacoes(ctx context.Context, aes []string) (map[string]Situacao, error) {
	out := map[string]Situacao{}
	for len(aes) > 0 {
		lote := aes[:min(len(aes), 500)]
		aes = aes[len(lote):]
		marcas := strings.TrimSuffix(strings.Repeat("?,", len(lote)), ",")
		args := make([]any, len(lote))
		for i, ae := range lote {
			args[i] = ae
		}
		rows, err := b.r.QueryContext(ctx, `SELECT ae, codigo, descricao, fim, conferida_em FROM situacoes WHERE ae IN (`+marcas+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var (
				ae, fim, em string
				s           Situacao
			)
			if err := rows.Scan(&ae, &s.Codigo, &s.Descricao, &fim, &em); err != nil {
				rows.Close()
				return nil, err
			}
			if t, ok := parseHora(fim); ok {
				s.Fim = &t
			}
			s.Em, _ = parseHora(em)
			out[ae] = s
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// GravarAndamento troca as AEs em andamento na OpenTech pelas da lista da
// consulta (a lista inteira, da OpenTech).
func (b *Banco) GravarAndamento(ctx context.Context, consulta int64, aes map[string]bool) error {
	tx, err := b.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM andamento"); err != nil {
		return err
	}
	for ae, ok := range aes {
		if ae = strings.TrimSpace(ae); !ok || ae == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO andamento (ae, consulta) VALUES (?, ?)", ae, consulta); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// EmAndamento: as AEs em andamento na OpenTech na última consulta que trouxe
// a lista (vazio antes da primeira).
func (b *Banco) EmAndamento(ctx context.Context) (map[string]bool, error) {
	rows, err := b.r.QueryContext(ctx, "SELECT ae FROM andamento")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var ae string
		if err := rows.Scan(&ae); err != nil {
			return nil, err
		}
		out[ae] = true
	}
	return out, rows.Err()
}

// Local: o texto da posição de uma AE como o monitoramento da OpenTech
// mostra (REFERENCIAPOSICAO), com o horário da posição.
type Local struct {
	Referencia string
	Em         *time.Time
}

// GravarLocais troca os textos da posição das AEs pelos da consulta.
func (b *Banco) GravarLocais(ctx context.Context, consulta int64, ls map[string]Local) error {
	tx, err := b.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM locais"); err != nil {
		return err
	}
	for ae, l := range ls {
		if ae = strings.TrimSpace(ae); ae == "" || strings.TrimSpace(l.Referencia) == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO locais (ae, referencia, posicao_em, consulta) VALUES (?, ?, ?, ?)",
			ae, l.Referencia, horaOuVazio(l.Em), consulta); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Locais: o texto da posição de cada AE na última consulta que o trouxe.
func (b *Banco) Locais(ctx context.Context) (map[string]Local, error) {
	rows, err := b.r.QueryContext(ctx, "SELECT ae, referencia, posicao_em FROM locais")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Local{}
	for rows.Next() {
		var ae, ref, em string
		if err := rows.Scan(&ae, &ref, &em); err != nil {
			return nil, err
		}
		l := Local{Referencia: ref}
		if t, ok := parseHora(em); ok {
			l.Em = &t
		}
		out[ae] = l
	}
	return out, rows.Err()
}

// UltimaTerminada: o número da última consulta terminada (0 sem nenhuma).
// O servidor avisa as telas da que outro processo fez (aslam rastreio
// consultar).
func (b *Banco) UltimaTerminada(ctx context.Context) (int64, error) {
	var id sql.NullInt64
	if err := b.r.QueryRowContext(ctx, "SELECT MAX(id) FROM consultas WHERE terminada_em IS NOT NULL AND terminada_em != ''").Scan(&id); err != nil {
		return 0, err
	}
	return id.Int64, nil
}

func ptrOuNulo(v *float64) any {
	if v == nil {
		return nil
	}
	return *v
}

func kmOuNulo(v *float64) any {
	if v == nil {
		return nil
	}
	return arred(*v)
}

// arred: km com 3 casas (metros).
func arred(v float64) float64 { return math.Round(v*1000) / 1000 }

func horaOuVazio(t *time.Time) string {
	if t == nil {
		return ""
	}
	return fmtHora(*t)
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

// BackupRotativo grava rastreio-AAAAMMDD-HHMMSS.db em dir e mantém os keep
// mais recentes.
func (b *Banco) BackupRotativo(ctx context.Context, dir string, keep int) (string, error) {
	path := filepath.Join(dir, fmt.Sprintf("rastreio-%s.db", domain.Now().Format("20060102-150405")))
	if err := b.Backup(ctx, path); err != nil {
		return "", err
	}
	entradas, err := os.ReadDir(dir)
	if err != nil {
		return path, nil
	}
	var antigos []string
	for _, e := range entradas {
		if strings.HasPrefix(e.Name(), "rastreio-") && strings.HasSuffix(e.Name(), ".db") {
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
			prox := time.Date(agora.Year(), agora.Month(), agora.Day(), hora, 20, 0, 0, domain.Loc)
			if !prox.After(agora) {
				prox = prox.AddDate(0, 0, 1)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Until(prox)):
			}
			if p, err := b.BackupRotativo(ctx, dir, keep); err != nil {
				logf("backup diário do rastreio falhou: %v", err)
			} else {
				logf("backup diário do rastreio gravado em %s", p)
			}
		}
	}()
}

func fmtHora(t time.Time) string { return t.In(domain.Loc).Format(domain.DBTimeLayout) }

func parseHora(s string) (time.Time, bool) {
	if s == "" {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation(domain.DBTimeLayout, s, domain.Loc)
	return t, err == nil
}

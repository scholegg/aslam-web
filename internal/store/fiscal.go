package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"aslam/internal/domain"

	"modernc.org/sqlite"
)

// ─────────────────────────────────────────────────────────────
//  BANCO FISCAL (fiscal.db)
//
//  Peso e autorização de cada NF, CTe do frete, descarga e CTe das diárias
//  e da devolução ficam num arquivo próprio, anexado (ATTACH) como
//  "fiscal" a toda conexão do aslam.db: a mesma transação grava nos dois e
//  as leituras juntam viagens e notas no próprio SQL. Em WAL, o commit é
//  atômico em cada arquivo; só uma queda da máquina no meio de um commit
//  poderia gravar um e não o outro.
//
//  A ligação é viagem_id (o id da linha do painel). As notas de uma linha
//  são as NFs do seu Documento, mantidas em sincronia pelo store.
// ─────────────────────────────────────────────────────────────

//go:embed migracoes_fiscal/*.sql
var migracoesFiscalFS embed.FS

// conector abre as conexões por um driver próprio, com o gancho que anexa
// o banco fiscal (sem afetar as conexões do WMS, que usam o driver comum).
type conector struct {
	drv *sqlite.Driver
	dsn string
}

func (c conector) Connect(context.Context) (driver.Conn, error) { return c.drv.Open(c.dsn) }
func (c conector) Driver() driver.Driver                        { return c.drv }

func abrirComFiscal(dsn, fiscal string, write bool) *sql.DB {
	drv := &sqlite.Driver{}
	drv.RegisterConnectionHook(func(c sqlite.ExecQuerierContext, _ string) error {
		ctx := context.Background()
		if _, err := c.ExecContext(ctx, "ATTACH DATABASE ? AS fiscal", []driver.NamedValue{{Ordinal: 1, Value: fiscal}}); err != nil {
			return fmt.Errorf("anexar o banco fiscal %s: %w", fiscal, err)
		}
		pragmas := []string{"PRAGMA fiscal.cache_size = -8000", "PRAGMA fiscal.mmap_size = 268435456"}
		if write {
			pragmas = append(pragmas, "PRAGMA fiscal.journal_mode = WAL", "PRAGMA fiscal.synchronous = NORMAL")
		}
		for _, p := range pragmas {
			if _, err := c.ExecContext(ctx, p, nil); err != nil {
				return fmt.Errorf("%s: %w", p, err)
			}
		}
		return nil
	})
	return sql.OpenDB(conector{drv: drv, dsn: dsn})
}

// Opcoes da abertura do banco.
type Opcoes struct {
	// Fiscal: arquivo do banco fiscal; vazio = fiscal.db na pasta do banco.
	Fiscal string
	// RecopiarFiscal: com o fiscal.db vazio depois de já ter sido usado,
	// recopia os valores antigos (congelados) da tabela de viagens em vez
	// de recusar a abertura. Só para quando não há backup do fiscal.db.
	RecopiarFiscal bool
}

// CaminhoFiscal: o arquivo padrão do banco fiscal para um aslam.db.
func CaminhoFiscal(path string) string { return filepath.Join(filepath.Dir(path), "fiscal.db") }

// ArquivoFiscal: o arquivo do banco fiscal em uso.
func (s *Store) ArquivoFiscal() string { return s.fiscal }

var errFiscalAusente = errors.New("o banco fiscal está vazio, mas os dados fiscais já tinham sido copiados para ele: " +
	"restaure o fiscal.db do backup (Litestream ou backups diários fiscal-*.db). " +
	"Sem backup, suba uma vez com ASLAM_FISCAL_RECOPIAR=1 para recopiar os valores antigos das viagens")

// migrarFiscal aplica as migrações do banco fiscal (user_version próprio).
// A primeira copia para ele os campos fiscais que estavam nas viagens.
func migrarFiscal(db *sql.DB, recopiar bool) error {
	var version int
	if err := db.QueryRow("PRAGMA fiscal.user_version").Scan(&version); err != nil {
		return err
	}
	if version == 0 && !recopiar {
		var n int
		if err := db.QueryRow("SELECT COUNT(*) FROM banco_fiscal").Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return errFiscalAusente
		}
	}
	entries, err := fs.ReadDir(migracoesFiscalFS, "migracoes_fiscal")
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
		body, err := migracoesFiscalFS.ReadFile("migracoes_fiscal/" + name)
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
		if n == 1 {
			if err := copiarParaFiscal(tx); err != nil {
				tx.Rollback()
				return fmt.Errorf("cópia dos dados fiscais: %w", err)
			}
		}
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA fiscal.user_version = %d", n)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// copiarParaFiscal leva para o banco fiscal o que estava nas viagens: uma
// nota por NF do Documento e os valores da entrega. Peso e autorização só
// vão para a nota quando a linha tem uma nota só; com várias, o valor
// guardado era a soma (ou a mais recente) e fica para a reimportação das
// DANFEs, que grava nota a nota.
func copiarParaFiscal(tx *sql.Tx) error {
	type linha struct {
		id                     int64
		ano, mes               int
		doc, aut, cteD, cteDev string
		peso, gastos, dif      sql.NullFloat64
	}
	rows, err := tx.Query(`SELECT id, ano, mes, documento, peso, COALESCE(data_hora_nfe, ''), gastos_descargas, valor_dif_descarga,
		cte_diarias, cte_frete_devolucao FROM viagens ORDER BY id`)
	if err != nil {
		return err
	}
	var ls []linha
	for rows.Next() {
		var l linha
		if err := rows.Scan(&l.id, &l.ano, &l.mes, &l.doc, &l.peso, &l.aut, &l.gastos, &l.dif, &l.cteD, &l.cteDev); err != nil {
			rows.Close()
			return err
		}
		ls = append(ls, l)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	agora := fmtTime(domain.Now())
	insNota, err := tx.Prepare(`INSERT INTO fiscal.notas (viagem_id, ordem, numero, peso, autorizacao, criado_em, alterado_em, alterado_por)
		VALUES (?, ?, ?, ?, ?, ?, ?, 'cópia inicial')`)
	if err != nil {
		return err
	}
	defer insNota.Close()
	insEntrega, err := tx.Prepare(`INSERT INTO fiscal.entregas (viagem_id, gastos_descargas, valor_dif_descarga, cte_diarias, cte_frete_devolucao, alterado_em, alterado_por)
		VALUES (?, ?, ?, ?, ?, ?, 'cópia inicial')`)
	if err != nil {
		return err
	}
	defer insEntrega.Close()

	var notas, entregas, semNota, pendentes int
	for _, l := range ls {
		nums := domain.NotasDaLinha(l.doc)
		temFiscal := l.peso.Valid || l.aut != ""
		for i, num := range nums {
			var peso, aut any
			if len(nums) == 1 {
				if l.peso.Valid {
					peso = l.peso.Float64
				}
				if l.aut != "" {
					aut = l.aut
				}
			}
			if _, err := insNota.Exec(l.id, i, num, peso, aut, agora, agora); err != nil {
				return err
			}
			notas++
		}
		switch {
		case temFiscal && len(nums) == 0:
			semNota++
		case temFiscal && len(nums) > 1:
			pendentes++
		}
		if l.gastos.Valid || l.dif.Valid || l.cteD != "" || l.cteDev != "" {
			if _, err := insEntrega.Exec(l.id, l.gastos, l.dif, l.cteD, l.cteDev, agora); err != nil {
				return err
			}
			entregas++
		}
	}
	detalhe := fmt.Sprintf("dados fiscais copiados para o banco fiscal: %d nota(s) de %d linha(s), %d entrega(s) com valores", notas, len(ls), entregas)
	if pendentes > 0 {
		detalhe += fmt.Sprintf("; %d linha(s) com várias notas ficaram sem peso/autorização por nota (reimporte as DANFEs)", pendentes)
	}
	if semNota > 0 {
		detalhe += fmt.Sprintf("; %d linha(s) sem Documento tinham peso/autorização e ficaram de fora", semNota)
	}
	if _, err := tx.Exec(`INSERT INTO auditoria (em, usuario_nome, acao, documento, campo, antes, depois, detalhe)
		VALUES (?, 'sistema', 'migrar_fiscal', '', '', '', '', ?)`, agora, detalhe); err != nil {
		return err
	}
	_, err = tx.Exec("INSERT INTO banco_fiscal (id, copiado_em) VALUES (1, ?) ON CONFLICT (id) DO UPDATE SET copiado_em = excluded.copiado_em", agora)
	return err
}

// ─────────────────────────────────────────────────────────────
//  LEITURA: os campos fiscais da linha vêm do banco fiscal
// ─────────────────────────────────────────────────────────────

// exprFiscal: expressão SQL de cada campo fiscal na leitura de viagens.
var exprFiscal = map[string]string{
	"peso":              "(SELECT ROUND(SUM(n.peso), 3) FROM fiscal.notas n WHERE n.viagem_id = viagens.id)",
	"dataHoraNfe":       "(SELECT MAX(n.autorizacao) FROM fiscal.notas n WHERE n.viagem_id = viagens.id)",
	"gastosDescargas":   "(SELECT e.gastos_descargas FROM fiscal.entregas e WHERE e.viagem_id = viagens.id)",
	"valorDifDescarga":  "(SELECT e.valor_dif_descarga FROM fiscal.entregas e WHERE e.viagem_id = viagens.id)",
	"cteDiarias":        "COALESCE((SELECT e.cte_diarias FROM fiscal.entregas e WHERE e.viagem_id = viagens.id), '')",
	"cteFreteDevolucao": "COALESCE((SELECT e.cte_frete_devolucao FROM fiscal.entregas e WHERE e.viagem_id = viagens.id), '')",
}

// Quantas notas a linha tem e quantas já têm peso.
const colunasContagemNotas = "(SELECT COUNT(*) FROM fiscal.notas n WHERE n.viagem_id = viagens.id), " +
	"(SELECT COUNT(n.peso) FROM fiscal.notas n WHERE n.viagem_id = viagens.id)"

// Nota é uma NF do banco fiscal, ligada a uma linha do painel.
type Nota struct {
	ID          int64
	ViagemID    int64
	Ordem       int
	Numero      string
	Unidade     string
	Peso        *float64
	Autorizacao *time.Time
	CteFrete    string
	AlteradoEm  time.Time
	AlteradoPor string
}

// TemDados: a nota tem algo além do número (vale auditar ao apagar).
func (n Nota) TemDados() bool {
	return n.Peso != nil || n.Autorizacao != nil || n.CteFrete != "" || n.Unidade != ""
}

// resumo: os valores da nota, para a auditoria.
func (n Nota) resumo() string {
	m := map[string]string{}
	if n.Unidade != "" {
		m["Unidade"] = n.Unidade
	}
	if n.Peso != nil {
		m["Peso"] = strconv.FormatFloat(*n.Peso, 'f', -1, 64)
	}
	if n.Autorizacao != nil {
		m["Autorização"] = n.Autorizacao.Format(domain.DBTimeLayout)
	}
	if n.CteFrete != "" {
		m["CTe do frete"] = n.CteFrete
	}
	b, _ := json.Marshal(m)
	return string(b)
}

const colunasNota = "id, viagem_id, ordem, numero, unidade, peso, COALESCE(autorizacao, ''), cte_frete, alterado_em, alterado_por"

// colunasNotaN: as mesmas, qualificadas (consultas com viagens, que também
// tem id, ordem e peso).
const colunasNotaN = "n.id, n.viagem_id, n.ordem, n.numero, n.unidade, n.peso, COALESCE(n.autorizacao, ''), n.cte_frete, n.alterado_em, n.alterado_por"

func scanNota(sc rowScanner) (Nota, error) {
	var n Nota
	var peso sql.NullFloat64
	var aut, em string
	if err := sc.Scan(&n.ID, &n.ViagemID, &n.Ordem, &n.Numero, &n.Unidade, &peso, &aut, &n.CteFrete, &em, &n.AlteradoPor); err != nil {
		return n, err
	}
	if peso.Valid {
		p := peso.Float64
		n.Peso = &p
	}
	if t, ok := domain.ParseDBTime(aut); ok {
		n.Autorizacao = &t
	}
	n.AlteradoEm, _ = domain.ParseDBTime(em)
	return n, nil
}

func lerNotas(ctx context.Context, q querier, where string, args ...any) ([]Nota, error) {
	rows, err := q.QueryContext(ctx, "SELECT "+colunasNota+" FROM fiscal.notas "+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Nota
	for rows.Next() {
		n, err := scanNota(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// NotasDe: as notas das linhas informadas (viagem → notas, na ordem do
// Documento).
func (s *Store) NotasDe(ctx context.Context, ids []int64) (map[int64][]Nota, error) {
	out := map[int64][]Nota{}
	for len(ids) > 0 {
		lote := ids[:min(len(ids), 500)]
		ids = ids[len(lote):]
		args := make([]any, len(lote))
		for i, id := range lote {
			args[i] = id
		}
		ns, err := lerNotas(ctx, s.r, "WHERE viagem_id IN ("+strings.TrimSuffix(strings.Repeat("?,", len(lote)), ",")+") ORDER BY viagem_id, ordem, id", args...)
		if err != nil {
			return nil, err
		}
		for _, n := range ns {
			out[n.ViagemID] = append(out[n.ViagemID], n)
		}
	}
	return out, nil
}

// NotasDaViagem: as notas de uma linha, lidas dentro da transação.
func (tx *Tx) NotasDaViagem(id int64) ([]Nota, error) {
	return lerNotas(tx.ctx, tx, "WHERE viagem_id = ? ORDER BY ordem, id", id)
}

// NotaForUpdate: uma nota, lida dentro da transação.
func (tx *Tx) NotaForUpdate(id int64) (Nota, error) {
	ns, err := lerNotas(tx.ctx, tx, "WHERE id = ?", id)
	if err != nil {
		return Nota{}, err
	}
	if len(ns) == 0 {
		return Nota{}, ErrNotFound
	}
	return ns[0], nil
}

// ─────────────────────────────────────────────────────────────
//  ESCRITA (dentro da transação do store)
// ─────────────────────────────────────────────────────────────

// sincronizarNotas faz as notas da linha serem as NFs do Documento: cria
// as que faltam, acerta a ordem e apaga as que saíram (com auditoria dos
// valores que elas tinham).
func (tx *Tx) sincronizarNotas(t *domain.Trip, acao string) error {
	quer := domain.NotasDaLinha(t.Documento)
	tem, err := tx.NotasDaViagem(t.ID)
	if err != nil {
		return err
	}
	pos := map[string]int{}
	for i, n := range quer {
		pos[n] = i
	}
	existe := map[string]bool{}
	agora := fmtTime(tx.now)
	for _, n := range tem {
		i, fica := pos[n.Numero]
		if !fica {
			if _, err := tx.ExecContext(tx.ctx, "DELETE FROM fiscal.notas WHERE id = ?", n.ID); err != nil {
				return err
			}
			if n.TemDados() {
				if err := tx.Audit(AuditEntry{Acao: acao, ViagemID: t.ID, Comp: Comp{t.Ano, t.Mes}, Documento: t.Documento, Campo: "nota",
					Antes: n.Numero, Detalhe: "nota " + n.Numero + " saiu do Documento; valores: " + n.resumo()}); err != nil {
					return err
				}
			}
			continue
		}
		existe[n.Numero] = true
		if n.Ordem != i {
			if _, err := tx.ExecContext(tx.ctx, "UPDATE fiscal.notas SET ordem = ? WHERE id = ?", i, n.ID); err != nil {
				return err
			}
		}
	}
	for i, num := range quer {
		if existe[num] {
			continue
		}
		if _, err := tx.ExecContext(tx.ctx, `INSERT INTO fiscal.notas (viagem_id, ordem, numero, criado_em, alterado_em, alterado_por)
			VALUES (?, ?, ?, ?, ?, ?)`, t.ID, i, num, agora, agora, tx.actor.Nome); err != nil {
			return err
		}
	}
	return nil
}

// gravarCampoDaNota: peso ou autorização informados na linha. Só vale para
// linha de uma nota só; com várias, cada nota tem o seu (Dados Fiscais).
func (tx *Tx) gravarCampoDaNota(t *domain.Trip, key string) error {
	notas, err := tx.NotasDaViagem(t.ID)
	if err != nil {
		return err
	}
	rotulo := domain.RotuloCampo(key)
	switch len(notas) {
	case 0:
		return msgErro("A linha não tem Documento (número da nota): informe o Documento antes de %s.", rotulo)
	case 1:
	default:
		return msgErro("Esta linha tem %d notas: %s é informado nota a nota, em Administração → Dados Fiscais.", len(notas), rotulo)
	}
	col, val := "peso", any(nil)
	switch key {
	case "peso":
		if t.Peso != nil {
			val = *t.Peso
		}
	case "dataHoraNfe":
		col = "autorizacao"
		if t.DataHoraNfe != nil {
			val = t.DataHoraNfe.Format(domain.DBTimeLayout)
		}
	}
	_, err = tx.ExecContext(tx.ctx, "UPDATE fiscal.notas SET "+col+" = ?, alterado_em = ?, alterado_por = ? WHERE id = ?",
		val, fmtTime(tx.now), tx.actor.Nome, notas[0].ID)
	return err
}

// gravarEntrega grava os quatro campos da entrega da linha (apaga a linha
// do banco fiscal quando todos ficam vazios).
func (tx *Tx) gravarEntrega(t *domain.Trip) error {
	if t.GastosDescargas == nil && t.ValorDifDescarga == nil && t.CteDiarias == "" && t.CteFreteDevolucao == "" {
		_, err := tx.ExecContext(tx.ctx, "DELETE FROM fiscal.entregas WHERE viagem_id = ?", t.ID)
		return err
	}
	_, err := tx.ExecContext(tx.ctx, `INSERT INTO fiscal.entregas (viagem_id, gastos_descargas, valor_dif_descarga, cte_diarias, cte_frete_devolucao, alterado_em, alterado_por)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (viagem_id) DO UPDATE SET gastos_descargas = excluded.gastos_descargas, valor_dif_descarga = excluded.valor_dif_descarga,
			cte_diarias = excluded.cte_diarias, cte_frete_devolucao = excluded.cte_frete_devolucao,
			alterado_em = excluded.alterado_em, alterado_por = excluded.alterado_por`,
		t.ID, floatOrNil(t.GastosDescargas), floatOrNil(t.ValorDifDescarga), t.CteDiarias, t.CteFreteDevolucao, fmtTime(tx.now), tx.actor.Nome)
	return err
}

func floatOrNil(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

// fiscalDaNovaLinha grava a parte fiscal de uma linha recém-criada. Um id
// novo pode repetir o de uma linha apagada: o que estiver no banco fiscal
// com esse id é resto dela e sai antes. Devolve false quando a linha tem
// várias notas e veio com peso ou autorização (sem como saber de qual
// nota): esses valores esperam a DANFE.
func (tx *Tx) fiscalDaNovaLinha(t *domain.Trip, acao string) (bool, error) {
	for _, q := range []string{"DELETE FROM fiscal.notas WHERE viagem_id = ?", "DELETE FROM fiscal.entregas WHERE viagem_id = ?"} {
		if _, err := tx.ExecContext(tx.ctx, q, t.ID); err != nil {
			return false, err
		}
	}
	if err := tx.sincronizarNotas(t, acao); err != nil {
		return false, err
	}
	ok := true
	if t.Peso != nil || t.DataHoraNfe != nil {
		switch n := len(domain.NotasDaLinha(t.Documento)); {
		case n == 1:
			for _, k := range []string{"peso", "dataHoraNfe"} {
				if !t.Get(k).IsEmpty() {
					if err := tx.gravarCampoDaNota(t, k); err != nil {
						return false, err
					}
				}
			}
		default:
			ok = false
		}
	}
	if t.GastosDescargas != nil || t.ValorDifDescarga != nil || t.CteDiarias != "" || t.CteFreteDevolucao != "" {
		if err := tx.gravarEntrega(t); err != nil {
			return false, err
		}
	}
	return ok, nil
}

// apagarFiscalDaLinha: a linha saiu do painel; as notas e a entrega dela
// saem do banco fiscal junto.
func (tx *Tx) apagarFiscalDaLinha(id int64) error {
	for _, q := range []string{"DELETE FROM fiscal.notas WHERE viagem_id = ?", "DELETE FROM fiscal.entregas WHERE viagem_id = ?"} {
		if _, err := tx.ExecContext(tx.ctx, q, id); err != nil {
			return err
		}
	}
	return nil
}

// CopiarNotas leva unidade, peso, autorização e CTe do frete das
// notas de uma linha para as notas de mesmo número de outra (duplicar
// linha, refazer o mês pela planilha).
func (tx *Tx) CopiarNotas(de []Nota, para *domain.Trip) error {
	if len(de) == 0 {
		return nil
	}
	porNumero := map[string]Nota{}
	for _, n := range de {
		porNumero[n.Numero] = n
	}
	alvo, err := tx.NotasDaViagem(para.ID)
	if err != nil {
		return err
	}
	for _, n := range alvo {
		o, ok := porNumero[n.Numero]
		if !ok || !o.TemDados() {
			continue
		}
		var aut any
		if o.Autorizacao != nil {
			aut = o.Autorizacao.Format(domain.DBTimeLayout)
		}
		if _, err := tx.ExecContext(tx.ctx, `UPDATE fiscal.notas SET unidade = ?, peso = ?, autorizacao = ?, cte_frete = ?,
			alterado_em = ?, alterado_por = ? WHERE id = ?`,
			o.Unidade, floatOrNil(o.Peso), aut, o.CteFrete, fmtTime(tx.now), tx.actor.Nome, n.ID); err != nil {
			return err
		}
	}
	tx.Touch(Comp{para.Ano, para.Mes})
	tx.tripIDs = append(tx.tripIDs, para.ID)
	return nil
}

// NotasPreservadas: dados das notas de uma competência apagada, por
// documento e número, para religar às linhas recriadas (RestaurarNotas).
type NotasPreservadas map[string]Nota

func chavePreservada(docChave, numero string) string { return docChave + "\x00" + numero }

// notasDaCompetencia: as notas do mês com a chave do documento da linha.
func (tx *Tx) notasDaCompetencia(c Comp) ([]Nota, []string, error) {
	rows, err := tx.QueryContext(tx.ctx, "SELECT v.documento_chave, "+colunasNotaN+" FROM fiscal.notas n JOIN viagens v ON v.id = n.viagem_id WHERE v.ano = ? AND v.mes = ? ORDER BY v.ordem, v.id, n.ordem", c.Ano, c.Mes)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var notas []Nota
	var chaves []string
	for rows.Next() {
		var k string
		n, err := scanNota(prefixado{rows, &k})
		if err != nil {
			return nil, nil, err
		}
		notas = append(notas, n)
		chaves = append(chaves, k)
	}
	return notas, chaves, rows.Err()
}

// prefixado lê uma coluna antes das da nota.
type prefixado struct {
	sc  rowScanner
	pre *string
}

func (p prefixado) Scan(dest ...any) error { return p.sc.Scan(append([]any{p.pre}, dest...)...) }

// ApagarCompetencia apaga todas as linhas do mês, com as notas e entregas
// delas no banco fiscal (planilha no modo substituir). Devolve o que as
// notas tinham, para RestaurarNotas.
func (tx *Tx) ApagarCompetencia(c Comp) (NotasPreservadas, error) {
	notas, chaves, err := tx.notasDaCompetencia(c)
	if err != nil {
		return nil, err
	}
	p := NotasPreservadas{}
	for i, n := range notas {
		k := chavePreservada(chaves[i], n.Numero)
		if _, ok := p[k]; !ok && n.TemDados() {
			p[k] = n
		}
	}
	for _, q := range []string{
		"DELETE FROM fiscal.notas WHERE viagem_id IN (SELECT id FROM viagens WHERE ano = ? AND mes = ?)",
		"DELETE FROM fiscal.entregas WHERE viagem_id IN (SELECT id FROM viagens WHERE ano = ? AND mes = ?)",
		"DELETE FROM viagens WHERE ano = ? AND mes = ?",
	} {
		if _, err := tx.ExecContext(tx.ctx, q, c.Ano, c.Mes); err != nil {
			return nil, err
		}
	}
	tx.Touch(c)
	return p, nil
}

// RestaurarNotas devolve às notas recriadas do mês (mesmo documento e
// número) o que a planilha não traz: unidade e CTe do frete, e o
// peso e a autorização quando a linha não os trouxe.
func (tx *Tx) RestaurarNotas(c Comp, p NotasPreservadas) error {
	if len(p) == 0 {
		return nil
	}
	notas, chaves, err := tx.notasDaCompetencia(c)
	if err != nil {
		return err
	}
	usadas := map[string]bool{}
	for i, n := range notas {
		k := chavePreservada(chaves[i], n.Numero)
		o, ok := p[k]
		if !ok || usadas[k] {
			continue
		}
		usadas[k] = true
		d := n
		if d.Unidade == "" {
			d.Unidade = o.Unidade
		}
		if d.CteFrete == "" {
			d.CteFrete = o.CteFrete
		}
		if d.Peso == nil {
			d.Peso = o.Peso
		}
		if d.Autorizacao == nil {
			d.Autorizacao = o.Autorizacao
		}
		var aut any
		if d.Autorizacao != nil {
			aut = d.Autorizacao.Format(domain.DBTimeLayout)
		}
		if _, err := tx.ExecContext(tx.ctx, "UPDATE fiscal.notas SET unidade = ?, cte_frete = ?, peso = ?, autorizacao = ? WHERE id = ?",
			d.Unidade, d.CteFrete, floatOrNil(d.Peso), aut, n.ID); err != nil {
			return err
		}
	}
	return nil
}

// AlterarNota grava os campos que mudaram entre antes e depois (unidade,
// peso, autorização e CTe do frete) e audita cada um, ligado à
// linha do painel da nota.
func (tx *Tx) AlterarNota(antes, depois Nota, acao string) error {
	if !domain.UnidadeValida(depois.Unidade) {
		return msgErro("Unidade emitente inválida: use %s.", strings.Join(domain.UnidadesEmitentes, ", "))
	}
	type mud struct {
		campo, col string
		a, d       string
		v          any
	}
	var muds []mud
	if antes.Unidade != depois.Unidade {
		muds = append(muds, mud{"unidadeNota", "unidade", antes.Unidade, depois.Unidade, depois.Unidade})
	}
	if a, d := numRaw(antes.Peso), numRaw(depois.Peso); a != d {
		muds = append(muds, mud{"peso", "peso", a, d, floatOrNil(depois.Peso)})
	}
	if a, d := horaRaw(antes.Autorizacao), horaRaw(depois.Autorizacao); a != d {
		var v any
		if d != "" {
			v = d
		}
		muds = append(muds, mud{"dataHoraNfe", "autorizacao", a, d, v})
	}
	if antes.CteFrete != depois.CteFrete {
		muds = append(muds, mud{"cteFrete", "cte_frete", antes.CteFrete, depois.CteFrete, depois.CteFrete})
	}
	if len(muds) == 0 {
		return nil
	}
	var ano, mes int
	var doc string
	err := tx.QueryRowContext(tx.ctx, "SELECT ano, mes, documento FROM viagens WHERE id = ?", antes.ViagemID).Scan(&ano, &mes, &doc)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	sets := make([]string, 0, len(muds)+2)
	args := make([]any, 0, len(muds)+3)
	for _, m := range muds {
		sets = append(sets, m.col+" = ?")
		args = append(args, m.v)
	}
	sets = append(sets, "alterado_em = ?", "alterado_por = ?")
	args = append(args, fmtTime(tx.now), tx.actor.Nome, antes.ID)
	if _, err := tx.ExecContext(tx.ctx, "UPDATE fiscal.notas SET "+strings.Join(sets, ", ")+" WHERE id = ?", args...); err != nil {
		return err
	}
	// Peso e autorização aparecem no painel: a linha muda de versão. O resto
	// (CTe do frete, unidade) só interessa a quem lê as notas.
	painel := false
	for _, m := range muds {
		painel = painel || m.campo == "peso" || m.campo == "dataHoraNfe"
	}
	if painel {
		if _, err := tx.ExecContext(tx.ctx, "UPDATE viagens SET versao = versao + 1, atualizado_em = ?, atualizado_por = ? WHERE id = ?",
			fmtTime(tx.now), tx.actor.Nome, antes.ViagemID); err != nil {
			return err
		}
		tx.mexeuLinha = true
	} else {
		tx.soNotas = true
	}
	c := Comp{ano, mes}
	tx.Touch(c)
	tx.tripIDs = append(tx.tripIDs, antes.ViagemID)
	for _, m := range muds {
		if err := tx.Audit(AuditEntry{Acao: acao, ViagemID: antes.ViagemID, Comp: c, Documento: doc,
			Campo: m.campo, Antes: m.a, Depois: m.d, Detalhe: "nota " + antes.Numero}); err != nil {
			return err
		}
	}
	return nil
}

func numRaw(p *float64) string {
	if p == nil {
		return ""
	}
	return strconv.FormatFloat(*p, 'f', -1, 64)
}

func horaRaw(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format(domain.DBTimeLayout)
}

// ─────────────────────────────────────────────────────────────
//  CONSULTAS PARA AS TELAS (Dados Fiscais, WMS)
// ─────────────────────────────────────────────────────────────

// NotaDaLinha: a nota com os dados da linha do painel a que pertence.
type NotaDaLinha struct {
	Nota
	Comp           Comp
	AE, Documento  string
	CidadeOrigem   string
	Destinatario   string
	Placa, Cidade  string
	UF, Situacao   string
	OrdemDaLinha   int64
	NotasDaLinhaN  int // quantas notas a linha tem
	PosicaoNaLinha int // 1, 2... (ordem no Documento)
}

const selectNotasDaLinha = `SELECT n.id, n.viagem_id, n.ordem, n.numero, n.unidade, n.peso, COALESCE(n.autorizacao, ''), n.cte_frete,
	n.alterado_em, n.alterado_por, v.ano, v.mes, v.aut_embarque, v.documento, v.cidade_origem, v.destinatario, v.placa_veiculo,
	v.cidade_destinatario, v.estado_destinatario, v.situacao, v.ordem,
	(SELECT COUNT(*) FROM fiscal.notas x WHERE x.viagem_id = v.id)
	FROM fiscal.notas n JOIN viagens v ON v.id = n.viagem_id `

func lerNotasDaLinha(ctx context.Context, q querier, where string, args ...any) ([]NotaDaLinha, error) {
	rows, err := q.QueryContext(ctx, selectNotasDaLinha+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NotaDaLinha
	for rows.Next() {
		var l NotaDaLinha
		var peso sql.NullFloat64
		var aut, em string
		if err := rows.Scan(&l.ID, &l.ViagemID, &l.Ordem, &l.Numero, &l.Unidade, &peso, &aut, &l.CteFrete, &em, &l.AlteradoPor,
			&l.Comp.Ano, &l.Comp.Mes, &l.AE, &l.Documento, &l.CidadeOrigem, &l.Destinatario, &l.Placa, &l.Cidade, &l.UF, &l.Situacao,
			&l.OrdemDaLinha, &l.NotasDaLinhaN); err != nil {
			return nil, err
		}
		if peso.Valid {
			p := peso.Float64
			l.Peso = &p
		}
		if t, ok := domain.ParseDBTime(aut); ok {
			l.Autorizacao = &t
		}
		l.AlteradoEm, _ = domain.ParseDBTime(em)
		l.PosicaoNaLinha = l.Ordem + 1
		out = append(out, l)
	}
	return out, rows.Err()
}

// NotasDaCompetencia: as notas das linhas do mês, na ordem do painel.
func (s *Store) NotasDaCompetencia(ctx context.Context, c Comp) ([]NotaDaLinha, error) {
	return lerNotasDaLinha(ctx, s.r, "WHERE v.ano = ? AND v.mes = ? ORDER BY v.ordem, v.id, n.ordem, n.id", c.Ano, c.Mes)
}

// NotasDasAEs: as notas de todas as linhas (de qualquer mês) de cada AE,
// pela AE normalizada (domain.AeKey).
func (s *Store) NotasDasAEs(ctx context.Context, aes []string) (map[string][]NotaDaLinha, error) {
	out := map[string][]NotaDaLinha{}
	vistas := map[string]bool{}
	var chaves []any
	for _, ae := range aes {
		if k := domain.AeKey(ae); k != "" && !vistas[k] {
			vistas[k] = true
			chaves = append(chaves, k)
		}
	}
	for len(chaves) > 0 {
		lote := chaves[:min(len(chaves), 500)]
		chaves = chaves[len(lote):]
		ls, err := lerNotasDaLinha(ctx, s.r, "WHERE UPPER(TRIM(v.aut_embarque)) IN ("+strings.TrimSuffix(strings.Repeat("?,", len(lote)), ",")+
			") ORDER BY v.ano, v.mes, v.ordem, v.id, n.ordem, n.id", lote...)
		if err != nil {
			return nil, err
		}
		for _, l := range ls {
			k := domain.AeKey(l.AE)
			out[k] = append(out[k], l)
		}
	}
	return out, nil
}

// LinhasDasAEs: as linhas do painel (documentos) de cada AE, de qualquer
// mês, pela AE normalizada (domain.AeKey), na ordem do painel.
func (s *Store) LinhasDasAEs(ctx context.Context, aes []string) (map[string][]*domain.Trip, error) {
	out := map[string][]*domain.Trip{}
	vistas := map[string]bool{}
	var chaves []any
	for _, ae := range aes {
		if k := domain.AeKey(ae); k != "" && !vistas[k] {
			vistas[k] = true
			chaves = append(chaves, k)
		}
	}
	for len(chaves) > 0 {
		lote := chaves[:min(len(chaves), 500)]
		chaves = chaves[len(lote):]
		ts, err := s.queryTrips(ctx, s.r, "WHERE UPPER(TRIM(aut_embarque)) IN ("+strings.TrimSuffix(strings.Repeat("?,", len(lote)), ",")+
			") ORDER BY ano, mes, ordem, id", lote...)
		if err != nil {
			return nil, err
		}
		for _, t := range ts {
			k := domain.AeKey(t.AutEmbarque)
			out[k] = append(out[k], t)
		}
	}
	return out, nil
}

// LinhasComEntregaNoEstado: as linhas com AE, Estado destinatário uf e
// Previsão de Início a partir de desde (Controle de Escoltas: RJ).
func (s *Store) LinhasComEntregaNoEstado(ctx context.Context, uf string, desde time.Time) ([]*domain.Trip, error) {
	return s.queryTrips(ctx, s.r, "WHERE UPPER(TRIM(estado_destinatario)) = ? AND previsao_inicio >= ? AND TRIM(aut_embarque) <> '' ORDER BY previsao_inicio, id",
		strings.ToUpper(strings.TrimSpace(uf)), desde.In(domain.Loc).Format(domain.DBTimeLayout))
}

// AEsDasViagens: a AE (normalizada) de cada linha informada.
func (s *Store) AEsDasViagens(ctx context.Context, ids []int64) (map[int64]string, error) {
	out := map[int64]string{}
	for len(ids) > 0 {
		lote := ids[:min(len(ids), 500)]
		ids = ids[len(lote):]
		args := make([]any, len(lote))
		for i, id := range lote {
			args[i] = id
		}
		rows, err := s.r.QueryContext(ctx, "SELECT id, aut_embarque FROM viagens WHERE id IN ("+strings.TrimSuffix(strings.Repeat("?,", len(lote)), ",")+")", args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			var ae string
			if err := rows.Scan(&id, &ae); err != nil {
				rows.Close()
				return nil, err
			}
			if k := domain.AeKey(ae); k != "" {
				out[id] = k
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// BackupFiscal grava uma cópia consistente do banco fiscal em path.
func (s *Store) BackupFiscal(ctx context.Context, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	_ = os.Remove(path)
	_, err := s.w.ExecContext(ctx, "VACUUM fiscal INTO ?", path)
	return err
}

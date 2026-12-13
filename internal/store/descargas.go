package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"aslam/internal/domain"
)

// ─────────────────────────────────────────────────────────────
//  DESCARGA DO FATURAMENTO (WMS): as notas importadas no Faturamento, com
//  a descarga calculada (peso bruto × R$/t do cliente) e a DANFE lida, à
//  espera de aparecer no painel. O cálculo e a gravação nas linhas ficam
//  em ops (descarga.go).
// ─────────────────────────────────────────────────────────────

// EsperaDescarga: quanto uma nota fora do painel espera por ele.
const EsperaDescarga = 7 * 24 * time.Hour

// DescargaNF: uma nota importada no Faturamento do WMS.
type DescargaNF struct {
	ID          int64
	Chave       string
	Numero      string
	NumeroVenda string // remessa: a venda que ela entrega
	Unidade     string
	CNPJ        string // cliente da descarga ("" = não se aplica)
	Fora        string // por que não se aplica
	Peso        *float64
	DescargaTon *float64 // R$/t usado
	Descarga    *float64 // R$; nil: à espera do R$/t, ou não se aplica
	Dados       string   // a DANFE lida (JSON)
	NoPainel    bool
	Carga       string // AE da carga do WMS
	CargaID     int64  // a carga do WMS
	CteFrete    string // nº do CT-e do frete (importado do DACTE)
	CteChave    string // chave de acesso do CT-e
	CriadoEm    time.Time
	CriadoPor   string
	ExpiraEm    time.Time
}

const colunasDescarga = "id, chave, numero, numero_venda, unidade, cnpj, fora, peso, descarga_ton, descarga, dados, no_painel, carga, carga_id, " +
	"cte_frete, cte_chave, criado_em, criado_por, expira_em"

func scanDescarga(sc rowScanner) (DescargaNF, error) {
	var d DescargaNF
	var peso, ton, valor sql.NullFloat64
	var noPainel int
	var criado, expira string
	if err := sc.Scan(&d.ID, &d.Chave, &d.Numero, &d.NumeroVenda, &d.Unidade, &d.CNPJ, &d.Fora, &peso, &ton, &valor, &d.Dados,
		&noPainel, &d.Carga, &d.CargaID, &d.CteFrete, &d.CteChave, &criado, &d.CriadoPor, &expira); err != nil {
		return d, err
	}
	nulo := func(n sql.NullFloat64) *float64 {
		if !n.Valid {
			return nil
		}
		v := n.Float64
		return &v
	}
	d.Peso, d.DescargaTon, d.Descarga = nulo(peso), nulo(ton), nulo(valor)
	d.NoPainel = noPainel != 0
	d.CriadoEm, _ = domain.ParseDBTime(criado)
	d.ExpiraEm, _ = domain.ParseDBTime(expira)
	return d, nil
}

func lerDescargas(ctx context.Context, q querier, where string, args ...any) ([]DescargaNF, error) {
	rows, err := q.QueryContext(ctx, "SELECT "+colunasDescarga+" FROM fiscal.descargas "+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DescargaNF
	for rows.Next() {
		d, err := scanDescarga(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// emLotes chama fn com os textos em lotes (o SQLite limita os parâmetros):
// marcas é "?,?,?" do lote.
func emLotes(xs []string, fn func(marcas string, args []any) error) error {
	for len(xs) > 0 {
		lote := xs[:min(len(xs), 400)]
		xs = xs[len(lote):]
		args := make([]any, len(lote))
		for i, x := range lote {
			args[i] = x
		}
		if err := fn(strings.TrimSuffix(strings.Repeat("?,", len(lote)), ","), args); err != nil {
			return err
		}
	}
	return nil
}

// GravarDescargaNF grava a nota importada (de novo: os dados novos valem, e
// ela volta a esperar o painel por EsperaDescarga, para regravar o que
// mudou). Preenche d.ID.
func (tx *Tx) GravarDescargaNF(d *DescargaNF) error {
	agora := fmtTime(tx.now)
	expira := fmtTime(tx.now.Add(EsperaDescarga))
	if _, err := tx.ExecContext(tx.ctx, `INSERT INTO fiscal.descargas (chave, numero, numero_venda, unidade, cnpj, fora, peso, descarga_ton, descarga,
			dados, no_painel, carga, carga_id, criado_em, criado_por, alterado_em, expira_em)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (numero, unidade, chave) DO UPDATE SET numero_venda = excluded.numero_venda, cnpj = excluded.cnpj, fora = excluded.fora,
			peso = excluded.peso, descarga_ton = excluded.descarga_ton, descarga = excluded.descarga, dados = excluded.dados, no_painel = 0,
			carga = excluded.carga, carga_id = excluded.carga_id, alterado_em = excluded.alterado_em, expira_em = excluded.expira_em`,
		d.Chave, d.Numero, d.NumeroVenda, d.Unidade, d.CNPJ, d.Fora, floatOrNil(d.Peso), floatOrNil(d.DescargaTon), floatOrNil(d.Descarga),
		d.Dados, d.Carga, d.CargaID, agora, tx.actor.Nome, agora, expira); err != nil {
		return err
	}
	d.NoPainel = false
	return tx.QueryRowContext(tx.ctx, "SELECT id FROM fiscal.descargas WHERE numero = ? AND unidade = ? AND chave = ?",
		d.Numero, d.Unidade, d.Chave).Scan(&d.ID)
}

// GravarDescargaDanfe grava a nota do Importar DANFE da tela principal, já
// gravada numa linha do painel (no_painel = 1: não espera nem expira). A
// nota que o Faturamento do WMS já tem fica com a carga e o CTe dela, e o
// valor já calculado não se perde quando o cliente está sem o R$/t agora.
// Preenche d.ID, e d.DescargaTon e d.Descarga com o que ficou gravado.
func (tx *Tx) GravarDescargaDanfe(d *DescargaNF) error {
	agora := fmtTime(tx.now)
	if _, err := tx.ExecContext(tx.ctx, `INSERT INTO fiscal.descargas (chave, numero, numero_venda, unidade, cnpj, fora, peso, descarga_ton, descarga,
			dados, no_painel, carga, carga_id, criado_em, criado_por, alterado_em, expira_em)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, '', 0, ?, ?, ?, ?)
		ON CONFLICT (numero, unidade, chave) DO UPDATE SET
			numero_venda = CASE WHEN excluded.numero_venda <> '' THEN excluded.numero_venda ELSE numero_venda END,
			cnpj = excluded.cnpj, fora = excluded.fora, peso = excluded.peso,
			descarga_ton = CASE WHEN excluded.descarga IS NOT NULL OR excluded.cnpj <> cnpj THEN excluded.descarga_ton ELSE descarga_ton END,
			descarga = CASE WHEN excluded.descarga IS NOT NULL OR excluded.cnpj <> cnpj THEN excluded.descarga ELSE descarga END,
			dados = excluded.dados, no_painel = 1, alterado_em = excluded.alterado_em`,
		d.Chave, d.Numero, d.NumeroVenda, d.Unidade, d.CNPJ, d.Fora, floatOrNil(d.Peso), floatOrNil(d.DescargaTon), floatOrNil(d.Descarga),
		d.Dados, agora, tx.actor.Nome, agora, agora); err != nil {
		return err
	}
	d.NoPainel = true
	var ton, valor sql.NullFloat64
	if err := tx.QueryRowContext(tx.ctx, "SELECT id, descarga_ton, descarga FROM fiscal.descargas WHERE numero = ? AND unidade = ? AND chave = ?",
		d.Numero, d.Unidade, d.Chave).Scan(&d.ID, &ton, &valor); err != nil {
		return err
	}
	d.DescargaTon, d.Descarga = nil, nil
	if ton.Valid {
		d.DescargaTon = &ton.Float64
	}
	if valor.Valid {
		d.Descarga = &valor.Float64
	}
	return nil
}

// DescargasForaDoPainel: as notas que ainda esperam aparecer no painel.
func (tx *Tx) DescargasForaDoPainel() ([]DescargaNF, error) {
	return lerDescargas(tx.ctx, tx, "WHERE no_painel = 0 ORDER BY id")
}

// SoltarDescargasDaCarga: o Faturamento da carga foi refeito; as notas da
// importação de antes saem do resultado dela (ficam no banco, sem carga).
func (tx *Tx) SoltarDescargasDaCarga(cargaID int64) error {
	if cargaID <= 0 {
		return nil
	}
	_, err := tx.ExecContext(tx.ctx, "UPDATE fiscal.descargas SET carga_id = 0 WHERE carga_id = ?", cargaID)
	return err
}

// MarcarNoPainel: autorização, peso e pedido destas notas já estão no painel.
func (tx *Tx) MarcarNoPainel(ids []int64) error {
	for _, id := range ids {
		if _, err := tx.ExecContext(tx.ctx, "UPDATE fiscal.descargas SET no_painel = 1, alterado_em = ? WHERE id = ?", fmtTime(tx.now), id); err != nil {
			return err
		}
	}
	return nil
}

// DescargasDasNotas: as notas com descarga calculada cujo número (ou o da
// venda, na remessa) está em nums.
func (tx *Tx) DescargasDasNotas(nums []string) ([]DescargaNF, error) {
	var out []DescargaNF
	err := emLotes(nums, func(marcas string, args []any) error {
		ds, err := lerDescargas(tx.ctx, tx, "WHERE descarga IS NOT NULL AND (numero IN ("+marcas+") OR numero_venda IN ("+marcas+")) ORDER BY id",
			append(args, args...)...)
		out = append(out, ds...)
		return err
	})
	return out, err
}

// DescargasSemTon: as notas de clientes à espera do R$/t (dos CNPJs
// informados; nil: de todos).
func (tx *Tx) DescargasSemTon(cnpjs []string) ([]DescargaNF, error) {
	if cnpjs == nil {
		return lerDescargas(tx.ctx, tx, "WHERE descarga IS NULL AND cnpj <> '' ORDER BY id")
	}
	var out []DescargaNF
	err := emLotes(cnpjs, func(marcas string, args []any) error {
		ds, err := lerDescargas(tx.ctx, tx, "WHERE descarga IS NULL AND cnpj IN ("+marcas+") ORDER BY id", args...)
		out = append(out, ds...)
		return err
	})
	return out, err
}

// DescargasSemTon: as notas de clientes à espera do R$/t (leitura, para o
// pedido de cadastro na tela principal).
func (s *Store) DescargasSemTon(ctx context.Context) ([]DescargaNF, error) {
	return lerDescargas(ctx, s.r, "WHERE descarga IS NULL AND cnpj <> '' ORDER BY id")
}

// DescargasDaCarga: as notas do Faturamento de uma carga do WMS, na ordem
// do número.
func (s *Store) DescargasDaCarga(ctx context.Context, cargaID int64) ([]DescargaNF, error) {
	return lerDescargas(ctx, s.r, "WHERE carga_id = ? ORDER BY CAST(numero AS INTEGER), numero", cargaID)
}

// DescargasDasCargas: as notas do Faturamento de cada carga do WMS (a tela
// do WMS: colunas Nota Fiscal e Número CTe), na ordem do número.
func (s *Store) DescargasDasCargas(ctx context.Context, ids []int64) (map[int64][]DescargaNF, error) {
	out := map[int64][]DescargaNF{}
	for len(ids) > 0 {
		lote := ids[:min(len(ids), 400)]
		ids = ids[len(lote):]
		args := make([]any, len(lote))
		for i, id := range lote {
			args[i] = id
		}
		ds, err := lerDescargas(ctx, s.r, "WHERE carga_id IN ("+strings.TrimSuffix(strings.Repeat("?,", len(lote)), ",")+
			") ORDER BY carga_id, CAST(numero AS INTEGER), numero", args...)
		if err != nil {
			return nil, err
		}
		for _, d := range ds {
			out[d.CargaID] = append(out[d.CargaID], d)
		}
	}
	return out, nil
}

// DescargasDaCargaTx: as notas do Faturamento de uma carga, lidas dentro
// da transação (importação do CTe).
func (tx *Tx) DescargasDaCargaTx(cargaID int64) ([]DescargaNF, error) {
	return lerDescargas(tx.ctx, tx, "WHERE carga_id = ? ORDER BY CAST(numero AS INTEGER), numero", cargaID)
}

// GravarCTeDaDescarga: o CTe do frete (número e chave) de uma nota do
// Faturamento.
func (tx *Tx) GravarCTeDaDescarga(id int64, numero, chave string) error {
	_, err := tx.ExecContext(tx.ctx, "UPDATE fiscal.descargas SET cte_frete = ?, cte_chave = ?, alterado_em = ? WHERE id = ?",
		numero, chave, fmtTime(tx.now), id)
	return err
}

// NotasDoPainelPorNumero: as notas das linhas do painel com estes números
// (com a linha, para conferir a unidade de origem).
func (tx *Tx) NotasDoPainelPorNumero(nums []string) ([]NotaDaLinha, error) {
	var out []NotaDaLinha
	err := emLotes(nums, func(marcas string, args []any) error {
		ls, err := lerNotasDaLinha(tx.ctx, tx, "WHERE n.numero IN ("+marcas+") ORDER BY n.id", args...)
		out = append(out, ls...)
		return err
	})
	return out, err
}

// ContarForaDoPainel: quantas notas ainda esperam o painel.
func (s *Store) ContarForaDoPainel(ctx context.Context) (int, error) {
	var n int
	err := s.r.QueryRowContext(ctx, "SELECT COUNT(*) FROM fiscal.descargas WHERE no_painel = 0").Scan(&n)
	return n, err
}

// GravarValorDescarga: o R$/t e o valor calculados de uma nota.
func (tx *Tx) GravarValorDescarga(id int64, ton, valor float64) error {
	_, err := tx.ExecContext(tx.ctx, "UPDATE fiscal.descargas SET descarga_ton = ?, descarga = ?, alterado_em = ? WHERE id = ?",
		ton, valor, fmtTime(tx.now), id)
	return err
}

// ExpirarDescargas apaga as notas fora do painel que passaram do prazo, com
// a auditoria de cada uma.
func (tx *Tx) ExpirarDescargas() (int, error) {
	velhas, err := lerDescargas(tx.ctx, tx, "WHERE no_painel = 0 AND expira_em < ? ORDER BY id", fmtTime(tx.now))
	if err != nil {
		return 0, err
	}
	for _, d := range velhas {
		if _, err := tx.ExecContext(tx.ctx, "DELETE FROM fiscal.descargas WHERE id = ?", d.ID); err != nil {
			return 0, err
		}
		detalhe := "nota " + d.Numero + " importada no Faturamento do WMS"
		if d.Carga != "" {
			detalhe += " (AE " + d.Carga + ")"
		}
		detalhe += " não apareceu no painel em 7 dias: os dados da DANFE e a descarga foram descartados"
		if err := tx.Audit(AuditEntry{Acao: "descarga_expirada", Campo: "nota", Antes: d.Numero, Detalhe: detalhe}); err != nil {
			return 0, err
		}
	}
	return len(velhas), nil
}

// ViagensDasNotas: as linhas do painel que citam alguma das notas.
func (tx *Tx) ViagensDasNotas(nums []string) ([]int64, error) {
	var out []int64
	vistos := map[int64]bool{}
	err := emLotes(nums, func(marcas string, args []any) error {
		rows, err := tx.QueryContext(tx.ctx, "SELECT DISTINCT viagem_id FROM fiscal.notas WHERE numero IN ("+marcas+")", args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return err
			}
			if !vistos[id] {
				vistos[id] = true
				out = append(out, id)
			}
		}
		return rows.Err()
	})
	return out, err
}

// NotasNoPainel: quais destes números alguma linha do painel cita.
func (tx *Tx) NotasNoPainel(nums []string) (map[string]bool, error) {
	out := map[string]bool{}
	err := emLotes(nums, func(marcas string, args []any) error {
		rows, err := tx.QueryContext(tx.ctx, "SELECT DISTINCT numero FROM fiscal.notas WHERE numero IN ("+marcas+")", args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				return err
			}
			out[n] = true
		}
		return rows.Err()
	})
	return out, err
}

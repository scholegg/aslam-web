package averbacao

import (
	"context"
	"database/sql"
	"sort"
	"strconv"
	"strings"
	"time"

	"aslam/internal/domain"
)

type leitor interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// regraSQL: os itens das notas que entram no faturamento a averbar
// (n = notas, i = itens). As categorias são números da regra, não do usuário.
func regraSQL() string {
	var cs []string
	for _, c := range Categorias {
		cs = append(cs, strconv.Itoa(c))
	}
	return "n.situacao = '" + SituacaoQueEntra + "' AND n.uf <> '" + UFForaDaAverbacao + "' AND i.categoria IN (" + strings.Join(cs, ",") + ")"
}

// fat: o faturamento a averbar de uma unidade num dia.
type fat struct {
	Valor float64
	Notas int
}

type diaKey struct{ unidade, data string }

// faturamentos: por unidade e dia de emissão, entre de e ate (aaaa-mm-dd).
func faturamentos(ctx context.Context, db leitor, de, ate string) (map[diaKey]fat, error) {
	rows, err := db.QueryContext(ctx, `SELECT n.unidade, n.emissao, SUM(i.valor), COUNT(DISTINCT n.id) FROM notas n JOIN itens i ON i.nota_id = n.id
		WHERE n.emissao BETWEEN ? AND ? AND `+regraSQL()+` GROUP BY n.unidade, n.emissao`, de, ate)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[diaKey]fat{}
	for rows.Next() {
		var k diaKey
		var f fat
		if err := rows.Scan(&k.unidade, &k.data, &f.Valor, &f.Notas); err != nil {
			return nil, err
		}
		f.Valor = arred(f.Valor)
		out[k] = f
	}
	return out, rows.Err()
}

// Ocorrencia: o que explica a diferença do dia (nota, valor, motivo).
type Ocorrencia struct {
	ID            int64
	Unidade, Data string // data: aaaa-mm-dd
	Mercado       string // MI, ME ou vazio
	Notas         string
	Valor         *float64
	Motivo        string
	DataAverbacao string // aaaa-mm-dd ou vazio
	AtualizadoEm  time.Time
	AtualizadoPor string
}

// CampoOcorrencia: um campo editável da ocorrência.
type CampoOcorrencia struct{ Chave, Rotulo string }

// CamposOcorrencia na ordem da tela.
var CamposOcorrencia = []CampoOcorrencia{
	{"mercado", "Mercado"}, {"notas", "Nota(s) fiscal(is)"}, {"valor", "Valor NF"}, {"motivo", "Motivo"}, {"data_averbacao", "Data de averbação"},
}

// Motivos sugeridos (os da planilha); o usuário pode escrever outro.
var Motivos = []string{"Notas de transferência", "Averbada em outro dia", "NF faturada em outro dia e averbada neste",
	"Nota não averbada, sem retorno", "Averbada indevidamente", "Casco averbado junto"}

// Texto: o valor do campo como a tela mostra e edita.
func (o *Ocorrencia) Texto(campo string) string {
	switch campo {
	case "mercado":
		return o.Mercado
	case "notas":
		return o.Notas
	case "valor":
		return FmtValor(o.Valor)
	case "motivo":
		return o.Motivo
	case "data_averbacao":
		if o.DataAverbacao == "" {
			return ""
		}
		return FmtData(o.DataAverbacao)
	}
	return ""
}

const colunasOcorrencia = "id, unidade, data, mercado, notas, valor, motivo, COALESCE(data_averbacao, ''), atualizado_em, atualizado_por"

func lerOcorrencias(ctx context.Context, db leitor, onde string, args ...any) ([]*Ocorrencia, error) {
	rows, err := db.QueryContext(ctx, "SELECT "+colunasOcorrencia+" FROM ocorrencias "+onde, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Ocorrencia
	for rows.Next() {
		o := &Ocorrencia{}
		var valor sql.NullFloat64
		var em string
		if err := rows.Scan(&o.ID, &o.Unidade, &o.Data, &o.Mercado, &o.Notas, &valor, &o.Motivo, &o.DataAverbacao, &em, &o.AtualizadoPor); err != nil {
			return nil, err
		}
		if valor.Valid {
			v := valor.Float64
			o.Valor = &v
		}
		o.AtualizadoEm, _ = domain.ParseDBTime(em)
		out = append(out, o)
	}
	return out, rows.Err()
}

// Ocorrencia pelo id.
func (b *Banco) Ocorrencia(ctx context.Context, id int64) (*Ocorrencia, error) {
	ocs, err := lerOcorrencias(ctx, b.r, "WHERE id = ?", id)
	if err != nil {
		return nil, err
	}
	if len(ocs) == 0 {
		return nil, ErrNaoEncontrada
	}
	return ocs[0], nil
}

// Dia: o faturamento de uma unidade num dia, conferido com o averbado.
type Dia struct {
	Unidade       Unidade
	Data          string // aaaa-mm-dd
	Faturamento   float64
	Notas         int // notas que entram no faturamento
	Averbado      *float64
	Casco         *float64 // informativo: não entra na conta
	Ocorrencias   []*Ocorrencia
	Status        Status
	AtualizadoEm  time.Time
	AtualizadoPor string
}

// Diferenca: averbado − faturamento (nil sem averbado lançado).
func (d *Dia) Diferenca() *float64 {
	if d.Averbado == nil {
		return nil
	}
	v := arred(*d.Averbado - d.Faturamento)
	return &v
}

// DiferencaTom: "zero", "falta" (averbado menor), "sobra" (maior) ou vazio.
func (d *Dia) DiferencaTom() string {
	dif := d.Diferenca()
	switch {
	case dif == nil:
		return ""
	case centavos(*dif) == 0:
		return "zero"
	case *dif < 0:
		return "falta"
	}
	return "sobra"
}

// Texto: o valor do campo como a tela mostra e edita.
func (d *Dia) Texto(campo string) string {
	switch campo {
	case "averbado":
		return FmtValor(d.Averbado)
	case "casco":
		return FmtValor(d.Casco)
	}
	return ""
}

// ValorOcorrencias: a soma dos valores das ocorrências do dia.
func (d *Dia) ValorOcorrencias() float64 {
	s := 0.0
	for _, o := range d.Ocorrencias {
		if o.Valor != nil {
			s += *o.Valor
		}
	}
	return arred(s)
}

// dias: os dias entre de e ate com faturamento, averbado ou ocorrência em
// alguma unidade, cada um com as três unidades (como na planilha). Com
// soUnidade/soData, só aquele dia daquela unidade.
func dias(ctx context.Context, db leitor, de, ate string, soUnidade, soData string) ([]*Dia, error) {
	fats, err := faturamentos(ctx, db, de, ate)
	if err != nil {
		return nil, err
	}
	type lanc struct {
		averbado, casco *float64
		em              time.Time
		por             string
	}
	lancs := map[diaKey]lanc{}
	rows, err := db.QueryContext(ctx, "SELECT unidade, data, averbado, casco, atualizado_em, atualizado_por FROM dias WHERE data BETWEEN ? AND ?", de, ate)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var k diaKey
		var av, ca sql.NullFloat64
		var em string
		var l lanc
		if err := rows.Scan(&k.unidade, &k.data, &av, &ca, &em, &l.por); err != nil {
			rows.Close()
			return nil, err
		}
		if av.Valid {
			v := av.Float64
			l.averbado = &v
		}
		if ca.Valid {
			v := ca.Float64
			l.casco = &v
		}
		l.em, _ = domain.ParseDBTime(em)
		lancs[k] = l
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	ocs, err := lerOcorrencias(ctx, db, "WHERE data BETWEEN ? AND ? ORDER BY id", de, ate)
	if err != nil {
		return nil, err
	}
	porDia := map[diaKey][]*Ocorrencia{}
	datas := map[string]bool{}
	for _, o := range ocs {
		k := diaKey{o.Unidade, o.Data}
		porDia[k] = append(porDia[k], o)
		datas[o.Data] = true
	}
	for k := range fats {
		datas[k.data] = true
	}
	for k := range lancs {
		datas[k.data] = true
	}
	var lista []string
	for d := range datas {
		lista = append(lista, d)
	}
	sort.Strings(lista)
	var out []*Dia
	for _, data := range lista {
		for _, u := range Unidades {
			if soUnidade != "" && (u.Key != soUnidade || data != soData) {
				continue
			}
			k := diaKey{u.Key, data}
			f, l := fats[k], lancs[k]
			d := &Dia{Unidade: u, Data: data, Faturamento: f.Valor, Notas: f.Notas, Averbado: l.averbado, Casco: l.casco,
				Ocorrencias: porDia[k], AtualizadoEm: l.em, AtualizadoPor: l.por}
			d.Status = StatusDoDia(d.Faturamento, d.Averbado, len(d.Ocorrencias))
			out = append(out, d)
		}
	}
	return out, nil
}

func competencia(ano, mes int) (de, ate string) {
	ini := time.Date(ano, time.Month(mes), 1, 0, 0, 0, 0, domain.Loc)
	return ini.Format("2006-01-02"), ini.AddDate(0, 1, -1).Format("2006-01-02")
}

// DiasDoMes: os dias da competência, com as três unidades em cada um.
func (b *Banco) DiasDoMes(ctx context.Context, ano, mes int) ([]*Dia, error) {
	de, ate := competencia(ano, mes)
	return dias(ctx, b.r, de, ate, "", "")
}

// Dia de uma unidade (mesmo sem nada lançado).
func (b *Banco) Dia(ctx context.Context, unidade, data string) (*Dia, error) {
	u, ok := UnidadePorKey(unidade)
	if !ok {
		return nil, erro("Unidade inválida.")
	}
	if _, ok := lerData(data); !ok {
		return nil, erro("Data inválida.")
	}
	ds, err := dias(ctx, b.r, data, data, unidade, data)
	if err != nil {
		return nil, err
	}
	if len(ds) == 0 {
		return &Dia{Unidade: u, Data: data, Status: SemMovimento}, nil
	}
	return ds[0], nil
}

// Mes: uma competência com notas ou lançamentos.
type Mes struct {
	Ano, Mes int
	Dias     int // dias com nota ou lançamento
}

// Meses: as competências, da mais antiga à mais nova.
func (b *Banco) Meses(ctx context.Context) ([]Mes, error) {
	rows, err := b.r.QueryContext(ctx, `SELECT substr(d, 1, 7), COUNT(DISTINCT d) FROM (
		SELECT emissao AS d FROM notas UNION ALL SELECT data FROM dias UNION ALL SELECT data FROM ocorrencias) GROUP BY 1 ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Mes
	for rows.Next() {
		var comp string
		var m Mes
		if err := rows.Scan(&comp, &m.Dias); err != nil {
			return nil, err
		}
		a, ms, ok := strings.Cut(comp, "-")
		if !ok {
			continue
		}
		m.Ano, _ = strconv.Atoi(a)
		m.Mes, _ = strconv.Atoi(ms)
		if m.Ano > 0 && m.Mes >= 1 && m.Mes <= 12 {
			out = append(out, m)
		}
	}
	return out, rows.Err()
}

// NotaDoDia: uma nota que entra no faturamento do dia.
type NotaDoDia struct {
	Serie, Numero, Destinatario, UF string
	Categorias                      string // "65, 67"
	Valor                           float64
}

// NotasDoDia: as notas do faturamento a averbar da unidade no dia.
func (b *Banco) NotasDoDia(ctx context.Context, unidade, data string) ([]NotaDoDia, error) {
	rows, err := b.r.QueryContext(ctx, `SELECT n.serie, n.numero, n.destinatario, n.uf, SUM(i.valor), GROUP_CONCAT(DISTINCT i.categoria)
		FROM notas n JOIN itens i ON i.nota_id = n.id WHERE n.unidade = ? AND n.emissao = ? AND `+regraSQL()+`
		GROUP BY n.id ORDER BY CAST(n.numero AS INTEGER), n.numero`, unidade, data)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NotaDoDia
	for rows.Next() {
		var n NotaDoDia
		var cats sql.NullString
		if err := rows.Scan(&n.Serie, &n.Numero, &n.Destinatario, &n.UF, &n.Valor, &cats); err != nil {
			return nil, err
		}
		n.Valor = arred(n.Valor)
		n.Categorias = strings.ReplaceAll(cats.String, ",", ", ")
		out = append(out, n)
	}
	return out, rows.Err()
}

// Importacao: a última importação do relatório.
type Importacao struct {
	Em               time.Time
	Usuario, Arquivo string
	De, Ate          string
}

// UltimaImportacao (nil se nunca houve).
func (b *Banco) UltimaImportacao(ctx context.Context) (*Importacao, error) {
	var im Importacao
	var em string
	var de, ate sql.NullString
	err := b.r.QueryRowContext(ctx, "SELECT em, usuario, arquivo, de, ate FROM importacoes ORDER BY id DESC LIMIT 1").Scan(&em, &im.Usuario, &im.Arquivo, &de, &ate)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	im.Em, _ = domain.ParseDBTime(em)
	im.De, im.Ate = de.String, ate.String
	return &im, nil
}

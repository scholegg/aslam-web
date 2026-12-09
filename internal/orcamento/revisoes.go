package orcamento

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"

	"aslam/internal/domain"
)

// Status de uma revisão.
const (
	Rascunho = "rascunho"
	Fechada  = "fechada"
)

// Revisao do orçamento.
type Revisao struct {
	ID           int64
	Ano          int
	Nome         string
	MesCorte     int // 1..MesCorte realizados; 0 = o ano todo calculado
	Status       string
	Observacao   string
	Origem       string
	Resultado    string // JSON congelado ao fechar
	Versao       int
	CriadaEm     string
	CriadaPor    string
	FechadaEm    string
	FechadaPor   string
	AtualizadaEm string
}

// Rotulo: "RV maio/2026".
func (r *Revisao) Rotulo() string { return r.Nome + "/" + strconv.Itoa(r.Ano) }

// Aberta: a revisão aceita alterações.
func (r *Revisao) Aberta() bool { return r.Status == Rascunho }

const colsRev = "id, ano, nome, mes_corte, status, observacao, origem, COALESCE(resultado, ''), versao, criada_em, criada_por, COALESCE(fechada_em, ''), fechada_por, atualizada_em"

type scanner interface{ Scan(dest ...any) error }

func lerRev(s scanner) (*Revisao, error) {
	r := &Revisao{}
	err := s.Scan(&r.ID, &r.Ano, &r.Nome, &r.MesCorte, &r.Status, &r.Observacao, &r.Origem, &r.Resultado, &r.Versao,
		&r.CriadaEm, &r.CriadaPor, &r.FechadaEm, &r.FechadaPor, &r.AtualizadaEm)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNaoEncontrada
	}
	return r, err
}

// Revisoes: todas, da mais nova para a mais antiga.
func (b *Banco) Revisoes(ctx context.Context) ([]*Revisao, error) {
	rows, err := b.r.QueryContext(ctx, "SELECT "+colsRev+" FROM revisoes ORDER BY ano DESC, id DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Revisao
	for rows.Next() {
		r, err := lerRev(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Revisao lê uma revisão.
func (b *Banco) Revisao(ctx context.Context, id int64) (*Revisao, error) {
	return lerRev(b.r.QueryRowContext(ctx, "SELECT "+colsRev+" FROM revisoes WHERE id = ?", id))
}

func (t *tx) revisao(id int64) (*Revisao, error) {
	return lerRev(t.QueryRowContext(t.ctx, "SELECT "+colsRev+" FROM revisoes WHERE id = ?", id))
}

// Dados: as premissas de uma revisão.
type Dados struct {
	V map[Chave]float64
	T map[Chave]string
}

// Val: o valor da célula (0 quando vazia).
func (d *Dados) Val(g, u, i string, m int) float64 { return d.V[Chave{g, u, i, m}] }

// Tem: a célula tem valor.
func (d *Dados) Tem(k Chave) bool { _, ok := d.V[k]; return ok }

// Param: o parâmetro da unidade (ou o geral).
func (d *Dados) Param(key, u string) float64 {
	if p, ok := ParamPorKey(key); ok && !p.PorUnidade {
		u = ""
	}
	return d.V[Chave{G: GPar, U: u, I: key}]
}

type consultor interface {
	QueryContext(ctx context.Context, q string, a ...any) (*sql.Rows, error)
}

func lerDados(ctx context.Context, db consultor, id int64) (*Dados, error) {
	d := &Dados{V: map[Chave]float64{}, T: map[Chave]string{}}
	rows, err := db.QueryContext(ctx, "SELECT grupo, unidade, item, mes, valor FROM valores WHERE revisao_id = ?", id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var k Chave
		var v float64
		if err := rows.Scan(&k.G, &k.U, &k.I, &k.M, &v); err != nil {
			rows.Close()
			return nil, err
		}
		d.V[k] = v
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = db.QueryContext(ctx, "SELECT grupo, unidade, item, texto FROM textos WHERE revisao_id = ?", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k Chave
		var s string
		if err := rows.Scan(&k.G, &k.U, &k.I, &s); err != nil {
			return nil, err
		}
		d.T[k] = s
	}
	return d, rows.Err()
}

// Dados lê as premissas da revisão.
func (b *Banco) Dados(ctx context.Context, id int64) (*Dados, error) { return lerDados(ctx, b.r, id) }

// NovaRevisao: o pedido de criação.
type NovaRevisao struct {
	Ano        int
	Nome       string
	MesCorte   int
	Observacao string
	Origem     int64 // copia as premissas desta revisão (0: em branco, com os padrões)
	// AnteriorDaOrigem: o orçamento anterior da nova passa a ser o
	// resultado da origem (o "orçamento antigo" da revisão).
	AnteriorDaOrigem bool
}

func validarCab(ano int, nome string, corte int) (string, error) {
	nome = strings.Join(strings.Fields(nome), " ")
	switch {
	case nome == "":
		return "", erro("Informe o nome da revisão (por exemplo, RV maio).")
	case len([]rune(nome)) > 60:
		return "", erro("O nome da revisão tem no máximo 60 caracteres.")
	case ano < 2000 || ano > 2100:
		return "", erro("Ano inválido.")
	case corte < 0 || corte > 11:
		return "", erro("Mês de corte inválido: escolha de nenhum (o ano todo calculado) a novembro.")
	}
	return nome, nil
}

func ehNomeRepetido(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE") && strings.Contains(err.Error(), "revisoes")
}

// Criar grava uma revisão nova (rascunho) e devolve o id.
func (b *Banco) Criar(ctx context.Context, autor Autor, n NovaRevisao) (int64, error) {
	nome, err := validarCab(n.Ano, n.Nome, n.MesCorte)
	if err != nil {
		return 0, err
	}
	var id int64
	err = b.escrever(ctx, autor, func(t *tx) error {
		var origem *Revisao
		if n.Origem > 0 {
			if origem, err = t.revisao(n.Origem); err != nil {
				return err
			}
		}
		agora := fmtHora(t.agora)
		rotuloOrigem := ""
		if origem != nil {
			rotuloOrigem = "copiada de " + origem.Rotulo()
		}
		res, err := t.ExecContext(t.ctx, `INSERT INTO revisoes (ano, nome, mes_corte, observacao, origem, criada_em, criada_por, atualizada_em)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, n.Ano, nome, n.MesCorte, strings.TrimSpace(n.Observacao), rotuloOrigem, agora, autor.Nome, agora)
		if ehNomeRepetido(err) {
			return erro("Já existe a revisão %s/%d.", nome, n.Ano)
		}
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		if origem == nil {
			for k, v := range Padroes() {
				if err := t.exec("INSERT INTO valores (revisao_id, grupo, unidade, item, mes, valor) VALUES (?, ?, ?, ?, ?, ?)", id, k.G, k.U, k.I, k.M, v); err != nil {
					return err
				}
			}
		} else {
			if err := t.exec(`INSERT INTO valores (revisao_id, grupo, unidade, item, mes, valor)
				SELECT ?, grupo, unidade, item, mes, valor FROM valores WHERE revisao_id = ?`, id, origem.ID); err != nil {
				return err
			}
			if err := t.exec(`INSERT INTO textos (revisao_id, grupo, unidade, item, texto)
				SELECT ?, grupo, unidade, item, texto FROM textos WHERE revisao_id = ?`, id, origem.ID); err != nil {
				return err
			}
			if n.AnteriorDaOrigem {
				d, err := lerDados(t.ctx, t, origem.ID)
				if err != nil {
					return err
				}
				r := Calcular(origem, d)
				AplicarCongelado(r, origem.Resultado)
				if err := t.exec("DELETE FROM valores WHERE revisao_id = ? AND grupo = ?", id, GAnt); err != nil {
					return err
				}
				for _, c := range Contas {
					for _, u := range Unidades {
						for m := 1; m <= 12; m++ {
							v := math.Round(r.Valor(c.Cod, u.Cod, m)*100) / 100
							if v == 0 {
								continue
							}
							if err := t.exec("INSERT INTO valores (revisao_id, grupo, unidade, item, mes, valor) VALUES (?, ?, ?, ?, ?, ?)", id, GAnt, u.Cod, c.Cod, m, v); err != nil {
								return err
							}
						}
					}
				}
			}
		}
		rev, err := t.revisao(id)
		if err != nil {
			return err
		}
		depois := "em branco, com os parâmetros padrão"
		if origem != nil {
			depois = rotuloOrigem
			if n.AnteriorDaOrigem {
				depois += "; orçamento anterior = resultado de " + origem.Rotulo()
			}
		}
		return t.hist(rev, "criar", "Revisão", "", depois)
	})
	return id, err
}

// conferirVersao: a revisão não mudou desde que a tela foi aberta.
func conferirVersao(r *Revisao, versao int) error {
	if versao > 0 && r.Versao != versao {
		return erro("A revisão foi alterada por outra pessoa enquanto você editava. Atualize a tela e tente de novo.")
	}
	return nil
}

// Editar muda nome, mês de corte e observação de uma revisão em rascunho.
func (b *Banco) Editar(ctx context.Context, autor Autor, id int64, versao int, nome string, corte int, obs string) error {
	return b.escrever(ctx, autor, func(t *tx) error {
		r, err := t.revisao(id)
		if err != nil {
			return err
		}
		if !r.Aberta() {
			return erro("A revisão %s está fechada. Reabra para alterar.", r.Rotulo())
		}
		if err := conferirVersao(r, versao); err != nil {
			return err
		}
		nome, err := validarCab(r.Ano, nome, corte)
		if err != nil {
			return err
		}
		obs = strings.TrimSpace(obs)
		err = t.exec("UPDATE revisoes SET nome = ?, mes_corte = ?, observacao = ?, versao = versao + 1, atualizada_em = ? WHERE id = ?",
			nome, corte, obs, fmtHora(t.agora), id)
		if ehNomeRepetido(err) {
			return erro("Já existe a revisão %s/%d.", nome, r.Ano)
		}
		if err != nil {
			return err
		}
		if nome != r.Nome {
			if err := t.hist(r, "editar", "Nome", r.Nome, nome); err != nil {
				return err
			}
		}
		if corte != r.MesCorte {
			if err := t.hist(r, "editar", "Mês de corte (realizado até)", NomeCorte(r.MesCorte), NomeCorte(corte)); err != nil {
				return err
			}
		}
		if obs != r.Observacao {
			return t.hist(r, "editar", "Observação", r.Observacao, obs)
		}
		return nil
	})
}

// NomeCorte: "abril" ou "nenhum".
func NomeCorte(m int) string {
	if m < 1 || m > 12 {
		return "nenhum (o ano todo calculado)"
	}
	return NomeMes(m)
}

// NomeMes: "maio"; MesCurto: "mai" (os de domain vêm em caixa-alta).
func NomeMes(m int) string {
	if m < 1 || m > 12 {
		return ""
	}
	return strings.ToLower(domain.MonthName(m))
}

func MesCurto(m int) string {
	if m < 1 || m > 12 {
		return ""
	}
	return strings.ToLower(domain.MonthsShortPtBR[m-1])
}

// FecharRevisao congela o resultado e trava as premissas.
func (b *Banco) FecharRevisao(ctx context.Context, autor Autor, id int64, versao int) error {
	return b.escrever(ctx, autor, func(t *tx) error {
		r, err := t.revisao(id)
		if err != nil {
			return err
		}
		if !r.Aberta() {
			return erro("A revisão %s já está fechada.", r.Rotulo())
		}
		if err := conferirVersao(r, versao); err != nil {
			return err
		}
		d, err := lerDados(t.ctx, t, id)
		if err != nil {
			return err
		}
		res := Calcular(r, d)
		js, err := json.Marshal(res.Congelar())
		if err != nil {
			return err
		}
		agora := fmtHora(t.agora)
		if err := t.exec("UPDATE revisoes SET status = ?, resultado = ?, fechada_em = ?, fechada_por = ?, versao = versao + 1, atualizada_em = ? WHERE id = ?",
			Fechada, string(js), agora, autor.Nome, agora, id); err != nil {
			return err
		}
		return t.hist(r, "fechar", "Revisão", "rascunho", "fechada; total "+domain.FmtCurrency(res.TotalGeral(1, 12)))
	})
}

// Reabrir volta a revisão para rascunho (descarta os valores congelados).
func (b *Banco) Reabrir(ctx context.Context, autor Autor, id int64, versao int) error {
	return b.escrever(ctx, autor, func(t *tx) error {
		r, err := t.revisao(id)
		if err != nil {
			return err
		}
		if r.Aberta() {
			return erro("A revisão %s já está em rascunho.", r.Rotulo())
		}
		if err := conferirVersao(r, versao); err != nil {
			return err
		}
		if err := t.exec("UPDATE revisoes SET status = ?, resultado = NULL, fechada_em = NULL, fechada_por = '', versao = versao + 1, atualizada_em = ? WHERE id = ?",
			Rascunho, fmtHora(t.agora), id); err != nil {
			return err
		}
		return t.hist(r, "reabrir", "Revisão", "fechada em "+r.FechadaEm+" por "+r.FechadaPor, "rascunho")
	})
}

// Excluir apaga uma revisão em rascunho (o histórico fica, com o nome).
func (b *Banco) Excluir(ctx context.Context, autor Autor, id int64, versao int) error {
	return b.escrever(ctx, autor, func(t *tx) error {
		r, err := t.revisao(id)
		if err != nil {
			return err
		}
		if !r.Aberta() {
			return erro("A revisão %s está fechada e não pode ser excluída. Reabra antes, se for o caso.", r.Rotulo())
		}
		if err := conferirVersao(r, versao); err != nil {
			return err
		}
		if err := t.hist(r, "excluir", "Revisão", r.Rotulo(), ""); err != nil {
			return err
		}
		return t.exec("DELETE FROM revisoes WHERE id = ?", id)
	})
}

// Alteracao: uma célula alterada na tela (ou na importação).
type Alteracao struct {
	G     string `json:"g"`
	U     string `json:"u"`
	I     string `json:"i"`
	M     int    `json:"m"`
	Texto bool   `json:"t,omitempty"` // célula de texto
	Valor string `json:"v"`           // o que foi digitado ("" apaga)
	Orig  string `json:"o"`           // o que a tela mostrava
	// SemConferir: a importação não confere o valor anterior.
	SemConferir bool `json:"-"`
}

func (a Alteracao) chave() Chave { return Chave{a.G, a.U, a.I, a.M} }

// ErroCelula: problema numa alteração (índice na lista enviada).
type ErroCelula struct {
	N   int    `json:"n"`
	Msg string `json:"msg"`
}

// FmtEntrada: o valor como a célula mostra para editar: sem perder casas
// (até 6) e com milhar.
func FmtEntrada(v float64) string {
	for d := 0; d <= 6; d++ {
		p := math.Pow(10, float64(d))
		if math.Abs(math.Round(v*p)/p-v) <= 1e-9*math.Max(1, math.Abs(v)) {
			return domain.FormatNumberBR(v, d)
		}
	}
	return domain.FormatNumberBR(v, 6)
}

// LerNumero: o número digitado em pt-BR ("1.234,56", "8,6", "27.500",
// "0,05%"); ok=false quando vazio ou inválido.
func LerNumero(s string) (float64, bool) {
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "%"))
	if s == "" {
		return 0, false
	}
	return domain.ParseDecimalInput(s)
}

func iguais(a, b float64) bool { return math.Abs(a-b) <= 1e-6*math.Max(1, math.Abs(b)) }

// Gravar aplica as alterações numa revisão em rascunho, todas ou nenhuma:
// com algum erro, nada é gravado e os erros voltam por alteração.
func (b *Banco) Gravar(ctx context.Context, autor Autor, id int64, alts []Alteracao, acao string) (int, []ErroCelula, error) {
	var erros []ErroCelula
	n := 0
	err := b.escrever(ctx, autor, func(t *tx) error {
		r, err := t.revisao(id)
		if err != nil {
			return err
		}
		if !r.Aberta() {
			return erro("A revisão %s está fechada. Reabra para alterar.", r.Rotulo())
		}
		d, err := lerDados(t.ctx, t, id)
		if err != nil {
			return err
		}
		vistos := map[Chave]bool{}
		type mud struct {
			a          Alteracao
			k          Chave
			antes      string
			novo       float64
			tem, texto bool
		}
		var muds []mud
		for i, a := range alts {
			k := a.chave()
			if vistos[k] {
				erros = append(erros, ErroCelula{i, "Célula repetida na mesma gravação."})
				continue
			}
			vistos[k] = true
			if a.Texto {
				if !TextoValido(k) {
					erros = append(erros, ErroCelula{i, "Célula inexistente."})
					continue
				}
				novo := strings.TrimSpace(a.Valor)
				if len([]rune(novo)) > 80 {
					erros = append(erros, ErroCelula{i, "Texto com mais de 80 caracteres."})
					continue
				}
				atual := d.T[k]
				if !a.SemConferir && strings.TrimSpace(a.Orig) != atual {
					erros = append(erros, ErroCelula{i, "Alterada por outra pessoa enquanto você editava (agora: " + orVazio(atual) + ")."})
					continue
				}
				if novo != atual {
					muds = append(muds, mud{a: a, k: k, antes: atual, tem: novo != "", texto: true})
				}
				continue
			}
			if !ChaveValida(k) {
				erros = append(erros, ErroCelula{i, "Célula inexistente."})
				continue
			}
			atual, tinha := d.V[k]
			if !a.SemConferir {
				o, temOrig := LerNumero(a.Orig)
				if temOrig != tinha || (tinha && !iguais(o, atual)) {
					erros = append(erros, ErroCelula{i, "Alterada por outra pessoa enquanto você editava (agora: " + orVazio(fmtSe(atual, tinha)) + ")."})
					continue
				}
			}
			v, tem := LerNumero(a.Valor)
			if !tem && strings.TrimSpace(a.Valor) != "" {
				erros = append(erros, ErroCelula{i, "Número inválido: " + a.Valor + "."})
				continue
			}
			if tem && math.Abs(v) > 1e13 {
				erros = append(erros, ErroCelula{i, "Número grande demais."})
				continue
			}
			if tem && v < 0 && !aceitaNegativo(k) {
				erros = append(erros, ErroCelula{i, "Este campo não aceita valor negativo."})
				continue
			}
			if k.G == GVerba && strings.HasSuffix(k.I, "|entra") && tem && v != 0 && v != 1 {
				erros = append(erros, ErroCelula{i, "Entra no total: 1 (sim) ou 0 (não)."})
				continue
			}
			if tem == tinha && (!tem || iguais(v, atual)) {
				continue
			}
			muds = append(muds, mud{a: a, k: k, antes: fmtSe(atual, tinha), novo: v, tem: tem})
		}
		if len(erros) > 0 {
			return errCelulas
		}
		for _, m := range muds {
			k := m.k
			var depois string
			switch {
			case m.texto && m.tem:
				depois = strings.TrimSpace(m.a.Valor)
				err = t.exec(`INSERT INTO textos (revisao_id, grupo, unidade, item, texto) VALUES (?, ?, ?, ?, ?)
					ON CONFLICT (revisao_id, grupo, unidade, item) DO UPDATE SET texto = excluded.texto`, id, k.G, k.U, k.I, depois)
			case m.texto:
				err = t.exec("DELETE FROM textos WHERE revisao_id = ? AND grupo = ? AND unidade = ? AND item = ?", id, k.G, k.U, k.I)
			case m.tem:
				depois = FmtEntrada(m.novo)
				err = t.exec(`INSERT INTO valores (revisao_id, grupo, unidade, item, mes, valor) VALUES (?, ?, ?, ?, ?, ?)
					ON CONFLICT (revisao_id, grupo, unidade, item, mes) DO UPDATE SET valor = excluded.valor`, id, k.G, k.U, k.I, k.M, m.novo)
			default:
				err = t.exec("DELETE FROM valores WHERE revisao_id = ? AND grupo = ? AND unidade = ? AND item = ? AND mes = ?", id, k.G, k.U, k.I, k.M)
			}
			if err != nil {
				return err
			}
			if err := t.hist(r, acao, Descrever(k), m.antes, depois); err != nil {
				return err
			}
			n++
		}
		if n > 0 {
			return t.exec("UPDATE revisoes SET versao = versao + 1, atualizada_em = ? WHERE id = ?", fmtHora(t.agora), id)
		}
		return nil
	})
	if errors.Is(err, errCelulas) {
		return 0, erros, nil
	}
	return n, nil, err
}

var errCelulas = errors.New("erros nas células")

// aceitaNegativo: só o reajuste de tarifa pode ser negativo.
func aceitaNegativo(k Chave) bool { return k.G == GTar && strings.HasSuffix(k.I, "_reaj") }

func fmtSe(v float64, tem bool) string {
	if !tem {
		return ""
	}
	return FmtEntrada(v)
}

func orVazio(s string) string {
	if s == "" {
		return "vazia"
	}
	return s
}

// EntradaHist: uma linha do histórico.
type EntradaHist struct {
	Em, Usuario, Acao, Onde, Antes, Depois, Revisao string
}

// Historico: as últimas alterações da revisão (as mais novas primeiro).
func (b *Banco) Historico(ctx context.Context, id int64, limite int) ([]EntradaHist, int, error) {
	var total int
	if err := b.r.QueryRowContext(ctx, "SELECT COUNT(*) FROM historico WHERE revisao_id = ?", id).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := b.r.QueryContext(ctx, "SELECT em, usuario, acao, onde, antes, depois, revisao FROM historico WHERE revisao_id = ? ORDER BY id DESC LIMIT ?", id, limite)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []EntradaHist
	for rows.Next() {
		var e EntradaHist
		if err := rows.Scan(&e.Em, &e.Usuario, &e.Acao, &e.Onde, &e.Antes, &e.Depois, &e.Revisao); err != nil {
			return nil, 0, err
		}
		out = append(out, e)
	}
	return out, total, rows.Err()
}

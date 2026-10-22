package escoltas

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"

	"aslam/internal/domain"
)

// AbaRel: o que foi lido de uma aba.
type AbaRel struct {
	Nome   string
	Mes    int
	Linhas int
}

// Relatorio da importação da planilha de escoltas.
type Relatorio struct {
	Arquivo   string
	Ano       int
	Simulacao bool
	Abas      []AbaRel
	Ignoradas []string // abas que não são de mês
	Repetidos []int64  // nº SLC em mais de uma linha
	Total     int
	PorSit    map[Situacao]int
}

var errSimulacao = errors.New("simulação")

var anoRe = regexp.MustCompile(`20\d\d`)
var progressoRe = regexp.MustCompile(`^(\d+)\s*[°ºo]?\s*/\s*(\d+)$`)
var digitosRe = regexp.MustCompile(`\d+`)

// Importar lê a planilha de escoltas (uma aba por mês, JANEIRO..DEZEMBRO,
// com o cabeçalho DATA DE SOLICITAÇÃO, MOTORISTA, PLACAS, CLIENTE, PONTO DE
// ENCONTRO, Nº SLC, UNIDADE, DATA DE AGENDAMENTO, HORA, QUANT. ENTREGA,
// VALOR DA OPERAÇÃO e, quando houver, DATA FINALIZAÇÃO e QTD. ACL).
//
// A situação vem do que a planilha escreve no valor: número, "VAZIO" ou
// data de finalização = Finalizada; "CHEGANDO" = Em trânsito (sem motorista,
// placas e cliente = Reservada); "FAZENDO ENTREGA" = No cliente, com o
// progresso "01°/05" da coluna de finalização; "CANCELAD..." = Cancelada,
// com o motivo da coluna ao lado. As linhas de totais são ignoradas.
//
// ano 0 = o ano do nome do arquivo (ou o atual). Com o banco já preenchido,
// só substituindo tudo.
func Importar(ctx context.Context, b *Banco, autor Autor, r io.Reader, nome string, ano int, simular, substituir bool) (*Relatorio, error) {
	f, err := excelize.OpenReader(r)
	if err != nil {
		return nil, fmt.Errorf("não foi possível abrir a planilha: %w", err)
	}
	defer f.Close()
	if ano == 0 {
		if m := anoRe.FindString(nome); m != "" {
			ano, _ = strconv.Atoi(m)
		} else {
			ano = domain.Now().Year()
		}
	}
	rel := &Relatorio{Arquivo: nome, Ano: ano, Simulacao: simular, PorSit: map[Situacao]int{}}
	var todas []*Escolta
	for _, aba := range f.GetSheetList() {
		mes := domain.MonthFromName(aba)
		if mes == 0 {
			rel.Ignoradas = append(rel.Ignoradas, aba)
			continue
		}
		linhas, err := f.GetRows(aba, excelize.Options{RawCellValue: true})
		if err != nil {
			return nil, fmt.Errorf("aba %s: %w", aba, err)
		}
		es := lerAba(linhas, ano, mes)
		rel.Abas = append(rel.Abas, AbaRel{Nome: aba, Mes: mes, Linhas: len(es)})
		todas = append(todas, es...)
	}
	if len(rel.Abas) == 0 {
		return nil, erro("Nenhuma aba com nome de mês (JANEIRO..DEZEMBRO) na planilha.")
	}
	vistos := map[int64]int{}
	for _, e := range todas {
		rel.Total++
		rel.PorSit[e.Situacao]++
		if e.SLC != nil {
			vistos[*e.SLC]++
		}
	}
	for slc, n := range vistos {
		if n > 1 {
			rel.Repetidos = append(rel.Repetidos, slc)
		}
	}
	sort.Slice(rel.Repetidos, func(i, j int) bool { return rel.Repetidos[i] < rel.Repetidos[j] })

	err = b.Escrever(ctx, autor, func(tx *Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM escoltas").Scan(&n); err != nil {
			return err
		}
		if n > 0 && !substituir {
			return erro("O banco já tem %d escolta(s). Para trocar tudo pelo conteúdo da planilha, importe substituindo.", n)
		}
		if n > 0 {
			if _, err := tx.ExecContext(ctx, "DELETE FROM escoltas"); err != nil {
				return err
			}
		}
		for _, e := range todas {
			if err := tx.inserir(e); err != nil {
				return err
			}
		}
		if err := tx.Historico(nil, "importar", fmt.Sprintf("%d escolta(s)", n), fmt.Sprintf("%d escolta(s) de %s", rel.Total, nome)); err != nil {
			return err
		}
		if simular {
			return errSimulacao
		}
		return nil
	})
	if err != nil && !errors.Is(err, errSimulacao) {
		return nil, err
	}
	return rel, nil
}

// colunasDaAba: a posição de cada coluna pelo nome do cabeçalho.
type colunasDaAba struct{ sol, mot, placas, cliente, ponto, slc, unidade, ag, hora, qtd, valor, fim, acl int }

func acharCabecalho(linhas [][]string) (int, colunasDaAba, bool) {
	for i := 0; i < len(linhas) && i < 15; i++ {
		c := colunasDaAba{-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1}
		for j, v := range linhas[i] {
			k := chave(v)
			switch {
			case strings.Contains(k, "SOLICITA"):
				c.sol = j
			case strings.Contains(k, "MOTORISTA"):
				c.mot = j
			case strings.Contains(k, "PLACA"):
				c.placas = j
			case strings.Contains(k, "CLIENTE"):
				c.cliente = j
			case strings.Contains(k, "PONTO"):
				c.ponto = j
			case strings.Contains(k, "SLC"):
				c.slc = j
			case strings.Contains(k, "UNIDADE"):
				c.unidade = j
			case strings.Contains(k, "AGENDAMENTO"):
				c.ag = j
			case k == "HORA":
				c.hora = j
			case strings.Contains(k, "QUANT") && strings.Contains(k, "ENTREGA"):
				c.qtd = j
			case strings.Contains(k, "VALOR"):
				c.valor = j
			case strings.Contains(k, "FINALIZA"):
				c.fim = j
			case strings.Contains(k, "ACL"):
				c.acl = j
			}
		}
		if c.mot >= 0 && c.slc >= 0 && c.cliente >= 0 {
			// Abas antigas usam a coluna depois do valor sem cabeçalho (o
			// motivo do cancelamento): é a mesma da data de finalização.
			if c.fim < 0 && c.valor >= 0 {
				c.fim = c.valor + 1
			}
			return i, c, true
		}
	}
	return 0, colunasDaAba{}, false
}

func lerAba(linhas [][]string, ano, mes int) []*Escolta {
	cab, c, ok := acharCabecalho(linhas)
	if !ok {
		return nil
	}
	cel := func(l []string, j int) string {
		if j < 0 || j >= len(l) {
			return ""
		}
		return limpar(l[j])
	}
	comp := time.Date(ano, time.Month(mes), 1, 0, 0, 0, 0, domain.Loc)
	inicioMes := time.Date(domain.Now().Year(), domain.Now().Month(), 1, 0, 0, 0, 0, domain.Loc)
	var out []*Escolta
	for _, l := range linhas[cab+1:] {
		slcTxt, mot, cliente, placas := cel(l, c.slc), cel(l, c.mot), cel(l, c.cliente), cel(l, c.placas)
		if slcTxt == "" && mot == "" && cliente == "" {
			continue // linha vazia ou de totais
		}
		e := &Escolta{Ano: ano, Mes: mes, Motorista: strings.ToUpper(mot), Cliente: cliente, Placas: strings.ToUpper(strings.ReplaceAll(placas, " ", "")),
			PontoEncontro: cel(l, c.ponto), Unidade: NormalizarUnidade(cel(l, c.unidade))}
		if n, ok := inteiro(slcTxt); ok {
			e.SLC = &n
		}
		e.DataSolicitacao = dataCelula(cel(l, c.sol))
		e.DataAgendamento = dataCelula(cel(l, c.ag))
		e.Hora = horaCelula(cel(l, c.hora))
		if m := digitosRe.FindString(cel(l, c.qtd)); m != "" {
			if n, ok := inteiro(m); ok {
				e.QtdEntregas = &n
			}
		}
		if n, ok := inteiro(cel(l, c.acl)); ok {
			e.QtdACL = &n
		}
		// Coluna de finalização: data, progresso "01°/05" ou motivo.
		fim := cel(l, c.fim)
		progresso := false
		if t := dataCelula(fim); t != nil {
			e.DataFinalizacao = t
		} else if m := progressoRe.FindStringSubmatch(fim); m != nil {
			feitas, _ := inteiro(m[1])
			total, _ := inteiro(m[2])
			e.EntregasFeitas = &feitas
			if e.QtdEntregas == nil {
				e.QtdEntregas = &total
			}
			progresso = true
		} else if fim != "" {
			e.Observacao = fim
		}
		// Valor: número ou a situação escrita no lugar.
		valor := cel(l, c.valor)
		v, numero := numeroCelula(valor)
		k := chave(valor)
		switch {
		case numero:
			e.Valor = &v
			e.Situacao = Finalizada
		case strings.Contains(k, "CANCELAD"):
			e.Situacao = Cancelada
		case k == "VAZIO":
			e.Situacao = Finalizada
		case k == "FAZENDO ENTREGA" || progresso:
			e.Situacao = NoCliente
		case k == "CHEGANDO":
			e.Situacao = EmTransito
		case e.DataFinalizacao != nil || (k == "" && comp.Before(inicioMes)):
			e.Situacao = Finalizada
		default:
			e.Situacao = EmTransito
		}
		if !numero && k != "" && k != "VAZIO" && k != "CHEGANDO" && k != "FAZENDO ENTREGA" && !strings.Contains(k, "CANCELAD") {
			e.Observacao = strings.TrimSpace(strings.Join([]string{valor, e.Observacao}, " "))
		}
		if e.Situacao == EmTransito && cliente == "" && placas == "" && e.DataAgendamento == nil {
			e.Situacao = Reservada
		}
		out = append(out, e)
	}
	return out
}

func inteiro(s string) (int64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil && f >= 0 && f < 1e9 && f == math.Trunc(f) {
		return int64(f), true
	}
	return 0, false
}

// numeroCelula: o valor numérico da célula (bruto da planilha).
func numeroCelula(s string) (float64, bool) {
	if s == "" {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
		return 0, false
	}
	return math.Round(f*100) / 100, true
}

// dataCelula: serial do Excel (bruto) ou texto dd/mm/aaaa.
func dataCelula(s string) *time.Time {
	if s == "" {
		return nil
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		if f < 30000 || f > 80000 { // fora de 1982..2119: não é data
			return nil
		}
		t := domain.FromExcelSerial(f)
		d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, domain.Loc)
		return &d
	}
	if t, ok := lerData(s); ok {
		return &t
	}
	return nil
}

// horaCelula: fração do dia do Excel (bruto, com ou sem data) ou hh:mm.
func horaCelula(s string) string {
	if s == "" {
		return ""
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		_, frac := math.Modf(f)
		min := int(math.Round(frac * 24 * 60))
		if min >= 24*60 {
			min = 0
		}
		return pad2(min/60) + ":" + pad2(min%60)
	}
	if h, ok := lerHora(s); ok {
		return h
	}
	return ""
}

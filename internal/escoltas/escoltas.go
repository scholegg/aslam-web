package escoltas

import (
	"strconv"
	"strings"
	"time"

	"aslam/internal/domain"
)

// Situacao: onde a escolta está. O caminho é Em trânsito → No cliente ⇄ No
// estacionamento (entre uma entrega e outra) → Finalizada; Reservada é o
// nº SLC guardado ainda sem dados e Cancelada sai do caminho.
type Situacao string

const (
	Reservada      Situacao = "reservada"
	EmTransito     Situacao = "em_transito"
	NoCliente      Situacao = "no_cliente"
	Estacionamento Situacao = "estacionamento"
	Finalizada     Situacao = "finalizada"
	Cancelada      Situacao = "cancelada"
)

// Situacoes na ordem dos indicadores e do seletor.
var Situacoes = []Situacao{EmTransito, NoCliente, Estacionamento, Finalizada, Reservada, Cancelada}

// Nome da situação nas telas.
func (s Situacao) Nome() string {
	switch s {
	case Reservada:
		return "Reservada"
	case EmTransito:
		return "Em trânsito"
	case NoCliente:
		return "No cliente"
	case Estacionamento:
		return "No estacionamento"
	case Finalizada:
		return "Finalizada"
	case Cancelada:
		return "Cancelada"
	}
	return string(s)
}

// Tom: a cor da situação (classes tone-* do Aslam).
func (s Situacao) Tom() string {
	switch s {
	case EmTransito:
		return "info"
	case NoCliente:
		return "blue"
	case Estacionamento:
		return "warn"
	case Finalizada:
		return "pos"
	case Cancelada:
		return "crit"
	}
	return "muted"
}

// Valida: a situação existe.
func (s Situacao) Valida() bool {
	for _, x := range Situacoes {
		if x == s {
			return true
		}
	}
	return false
}

// Escolta: uma escolta solicitada (uma linha da planilha).
type Escolta struct {
	ID              int64
	Ano, Mes        int
	SLC             *int64
	Situacao        Situacao
	Viagem          string // AE da viagem no painel
	DataSolicitacao *time.Time
	Motorista       string
	Placas          string
	Cliente         string
	PontoEncontro   string
	Unidade         string
	DataAgendamento *time.Time
	Hora            string
	QtdEntregas     *int64
	EntregasFeitas  *int64
	Valor           *float64
	DataFinalizacao *time.Time
	QtdACL          *int64
	Observacao      string
	Versao          int64
	AtualizadoEm    time.Time
	AtualizadoPor   string
}

// Campo editável na linha da tela.
type Campo struct {
	Chave, Coluna, Rotulo, Tipo string // tipo: texto, data, hora, inteiro, dinheiro
	Max                         int    // tamanho máximo do texto
}

// Campos na ordem da tabela (a situação tem seletor próprio).
var Campos = []Campo{
	{"slc", "slc", "Nº SLC", "inteiro", 0},
	{"viagem", "viagem", "Viagem (AE)", "texto", 40},
	{"data_solicitacao", "data_solicitacao", "Data de solicitação", "data", 0},
	{"motorista", "motorista", "Motorista", "texto", 120},
	{"placas", "placas", "Placas", "texto", 60},
	{"cliente", "cliente", "Cliente", "texto", 200},
	{"ponto_encontro", "ponto_encontro", "Ponto de encontro", "texto", 120},
	{"unidade", "unidade", "Unidade", "texto", 80},
	{"data_agendamento", "data_agendamento", "Data de agendamento", "data", 0},
	{"hora", "hora", "Hora", "hora", 0},
	{"qtd_entregas", "qtd_entregas", "Quant. entregas", "inteiro", 0},
	{"valor", "valor", "Valor da operação", "dinheiro", 0},
	{"data_finalizacao", "data_finalizacao", "Data de finalização", "data", 0},
	{"qtd_acl", "qtd_acl", "Qtd. ACL", "inteiro", 0},
	{"observacao", "observacao", "Observação", "texto", 500},
}

// CampoPorChave devolve o campo (ok=false se não existe).
func CampoPorChave(k string) (Campo, bool) {
	for _, c := range Campos {
		if c.Chave == k {
			return c, true
		}
	}
	return Campo{}, false
}

// Unidades: as unidades de origem das escoltas (nome oficial).
var Unidades = []string{"Matupá - MT", "Sinop - MT", "Nova Canaã do Norte - MT", "Ji-Paraná - RO"}

// NormalizarUnidade: "SINOP/MT", "sinop", "JI-PARANÁ" no nome oficial; o
// que não for nenhuma das unidades fica como digitado.
func NormalizarUnidade(s string) string {
	s = limpar(s)
	k := chave(s)
	switch {
	case k == "":
		return ""
	case strings.Contains(k, "SINOP"):
		return "Sinop - MT"
	case strings.Contains(k, "MATUPA"):
		return "Matupá - MT"
	case strings.Contains(k, "NOVA CANAA"):
		return "Nova Canaã do Norte - MT"
	case strings.Contains(k, "JI-PARANA"), strings.Contains(k, "JI PARANA"), strings.Contains(k, "JIPARANA"):
		return "Ji-Paraná - RO"
	}
	return s
}

// limpar: sem tabulações e espaços repetidos.
func limpar(s string) string { return strings.Join(strings.Fields(s), " ") }

// chave: maiúsculas e sem acento (comparações).
func chave(s string) string {
	return strings.ToUpper(strings.NewReplacer("á", "a", "à", "a", "â", "a", "ã", "a", "Á", "A", "À", "A", "Â", "A", "Ã", "A",
		"é", "e", "ê", "e", "É", "E", "Ê", "E", "í", "i", "Í", "I", "ó", "o", "ô", "o", "õ", "o", "Ó", "O", "Ô", "O", "Õ", "O",
		"ú", "u", "Ú", "U", "ç", "c", "Ç", "C").Replace(limpar(s)))
}

// Texto: o valor do campo como a tela mostra e edita.
func (e *Escolta) Texto(chave string) string {
	switch chave {
	case "slc":
		return fmtInt(e.SLC)
	case "viagem":
		return e.Viagem
	case "data_solicitacao":
		return fmtData(e.DataSolicitacao)
	case "motorista":
		return e.Motorista
	case "placas":
		return e.Placas
	case "cliente":
		return e.Cliente
	case "ponto_encontro":
		return e.PontoEncontro
	case "unidade":
		return e.Unidade
	case "data_agendamento":
		return fmtData(e.DataAgendamento)
	case "hora":
		return e.Hora
	case "qtd_entregas":
		return fmtInt(e.QtdEntregas)
	case "valor":
		if e.Valor == nil {
			return ""
		}
		return domain.FormatNumberBR(*e.Valor, 2)
	case "data_finalizacao":
		return fmtData(e.DataFinalizacao)
	case "qtd_acl":
		return fmtInt(e.QtdACL)
	case "observacao":
		return e.Observacao
	case "situacao":
		return string(e.Situacao)
	}
	return ""
}

// ValorDoCampo: o texto digitado convertido para o banco (nil = vazio).
func ValorDoCampo(c Campo, s string) (any, error) {
	s = limpar(s)
	if s == "" {
		return nil, nil
	}
	switch c.Tipo {
	case "inteiro":
		n, err := strconv.ParseInt(strings.ReplaceAll(s, ".", ""), 10, 64)
		if err != nil || n < 0 || n > 1e9 {
			return nil, erro("%s: digite um número inteiro.", c.Rotulo)
		}
		return n, nil
	case "dinheiro":
		v, st := domain.NormalizeCurrencyInput(s)
		if st != domain.CurrencyOK {
			return nil, erro("%s: digite um valor em reais (ex.: 1.234,56).", c.Rotulo)
		}
		return v, nil
	case "data":
		t, ok := lerData(s)
		if !ok {
			return nil, erro("%s: digite a data como dd/mm/aaaa.", c.Rotulo)
		}
		return t.Format("2006-01-02"), nil
	case "hora":
		h, ok := lerHora(s)
		if !ok {
			return nil, erro("%s: digite a hora como hh:mm.", c.Rotulo)
		}
		return h, nil
	}
	if c.Chave == "placas" {
		s = strings.ToUpper(strings.ReplaceAll(s, " ", ""))
	}
	if c.Chave == "viagem" {
		s = domain.AeKey(s)
	}
	if c.Chave == "unidade" {
		s = NormalizarUnidade(s)
	}
	if c.Max > 0 && len([]rune(s)) > c.Max {
		return nil, erro("%s: no máximo %d caracteres.", c.Rotulo, c.Max)
	}
	return s, nil
}

// lerData: dd/mm/aaaa, dd/mm/aa ou aaaa-mm-dd.
func lerData(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, f := range []string{"02/01/2006", "2/1/2006", "02/01/06", "2/1/06", "2006-01-02"} {
		if t, err := time.ParseInLocation(f, s, domain.Loc); err == nil && t.Year() >= 2000 && t.Year() <= 2100 {
			return t, true
		}
	}
	return time.Time{}, false
}

// lerHora: hh:mm ou hhmm.
func lerHora(s string) (string, bool) {
	s = strings.ReplaceAll(strings.TrimSpace(strings.ToLower(s)), "h", ":")
	s = strings.TrimSuffix(s, ":")
	if !strings.Contains(s, ":") && len(s) == 4 {
		s = s[:2] + ":" + s[2:]
	}
	p := strings.SplitN(s, ":", 2)
	if len(p) != 2 {
		return "", false
	}
	h, e1 := strconv.Atoi(p[0])
	m, e2 := strconv.Atoi(p[1])
	if e1 != nil || e2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return "", false
	}
	return pad2(h) + ":" + pad2(m), true
}

func pad2(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

func fmtInt(n *int64) string {
	if n == nil {
		return ""
	}
	return strconv.FormatInt(*n, 10)
}

func fmtData(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format("02/01/2006")
}

// Busca: o texto em que a busca da tela procura.
func (e *Escolta) Busca() string {
	return chave(strings.Join([]string{fmtInt(e.SLC), e.Viagem, e.Motorista, e.Placas, e.Cliente, e.Unidade, e.PontoEncontro,
		e.Observacao, e.Situacao.Nome()}, " | "))
}

// ChaveBusca: o termo da busca no mesmo formato de Busca.
func ChaveBusca(s string) string { return chave(s) }

// Competencia: "OUTUBRO/2026".
func (e *Escolta) Competencia() string {
	return strings.ToUpper(domain.MonthName(e.Mes)) + "/" + strconv.Itoa(e.Ano)
}

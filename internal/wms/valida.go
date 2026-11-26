package wms

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"aslam/internal/domain"
)

// Erro é uma recusa com mensagem pronta para o operador.
type Erro struct{ Msg string }

func (e *Erro) Error() string { return e.Msg }

// Errof cria um Erro formatado.
func Errof(format string, a ...any) error { return &Erro{Msg: fmt.Sprintf(format, a...)} }

// EhErroUsuario: o erro tem mensagem para a tela.
func EhErroUsuario(err error) bool {
	var e *Erro
	return errors.As(err, &e)
}

// DataMinima: a validação de data da planilha (>= 01/01/2024).
var DataMinima = time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)

// Placa antiga (ABC1234) ou Mercosul (ABC1D23): 7 caracteres.
var rePlaca = regexp.MustCompile(`^[A-Z]{3}[0-9][A-Z0-9][0-9]{2}$`)

const maxTexto = 120

// maxObservacao: tamanho das observações (texto livre).
const maxObservacao = 500

// maxClientes: tamanho do campo Cliente (um ou mais clientes).
const maxClientes = 300

// maxVolume: teto do peso pedido e do peso máximo, em kg (acima disso é digitação errada).
const maxVolume = 1e7

// Contexto para validar: listas do cadastro e referências de data.
type Contexto struct {
	Listas map[string][]string // ativos de cada lista
	Agora  time.Time
	// DiaRef: dia usado quando o horário vem só como "hh:mm" (o dia da
	// chegada ou, sem ela, o do carregamento).
	DiaRef *time.Time
}

// Normalizar valida o valor digitado para o campo e devolve a forma
// canônica. Vazio limpa o campo (quem pode limpar é decidido em ops).
func Normalizar(c Campo, bruto string, ctx Contexto) (string, error) {
	// Nenhum campo do WMS chega perto disso: o teto vem antes de qualquer
	// processamento (e da mensagem de erro, que repete o valor).
	if len(bruto) > maxBruto {
		return "", Errof("%s: valor longo demais.", c.Rotulo)
	}
	s := strings.Join(strings.Fields(bruto), " ")
	if s == "" {
		return "", nil
	}
	// Caracteres de controle e invisíveis (NUL, U+200B, U+202E...) deixariam
	// um romaneio "vazio" ou com o texto exibido ao contrário.
	if strings.ContainsFunc(s, func(r rune) bool { return unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) }) {
		return "", Errof("%s: há caractere inválido (de controle ou invisível) no valor.", c.Rotulo)
	}
	switch c.Tipo {
	case TipoTexto:
		if len([]rune(s)) > maxTexto {
			return "", Errof("%s: no máximo %d caracteres.", c.Rotulo, maxTexto)
		}
		return strings.ToUpper(s), nil

	case TipoLista:
		lista := ctx.Listas[c.Lista]
		if len(lista) == 0 {
			if len([]rune(s)) > maxTexto {
				return "", Errof("%s: no máximo %d caracteres.", c.Rotulo, maxTexto)
			}
			return s, nil // lista ainda não cadastrada: aceita o texto
		}
		alvo := domain.NormalizeStatus(s)
		for _, v := range lista {
			if domain.NormalizeStatus(v) == alvo {
				return v, nil
			}
		}
		return "", Errof("%s \"%s\" não está no cadastro. Escolha um item da lista (Administração do WMS → Listas).", c.Rotulo, resumo(s))

	case TipoPlaca:
		p := strings.ToUpper(strings.NewReplacer("-", "", " ", "", ".", "").Replace(s))
		if len(p) != 7 || !rePlaca.MatchString(p) {
			return "", Errof("%s inválida: use 7 caracteres, como ABC1234 ou ABC1D23.", c.Rotulo)
		}
		return p, nil

	case TipoData:
		t, ok := lerData(s)
		if !ok {
			return "", Errof("%s inválida: use dd/mm/aaaa.", c.Rotulo)
		}
		if t.Before(DataMinima) || t.Year() > 2100 {
			return "", Errof("%s deve ser a partir de 01/01/2024.", c.Rotulo)
		}
		return t.Format(LayoutData), nil

	case TipoObservacao:
		if len([]rune(s)) > maxObservacao {
			return "", Errof("%s: no máximo %d caracteres.", c.Rotulo, maxObservacao)
		}
		return s, nil

	case TipoPedidos:
		return NormalizarPedidos(c.Rotulo, s)

	case TipoClientes:
		if len([]rune(s)) > maxClientes {
			return "", Errof("%s: no máximo %d caracteres.", c.Rotulo, maxClientes)
		}
		return strings.ToUpper(s), nil

	case TipoMercado:
		switch NormalizarBusca(s) {
		case "MI", "MERCADO INTERNO", "INTERNO":
			return "MI", nil
		case "ME", "MERCADO EXTERNO", "EXTERNO", "EXPORTACAO":
			return "ME", nil
		}
		return "", Errof("%s: escolha MI (mercado interno) ou ME (mercado externo).", c.Rotulo)

	case TipoDecimal:
		// "24.500,5", "24500.5" ou "24.500 kg": só número (e a unidade kg).
		d := strings.TrimSpace(strings.TrimSuffix(strings.ToLower(s), "kg"))
		n, ok := domain.ParseDecimalInput(d)
		if strings.IndexFunc(d, unicode.IsLetter) >= 0 || !ok || n < 0 || n > maxVolume {
			return "", Errof("%s: informe o peso em kg, só com números (ex.: 24.500,5).", c.Rotulo)
		}
		return strconv.FormatFloat(math.Round(n*1000)/1000, 'f', -1, 64), nil

	case TipoInteiro:
		d := strings.NewReplacer(".", "", " ", "").Replace(s)
		n, err := strconv.ParseInt(d, 10, 64)
		if err != nil || n < 0 {
			return "", Errof("%s: informe um número inteiro, sem letras.", c.Rotulo)
		}
		return strconv.FormatInt(n, 10), nil

	case TipoHora:
		t, ok := lerHora(s, ctx)
		if !ok {
			return "", Errof("%s inválida: use dd/mm/aaaa hh:mm (ou só hh:mm).", c.Rotulo)
		}
		if t.Before(DataMinima) {
			return "", Errof("%s deve ser a partir de 01/01/2024.", c.Rotulo)
		}
		if !ctx.Agora.IsZero() && t.After(ctx.Agora.Add(5*time.Minute)) {
			return "", Errof("%s no futuro (%s): confira a data e a hora.", c.Rotulo, t.Format("02/01/2006 15:04"))
		}
		return t.Format(LayoutHora), nil
	}
	return "", Errof("O campo %s não pode ser alterado.", c.Rotulo)
}

func lerData(s string) (time.Time, bool) {
	for _, l := range []string{"02/01/2006", "2/1/2006", "02/01/06", "2006-01-02"} {
		if t, err := time.ParseInLocation(l, s, domain.Loc); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func lerHora(s string, ctx Contexto) (time.Time, bool) {
	for _, l := range []string{"02/01/2006 15:04", "02/01/2006 15:04:05", "2/1/2006 15:04", "2006-01-02T15:04", "2006-01-02T15:04:05", "2006-01-02 15:04"} {
		if t, err := time.ParseInLocation(l, s, domain.Loc); err == nil {
			return t, true
		}
	}
	if hm, err := time.ParseInLocation("15:04", s, domain.Loc); err == nil {
		ref := ctx.Agora
		if ctx.DiaRef != nil {
			ref = *ctx.DiaRef
		}
		if ref.IsZero() {
			return time.Time{}, false
		}
		return time.Date(ref.Year(), ref.Month(), ref.Day(), hm.Hour(), hm.Minute(), 0, 0, domain.Loc), true
	}
	return time.Time{}, false
}

// Exibir: valor canônico no formato da tela (dd/mm/aaaa, dd/mm hh:mm...).
func Exibir(c Campo, v string) string {
	if v == "" {
		return ""
	}
	switch c.Tipo {
	case TipoData:
		if t, err := time.ParseInLocation(LayoutData, v, domain.Loc); err == nil {
			return t.Format("02/01/2006")
		}
	case TipoHora:
		if t, err := time.ParseInLocation(LayoutHora, v, domain.Loc); err == nil {
			return t.Format("02/01/2006 15:04")
		}
	case TipoInteiro:
		if n, err := strconv.ParseFloat(v, 64); err == nil {
			return domain.FormatNumberBR(n, 0)
		}
	case TipoDecimal:
		if n, err := strconv.ParseFloat(v, 64); err == nil {
			casas := 0
			if i := strings.IndexByte(v, '.'); i >= 0 {
				casas = min(len(v)-i-1, 3)
			}
			return domain.FormatNumberBR(n, casas)
		}
	}
	if c.Chave == "permanencia" {
		if n, err := strconv.ParseFloat(v, 64); err == nil {
			return domain.FormatNumberBR(n, 2)
		}
	}
	if c.Chave == "alterado_em" {
		if t, err := time.ParseInLocation(LayoutHora, v, domain.Loc); err == nil {
			return t.Format("02/01/2006 15:04")
		}
	}
	return v
}

// ParaEditar: valor canônico como vai no campo do formulário.
func ParaEditar(c Campo, v string) string {
	if c.Tipo == TipoInteiro {
		return v
	}
	return Exibir(c, v)
}

// maxBruto: tamanho máximo, em bytes, de um valor digitado.
const maxBruto = 1000

// resumo: começo do valor para repetir numa mensagem de erro.
func resumo(s string) string {
	if r := []rune(s); len(r) > 60 {
		return string(r[:60]) + "…"
	}
	return s
}

// Pedidos: até maxPedidos números (ou códigos) de até maxPedido caracteres.
const (
	maxPedidos = 30
	maxPedido  = 30
)

var sepPedidos = regexp.MustCompile(`[\s,;]+`)

// NormalizarPedidos: os pedidos digitados separados por vírgula, ponto e
// vírgula ou espaço viram "51001, 51002" (maiúsculas, sem repetidos, na
// ordem digitada).
func NormalizarPedidos(rotulo, s string) (string, error) {
	var out []string
	visto := map[string]bool{}
	for _, p := range sepPedidos.Split(strings.TrimSpace(s), -1) {
		p = strings.ToUpper(strings.Trim(p, ".-/"))
		if p == "" || visto[p] {
			continue
		}
		if len([]rune(p)) > maxPedido {
			return "", Errof("%s: o pedido \"%s\" tem mais de %d caracteres. Separe os pedidos por vírgula.", rotulo, resumo(p), maxPedido)
		}
		if strings.ContainsFunc(p, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("-./", r)
		}) {
			return "", Errof("%s: \"%s\" não é um número de pedido. Separe os pedidos por vírgula.", rotulo, resumo(p))
		}
		visto[p] = true
		out = append(out, p)
	}
	if len(out) > maxPedidos {
		return "", Errof("%s: no máximo %d pedidos.", rotulo, maxPedidos)
	}
	return strings.Join(out, ", "), nil
}

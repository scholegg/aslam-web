package domain

import (
	"regexp"
	"strconv"
	"strings"
)

// ─────────────────────────────────────────────────────────────
//  DADOS FISCAIS: campos guardados no banco fiscal (fiscal.db), separado
//  das viagens. O Documento continua na viagem (vem do CSV) e é o elo:
//  cada NF citada nele é uma nota do banco fiscal, com peso, autorização
//  e CTe do frete próprios. A linha do painel mostra a soma dos pesos e
//  a autorização mais recente das suas notas.
// ─────────────────────────────────────────────────────────────

// CamposDaNota: cada nota tem o seu valor; na linha, a soma (peso) ou o
// mais recente (autorização).
var CamposDaNota = map[string]bool{"peso": true, "dataHoraNfe": true}

// CamposDaEntrega: um valor por linha do painel (a entrega), mesmo quando
// ela tem várias notas.
var CamposDaEntrega = map[string]bool{
	"gastosDescargas":   true,
	"valorDifDescarga":  true,
	"cteDiarias":        true,
	"cteFreteDevolucao": true,
}

// CampoFiscal: o campo fica no banco fiscal, não na tabela de viagens.
func CampoFiscal(key string) bool { return CamposDaNota[key] || CamposDaEntrega[key] }

// PesoParcial: a linha tem várias notas e só parte delas tem peso.
func (t *Trip) PesoParcial() bool { return t.NotasComPeso > 0 && t.NotasComPeso < t.NotasTotal }

// UnidadesEmitentes: as unidades que emitem as notas, como a DANFE mostra
// a cidade do emitente.
var UnidadesEmitentes = []string{"Matupá", "Nova Canaã do Norte", "Sinop"}

// UnidadeValida: vazio (ainda sem DANFE) ou uma das unidades emitentes.
func UnidadeValida(u string) bool {
	if u == "" {
		return true
	}
	for _, x := range UnidadesEmitentes {
		if u == x {
			return true
		}
	}
	return false
}

// rotulosExtras: campos da auditoria que não são colunas da planilha.
var rotulosExtras = map[string]string{
	"cteFrete":    "CTe do frete",
	"unidadeNota": "Unidade emitente",
	"chaveNota":   "Chave de acesso",
	"nota":        "Nota fiscal",
}

// RotuloCampo: nome do campo para a tela (coluna da planilha ou campo da
// nota); a própria chave quando não há nome.
func RotuloCampo(key string) string {
	if f := FieldByKey(key); f != nil {
		return f.Header
	}
	if r, ok := rotulosExtras[key]; ok {
		return r
	}
	return key
}

// Intervalo explícito "88607 A 88611". O hífen NUNCA é intervalo.
var rxDocIntervalo = regexp.MustCompile(`(\d{1,9})\s*(?:A|ATE)\s*(\d{1,9})`)

// Teto do que uma célula Documento pode citar (uma AE real cita poucas NFs)
// e trava contra erro de digitação: "88607 A 9999999" não expande.
const (
	maxDocTexto     = 1000
	maxDocNotas     = 500
	maxDocIntervalo = 200
	maxNumeroNota   = 60
)

// NormalizeNf: só os dígitos, sem zeros à esquerda ("000.088.607" → "88607").
func NormalizeNf(bruto string) string {
	var b strings.Builder
	for _, c := range bruto {
		if c >= '0' && c <= '9' {
			b.WriteRune(c)
		}
	}
	return strings.TrimLeft(b.String(), "0")
}

// NotasDoDocumento: NFs citadas na célula Documento, na ordem. Aceita
// "88607", "88607-88608", "88607/88608", "88607 E 88608" e "88607 A 88611".
//
// Roda para toda viagem dentro de gravações: há teto de texto e de NFs, para
// uma célula forjada (muitos intervalos "A") não segurar o banco.
func NotasDoDocumento(texto string) []string {
	var chaves []string
	if strings.TrimSpace(texto) == "" {
		return chaves
	}
	if len(texto) > maxDocTexto {
		texto = texto[:maxDocTexto]
	}
	vistas := map[string]bool{}
	add := func(bruto string) {
		if len(chaves) >= maxDocNotas {
			return
		}
		c := NormalizeNf(bruto)
		if c == "" || vistas[c] {
			return
		}
		vistas[c] = true
		chaves = append(chaves, c)
	}
	flat := strings.Join(strings.Fields(strings.ToUpper(strings.NewReplacer("É", "E", "é", "E").Replace(texto))), " ")
	for _, m := range rxDocIntervalo.FindAllStringSubmatch(flat, -1) {
		ini, err1 := strconv.ParseInt(m[1], 10, 64)
		fim, err2 := strconv.ParseInt(m[2], 10, 64)
		if err1 != nil || err2 != nil || fim < ini || fim-ini > maxDocIntervalo {
			continue
		}
		for n := ini; n <= fim && len(chaves) < maxDocNotas; n++ {
			add(strconv.FormatInt(n, 10))
		}
	}
	resto := rxDocIntervalo.ReplaceAllString(flat, " ")
	for _, tok := range strings.FieldsFunc(resto, func(r rune) bool {
		return r == '-' || r == '/' || r == ',' || r == ';' || r == '+' || r == ' ' || r == '\t'
	}) {
		add(tok)
	}
	return chaves
}

// NotasDaLinha: as notas de uma linha do painel. São as NFs do Documento;
// quando ele não cita número nenhum ("S/N"), o próprio Documento conta
// como uma nota, para os dados fiscais da linha terem onde ficar.
func NotasDaLinha(documento string) []string {
	if ns := NotasDoDocumento(documento); len(ns) > 0 {
		return ns
	}
	k := NormalizeDocumentKey(documento)
	if k == "" {
		return nil
	}
	if r := []rune(k); len(r) > maxNumeroNota {
		k = string(r[:maxNumeroNota])
	}
	return []string{k}
}

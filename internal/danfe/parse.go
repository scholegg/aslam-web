// Package danfe extrai protocolo de autorização, peso bruto e nº do pedido
// de DANFEs (NF-e) em PDF. Port de ParseDanfeFile do FormAslam.cs, com os
// padrões calibrados nas DANFEs Frialto/Vale Grande.
//
// O RE2 do Go não tem lookbehind/lookahead. Onde o C# usa (?!\d), aqui o
// padrão consome um caractere não-dígito ou o fim — com a semântica
// leftmost-first do Go, o grupo capturado é o mesmo. A chave de acesso e
// as placas, que exigem as duas fronteiras, são varridas à mão.
package danfe

import (
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"aslam/internal/domain"

	"golang.org/x/text/unicode/norm"
)

// Intervalo explícito "88607 A 88611". O hífen NUNCA é intervalo.
var rxDocIntervalo = regexp.MustCompile(`(\d{1,9})\s*(?:A|ATE)\s*(\d{1,9})`)

// Trava contra erro de digitação: "88607 A 9999999" não expande.
const maxDocIntervalo = 200

var (
	// Protocolo: 15 dígitos + " - " + data/hora.
	rxProtocolo = regexp.MustCompile(`(?:^|\D)\d{15}\s*-\s*(\d{2}/\d{2}/\d{4}\s+\d{2}:\d{2}:\d{2})`)
	// Peso bruto e líquido: os únicos números com EXATAMENTE 3 decimais.
	rxPesosPar = regexp.MustCompile(`(\d{1,3}(?:\.\d{3})*,\d{3})\s+(\d{1,3}(?:\.\d{3})*,\d{3})(?:\D|$)`)
	// Rótulo do bloco de volumes: garante que o peso venha DESTE campo.
	rxLabelPesos = regexp.MustCompile(`PESO\s+BRUTO\s+PESO\s+LIQUIDO`)
	rxPesoUnico  = regexp.MustCompile(`(\d{1,3}(?:\.\d{3})*,\d{3})(?:\D|$)`)
	// "Nro pedido: 506222." nas informações complementares.
	rxNroPedido = regexp.MustCompile(`NRO\s*PEDIDO\s*[:\-]?\s*(\d+)`)
	// "Nº 000.088.607" (exige milhar: descarta "No 88608" das inf. complementares).
	rxNumeroNfImpresso = regexp.MustCompile(`N[º°O]\s*(\d{1,3}(?:\.\d{3})+)(?:\D|$)`)
	// Natureza: "6118 VENDA...", "6923 REMESSA...".
	rxCfopNatureza = regexp.MustCompile(`\b([56]\d{3})\s+(VENDA|REMESSA)`)
	// Referências cruzadas do par (no texto 'glued').
	rxRefRemessa = regexp.MustCompile(`NFE\s+DE\s+REMESSA\s+N[O°º]?\s*(\d+)`)
	rxRefVenda   = regexp.MustCompile(`NFE\s+DE\s+VENDA(?:\s+A\s+ORDEM)?\s+N[O°º]?\s*(\d+)`)

	rxNewline = regexp.MustCompile(`\r?\n`)
	rxBlanks  = regexp.MustCompile(`[ \t]+`)
	rxSpaces  = regexp.MustCompile(`\s+`)
)

// Record é uma nota lida (DanfeRecord).
type Record struct {
	Arquivo      string
	Pagina       int
	NumeroNf     string
	Chave        string
	Protocolo    *time.Time
	PesoBruto    *float64
	NroPedido    string
	Divergencias []string
	Cfop         string
	RefRemessa   string
	RefVenda     string
	Placas       map[string]bool
}

// IsVendaTriangular: 5118/6118, venda com remessa por conta e ordem.
func (r *Record) IsVendaTriangular() bool { return r.Cfop == "6118" || r.Cfop == "5118" }

// IsRemessa: 5923/6923, remessa por conta e ordem.
func (r *Record) IsRemessa() bool { return r.Cfop == "6923" || r.Cfop == "5923" }

// CamposNaoLidos: o que faltou extrair.
func (r *Record) CamposNaoLidos() []string {
	var f []string
	if r.Protocolo == nil {
		f = append(f, "protocolo_autorizacao")
	}
	if r.PesoBruto == nil {
		f = append(f, "peso_bruto")
	}
	if r.NroPedido == "" {
		f = append(f, "nro_pedido")
	}
	return f
}

func stripMarks(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(s) {
		if !unicode.Is(unicode.Mn, r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Flatten junta as linhas com sep, tira acento e sobe para maiúsculas.
// sep " " para campos distintos; "" para o bloco de informações
// complementares, quebrado em largura fixa no meio das palavras.
func Flatten(texto, sep string) string {
	if texto == "" {
		return ""
	}
	s := rxNewline.ReplaceAllString(texto, sep)
	s = strings.ReplaceAll(s, " ", " ")
	s = stripMarks(s)
	s = rxBlanks.ReplaceAllString(s, " ")
	return strings.TrimSpace(strings.ToUpper(s))
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

// ExtractChave: (?<!\d)((?:\d{4}[ ]?){11})(?!\d) -> 44 dígitos.
func ExtractChave(flat string) string {
	n := len(flat)
	for i := 0; i < n; i++ {
		if !isDigit(flat[i]) || (i > 0 && isDigit(flat[i-1])) {
			continue
		}
		j := i
		var digits strings.Builder
		ok := true
		for g := 0; g < 11; g++ {
			if g > 0 && j < n && flat[j] == ' ' {
				j++
			}
			if j+4 > n {
				ok = false
				break
			}
			for k := 0; k < 4; k++ {
				if !isDigit(flat[j+k]) {
					ok = false
					break
				}
			}
			if !ok {
				break
			}
			digits.WriteString(flat[j : j+4])
			j += 4
		}
		if !ok {
			continue
		}
		if j < n && isDigit(flat[j]) {
			continue
		}
		return digits.String()
	}
	return ""
}

// NfFromChave: posições 26..34 da chave (nNF).
func NfFromChave(chave string) string {
	if len(chave) != 44 {
		return ""
	}
	return NormalizeNf(chave[25:34])
}

// NormalizeNf: "Nº 000.088.607" -> "88607"; zerado ou sem dígito -> "".
func NormalizeNf(bruto string) string {
	var b strings.Builder
	for _, c := range bruto {
		if c >= '0' && c <= '9' {
			b.WriteRune(c)
		}
	}
	return strings.TrimLeft(b.String(), "0")
}

// ParseDecimal: "12.391,429" -> 12391.429; zero -> nil.
func ParseDecimal(bruto string) *float64 {
	raw := strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(bruto), ".", ""), ",", ".")
	n, err := strconv.ParseFloat(raw, 64)
	if err != nil || n == 0 {
		return nil
	}
	return &n
}

// ParseDateTime: "dd/MM/yyyy HH:mm:ss", formato exato.
func ParseDateTime(bruto string) *time.Time {
	v := strings.TrimSpace(rxSpaces.ReplaceAllString(bruto, " "))
	t, err := time.ParseInLocation("02/01/2006 15:04:05", v, domain.Loc)
	if err != nil {
		return nil
	}
	return &t
}

// ExtractPesoBruto: SEMPRE do campo "PESO BRUTO" do bloco de volumes; nunca
// soma nem deriva dos itens. Valida bruto >= líquido.
func ExtractPesoBruto(flat string) *float64 {
	loc := rxLabelPesos.FindStringIndex(flat)
	if loc == nil {
		return nil
	}
	ini := loc[1]
	fim := ini + 800
	if fim > len(flat) {
		fim = len(flat)
	}
	janela := flat[ini:fim]
	for _, m := range rxPesosPar.FindAllStringSubmatch(janela, -1) {
		bruto, liquido := ParseDecimal(m[1]), ParseDecimal(m[2])
		if bruto != nil && liquido != nil && *bruto >= *liquido {
			return bruto
		}
	}
	if m := rxPesoUnico.FindStringSubmatch(janela); m != nil {
		return ParseDecimal(m[1])
	}
	return nil
}

func isWordOrSlash(r rune) bool {
	return r == '_' || r == '/' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// ExtractPlacas: (?<![\w/])([A-Z]{3}[0-9][A-Z0-9][0-9]{2})(?![\w/]). Colada
// a "/" não conta: o lacre "065122/SIF4490" tem formato de placa.
func ExtractPlacas(flat string) []string {
	rs := []rune(flat)
	var out []string
	isUp := func(r rune) bool { return r >= 'A' && r <= 'Z' }
	isDg := func(r rune) bool { return r >= '0' && r <= '9' }
	for i := 0; i+7 <= len(rs); i++ {
		if i > 0 && isWordOrSlash(rs[i-1]) {
			continue
		}
		w := rs[i : i+7]
		if !(isUp(w[0]) && isUp(w[1]) && isUp(w[2]) && isDg(w[3]) && (isUp(w[4]) || isDg(w[4])) && isDg(w[5]) && isDg(w[6])) {
			continue
		}
		if i+7 < len(rs) && isWordOrSlash(rs[i+7]) {
			continue
		}
		out = append(out, string(w))
		i += 6
	}
	return out
}

// ParseFile lê as páginas de um PDF e acumula as notas em notas.
// paginasSemNf recebe as páginas descartadas (sem texto ou sem número).
func ParseFile(arquivo string, pages []string, notas []*Record, paginasSemNf []string) ([]*Record, []string) {
	for idx, texto := range pages {
		p := idx + 1
		flat := Flatten(texto, " ")
		glued := Flatten(texto, "")

		if strings.TrimSpace(flat) == "" {
			// Sem camada de texto: DANFE digitalizada, exigiria OCR.
			paginasSemNf = append(paginasSemNf, arquivo+" p."+strconv.Itoa(p)+" (sem texto extraível)")
			continue
		}

		chave := ExtractChave(flat)
		numeroNf := NfFromChave(chave)
		if numeroNf == "" {
			if m := rxNumeroNfImpresso.FindStringSubmatch(flat); m != nil {
				numeroNf = NormalizeNf(m[1])
			}
		}
		if numeroNf == "" {
			paginasSemNf = append(paginasSemNf, arquivo+" p."+strconv.Itoa(p))
			continue
		}

		// Identidade = chave de acesso. Página sem chave só completa nota do
		// MESMO arquivo com o mesmo número (folha de continuação).
		var nota *Record
		if chave != "" {
			for _, n := range notas {
				if n.Chave == chave {
					nota = n
					break
				}
			}
		}
		if nota == nil {
			for _, n := range notas {
				if n.Arquivo == arquivo && n.NumeroNf == numeroNf && (chave == "" || n.Chave == "") {
					nota = n
					break
				}
			}
		}
		nova := nota == nil
		if nova {
			nota = &Record{Arquivo: arquivo, Pagina: p, NumeroNf: numeroNf, Chave: chave, Placas: map[string]bool{}}
		} else if nota.Chave == "" && chave != "" {
			nota.Chave = chave
		}

		if nota.Cfop == "" {
			if m := rxCfopNatureza.FindStringSubmatch(flat); m != nil {
				nota.Cfop = m[1]
			}
		}
		if nota.RefRemessa == "" {
			if m := rxRefRemessa.FindStringSubmatch(glued); m != nil {
				nota.RefRemessa = NormalizeNf(m[1])
			}
		}
		if nota.RefVenda == "" {
			if m := rxRefVenda.FindStringSubmatch(glued); m != nil {
				nota.RefVenda = NormalizeNf(m[1])
			}
		}
		for _, pl := range ExtractPlacas(flat) {
			nota.Placas[pl] = true
		}

		// Chave e número impresso divergentes: leitura suspeita, registra.
		if m := rxNumeroNfImpresso.FindStringSubmatch(flat); chave != "" && m != nil {
			if impresso := NormalizeNf(m[1]); impresso != "" && impresso != numeroNf {
				nota.Divergencias = append(nota.Divergencias, "chave="+numeroNf+" vs impresso="+impresso)
			}
		}
		if nota.Protocolo == nil {
			if m := rxProtocolo.FindStringSubmatch(flat); m != nil {
				nota.Protocolo = ParseDateTime(m[1])
			}
		}
		if nota.PesoBruto == nil {
			nota.PesoBruto = ExtractPesoBruto(flat)
		}
		if nota.NroPedido == "" {
			m := rxNroPedido.FindStringSubmatch(flat)
			if m == nil {
				m = rxNroPedido.FindStringSubmatch(glued) // linha quebrada no meio da palavra
			}
			if m != nil {
				nota.NroPedido = strings.TrimSpace(rxSpaces.ReplaceAllString(m[1], " "))
			}
		}
		if nova {
			notas = append(notas, nota)
		}
	}
	return notas, paginasSemNf
}

// Teto do que uma célula Documento pode citar (uma AE real cita poucas NFs).
const (
	maxDocTexto = 1000
	maxDocNotas = 500
)

// ParseDocumentoCell: NFs citadas na célula Documento, na ordem. Aceita
// "88607", "88607-88608", "88607/88608", "88607 E 88608" e "88607 A 88611".
//
// Roda para toda viagem dentro da gravação da DANFE: com a busca linear e
// sem teto, uma célula forjada de poucos KB (muitos intervalos "A") levava
// dezenas de segundos segurando o banco. Agora há teto de texto e de NFs.
func ParseDocumentoCell(texto string) []string {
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
	flat := Flatten(texto, " ")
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

// NormalizePlaca: "UBC-9J81", "ubc 9j81" -> "UBC9J81".
func NormalizePlaca(p string) string {
	var b strings.Builder
	for _, r := range p {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToUpper(r))
		}
	}
	return b.String()
}

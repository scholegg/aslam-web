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
	// Natureza: o CFOP de saída (5 no estado, 6 outro estado, 7 exterior) e
	// a descrição: "6118 VENDA...", "6923 REMESSA...", "5151 TRANSF.PRODUCAO",
	// "7101 VENDA EXPORTACAO".
	rxCfopNatureza = regexp.MustCompile(`\b([567]\d{3})\s+(VENDA|REMESSA|TRANSF|DEVOL|RETORNO|BONIF|OUTRA|SIMPLES|ANULA|INDUSTRIAL|DOACAO|AMOSTRA|COMPLEMENT|ESTORNO|LANCAMENTO)`)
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
	Unidade      string // unidade emitente (domain.UnidadesEmitentes), pela cidade do emitente
	Protocolo    *time.Time
	PesoBruto    *float64
	NroPedido    string
	Divergencias []string
	Cfop         string
	RefRemessa   string
	RefVenda     string
	Placas       map[string]bool
	// Destinatário (cadastro de clientes): o CNPJ, ou a marca de pessoa física.
	DestCNPJ string
	DestCPF  bool
}

// MercadoInterno: CFOP de saída para o Brasil (5 no estado, 6 outro
// estado); 7 é exportação.
func (r *Record) MercadoInterno() bool { return r.Cfop != "" && (r.Cfop[0] == '5' || r.Cfop[0] == '6') }

// EhVenda: CFOP de venda (x101 a x125; x401 a x405, com substituição
// tributária). Remessa, transferência, devolução e as outras não são.
func (r *Record) EhVenda() bool {
	c, err := strconv.Atoi(r.Cfop)
	if err != nil {
		return false
	}
	c %= 1000
	return c >= 101 && c <= 125 || c >= 401 && c <= 405
}

// IsVendaAOrdem: 5118/5119/6118/6119, venda entregue a outro destinatário
// por conta e ordem do comprador; a mercadoria vai na nota de remessa
// (5923/6923), para quem a recebe.
func (r *Record) IsVendaAOrdem() bool {
	switch r.Cfop {
	case "5118", "5119", "6118", "6119":
		return true
	}
	return false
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
	if r.Unidade == "" {
		f = append(f, "unidade_emitente")
	}
	return f
}

// Cidades das unidades emitentes, como ficam no texto achatado (sem acento).
var unidadeDoTexto = map[string]string{
	"NOVA CANAA DO NORTE": "Nova Canaã do Norte",
	"MATUPA":              "Matupá",
	"SINOP":               "Sinop",
}

var (
	// CNPJ impresso: "06.088.741/0005-86" ou os 14 algarismos juntos.
	rxCNPJImpresso = regexp.MustCompile(`\b\d{2}\.?\d{3}\.?\d{3}/?\d{4}-?\d{2}\b`)
	// Endereço do emitente: "SINOP - MT", "MATUPA/MT", "NOVA CANAA DO NORTE-MT".
	rxUnidadeUF = regexp.MustCompile(`(NOVA CANAA DO NORTE|MATUPA|SINOP)\s*[-/]?\s*MT\b`)
	// Início do bloco do destinatário: a cidade dele não é a do emitente.
	rxDestinatario = regexp.MustCompile(`DESTINATARIO\s*/?\s*REMETENTE`)
)

var (
	// O CNPJ/CPF do destinatário seguido da data da emissão: na DANFE, a
	// linha do destinatário é "CNPJ/CPF · DATA DA EMISSÃO", e no texto do
	// PDF os dois vêm colados ("04.932.284/0001-05 23/10/2026"), muitas vezes
	// antes do título do bloco. O CNPJ do emitente (depois da inscrição
	// estadual) e o do transportador (depois do nome) não têm data ao lado.
	rxDestComData = regexp.MustCompile(`(?:^|\D)(\d{2}\.\d{3}\.\d{3}\s?/\s?\d{4}\s?-\s?\d{2}|\d{3}\.\d{3}\.\d{3}\s?-\s?\d{2})\s+\d{2}/\d{2}/\d{4}`)
	// Fim do bloco do destinatário: o bloco seguinte da DANFE.
	rxFimDestinatario = regexp.MustCompile(`FATURA|DUPLICATA|CALCULO DO IMPOSTO|TRANSPORTADOR|DADOS DOS? PRODUTOS?|LOCAL DE (?:ENTREGA|RETIRADA)`)
	rxCNPJFormatado   = regexp.MustCompile(`(?:^|\D)(\d{2}\.\d{3}\.\d{3}\s?/\s?\d{4}\s?-\s?\d{2})(?:\D|$)`)
	rxCPFFormatado    = regexp.MustCompile(`(?:^|\D)\d{3}\.\d{3}\.\d{3}\s?-\s?\d{2}(?:\D|$)`)
)

// ExtractDestinatario: o CNPJ do destinatário (14 algarismos, com os
// dígitos verificadores certos); cpf: o destinatário é pessoa física. Vale
// o primeiro CNPJ/CPF seguido da data da emissão. Sem nenhum assim, o
// primeiro CNPJ no bloco DESTINATÁRIO / REMETENTE, quando os valores vêm
// depois do título (até o bloco seguinte; assim não se confunde com o do
// emitente nem com o do transportador ou do local de entrega). Vazio na
// exportação (sem CNPJ) e quando não há o que ler.
func ExtractDestinatario(flat string) (cnpj string, cpf bool) {
	if m := rxDestComData.FindStringSubmatch(flat); m != nil {
		d := domain.SoDigitos(m[1])
		if len(d) == 11 {
			return "", true
		}
		if domain.CNPJValido(d) {
			return d, false
		}
		return "", false
	}
	loc := rxDestinatario.FindStringIndex(flat)
	if loc == nil {
		return "", false
	}
	janela := flat[loc[1]:]
	if fim := rxFimDestinatario.FindStringIndex(janela); fim != nil {
		janela = janela[:fim[0]]
	}
	if len(janela) > 1500 {
		janela = janela[:1500]
	}
	for _, m := range rxCNPJFormatado.FindAllStringSubmatch(janela, -1) {
		if d := domain.SoDigitos(m[1]); domain.CNPJValido(d) {
			return d, false
		}
	}
	// Sem a pontuação: 14 algarismos isolados, com os dígitos certos.
	for i := 0; i+14 <= len(janela); i++ {
		if !isDigit(janela[i]) || (i > 0 && isDigit(janela[i-1])) {
			continue
		}
		j := i
		for j < len(janela) && isDigit(janela[j]) {
			j++
		}
		if j-i == 14 && domain.CNPJValido(janela[i:j]) {
			return janela[i:j], false
		}
		i = j
	}
	return "", rxCPFFormatado.MatchString(janela)
}

// UnidadeEmitente: a cidade da unidade que emitiu a nota (Sinop, Matupá ou
// Nova Canaã do Norte), do sinal mais seguro para o menos:
//  1. o CNPJ do emitente dentro da chave de acesso (posições 7 a 20): não
//     depende do desenho da DANFE nem de onde o leitor de PDF põe cada bloco;
//  2. o CNPJ de uma das unidades impresso no cabeçalho (antes do
//     destinatário), se for de uma só;
//  3. a cidade do endereço no cabeçalho (ExtractUnidade).
//
// Vazio quando nenhum dos três aponta uma unidade.
func UnidadeEmitente(chave, flat string) string {
	if len(chave) == 44 {
		if u := domain.UnidadeDoCNPJ(chave[6:20]); u != "" {
			return u
		}
	}
	janela := flat
	if loc := rxDestinatario.FindStringIndex(flat); loc != nil {
		janela = flat[:loc[0]]
	}
	achou := ""
	for _, c := range rxCNPJImpresso.FindAllString(janela, -1) {
		if u := domain.UnidadeDoCNPJ(c); u != "" {
			if achou != "" && achou != u {
				achou = ""
				break
			}
			achou = u
		}
	}
	if achou != "" {
		return achou
	}
	return ExtractUnidade(flat)
}

// ExtractUnidade: a unidade emitente, pela cidade no bloco do emitente
// (tudo antes do destinatário). Vazio quando não há cidade conhecida ou
// quando aparece mais de uma sem a UF colada.
func ExtractUnidade(flat string) string {
	janela := flat
	if loc := rxDestinatario.FindStringIndex(flat); loc != nil {
		janela = flat[:loc[0]]
	}
	if m := rxUnidadeUF.FindStringSubmatch(janela); m != nil {
		return unidadeDoTexto[m[1]]
	}
	achou := ""
	for cidade, unidade := range unidadeDoTexto {
		if strings.Contains(janela, cidade) {
			if achou != "" && achou != unidade {
				return ""
			}
			achou = unidade
		}
	}
	return achou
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
func NormalizeNf(bruto string) string { return domain.NormalizeNf(bruto) }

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

		if nota.Unidade == "" {
			nota.Unidade = UnidadeEmitente(nota.Chave, flat)
		}
		if nota.DestCNPJ == "" && !nota.DestCPF {
			nota.DestCNPJ, nota.DestCPF = ExtractDestinatario(flat)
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

// ParseDocumentoCell: NFs citadas na célula Documento, na ordem (a regra
// fica em domain.NotasDoDocumento, que também liga as notas ao banco fiscal).
func ParseDocumentoCell(texto string) []string { return domain.NotasDoDocumento(texto) }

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

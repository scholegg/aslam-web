package danfe

import (
	"regexp"
	"strings"

	"aslam/internal/domain"
)

// ─────────────────────────────────────────────────────────────
//  DACTE: o CT-e do frete lido do PDF, importado na coluna Número CTe da
//  carga do WMS. Em vez de procurar campos pelo layout (cada transportadora
//  imprime o seu), o leitor junta as chaves de acesso de 44 dígitos da
//  página, com o dígito verificador conferido: a do modelo 57 (CT-e) ou 67
//  (CT-e OS) é a do próprio CT-e (a 1ª da página, no cabeçalho), e as do
//  modelo 55 são as NF-e que ele transporta (documentos originários).
//
//  As chaves aparecem impressas de vários jeitos, conferidos em 24 DACTEs
//  reais de 20 transportadoras (26/11/2026): juntas, em grupos de 4 com
//  espaço ou ponto, com a pontuação do CNPJ e dos campos
//  ("51.2611.15.125.243/0003-95-57-001-000.004.681-103.973.593-0") ou em
//  blocos de tamanhos diferentes ("5126110608874100082955 001 000093183
//  1456835804"). Há DACTE que cita a nota sem a chave, só com o CNPJ do
//  emitente, a série e o número ("NFe 06.088.741/0005-86 3 / 091837").
//  Páginas de DANFE e de MDF-e no mesmo PDF ficam de fora.
// ─────────────────────────────────────────────────────────────

// NotaCitada: uma NF-e que o CT-e transporta. Chave vazia quando o DACTE
// cita só o CNPJ do emitente, a série e o número.
type NotaCitada struct {
	Chave  string
	CNPJ   string // emitente, 14 dígitos
	Numero string // sem os zeros à esquerda
}

// Unidade: a unidade emitente da nota (vazio: CNPJ que não é de unidade).
func (n NotaCitada) Unidade() string { return domain.UnidadeDoCNPJ(n.CNPJ) }

// Dacte: um CT-e lido de um PDF.
type Dacte struct {
	Arquivo string
	Chave   string       // 44 dígitos, modelo 57 ou 67
	Numero  string       // nCT, sem os zeros à esquerda
	Notas   []NotaCitada // as NF-e citadas, sem repetir, na ordem
}

// Modelo da chave de acesso (posições 21 e 22).
func modeloDaChave(chave string) string {
	if len(chave) != 44 {
		return ""
	}
	return chave[20:22]
}

// EhChaveCTe: chave válida de CT-e (57) ou CT-e OS (67).
func EhChaveCTe(chave string) bool {
	m := modeloDaChave(chave)
	return (m == "57" || m == "67") && ChaveValida(chave)
}

// EhChaveNFe: chave válida de NF-e (55).
func EhChaveNFe(chave string) bool { return modeloDaChave(chave) == "55" && ChaveValida(chave) }

// ufsIBGE: os códigos de UF do IBGE (início da chave de acesso).
var ufsIBGE = map[string]bool{"11": true, "12": true, "13": true, "14": true, "15": true, "16": true, "17": true,
	"21": true, "22": true, "23": true, "24": true, "25": true, "26": true, "27": true, "28": true, "29": true,
	"31": true, "32": true, "33": true, "35": true, "41": true, "42": true, "43": true, "50": true, "51": true, "52": true, "53": true}

// ChaveValida: 44 dígitos, UF e mês plausíveis e o dígito verificador
// (módulo 11, pesos 2 a 9 da direita para a esquerda) certo.
func ChaveValida(chave string) bool {
	if len(chave) != 44 || !ufsIBGE[chave[:2]] || chave[4:6] < "01" || chave[4:6] > "12" {
		return false
	}
	soma, peso := 0, 2
	for i := 42; i >= 0; i-- {
		c := chave[i]
		if !isDigit(c) {
			return false
		}
		soma += int(c-'0') * peso
		if peso++; peso > 9 {
			peso = 2
		}
	}
	dv := 11 - soma%11
	if dv >= 10 {
		dv = 0
	}
	return isDigit(chave[43]) && int(chave[43]-'0') == dv
}

// NumeroDaChave: o nº do documento (posições 26 a 34), sem os zeros.
func NumeroDaChave(chave string) string { return NfFromChave(chave) }

// UnidadeDaChave: a unidade emitente pelo CNPJ da chave (posições 7 a 20);
// vazio quando o CNPJ não é de uma unidade.
func UnidadeDaChave(chave string) string {
	if len(chave) != 44 {
		return ""
	}
	return domain.UnidadeDoCNPJ(chave[6:20])
}

// ehSeparador: o que pode haver entre os blocos de dígitos de uma chave.
func ehSeparador(c byte) bool { return c == ' ' || c == '.' || c == '-' || c == '/' }

// gruposDeDigitos: o texto em sequências de blocos de dígitos ligados por
// um separador só (espaço, ponto, hífen ou barra).
func gruposDeDigitos(flat string) [][]string {
	var seqs [][]string
	var atual []string
	n := len(flat)
	for i := 0; i < n; {
		if !isDigit(flat[i]) {
			i++
			continue
		}
		j := i
		for j < n && isDigit(flat[j]) {
			j++
		}
		atual = append(atual, flat[i:j])
		// O bloco seguinte continua a sequência só depois de um separador.
		if j+1 < n && ehSeparador(flat[j]) && isDigit(flat[j+1]) {
			i = j + 1
			continue
		}
		seqs = append(seqs, atual)
		atual = nil
		i = j
	}
	return seqs
}

// ExtrairChaves: as chaves de acesso válidas do texto, na ordem, impressas
// juntas ou em blocos (de qualquer tamanho) ligados por espaço, ponto,
// hífen ou barra. Uma chave começa e termina na divisa de um bloco.
func ExtrairChaves(flat string) []string {
	var out []string
	for _, blocos := range gruposDeDigitos(flat) {
		for i := 0; i < len(blocos); i++ {
			var b strings.Builder
			for j := i; j < len(blocos) && b.Len() < 44; j++ {
				b.WriteString(blocos[j])
				if b.Len() == 44 && ChaveValida(b.String()) {
					out = append(out, b.String())
					i = j // a próxima começa depois desta
				}
			}
		}
	}
	return out
}

// rxNotaSemChave: "NFE 06.088.741/0005-86 3 / 091837" e "NF-E CHAVE:
// 06.088.741/0004-03 001/000203956" (texto já em maiúsculas e sem acento).
var rxNotaSemChave = regexp.MustCompile(`NF-?E\s*(?:CHAVE\s*:?\s*)?:?\s*(\d{2}\.?\d{3}\.?\d{3}/?\d{4}-?\d{2})\s+(\d{1,3})\s*/\s*(\d{1,9})\b`)

// notasSemChave: as NF-e citadas pelo CNPJ do emitente, série e número.
func notasSemChave(flat string) []NotaCitada {
	var out []NotaCitada
	for _, m := range rxNotaSemChave.FindAllStringSubmatch(flat, -1) {
		if num := NormalizeNf(m[3]); num != "" {
			out = append(out, NotaCitada{CNPJ: domain.SoDigitos(m[1]), Numero: num})
		}
	}
	return out
}

// paginaDeOutroDocumento: DANFE ou MDF-e impressos no mesmo PDF do DACTE.
func paginaDeOutroDocumento(flat string) bool {
	if strings.Contains(flat, "DACTE") || strings.Contains(flat, "CONHECIMENTO DE TRANSPORTE") {
		return false
	}
	return strings.Contains(flat, "DANFE") || strings.Contains(flat, "DAMDFE") || strings.Contains(flat, "MANIFESTO ELETRONICO")
}

// incluirNota põe a nota no CT-e sem repetir (a citada sem chave some
// quando a mesma vem com a chave).
func (d *Dacte) incluirNota(n NotaCitada) {
	for i, x := range d.Notas {
		if x.CNPJ == n.CNPJ && x.Numero == n.Numero {
			if x.Chave == "" && n.Chave != "" {
				d.Notas[i] = n
			}
			return
		}
	}
	d.Notas = append(d.Notas, n)
}

// LerDactes: os CT-e das páginas de um PDF. Cada página com chave de CT-e
// é desse CT-e; a página sem ela continua o anterior (a lista de notas que
// passa para a 2ª página). Um arquivo pode trazer mais de um CT-e.
func LerDactes(arquivo string, pages []string) []*Dacte {
	var out []*Dacte
	porChave := map[string]*Dacte{}
	var atual *Dacte
	for _, p := range pages {
		flat := Flatten(p, " ")
		if paginaDeOutroDocumento(flat) {
			atual = nil // o que vem depois de uma DANFE não continua o CT-e
			continue
		}
		var cte string
		var notas []NotaCitada
		for _, k := range ExtrairChaves(flat) {
			switch {
			case cte == "" && EhChaveCTe(k):
				cte = k
			case EhChaveNFe(k):
				notas = append(notas, NotaCitada{Chave: k, CNPJ: k[6:20], Numero: NumeroDaChave(k)})
			}
		}
		notas = append(notas, notasSemChave(flat)...)
		if cte != "" {
			if d, ok := porChave[cte]; ok {
				atual = d
			} else {
				atual = &Dacte{Arquivo: arquivo, Chave: cte, Numero: NumeroDaChave(cte)}
				porChave[cte] = atual
				out = append(out, atual)
			}
		}
		if atual == nil {
			continue
		}
		for _, n := range notas {
			atual.incluirNota(n)
		}
	}
	return out
}

// SemTexto: o PDF não tem texto (imagem escaneada): não há o que ler.
func SemTexto(pages []string) bool {
	for _, p := range pages {
		if strings.TrimSpace(p) != "" {
			return false
		}
	}
	return true
}

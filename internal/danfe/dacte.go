package danfe

import (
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
// ─────────────────────────────────────────────────────────────

// Dacte: um CT-e lido de um PDF.
type Dacte struct {
	Arquivo string
	Chave   string   // 44 dígitos, modelo 57 ou 67
	Numero  string   // nCT, sem os zeros à esquerda
	NFes    []string // chaves das NF-e citadas, sem repetir, na ordem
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

// ChaveValida: 44 dígitos com o dígito verificador (módulo 11, pesos 2 a 9
// da direita para a esquerda) certo.
func ChaveValida(chave string) bool {
	if len(chave) != 44 {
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

// ExtrairChaves: as sequências de 44 dígitos do texto (juntas ou em grupos
// de 4 separados por espaço), na ordem, sem conferir o dígito.
func ExtrairChaves(flat string) []string {
	var out []string
	n := len(flat)
	for i := 0; i < n; i++ {
		if !isDigit(flat[i]) || (i > 0 && isDigit(flat[i-1])) {
			continue
		}
		var b strings.Builder
		j := i
		for b.Len() < 44 && j < n {
			if isDigit(flat[j]) {
				b.WriteByte(flat[j])
				j++
				continue
			}
			// Espaço só entre grupos de 4 dígitos.
			if flat[j] == ' ' && b.Len()%4 == 0 && j+1 < n && isDigit(flat[j+1]) {
				j++
				continue
			}
			break
		}
		if b.Len() != 44 || (j < n && isDigit(flat[j])) {
			continue
		}
		out = append(out, b.String())
		i = j - 1
	}
	return out
}

// LerDactes: os CT-e das páginas de um PDF. Cada página com chave de CT-e
// é desse CT-e; a página sem ela continua o anterior (a lista de notas que
// passa para a 2ª página). Um arquivo pode trazer mais de um CT-e.
func LerDactes(arquivo string, pages []string) []*Dacte {
	var out []*Dacte
	porChave := map[string]*Dacte{}
	var atual *Dacte
	for _, p := range pages {
		var cte string
		var nfes []string
		for _, k := range ExtrairChaves(Flatten(p, " ")) {
			switch {
			case cte == "" && EhChaveCTe(k):
				cte = k
			case EhChaveNFe(k):
				nfes = append(nfes, k)
			}
		}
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
		for _, k := range nfes {
			if !contem(atual.NFes, k) {
				atual.NFes = append(atual.NFes, k)
			}
		}
	}
	return out
}

func contem(xs []string, v string) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}

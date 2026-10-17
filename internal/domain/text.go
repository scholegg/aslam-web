package domain

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// stripMarks remove acentos (decomposição NFD sem as marcas combinantes).
func stripMarks(s string) string {
	d := norm.NFD.String(s)
	var b strings.Builder
	b.Grow(len(d))
	for _, r := range d {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// NormalizeStatus: sem acento, maiúsculas, aparado (formatters.js).
func NormalizeStatus(v string) string {
	return strings.TrimSpace(strings.ToUpper(stripMarks(v)))
}

// NormalizeHeader replica NormalizeHeader do C#: sem acento, maiúsculas,
// espaço duplo reduzido UMA vez e aparado. Usado para cabeçalhos de CSV e
// nomes de aba.
func NormalizeHeader(v string) string {
	s := strings.TrimSpace(v)
	if s == "" {
		return ""
	}
	s = norm.NFC.String(stripMarks(s))
	s = strings.ToUpper(s)
	s = strings.ReplaceAll(s, "  ", " ")
	return strings.TrimSpace(s)
}

// NormalizeDocumentKey: comparação ESTRITA pelo conteúdo completo da coluna
// Documento (NormalizeDocumentKey do C#). Não converte para número, para
// "00123" e "123" continuarem distintos.
func NormalizeDocumentKey(v string) string {
	raw := strings.TrimSpace(v)
	if raw == "" || raw == "..." {
		return ""
	}
	if len(raw) >= 2 && ((raw[0] == '"' && raw[len(raw)-1] == '"') || (raw[0] == '\'' && raw[len(raw)-1] == '\'')) {
		raw = strings.TrimSpace(raw[1 : len(raw)-1])
	}
	raw = strings.NewReplacer(" ", " ", "\r", " ", "\n", " ", "\t", " ").Replace(raw)
	for strings.Contains(raw, "  ") {
		raw = strings.ReplaceAll(raw, "  ", " ")
	}
	if strings.TrimSpace(raw) == "" || raw == "..." {
		return ""
	}
	return strings.ToUpper(raw)
}

// AeKey: chave de agrupamento por Aut. de Embarque (vazia = sem AE).
func AeKey(ae string) string {
	return strings.ToUpper(strings.TrimSpace(ae))
}

// IsBlank: célula sem conteúdo.
func IsBlank(s string) bool { return strings.TrimSpace(s) == "" }

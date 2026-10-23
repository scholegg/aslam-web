package averbacao

import (
	"bytes"
	"compress/gzip"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"strings"
)

// maxDados: o tamanho máximo dos dados decodificados (as notas de um
// relatório grande cabem com folga).
const maxDados = 16 << 20

// Codificar: o arquivo lido em texto assinado (JSON comprimido + HMAC), que
// a tela devolve para recalcular sem guardar nada no servidor.
func (a *Arquivo) Codificar(segredo []byte) (string, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if err := json.NewEncoder(zw).Encode(a); err != nil {
		return "", err
	}
	if err := zw.Close(); err != nil {
		return "", err
	}
	corpo := base64.RawURLEncoding.EncodeToString(buf.Bytes())
	return corpo + "." + assinar(corpo, segredo), nil
}

// Decodificar confere a assinatura e devolve o arquivo.
func Decodificar(s string, segredo []byte) (*Arquivo, error) {
	corpo, ass, ok := strings.Cut(strings.TrimSpace(s), ".")
	if !ok || !hmac.Equal([]byte(ass), []byte(assinar(corpo, segredo))) {
		return nil, erro("Os dados da conferência expiraram (o sistema foi reiniciado ou a página é antiga). Envie o relatório de novo.")
	}
	b, err := base64.RawURLEncoding.DecodeString(corpo)
	if err != nil {
		return nil, erro("Dados da conferência inválidos. Envie o relatório de novo.")
	}
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, erro("Dados da conferência inválidos. Envie o relatório de novo.")
	}
	var a Arquivo
	if err := json.NewDecoder(io.LimitReader(zr, maxDados)).Decode(&a); err != nil {
		return nil, erro("Dados da conferência inválidos. Envie o relatório de novo.")
	}
	return &a, nil
}

func assinar(corpo string, segredo []byte) string {
	m := hmac.New(sha256.New, segredo)
	m.Write([]byte(corpo))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

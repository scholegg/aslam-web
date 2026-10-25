package domain

import "strings"

// SoDigitos: só os algarismos de s ("06.088.741/0005-86" -> "06088741000586").
func SoDigitos(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
}

// CNPJValido: 14 algarismos com os dois dígitos verificadores certos (e não
// todos iguais, como 00000000000000).
func CNPJValido(digitos string) bool {
	if len(digitos) != 14 || strings.Count(digitos, digitos[:1]) == 14 {
		return false
	}
	for _, c := range digitos {
		if c < '0' || c > '9' {
			return false
		}
	}
	dv := func(n int) byte {
		pesos := []int{6, 5, 4, 3, 2, 9, 8, 7, 6, 5, 4, 3, 2}[13-n:]
		soma := 0
		for i := 0; i < n; i++ {
			soma += int(digitos[i]-'0') * pesos[i]
		}
		if r := soma % 11; r >= 2 {
			return byte('0' + 11 - r)
		}
		return '0'
	}
	return digitos[12] == dv(12) && digitos[13] == dv(13)
}

// FmtCNPJ: "06.088.741/0005-86" (o texto como veio, se não tiver 14 algarismos).
func FmtCNPJ(s string) string {
	d := SoDigitos(s)
	if len(d) != 14 {
		return s
	}
	return d[:2] + "." + d[2:5] + "." + d[5:8] + "/" + d[8:12] + "-" + d[12:]
}

// RaizCNPJPropria: a raiz do CNPJ da própria empresa (as unidades): nota
// para ela não é de cliente.
const RaizCNPJPropria = "06088741"

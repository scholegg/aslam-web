package relpdf

import (
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Larguras (milésimos do corpo) da Helvetica e da Helvetica-Bold nos
// caracteres ASCII 32..126, das métricas padrão (AFM) das fontes base do PDF.
var (
	helvetica = [95]int{
		278, 278, 355, 556, 556, 889, 667, 191, 333, 333, 389, 584, 278, 333, 278, 278, // espaço ! " # $ % & ' ( ) * + , - . /
		556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 278, 278, 584, 584, 584, 556, // 0-9 : ; < = > ?
		1015, 667, 667, 722, 722, 667, 611, 778, 722, 278, 500, 667, 556, 833, 722, 778, // @ A-O
		667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 278, 278, 278, 469, 556, // P-Z [ \ ] ^ _
		333, 556, 556, 500, 556, 556, 278, 556, 556, 222, 222, 500, 222, 833, 556, 556, // ` a-o
		556, 556, 333, 500, 278, 556, 500, 722, 500, 500, 500, 334, 260, 334, 584, // p-z { | } ~
	}
	helveticaBold = [95]int{
		278, 333, 474, 556, 556, 889, 722, 238, 333, 333, 389, 584, 278, 333, 278, 278,
		556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 333, 333, 584, 584, 584, 611,
		975, 722, 722, 722, 722, 667, 611, 778, 722, 278, 556, 722, 611, 833, 722, 778,
		667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 333, 278, 333, 584, 556,
		333, 556, 611, 556, 611, 556, 333, 611, 611, 278, 278, 556, 278, 889, 611, 611,
		611, 611, 389, 556, 333, 611, 556, 778, 556, 556, 500, 389, 280, 389, 584,
	}
)

// largura de um caractere: o acentuado mede como a letra sem acento; o
// resto fora do ASCII, como um algarismo.
func largura(r rune, negrito bool) int {
	t := &helvetica
	if negrito {
		t = &helveticaBold
	}
	if r >= 32 && r <= 126 {
		return t[r-32]
	}
	switch r {
	case '—':
		return 1000
	case '–', '…':
		return 556
	case '·':
		return 278
	case '°':
		return 400
	}
	for _, b := range norm.NFD.String(string(r)) {
		if b < 128 && !unicode.Is(unicode.Mn, b) && b >= 32 {
			return t[b-32]
		}
	}
	return 556
}

// Medida: a largura do texto, em pontos, no corpo tam.
func (d *Doc) Medida(s string, tam float64, negrito bool) float64 {
	m := 0
	for _, r := range s {
		m += largura(r, negrito)
	}
	return float64(m) * tam / 1000
}

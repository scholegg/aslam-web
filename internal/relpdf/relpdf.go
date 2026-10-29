// Package relpdf gera PDFs simples de relatório (A4 retrato ou deitado): texto em
// Helvetica e Helvetica-Bold, linhas e retângulos. Sem fontes embutidas:
// os textos vão em WinAnsi (Windows-1252), que cobre o português.
package relpdf

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/unicode/norm"
)

// Dimensões da página A4 em pé, em pontos (deitada: trocadas).
const (
	Largura = 595.28
	Altura  = 841.89
)

// Cor RGB (0..1).
type Cor struct{ R, G, B float64 }

// Hex: "#2a78d6" → Cor.
func Hex(s string) Cor {
	s = strings.TrimPrefix(s, "#")
	if len(s) != 6 {
		return Cor{}
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return Cor{}
	}
	return Cor{float64(v>>16&0xff) / 255, float64(v>>8&0xff) / 255, float64(v&0xff) / 255}
}

// Doc: o documento, página a página. As coordenadas são em pontos, com a
// origem no canto superior esquerdo (y cresce para baixo).
type Doc struct {
	titulo string
	pags   []*bytes.Buffer
	cur    *bytes.Buffer
	enc    *encoding.Encoder
	w, h   float64
}

// Novo documento (A4 em pé) com uma página em branco.
func Novo(titulo string) *Doc {
	d := &Doc{titulo: titulo, enc: encoding.ReplaceUnsupported(charmap.Windows1252.NewEncoder()), w: Largura, h: Altura}
	d.Pagina()
	return d
}

// NovoDeitado: documento em A4 deitado.
func NovoDeitado(titulo string) *Doc {
	d := Novo(titulo)
	d.w, d.h = Altura, Largura
	return d
}

// Tamanho da página (largura, altura), em pontos.
func (d *Doc) Tamanho() (float64, float64) { return d.w, d.h }

// Pagina começa uma página nova.
func (d *Doc) Pagina() {
	d.cur = &bytes.Buffer{}
	d.pags = append(d.pags, d.cur)
}

// Paginas: quantas páginas o documento tem.
func (d *Doc) Paginas() int { return len(d.pags) }

// NaPagina escreve as próximas operações na página i (0..Paginas-1), para o
// rodapé "página x de n" depois de tudo pronto.
func (d *Doc) NaPagina(i int) { d.cur = d.pags[i] }

func n(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }

func (d *Doc) winAnsi(s string) []byte {
	b, err := d.enc.Bytes([]byte(norm.NFC.String(s)))
	if err != nil {
		return []byte(s)
	}
	return b
}

func escapar(b []byte) string {
	var sb strings.Builder
	for _, c := range b {
		switch c {
		case '\\', '(', ')':
			sb.WriteByte('\\')
			sb.WriteByte(c)
		case '\n', '\r', '\t':
			sb.WriteByte(' ')
		default:
			sb.WriteByte(c)
		}
	}
	return sb.String()
}

// Texto escreve s com a linha de base em y.
func (d *Doc) Texto(x, y, tam float64, negrito bool, cor Cor, s string) {
	f := "F1"
	if negrito {
		f = "F2"
	}
	fmt.Fprintf(d.cur, "BT %s %s %s rg /%s %s Tf %s %s Td (%s) Tj ET\n", n(cor.R), n(cor.G), n(cor.B), f, n(tam), n(x), n(d.h-y), escapar(d.winAnsi(s)))
}

// TextoDireita: o texto terminando em x.
func (d *Doc) TextoDireita(x, y, tam float64, negrito bool, cor Cor, s string) {
	d.Texto(x-d.Medida(s, tam, negrito), y, tam, negrito, cor, s)
}

// TextoCentro: o texto centrado em x.
func (d *Doc) TextoCentro(x, y, tam float64, negrito bool, cor Cor, s string) {
	d.Texto(x-d.Medida(s, tam, negrito)/2, y, tam, negrito, cor, s)
}

// Caber: s cortado (com "…") para caber em larg.
func (d *Doc) Caber(s string, larg, tam float64, negrito bool) string {
	if d.Medida(s, tam, negrito) <= larg {
		return s
	}
	r := []rune(s)
	for len(r) > 0 && d.Medida(string(r)+"…", tam, negrito) > larg {
		r = r[:len(r)-1]
	}
	return strings.TrimSpace(string(r)) + "…"
}

// Quebrar: s em linhas que cabem em larg.
func (d *Doc) Quebrar(s string, larg, tam float64, negrito bool) []string {
	var linhas []string
	atual := ""
	for _, p := range strings.Fields(s) {
		t := p
		if atual != "" {
			t = atual + " " + p
		}
		if atual != "" && d.Medida(t, tam, negrito) > larg {
			linhas = append(linhas, atual)
			atual = p
			continue
		}
		atual = t
	}
	if atual != "" {
		linhas = append(linhas, atual)
	}
	return linhas
}

// Retangulo preenchido.
func (d *Doc) Retangulo(x, y, w, h float64, cor Cor) {
	fmt.Fprintf(d.cur, "%s %s %s rg %s %s %s %s re f\n", n(cor.R), n(cor.G), n(cor.B), n(x), n(d.h-y-h), n(w), n(h))
}

// Linha reta.
func (d *Doc) Linha(x1, y1, x2, y2, esp float64, cor Cor) {
	fmt.Fprintf(d.cur, "%s %s %s RG %s w %s %s m %s %s l S\n", n(cor.R), n(cor.G), n(cor.B), n(esp), n(x1), n(d.h-y1), n(x2), n(d.h-y2))
}

// Bytes: o PDF pronto.
func (d *Doc) Bytes() []byte {
	var out bytes.Buffer
	var offs []int
	obj := func(corpo string) {
		offs = append(offs, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", len(offs), corpo)
	}
	out.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	np := len(d.pags)
	// 1 catálogo, 2 páginas, 3 e 4 fontes, 5 info; depois página e conteúdo.
	kids := make([]string, np)
	for i := range d.pags {
		kids[i] = fmt.Sprintf("%d 0 R", 6+2*i)
	}
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), np))
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding >>")
	obj(fmt.Sprintf("<< /Title (%s) /Producer (Aslam) >>", escapar(d.winAnsi(d.titulo))))
	for i, p := range d.pags {
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %s %s] /Resources << /Font << /F1 3 0 R /F2 4 0 R >> >> /Contents %d 0 R >>",
			n(d.w), n(d.h), 7+2*i))
		var z bytes.Buffer
		zw := zlib.NewWriter(&z)
		zw.Write(p.Bytes())
		zw.Close()
		offs = append(offs, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n<< /Length %d /Filter /FlateDecode >>\nstream\n", len(offs), z.Len())
		out.Write(z.Bytes())
		out.WriteString("\nendstream\nendobj\n")
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offs)+1)
	for _, o := range offs {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R /Info 5 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offs)+1, xref)
	return out.Bytes()
}

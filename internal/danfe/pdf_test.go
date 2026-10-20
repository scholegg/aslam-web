package danfe

import (
	"bytes"
	"compress/zlib"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// minimalPDF monta um PDF válido (com xref) com uma linha de texto por item.
func minimalPDF(lines ...string) []byte {
	var content strings.Builder
	content.WriteString("BT /F1 11 Tf 14 TL 50 760 Td\n")
	for _, l := range lines {
		fmt.Fprintf(&content, "(%s) Tj T*\n", l)
	}
	content.WriteString("ET")
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", content.Len(), content.String()),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	return b.Bytes()
}

func TestExtractorReadsText(t *testing.T) {
	if testing.Short() {
		t.Skip("PDFium WASM: pulado em -short")
	}
	ex := NewExtractor()
	defer ex.Close()
	pages, err := ex.Pages(context.Background(), minimalPDF("PESO BRUTO PESO LIQUIDO", "12.391,429 11.900,000"))
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 {
		t.Fatalf("páginas: %d", len(pages))
	}
	flat := Flatten(pages[0], " ")
	if p := ExtractPesoBruto(flat); p == nil || *p != 12391.429 {
		t.Errorf("texto extraído %q -> peso %v", pages[0], p)
	}
	if _, err := ex.Pages(context.Background(), []byte("não é pdf")); err == nil {
		t.Error("PDF inválido deveria falhar")
	}
}

// PDF hostil: 60 KB com um content stream comprimido que vira 20 MB de
// operadores de texto. Antes levava GBs de memória; agora o PDFium para no
// teto de memória (ou no prazo) e a próxima DANFE é lida normalmente.
func TestExtractorPDFHostil(t *testing.T) {
	if testing.Short() {
		t.Skip("lento")
	}
	unit := "BT /F1 1 Tf 1 0 0 1 10 10 Tm (A) Tj ET\n"
	var z bytes.Buffer
	zw, _ := zlib.NewWriterLevel(&z, zlib.BestCompression)
	zw.Write([]byte(strings.Repeat(unit, (20<<20)/len(unit))))
	zw.Close()
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
		fmt.Sprintf("<< /Length %d /Filter /FlateDecode >>\nstream\n%s\nendstream", z.Len(), z.String()),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)

	ex := NewExtractor()
	defer ex.Close()
	ini := time.Now()
	if _, err := ex.Pages(context.Background(), b.Bytes()); err == nil || strings.Contains(err.Error(), "wasm") {
		t.Errorf("PDF hostil: %v", err)
	}
	if d := time.Since(ini); d > prazoPorPDF+5*time.Second {
		t.Errorf("PDF hostil levou %s", d)
	}
	if pages, err := ex.Pages(context.Background(), minimalPDF("PESO BRUTO", "1,0")); err != nil || len(pages) != 1 {
		t.Errorf("DANFE depois do PDF hostil: %v", err)
	}
}

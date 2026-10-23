package xls

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"os"
	"strings"
	"testing"
	"unicode/utf16"
)

// linhas: "aba|linha|c1¦c2…" de cada linha com conteúdo (como o
// testdata/sintetica.txt, tirado do LibreOffice ao reabrir o .xls).
func linhas(t *testing.T, dados []byte) []string {
	t.Helper()
	var out []string
	err := Percorrer(dados, func(aba string, lin int, l []string) bool {
		if len(l) > 0 {
			out = append(out, fmt.Sprintf("%s|%d|%s", aba, lin+1, strings.Join(l, "¦")))
		}
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Planilha sintética salva pelo LibreOffice como Excel 97 (BIFF8): textos
// compartilhados que passam de um registro (CONTINUE no meio de um texto de
// 3 mil caracteres), acentos e símbolos da página 1252 em 16 bits, números,
// datas, fórmulas de texto, lógicos, várias abas e uma coluna distante.
func TestBIFF8(t *testing.T) {
	dados, err := os.ReadFile("testdata/sintetica.xls")
	if err != nil {
		t.Fatal(err)
	}
	quer, err := os.ReadFile("testdata/sintetica.txt")
	if err != nil {
		t.Fatal(err)
	}
	got := linhas(t, dados)
	want := strings.Split(strings.TrimRight(string(quer), "\n"), "\n")
	if len(got) != len(want) {
		t.Fatalf("%d linhas, queria %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("linha %d:\n tem  %q\n quer %q", i+1, got[i], want[i])
		}
	}
}

// ── Excel 95 (BIFF5), montado aqui: o LibreOffice não salva mais nele ──

func rec(tipo uint16, partes ...[]byte) []byte {
	d := bytes.Join(partes, nil)
	b := binary.LittleEndian.AppendUint16(nil, tipo)
	b = binary.LittleEndian.AppendUint16(b, uint16(len(d)))
	return append(b, d...)
}

func le16(v ...int) []byte {
	var b []byte
	for _, x := range v {
		b = binary.LittleEndian.AppendUint16(b, uint16(x))
	}
	return b
}

func le32(v uint32) []byte { return binary.LittleEndian.AppendUint32(nil, v) }

func f64(v float64) []byte { return binary.LittleEndian.AppendUint64(nil, math.Float64bits(v)) }

// cp1252: o texto nos bytes da página de código do Windows.
func cp1252(s string) []byte {
	especiais := map[rune]byte{'€': 0x80, '—': 0x97, '“': 0x93, '”': 0x94}
	var b []byte
	for _, r := range s {
		if c, ok := especiais[r]; ok {
			b = append(b, c)
		} else {
			b = append(b, byte(r))
		}
	}
	return b
}

func label5(lin, col int, s string) []byte {
	t := cp1252(s)
	return rec(recLabel, le16(lin, col, 15, len(t)), t)
}

// livroBIFF5: o fluxo Book de um Excel 95 com uma aba ("Relatório
// analítico") e o preenchimento pedido (registros NUMBER a mais, para o
// fluxo passar do corte do mini fluxo).
func livroBIFF5(enchimento int) []byte {
	nome := cp1252("Relatório analítico")
	bof := func(dt int) []byte { return rec(recBOF, le16(0x0500, dt, 0, 0)) }
	var aba bytes.Buffer
	aba.Write(bof(0x10))
	aba.Write(label5(1, 2, "Segurado: VALE[006088741000586]"))
	aba.Write(label5(7, 0, "Filial"))
	aba.Write(label5(7, 4, "Número"))
	aba.Write(label5(7, 9, "Emissão"))
	aba.Write(rec(recNumber, le16(8, 4, 15), f64(90653)))
	aba.Write(rec(recRK, le16(8, 3, 15), le32(3<<2|2)))         // inteiro 3
	aba.Write(rec(recRK, le16(8, 12, 15), le32(69165492<<2|3))) // 691654,92 (×100)
	aba.Write(rec(recMulRK, le16(9, 3), le16(15), le32(4<<2|2), le16(15), le32(90654<<2|2), le16(4)))
	aba.Write(label5(9, 9, "20/10/2026 — “açúcar” €"))
	// Fórmula de texto: o valor vem no STRING seguinte (depois do SHRFMLA).
	aba.Write(rec(recFormula, le16(10, 1, 15), []byte{0, 0, 0, 0, 0, 0, 0xFF, 0xFF}, le16(0), le32(0), le16(0)))
	aba.Write(rec(recShrFmla, make([]byte, 10)))
	s := cp1252("Total da Filial")
	aba.Write(rec(recString, le16(len(s)), s))
	aba.Write(rec(recBoolErr, le16(11, 0, 15), []byte{1, 0}))
	aba.Write(rec(recBoolErr, le16(11, 1, 15), []byte{0x2A, 1}))
	for i := 0; i < enchimento; i++ {
		aba.Write(rec(recNumber, le16(20+i, 0, 15), f64(float64(i)+0.5)))
	}
	// Gráfico embutido: as células dele ficam de fora.
	aba.Write(bof(0x20))
	aba.Write(label5(0, 0, "do gráfico"))
	aba.Write(rec(recEOF))
	aba.Write(rec(recEOF))

	var glob bytes.Buffer
	glob.Write(bof(0x05))
	glob.Write(rec(recCodePage, le16(1252)))
	tamBound := 4 + 4 + 2 + 1 + len(nome)
	posAba := glob.Len() + tamBound + 4 // depois do BOUNDSHEET e do EOF
	glob.Write(rec(recBoundSheet, le32(uint32(posAba)), []byte{0, 0}, []byte{byte(len(nome))}, nome))
	glob.Write(rec(recEOF))
	return append(glob.Bytes(), aba.Bytes()...)
}

// ole: um Compound File (versão 3, setores de 512) com um fluxo só; abaixo
// de 4096 bytes, o fluxo vai no mini fluxo da entrada raiz.
func ole(nomeFluxo string, fluxo []byte) []byte {
	const setor, livre, fim, fatSect = 512, 0xFFFFFFFF, 0xFFFFFFFE, 0xFFFFFFFD
	setores := func(n int) int { return (n + setor - 1) / setor }
	mini := len(fluxo) < 4096
	fat := []uint32{fatSect, fim} // 0: a FAT; 1: o diretório
	cadeia := func(n int) uint32 {
		ini := uint32(len(fat))
		for i := 0; i < n; i++ {
			if i == n-1 {
				fat = append(fat, fim)
			} else {
				fat = append(fat, uint32(len(fat)+1))
			}
		}
		return ini
	}
	var corpo []byte // os setores depois do diretório
	var miniFATIni, raizIni uint32 = fim, fim
	var raizTam, fluxoIni uint32
	if mini {
		n := (len(fluxo) + 63) / 64
		mf := make([]byte, setor)
		for i := 0; i < 128; i++ {
			v := uint32(livre)
			switch {
			case i < n-1:
				v = uint32(i + 1)
			case i == n-1:
				v = fim
			}
			binary.LittleEndian.PutUint32(mf[i*4:], v)
		}
		miniFATIni = cadeia(1)
		corpo = append(corpo, mf...)
		dados := make([]byte, setores(n*64)*setor)
		copy(dados, fluxo)
		raizIni, raizTam = cadeia(setores(n*64)), uint32(n*64)
		corpo = append(corpo, dados...)
		fluxoIni = 0
	} else {
		dados := make([]byte, setores(len(fluxo))*setor)
		copy(dados, fluxo)
		fluxoIni = cadeia(setores(len(fluxo)))
		corpo = append(corpo, dados...)
	}
	for len(fat) < 128 {
		fat = append(fat, livre)
	}
	cab := make([]byte, setor)
	copy(cab, assinatura)
	binary.LittleEndian.PutUint16(cab[0x18:], 0x3E)
	binary.LittleEndian.PutUint16(cab[0x1A:], 3)
	binary.LittleEndian.PutUint16(cab[0x1C:], 0xFFFE)
	binary.LittleEndian.PutUint16(cab[0x1E:], 9)
	binary.LittleEndian.PutUint16(cab[0x20:], 6)
	binary.LittleEndian.PutUint32(cab[0x2C:], 1) // setores da FAT
	binary.LittleEndian.PutUint32(cab[0x30:], 1) // diretório
	binary.LittleEndian.PutUint32(cab[0x38:], 4096)
	binary.LittleEndian.PutUint32(cab[0x3C:], miniFATIni)
	if mini {
		binary.LittleEndian.PutUint32(cab[0x40:], 1)
	}
	binary.LittleEndian.PutUint32(cab[0x44:], fim)
	for i := 0; i < 109; i++ {
		binary.LittleEndian.PutUint32(cab[0x4C+i*4:], livre)
	}
	binary.LittleEndian.PutUint32(cab[0x4C:], 0)
	fatB := make([]byte, setor)
	for i, v := range fat[:128] {
		binary.LittleEndian.PutUint32(fatB[i*4:], v)
	}
	ent := func(nome string, tipo byte, filho, ini, tam uint32) []byte {
		e := make([]byte, 128)
		u := utf16.Encode([]rune(nome))
		for i, c := range u {
			binary.LittleEndian.PutUint16(e[i*2:], c)
		}
		binary.LittleEndian.PutUint16(e[0x40:], uint16(len(u)*2+2))
		e[0x42], e[0x43] = tipo, 1
		binary.LittleEndian.PutUint32(e[0x44:], livre)
		binary.LittleEndian.PutUint32(e[0x48:], livre)
		binary.LittleEndian.PutUint32(e[0x4C:], filho)
		binary.LittleEndian.PutUint32(e[0x74:], ini)
		binary.LittleEndian.PutUint32(e[0x78:], tam)
		return e
	}
	dir := append(ent("Root Entry", 5, 1, raizIni, raizTam), ent(nomeFluxo, 2, livre, fluxoIni, uint32(len(fluxo)))...)
	dir = append(dir, make([]byte, setor-len(dir))...)
	out := append(cab, fatB...)
	out = append(out, dir...)
	return append(out, corpo...)
}

// Excel 95 (como o relatório do ATM): textos de 8 bits na página 1252, RK,
// MULRK, NUMBER, fórmula de texto, lógico e erro; o gráfico embutido fica de
// fora. Pelo fluxo comum e pelo mini fluxo (arquivo pequeno).
func TestBIFF5(t *testing.T) {
	for _, c := range []struct {
		nome       string
		enchimento int
	}{{"fluxo comum", 400}, {"mini fluxo", 0}} {
		t.Run(c.nome, func(t *testing.T) {
			arq := ole("Book", livroBIFF5(c.enchimento))
			got := linhas(t, arq)
			want := []string{
				"Relatório analítico|2|¦¦Segurado: VALE[006088741000586]",
				"Relatório analítico|8|Filial¦¦¦¦Número¦¦¦¦¦Emissão",
				"Relatório analítico|9|¦¦¦3¦90653¦¦¦¦¦¦¦¦691654.92",
				"Relatório analítico|10|¦¦¦4¦90654¦¦¦¦¦20/10/2026 — “açúcar” €",
				"Relatório analítico|11|¦Total da Filial",
				"Relatório analítico|12|TRUE¦#N/A",
			}
			if len(got) < len(want) {
				t.Fatalf("linhas: %q", got)
			}
			for i, w := range want {
				if got[i] != w {
					t.Errorf("linha %d:\n tem  %q\n quer %q", i+1, got[i], w)
				}
			}
			if len(got) != len(want)+c.enchimento {
				t.Errorf("%d linhas, queria %d", len(got), len(want)+c.enchimento)
			}
			for _, l := range got {
				if strings.Contains(l, "gráfico") {
					t.Errorf("célula do gráfico embutido: %s", l)
				}
			}
		})
	}
}

// Arquivo que não é .xls, com senha ou do Excel 4: erro, não pânico.
func TestErros(t *testing.T) {
	if err := Percorrer([]byte("PK\x03\x04 não é xls"), func(string, int, []string) bool { return true }); !errors.Is(err, ErrInvalido) {
		t.Errorf("zip: %v", err)
	}
	protegido := livroBIFF5(0)
	protegido = append(protegido[:12], append(rec(recFilePass, make([]byte, 6)), protegido[12:]...)...)
	if err := Percorrer(ole("Book", protegido), func(string, int, []string) bool { return true }); !errors.Is(err, ErrProtegido) {
		t.Errorf("com senha: %v", err)
	}
	antigo := livroBIFF5(0)
	binary.LittleEndian.PutUint16(antigo[4:], 0x0400)
	if err := Percorrer(ole("Book", antigo), func(string, int, []string) bool { return true }); !errors.Is(err, ErrFormatoAntigo) {
		t.Errorf("Excel 4: %v", err)
	}
}

// O arquivo vem de fora: bytes trocados ao acaso nunca derrubam a leitura
// (erro ou o que der para ler), nem em laço de setores.
func TestArquivoCorrompido(t *testing.T) {
	b8, err := os.ReadFile("testdata/sintetica.xls")
	if err != nil {
		t.Fatal(err)
	}
	bases := [][]byte{b8, ole("Book", livroBIFF5(400)), ole("Book", livroBIFF5(0))}
	rnd := rand.New(rand.NewSource(1))
	for i := 0; i < 3000; i++ {
		base := bases[i%len(bases)]
		d := append([]byte(nil), base...)
		for k := 0; k < 1+rnd.Intn(12); k++ {
			p := rnd.Intn(len(d))
			if rnd.Intn(4) == 0 && p < 1024 {
				p = 0x2C + rnd.Intn(0x200-0x2C) // o cabeçalho e o começo
			}
			d[p] = byte(rnd.Intn(256))
		}
		if rnd.Intn(10) == 0 {
			d = d[:rnd.Intn(len(d))]
		}
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("pânico na mutação %d: %v", i, r)
				}
			}()
			_ = Percorrer(d, func(string, int, []string) bool { return true })
		}()
	}
}

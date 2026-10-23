// Package xls lê planilhas .xls (Excel 95 e 97-2003, formatos BIFF5 e
// BIFF8): o contêiner OLE2 (Compound File) e, dentro dele, os registros de
// célula de cada aba. Relatórios de outros sistemas (o do ATM, por exemplo)
// ainda saem em BIFF5.
// Só o que as telas precisam: o texto de cada célula (número sem formato,
// como o valor bruto do Excel). O arquivo vem de fora: toda leitura confere
// os limites, e cadeias de setores com laço ou fora do arquivo são recusadas.
package xls

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"

	"golang.org/x/text/encoding/charmap"
)

var (
	// ErrInvalido: não é um .xls ou está corrompido.
	ErrInvalido = errors.New("arquivo .xls inválido ou corrompido")
	// ErrProtegido: a pasta de trabalho tem senha.
	ErrProtegido = errors.New("arquivo .xls protegido por senha")
	// ErrFormatoAntigo: Excel 4 ou anterior (fora do contêiner OLE2).
	ErrFormatoAntigo = errors.New("formato .xls antigo (Excel 4 ou anterior)")
	// ErrGrande: abas, células ou textos demais.
	ErrGrande = errors.New("planilha .xls grande demais")
)

// Limites de uma leitura.
const (
	maxFluxo   = 64 << 20  // bytes do fluxo Workbook
	maxCelulas = 2_000_000 // células com valor em todas as abas
	maxAbas    = 256
	maxColunas = 256 // o BIFF8 tem até 256 colunas (IV)
)

var assinatura = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}

// EhXLS: os dados começam com a assinatura do Compound File (OLE2).
func EhXLS(dados []byte) bool { return bytes.HasPrefix(dados, assinatura) }

// Percorrer chama fn com cada linha de cada aba (na ordem das abas e das
// linhas, as vazias também). linha começa em 0; celulas vem sem as vazias
// do fim. fn devolve false para pular o resto da aba.
func Percorrer(dados []byte, fn func(aba string, linha int, celulas []string) bool) error {
	wb, err := fluxoWorkbook(dados)
	if err != nil {
		return err
	}
	lv, err := globais(wb)
	if err != nil {
		return err
	}
	total := 0
	for _, a := range lv.abas {
		cs, err := lv.celulasDaAba(wb, a.pos, maxCelulas-total)
		if err != nil {
			return err
		}
		total += len(cs)
		sort.Slice(cs, func(i, j int) bool {
			if cs[i].lin != cs[j].lin {
				return cs[i].lin < cs[j].lin
			}
			return cs[i].col < cs[j].col
		})
		k := 0
		ultima := -1
		if len(cs) > 0 {
			ultima = int(cs[len(cs)-1].lin)
		}
		for lin := 0; lin <= ultima; lin++ {
			var l []string
			for ; k < len(cs) && int(cs[k].lin) == lin; k++ {
				c := cs[k]
				if c.v == "" {
					continue
				}
				for len(l) <= int(c.col) {
					l = append(l, "")
				}
				l[c.col] = c.v
			}
			if !fn(a.nome, lin, l) {
				break
			}
		}
	}
	return nil
}

// ─────────────────────────────────────────────────────────────
//  COMPOUND FILE (OLE2)
// ─────────────────────────────────────────────────────────────

const (
	fimDaCadeia = 0xFFFFFFFE
	setorLivre  = 0xFFFFFFFF
)

type cfb struct {
	d          []byte
	setor      int // bytes por setor
	fat        []uint32
	miniFAT    []uint32
	mini       []byte // o mini fluxo (fluxos pequenos)
	miniCorte  uint32
	versao     uint16
	diretorios []entrada
}

type entrada struct {
	nome   string
	tipo   byte // 1 storage, 2 stream, 5 root
	inicio uint32
	tam    uint64
}

func u16(b []byte, p int) uint16 { return binary.LittleEndian.Uint16(b[p:]) }
func u32(b []byte, p int) uint32 { return binary.LittleEndian.Uint32(b[p:]) }

// setorEm: os bytes do setor sid (nil se fora do arquivo).
func (c *cfb) setorEm(sid uint32) []byte {
	ini := (int64(sid) + 1) * int64(c.setor)
	if sid >= fimDaCadeia-3 || ini < 0 || ini+int64(c.setor) > int64(len(c.d)) {
		return nil
	}
	return c.d[ini : ini+int64(c.setor)]
}

// cadeia: os setores a partir de ini, seguindo a tabela (com teto contra laço).
func cadeia(tabela []uint32, ini uint32) ([]uint32, error) {
	var out []uint32
	for s := ini; s != fimDaCadeia; {
		if int(s) >= len(tabela) || len(out) > len(tabela) {
			return nil, ErrInvalido
		}
		out = append(out, s)
		s = tabela[s]
	}
	return out, nil
}

// lerCadeia: os bytes dos setores da cadeia, cortados em tam (tam < 0: tudo).
func (c *cfb) lerCadeia(ini uint32, tam int64) ([]byte, error) {
	ss, err := cadeia(c.fat, ini)
	if err != nil {
		return nil, err
	}
	if int64(len(ss))*int64(c.setor) > maxFluxo+int64(c.setor) {
		return nil, ErrGrande
	}
	out := make([]byte, 0, len(ss)*c.setor)
	for _, s := range ss {
		b := c.setorEm(s)
		if b == nil {
			return nil, ErrInvalido
		}
		out = append(out, b...)
	}
	if tam >= 0 {
		if tam > int64(len(out)) {
			return nil, ErrInvalido
		}
		out = out[:tam]
	}
	return out, nil
}

func abrirCFB(d []byte) (*cfb, error) {
	if len(d) < 512 || !EhXLS(d) {
		return nil, ErrInvalido
	}
	c := &cfb{d: d, versao: u16(d, 0x1A)}
	switch u16(d, 0x1E) {
	case 9:
		c.setor = 512
	case 12:
		c.setor = 4096
	default:
		return nil, ErrInvalido
	}
	if u16(d, 0x20) != 6 {
		return nil, ErrInvalido
	}
	c.miniCorte = u32(d, 0x38)
	// DIFAT: os setores da FAT (109 no cabeçalho, o resto em cadeia própria).
	nFAT := int(u32(d, 0x2C))
	if nFAT <= 0 || nFAT > len(d)/c.setor+1 {
		return nil, ErrInvalido
	}
	var difat []uint32
	for i := 0; i < 109 && len(difat) < nFAT; i++ {
		difat = append(difat, u32(d, 0x4C+i*4))
	}
	prox, nDIF := u32(d, 0x44), int(u32(d, 0x48))
	for i := 0; len(difat) < nFAT && i < nDIF; i++ {
		b := c.setorEm(prox)
		if b == nil {
			return nil, ErrInvalido
		}
		por := c.setor/4 - 1
		for k := 0; k < por && len(difat) < nFAT; k++ {
			difat = append(difat, u32(b, k*4))
		}
		prox = u32(b, por*4)
	}
	if len(difat) < nFAT {
		return nil, ErrInvalido
	}
	for _, s := range difat {
		b := c.setorEm(s)
		if b == nil {
			return nil, ErrInvalido
		}
		for k := 0; k < c.setor; k += 4 {
			c.fat = append(c.fat, u32(b, k))
		}
	}
	// Diretório.
	dir, err := c.lerCadeia(u32(d, 0x30), -1)
	if err != nil {
		return nil, err
	}
	for p := 0; p+128 <= len(dir); p += 128 {
		e := dir[p : p+128]
		n := int(u16(e, 0x40))
		if n < 2 || n > 64 || n%2 != 0 {
			c.diretorios = append(c.diretorios, entrada{})
			continue
		}
		nome := make([]uint16, 0, n/2-1)
		for k := 0; k < n-2; k += 2 {
			nome = append(nome, u16(e, k))
		}
		en := entrada{nome: string(utf16.Decode(nome)), tipo: e[0x42], inicio: u32(e, 0x74), tam: binary.LittleEndian.Uint64(e[0x78:])}
		if c.versao == 3 {
			en.tam &= 0xFFFFFFFF // na versão 3, só os 32 bits de baixo valem
		}
		c.diretorios = append(c.diretorios, en)
	}
	if len(c.diretorios) == 0 || c.diretorios[0].tipo != 5 {
		return nil, ErrInvalido
	}
	// Mini FAT e mini fluxo (guardado no fluxo da entrada raiz).
	if n := u32(d, 0x40); n > 0 {
		b, err := c.lerCadeia(u32(d, 0x3C), -1)
		if err != nil {
			return nil, err
		}
		for k := 0; k+4 <= len(b); k += 4 {
			c.miniFAT = append(c.miniFAT, u32(b, k))
		}
		raiz := c.diretorios[0]
		if raiz.tam > maxFluxo {
			return nil, ErrGrande
		}
		if c.mini, err = c.lerCadeia(raiz.inicio, int64(raiz.tam)); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// fluxo: o conteúdo de uma entrada do tipo stream.
func (c *cfb) fluxo(e entrada) ([]byte, error) {
	if e.tam > maxFluxo {
		return nil, ErrGrande
	}
	if e.tam >= uint64(c.miniCorte) {
		return c.lerCadeia(e.inicio, int64(e.tam))
	}
	ss, err := cadeia(c.miniFAT, e.inicio)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(ss)*64)
	for _, s := range ss {
		ini := int(s) * 64
		if ini+64 > len(c.mini) {
			return nil, ErrInvalido
		}
		out = append(out, c.mini[ini:ini+64]...)
	}
	if e.tam > uint64(len(out)) {
		return nil, ErrInvalido
	}
	return out[:e.tam], nil
}

func fluxoWorkbook(d []byte) ([]byte, error) {
	c, err := abrirCFB(d)
	if err != nil {
		return nil, err
	}
	// "Workbook" no BIFF8; "Book" no BIFF5.
	for _, nome := range []string{"Workbook", "Book"} {
		for _, e := range c.diretorios {
			if e.tipo == 2 && strings.EqualFold(e.nome, nome) {
				return c.fluxo(e)
			}
		}
	}
	return nil, ErrInvalido
}

// ─────────────────────────────────────────────────────────────
//  BIFF5 E BIFF8
// ─────────────────────────────────────────────────────────────

const (
	recBOF        = 0x0809
	recEOF        = 0x000A
	recBoundSheet = 0x0085
	recSST        = 0x00FC
	recContinue   = 0x003C
	recFilePass   = 0x002F
	recCodePage   = 0x0042
	recLabelSST   = 0x00FD
	recNumber     = 0x0203
	recRK         = 0x027E
	recMulRK      = 0x00BD
	recLabel      = 0x0204
	recRString    = 0x00D6
	recFormula    = 0x0006
	recString     = 0x0207
	recBoolErr    = 0x0205
	recShrFmla    = 0x04BC
	recArray      = 0x0221
	recTable      = 0x0236
)

type registro struct {
	tipo uint16
	dado []byte
	pos  int // início do registro no fluxo
}

// registros a partir de pos, até o fim do fluxo (o que não cabe é ignorado).
func registros(wb []byte, pos int, fn func(r registro) bool) {
	for pos >= 0 && pos+4 <= len(wb) {
		t, n := u16(wb, pos), int(u16(wb, pos+2))
		if pos+4+n > len(wb) {
			return
		}
		if !fn(registro{tipo: t, dado: wb[pos+4 : pos+4+n], pos: pos}) {
			return
		}
		pos += 4 + n
	}
}

type aba struct {
	nome string
	pos  int
}

// livro: as abas, a tabela de textos compartilhados (SST, só no BIFF8) e
// como ler os textos de 8 bits do BIFF5 (página de código do arquivo).
type livro struct {
	abas  []aba
	sst   []string
	biff5 bool
	cp    *charmap.Charmap
}

// texto8: texto de 8 bits do BIFF5, na página de código do arquivo.
func (lv *livro) texto8(b []byte) string {
	s, err := lv.cp.NewDecoder().Bytes(b)
	if err != nil {
		return string(b)
	}
	return string(s)
}

// paginas: as páginas de código dos textos de 8 bits (BIFF5); sem o
// registro, vale a do Windows em português (1252).
var paginas = map[uint16]*charmap.Charmap{1252: charmap.Windows1252, 850: charmap.CodePage850, 437: charmap.CodePage437,
	1250: charmap.Windows1250, 28591: charmap.ISO8859_1, 32769: charmap.Windows1252}

// globais: as abas de planilha (com a posição do BOF de cada uma), a SST e
// a página de código.
func globais(wb []byte) (*livro, error) {
	if len(wb) < 8 || u16(wb, 0) != recBOF {
		return nil, ErrInvalido
	}
	lv := &livro{cp: charmap.Windows1252}
	switch u16(wb, 4) {
	case 0x0600:
	case 0x0500:
		lv.biff5 = true
	default:
		return nil, ErrFormatoAntigo
	}
	var sstSegs [][]byte
	var err error
	emSST := false
	registros(wb, 0, func(r registro) bool {
		if r.tipo != recContinue {
			emSST = false
		}
		switch r.tipo {
		case recFilePass:
			err = ErrProtegido
			return false
		case recBoundSheet:
			if len(r.dado) < 8 {
				return true
			}
			if r.dado[5] != 0 { // 0: planilha (gráfico, macro e VB ficam de fora)
				return true
			}
			var nome string
			if lv.biff5 {
				if n := int(r.dado[6]); 7+n <= len(r.dado) {
					nome = lv.texto8(r.dado[7 : 7+n])
				}
			} else {
				nome, _ = textoCurto(r.dado[6:])
			}
			if len(lv.abas) < maxAbas {
				lv.abas = append(lv.abas, aba{nome: nome, pos: int(u32(r.dado, 0))})
			}
		case recCodePage:
			if len(r.dado) >= 2 {
				if cp := paginas[u16(r.dado, 0)]; cp != nil {
					lv.cp = cp
				}
			}
		case recSST:
			sstSegs, emSST = [][]byte{r.dado}, true
		case recContinue:
			if emSST {
				sstSegs = append(sstSegs, r.dado)
			}
		case recEOF:
			return false
		}
		return true
	})
	if err != nil {
		return nil, err
	}
	lv.sst, err = lerSST(sstSegs)
	return lv, err
}

// textoCurto: ShortXLUnicodeString (cch de 1 byte, flags, caracteres).
func textoCurto(b []byte) (string, bool) {
	if len(b) < 2 {
		return "", false
	}
	n, alto := int(b[0]), b[1]&1 == 1
	return caracteres(b[2:], n, alto)
}

func caracteres(b []byte, n int, alto bool) (string, bool) {
	if alto {
		if len(b) < 2*n {
			return "", false
		}
		us := make([]uint16, n)
		for i := range us {
			us[i] = u16(b, 2*i)
		}
		return string(utf16.Decode(us)), true
	}
	if len(b) < n {
		return "", false
	}
	rs := make([]rune, n)
	for i := range rs {
		rs[i] = rune(b[i]) // Latin-1: o byte é o próprio código
	}
	return string(rs), true
}

// leitor de um registro que continua em registros CONTINUE.
type leitor struct {
	segs [][]byte
	i, p int
}

func (l *leitor) livre() bool {
	for l.i < len(l.segs) && l.p >= len(l.segs[l.i]) {
		l.i, l.p = l.i+1, 0
	}
	return l.i < len(l.segs)
}

func (l *leitor) byte() (byte, bool) {
	if !l.livre() {
		return 0, false
	}
	b := l.segs[l.i][l.p]
	l.p++
	return b, true
}

func (l *leitor) u16() (uint16, bool) {
	a, ok1 := l.byte()
	b, ok2 := l.byte()
	return uint16(a) | uint16(b)<<8, ok1 && ok2
}

func (l *leitor) u32() (uint32, bool) {
	a, ok1 := l.u16()
	b, ok2 := l.u16()
	return uint32(a) | uint32(b)<<16, ok1 && ok2
}

func (l *leitor) pular(n int) bool {
	for n > 0 {
		if !l.livre() {
			return false
		}
		k := min(n, len(l.segs[l.i])-l.p)
		l.p += k
		n -= k
	}
	return true
}

// texto: n caracteres; num CONTINUE no meio dos caracteres, o primeiro
// byte do registro novo traz de novo o flag de 16 bits.
func (l *leitor) texto(n int, alto bool) (string, bool) {
	var sb strings.Builder
	for n > 0 {
		if l.i >= len(l.segs) {
			return "", false
		}
		if l.p >= len(l.segs[l.i]) {
			l.i, l.p = l.i+1, 0
			if l.i >= len(l.segs) || len(l.segs[l.i]) == 0 {
				return "", false
			}
			alto = l.segs[l.i][0]&1 == 1
			l.p = 1
			continue
		}
		seg := l.segs[l.i][l.p:]
		passo := 1
		if alto {
			passo = 2
		}
		k := min(n, len(seg)/passo)
		if k == 0 {
			return "", false
		}
		s, _ := caracteres(seg, k, alto)
		sb.WriteString(s)
		l.p += k * passo
		n -= k
	}
	return sb.String(), true
}

// textoUnicode: XLUnicodeRichExtendedString (o da SST, do LABEL e do STRING).
func (l *leitor) textoUnicode() (string, bool) {
	n, ok := l.u16()
	if !ok {
		return "", false
	}
	f, ok := l.byte()
	if !ok {
		return "", false
	}
	runs, ext := 0, 0
	if f&0x08 != 0 {
		v, ok := l.u16()
		if !ok {
			return "", false
		}
		runs = int(v)
	}
	if f&0x04 != 0 {
		v, ok := l.u32()
		if !ok || v > maxFluxo {
			return "", false
		}
		ext = int(v)
	}
	s, ok := "", true
	if n > 0 {
		s, ok = l.texto(int(n), f&1 == 1)
	}
	if !ok || (runs > 0 && !l.pular(runs*4)) || (ext > 0 && !l.pular(ext)) {
		return "", false
	}
	return s, true
}

func lerSST(segs [][]byte) ([]string, error) {
	if len(segs) == 0 {
		return nil, nil
	}
	if len(segs[0]) < 8 {
		return nil, ErrInvalido
	}
	unicos := u32(segs[0], 4)
	l := &leitor{segs: segs, p: 8}
	out := make([]string, 0, min(int(unicos), 1<<16))
	for k := uint32(0); k < unicos; k++ {
		s, ok := l.textoUnicode()
		if !ok {
			break // SST cortada: os textos que vieram valem
		}
		out = append(out, s)
	}
	return out, nil
}

type celula struct {
	lin, col uint16
	v        string
}

func numeroTexto(f float64) string {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return ""
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// rk: o número compactado do RK/MULRK.
func rk(v uint32) float64 {
	var f float64
	if v&2 != 0 {
		f = float64(int32(v) >> 2)
	} else {
		f = math.Float64frombits(uint64(v&0xFFFFFFFC) << 32)
	}
	if v&1 != 0 {
		f /= 100
	}
	return f
}

var erros = map[byte]string{0x00: "#NULL!", 0x07: "#DIV/0!", 0x0F: "#VALUE!", 0x17: "#REF!", 0x1D: "#NAME?", 0x24: "#NUM!", 0x2A: "#N/A"}

// textoDaCelula: o texto do LABEL, RSTRING e STRING (segs: o registro e os
// CONTINUE): XLUnicodeString no BIFF8; cch de 2 bytes e os bytes na página
// de código no BIFF5.
func (lv *livro) textoDaCelula(segs [][]byte) (string, bool) {
	if !lv.biff5 {
		return (&leitor{segs: segs}).textoUnicode()
	}
	b := bytes.Join(segs, nil)
	if len(b) < 2 {
		return "", false
	}
	n := int(u16(b, 0))
	if 2+n > len(b) {
		return "", false
	}
	return lv.texto8(b[2 : 2+n]), true
}

// celulasDaAba: as células com valor da aba que começa em pos (sem os
// gráficos embutidos, que vêm entre BOF e EOF próprios).
func (lv *livro) celulasDaAba(wb []byte, pos int, teto int) ([]celula, error) {
	if pos < 0 || pos+4 > len(wb) || u16(wb, pos) != recBOF {
		return nil, ErrInvalido
	}
	var cs []celula
	var err error
	nivel := 0
	var formulaTexto *celula // FORMULA de texto: o valor vem no STRING seguinte
	var segs [][]byte        // STRING (e CONTINUE) em leitura
	add := func(lin, col uint16, v string) bool {
		if col >= maxColunas {
			return true
		}
		if len(cs) >= teto {
			err = ErrGrande
			return false
		}
		cs = append(cs, celula{lin, col, v})
		return true
	}
	fecharString := func() {
		if formulaTexto != nil && segs != nil {
			if s, ok := lv.textoDaCelula(segs); ok {
				add(formulaTexto.lin, formulaTexto.col, s)
			}
		}
		formulaTexto, segs = nil, nil
	}
	registros(wb, pos, func(r registro) bool {
		d := r.dado
		if r.tipo == recContinue && segs != nil {
			segs = append(segs, d)
			return true
		}
		// Entre a FORMULA de texto e o STRING com o valor podem vir a
		// fórmula compartilhada, a matriz ou a tabela.
		if segs != nil || (formulaTexto != nil && r.tipo != recString && r.tipo != recShrFmla && r.tipo != recArray && r.tipo != recTable) {
			fecharString()
		}
		switch r.tipo {
		case recBOF:
			nivel++
			return true
		case recEOF:
			nivel--
			return nivel > 0
		}
		if nivel != 1 {
			return true
		}
		switch r.tipo {
		case recLabelSST:
			if len(d) >= 10 {
				if i := int(u32(d, 6)); i < len(lv.sst) {
					return add(u16(d, 0), u16(d, 2), lv.sst[i])
				}
			}
		case recNumber:
			if len(d) >= 14 {
				return add(u16(d, 0), u16(d, 2), numeroTexto(math.Float64frombits(binary.LittleEndian.Uint64(d[6:]))))
			}
		case recRK:
			if len(d) >= 10 {
				return add(u16(d, 0), u16(d, 2), numeroTexto(rk(u32(d, 6))))
			}
		case recMulRK:
			if len(d) >= 6 {
				lin, col := u16(d, 0), u16(d, 2)
				for k := 0; 4+k*6+6 <= len(d)-2; k++ {
					if !add(lin, col+uint16(k), numeroTexto(rk(u32(d, 4+k*6+2)))) {
						return false
					}
				}
			}
		case recLabel, recRString:
			if len(d) >= 8 {
				if s, ok := lv.textoDaCelula([][]byte{d[6:]}); ok {
					return add(u16(d, 0), u16(d, 2), s)
				}
			}
		case recBoolErr:
			if len(d) >= 8 {
				v := "FALSE"
				switch {
				case d[7] != 0:
					v = erros[d[6]]
				case d[6] != 0:
					v = "TRUE"
				}
				return add(u16(d, 0), u16(d, 2), v)
			}
		case recFormula:
			if len(d) >= 14 {
				lin, col := u16(d, 0), u16(d, 2)
				if d[12] != 0xFF || d[13] != 0xFF {
					return add(lin, col, numeroTexto(math.Float64frombits(binary.LittleEndian.Uint64(d[6:]))))
				}
				switch d[6] {
				case 0:
					formulaTexto = &celula{lin: lin, col: col}
				case 1:
					v := "FALSE"
					if d[8] != 0 {
						v = "TRUE"
					}
					return add(lin, col, v)
				case 2:
					return add(lin, col, erros[d[8]])
				}
			}
		case recString:
			if formulaTexto != nil {
				segs = [][]byte{d}
			}
		}
		return true
	})
	fecharString()
	return cs, err
}

// Package impressao monta a folha da programação de carregamentos do WMS
// (30/11/2026): A4 deitado, em PDF, no modelo da planilha de programação
// da unidade. Faixa do título, uma seção por tipo de carregamento (e a das
// transferências), cada uma com o cabeçalho das colunas e as cargas; no
// rodapé, as observações do embarque e a tabela de pesos de referência.
// Sem banco nem HTTP: quem chama monta a Folha.
package impressao

import (
	"strconv"
	"strings"

	"aslam/internal/relpdf"
)

// Folha: tudo o que vai impresso.
type Folha struct {
	Titulo  string // "PROGRAMAÇÃO DE CARREGAMENTOS UNIDADE MATUPÁ 30/11/2026"
	Filtros string // os filtros da tela, quando há (vazio: a lista inteira)
	Emissao string // "Emitido em 30/11/2026 15:42 por Fulano"
	Secoes  []Secao
	Notas   []string // observações do embarque, uma por carga
	Pesos   []Peso
	Vazio   string // sem nenhuma carga: o aviso no lugar das seções
}

// Secao: uma faixa verde e as cargas dela.
type Secao struct {
	Titulo string
	Linhas []Linha
}

// Linha: uma carga, já no texto da folha.
type Linha struct {
	Data, Veiculo, Cliente, Mercado, Destino, Romaneio, Container string
	Motorista, Transportadora, Placa, HEntrada, HSaida, Status    string
	Liberado                                                      bool // liberada ou saiu: o status em verde
}

// Peso: uma linha da tabela de pesos de referência; Veiculo pinta de azul
// (tipo de veículo), senão de vermelho (destino, como no modelo).
type Peso struct {
	Nome, Valor string
	Veiculo     bool
}

// Cores do modelo.
var (
	corTitulo    = relpdf.Hex("#196B24")
	corSecao     = relpdf.Hex("#47D45A")
	corCabecalho = relpdf.Hex("#F6C6AD")
	corVerdeCl   = relpdf.Hex("#DAF2D0")
	corLiberado  = relpdf.Hex("#00B050")
	corMercado   = relpdf.Hex("#E00000")
	corNota      = relpdf.Hex("#E00000")
	corAzul      = relpdf.Hex("#00B0F0")
	corVermelho  = relpdf.Hex("#C00000")
	corGrade     = relpdf.Hex("#1A1A1A")
	corTexto     = relpdf.Hex("#111111")
	corBranco    = relpdf.Hex("#FFFFFF")
	corCinza     = relpdf.Hex("#6B7280")
)

// coluna: título, peso da largura (as do modelo, ajustadas) e se o fundo
// é o verde-claro do modelo.
type coluna struct {
	titulo string
	peso   float64
	verde  bool
}

var colunas = []coluna{
	{"DATA", 7, true}, {"TIPO VEÍCULO", 15, true}, {"CLIENTE", 32, true}, {"MI/ME", 7, true},
	{"CIDADE/PAÍS DESTINO", 20, true}, {"ROMANEIO", 17, true}, {"Nº CONTAINER", 16, true},
	{"MOTORISTA", 26, false}, {"TRANSPORTADORA", 21, true}, {"PLACA", 19, false},
	{"HR ENTR. BALANÇA", 11.5, false}, {"HR SAÍDA BALANÇA", 11.5, false}, {"STATUS", 38, false},
}

func (l Linha) celulas() []string {
	return []string{l.Data, l.Veiculo, l.Cliente, l.Mercado, l.Destino, l.Romaneio, l.Container,
		l.Motorista, l.Transportadora, l.Placa, l.HEntrada, l.HSaida, l.Status}
}

const (
	margem    = 18.0 // 0,25" como o modelo
	topo      = 22.0
	base      = 28.0 // espaço do rodapé da página
	tam       = 6.4  // texto das células (negrito, como o modelo)
	tamCab    = 6.0
	entre     = 7.4 // entrelinha
	pad       = 1.6
	maxLinhas = 3 // linhas de texto numa célula; o resto é cortado com "…"
)

type pagina struct {
	d    *relpdf.Doc
	f    Folha
	y    float64
	larg []float64
	w, h float64
}

// PDF gera a folha.
func PDF(f Folha) []byte {
	d := relpdf.NovoDeitado(f.Titulo)
	w, h := d.Tamanho()
	p := &pagina{d: d, f: f, w: w, h: h}
	total := 0.0
	for _, c := range colunas {
		total += c.peso
	}
	for _, c := range colunas {
		p.larg = append(p.larg, (w-2*margem)*c.peso/total)
	}
	p.cabecalhoPagina(false)
	if len(f.Secoes) == 0 {
		p.d.Texto(margem, p.y+12, 9, true, corTexto, f.Vazio)
		p.y += 22
	}
	for _, s := range f.Secoes {
		p.secao(s)
	}
	p.rodapeFolha()
	p.numerar()
	return d.Bytes()
}

// cabecalhoPagina: a faixa do título (e, numa continuação, o aviso).
func (p *pagina) cabecalhoPagina(continua bool) {
	p.y = topo
	alt := 15.0
	p.d.Retangulo(margem, p.y, p.w-2*margem, alt, corTitulo)
	t := p.f.Titulo
	if continua {
		t += " (continuação)"
	}
	p.d.TextoCentro(p.w/2, p.y+10.4, 9.5, true, corBranco, t)
	p.y += alt
	if p.f.Filtros != "" {
		p.d.Texto(margem, p.y+8, 6.5, false, corCinza, p.f.Filtros)
		p.y += 10
	}
	p.y += 4
}

func (p *pagina) novaPagina() {
	p.d.Pagina()
	p.cabecalhoPagina(true)
}

// cabe: há espaço para alt na página; senão, abre outra.
func (p *pagina) cabe(alt float64) bool {
	if p.y+alt <= p.h-base {
		return true
	}
	p.novaPagina()
	return false
}

func (p *pagina) faixaSecao(titulo string) {
	alt := 10.5
	p.d.Retangulo(margem, p.y, p.w-2*margem, alt, corSecao)
	p.d.TextoCentro(p.w/2, p.y+7.6, 7.4, true, corTexto, titulo)
	p.y += alt
}

func (p *pagina) cabecalhoColunas() {
	linhas := make([][]string, len(colunas))
	n := 1
	for i, c := range colunas {
		linhas[i] = p.quebrar(c.titulo, p.larg[i]-2*pad, tamCab, 2)
		n = max(n, len(linhas[i]))
	}
	alt := float64(n)*entre + 2*pad
	x := margem
	for i := range colunas {
		p.d.Retangulo(x, p.y, p.larg[i], alt, corCabecalho)
		p.textoCelula(x, p.y, p.larg[i], alt, linhas[i], tamCab, corTexto)
		x += p.larg[i]
	}
	p.grade(p.y, alt)
	p.y += alt
}

// secao: a faixa, o cabeçalho e as cargas; na troca de página, repete a
// faixa (continuação) e o cabeçalho.
func (p *pagina) secao(s Secao) {
	p.y += 6
	p.cabe(10.5 + 2*entre + 2*pad + entre + 2*pad) // faixa, cabeçalho e uma linha juntos
	p.faixaSecao(s.Titulo)
	p.cabecalhoColunas()
	for _, l := range s.Linhas {
		cel := l.celulas()
		linhas := make([][]string, len(cel))
		n := 1
		for i, v := range cel {
			linhas[i] = p.quebrar(v, p.larg[i]-2*pad, tam, maxLinhas)
			n = max(n, len(linhas[i]))
		}
		alt := float64(n)*entre + 2*pad
		if !p.cabe(alt) {
			p.faixaSecao(s.Titulo + " (continuação)")
			p.cabecalhoColunas()
		}
		x := margem
		for i, c := range colunas {
			cor := corTexto
			switch {
			case i == 12 && l.Liberado:
				p.d.Retangulo(x, p.y, p.larg[i], alt, corLiberado)
				cor = corBranco
			case c.verde:
				p.d.Retangulo(x, p.y, p.larg[i], alt, corVerdeCl)
			}
			if i == 3 {
				cor = corMercado
			}
			p.textoCelula(x, p.y, p.larg[i], alt, linhas[i], tam, cor)
			x += p.larg[i]
		}
		p.grade(p.y, alt)
		p.y += alt
	}
}

// grade: as linhas de uma faixa de células (topo, base e divisões).
func (p *pagina) grade(y, alt float64) {
	x0, x1 := margem, p.w-margem
	p.d.Linha(x0, y, x1, y, 0.5, corGrade)
	p.d.Linha(x0, y+alt, x1, y+alt, 0.5, corGrade)
	x := x0
	p.d.Linha(x, y, x, y+alt, 0.5, corGrade)
	for _, l := range p.larg {
		x += l
		p.d.Linha(x, y, x, y+alt, 0.5, corGrade)
	}
}

// textoCelula: as linhas centradas na célula (como o modelo).
func (p *pagina) textoCelula(x, y, larg, alt float64, linhas []string, t float64, cor relpdf.Cor) {
	if len(linhas) == 0 {
		return
	}
	y0 := y + (alt-float64(len(linhas))*entre)/2 + entre - 1.9
	for i, s := range linhas {
		p.d.TextoCentro(x+larg/2, y0+float64(i)*entre, t, true, cor, s)
	}
}

// quebrar: o texto em até max linhas que cabem em larg; a palavra maior que
// a célula e a última linha que sobra são cortadas com "…".
func (p *pagina) quebrar(s string, larg, t float64, max int) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	ls := p.d.Quebrar(s, larg, t, true)
	for i := range ls {
		ls[i] = p.d.Caber(ls[i], larg, t, true)
	}
	if len(ls) > max {
		ult := strings.Join(ls[max-1:], " ")
		ls = append(ls[:max-1], p.d.Caber(ult, larg, t, true))
	}
	return ls
}

// rodapeFolha: as observações do embarque (à esquerda, em vermelho) e a
// tabela de pesos de referência (à direita), como no modelo.
func (p *pagina) rodapeFolha() {
	if len(p.f.Notas) == 0 && len(p.f.Pesos) == 0 {
		return
	}
	larg := p.w - 2*margem
	lPeso, lNota := 0.0, larg
	if len(p.f.Pesos) > 0 {
		lPeso = 190.0
		lNota = larg - lPeso - 24
	}
	altPeso := 11.0
	// Altura das notas, para ver se o bloco cabe junto com os pesos.
	var blocos [][]string
	altNotas := 0.0
	for _, n := range p.f.Notas {
		ls := p.d.Quebrar(n, lNota-8, 6.6, true)
		blocos = append(blocos, ls)
		altNotas += float64(len(ls))*entre + 2*pad + 1
	}
	p.y += 12
	alt := altNotas
	if a := float64(len(p.f.Pesos)) * altPeso; a > alt {
		alt = a
	}
	if p.y+min(alt, 120) > p.h-base { // começa numa página nova se nem o começo cabe
		p.novaPagina()
	}
	y0 := p.y
	// Pesos, à direita do bloco de notas.
	if len(p.f.Pesos) > 0 {
		x := margem + larg - lPeso
		y := y0
		for _, pe := range p.f.Pesos {
			cor := corVermelho
			if pe.Veiculo {
				cor = corAzul
			}
			p.d.Retangulo(x, y, lPeso, altPeso, cor)
			p.d.Linha(x, y, x+lPeso, y, 0.6, corBranco)
			p.d.TextoCentro(x+lPeso*0.55/2, y+7.7, 7, true, corBranco, p.d.Caber(strings.ToUpper(pe.Nome), lPeso*0.55-4, 7, true))
			p.d.TextoCentro(x+lPeso*0.55+lPeso*0.45/2, y+7.7, 7, true, corBranco, p.d.Caber(strings.ToUpper(pe.Valor), lPeso*0.45-4, 7, true))
			p.d.Linha(x+lPeso*0.55, y, x+lPeso*0.55, y+altPeso, 0.6, corBranco)
			y += altPeso
		}
	}
	// Notas, uma faixa verde-clara por carga.
	y := y0
	for _, ls := range blocos {
		a := float64(len(ls))*entre + 2*pad
		if y+a > p.h-base {
			p.d.Pagina()
			p.cabecalhoPagina(true)
			y = p.y
		}
		p.d.Retangulo(margem, y, lNota, a, corVerdeCl)
		p.d.Linha(margem, y+a, margem+lNota, y+a, 0.5, corGrade)
		p.d.Linha(margem, y, margem+lNota, y, 0.5, corGrade)
		p.d.Linha(margem, y, margem, y+a, 0.5, corGrade)
		p.d.Linha(margem+lNota, y, margem+lNota, y+a, 0.5, corGrade)
		for i, s := range ls {
			p.d.Texto(margem+4, y+pad+entre*float64(i+1)-1.9, 6.6, true, corNota, s)
		}
		y += a
	}
	p.y = max(y, y0+float64(len(p.f.Pesos))*altPeso)
}

// numerar: a emissão e "página x de n" no pé de cada página.
func (p *pagina) numerar() {
	n := p.d.Paginas()
	for i := 0; i < n; i++ {
		p.d.NaPagina(i)
		p.d.Texto(margem, p.h-12, 6.5, false, corCinza, p.f.Emissao)
		p.d.TextoDireita(p.w-margem, p.h-12, 6.5, false, corCinza, "página "+strconv.Itoa(i+1)+" de "+strconv.Itoa(n))
	}
}

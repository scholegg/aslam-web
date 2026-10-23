package averbacao

import (
	"sort"
	"strings"
)

// Situacao do dia de uma unidade na conferência.
type Situacao string

const (
	Confere     Situacao = "confere"      // averbado = faturamento das categorias
	AMais       Situacao = "a_mais"       // averbado maior: algo fora das categorias foi averbado
	AMenos      Situacao = "a_menos"      // averbado menor: algo faturado não foi averbado
	SemAverbado Situacao = "sem_averbado" // o averbado do dia não foi informado
)

// Situacoes na ordem dos indicadores.
var Situacoes = []Situacao{Confere, AMais, AMenos, SemAverbado}

// Nome da situação nas telas.
func (s Situacao) Nome() string {
	switch s {
	case Confere:
		return "Confere"
	case AMais:
		return "Averbado a mais"
	case AMenos:
		return "Averbado a menos"
	case SemAverbado:
		return "Sem averbado"
	}
	return string(s)
}

// Tom: a cor da situação (classes tone-* do Aslam).
func (s Situacao) Tom() string {
	switch s {
	case Confere:
		return "pos"
	case AMais:
		return "warn"
	case AMenos:
		return "crit"
	}
	return "muted"
}

// NomeUnidade: o nome da unidade da nota.
func (n Nota) NomeUnidade() string {
	if u, ok := UnidadePorKey(n.Unidade); ok {
		return u.Nome
	}
	return n.Unidade
}

// Linha: o dia de uma unidade conferido.
type Linha struct {
	Unidade      Unidade
	Data         string
	Faturamento  float64 // das categorias (verificável)
	Verificaveis []Nota  // notas que entram no faturamento
	ForaDaRegra  []Nota  // notas (ou parte delas) fora da regra
	Averbado     *float64
	Situacao     Situacao
	Explicam     []Nota // notas cuja soma é exatamente a diferença
	Explicada    bool
}

// ID: "avb-sinop-20261009".
func (l *Linha) ID() string {
	return "avb-" + l.Unidade.Key + "-" + strings.ReplaceAll(l.Data, "-", "")
}

// Chave: "sinop|2026-10-09" (o campo do averbado).
func (l *Linha) Chave() string { return ChaveDia(l.Unidade.Key, l.Data) }

// Diferenca: averbado − faturamento (nil sem averbado).
func (l *Linha) Diferenca() *float64 {
	if l.Averbado == nil {
		return nil
	}
	v := arred(*l.Averbado - l.Faturamento)
	return &v
}

// DiferencaTom: "zero", "falta" (averbado menor), "sobra" (maior) ou vazio.
func (l *Linha) DiferencaTom() string {
	d := l.Diferenca()
	switch {
	case d == nil:
		return ""
	case centavos(*d) == 0:
		return "zero"
	case *d < 0:
		return "falta"
	}
	return "sobra"
}

// Fora: a soma do que ficou fora da regra no dia.
func (l *Linha) Fora() float64 {
	s := 0.0
	for _, n := range l.ForaDaRegra {
		s += n.Fora
	}
	return arred(s)
}

// Explica: a nota é uma das que explicam a diferença.
func (l *Linha) Explica(n Nota) bool {
	for _, x := range l.Explicam {
		if x.Numero == n.Numero && x.Serie == n.Serie {
			return true
		}
	}
	return false
}

// TotalUnidade: a conferência de uma unidade no período.
type TotalUnidade struct {
	U                                 Unidade
	Faturamento, Averbado, Diferenca  float64 // nos dias com averbado informado
	SemAverbado                       float64 // faturamento dos dias sem averbado
	AverbadoFora, NaoAverbado         float64 // notas identificadas
	Conferem, AMais, AMenos, SemAverb int
}

// Barra: um item do gráfico (rótulo, valor e quantas notas).
type Barra struct {
	Rotulo string
	Valor  float64
	Notas  int
}

// Conferencia: o resultado de comparar o faturamento com o averbado.
type Conferencia struct {
	Arquivo                           *Arquivo
	Linhas                            []*Linha
	Faturamento                       float64 // todas as notas das categorias
	Conferido, Averbado, Diferenca    float64 // nos dias com averbado informado
	SemAverbado                       float64 // faturamento dos dias sem averbado
	Contagem                          map[Situacao]int
	PorUnidade                        []TotalUnidade
	AverbadasFora                     []Nota   // fora das categorias e averbadas (prováveis)
	NaoAverbadas                      []Nota   // das categorias e não averbadas (prováveis)
	SemExplicacao                     []*Linha // diferença sem combinação exata de notas
	PorMotivo                         []Barra  // averbadas fora, por categoria
	TotalAverbadasFora, TotalNaoAverb float64
}

// maxPorMotivo: barras do gráfico de motivos; o resto vira "Outras".
const maxPorMotivo = 7

// Conferir compara, dia a dia e por unidade, o faturamento das categorias
// com o averbado informado (chave "unidade|data"). Na diferença, procura as
// notas que a explicam: sobra (averbado a mais) entre as notas fora da
// regra do dia; falta (a menos) entre as notas das categorias do dia.
func Conferir(a *Arquivo, averbados map[string]float64) *Conferencia {
	c := &Conferencia{Arquivo: a, Contagem: map[Situacao]int{}}
	linhas := map[string]*Linha{}
	pegar := func(unidade, data string) *Linha {
		k := ChaveDia(unidade, data)
		if l := linhas[k]; l != nil {
			return l
		}
		u, ok := UnidadePorKey(unidade)
		if !ok {
			return nil
		}
		l := &Linha{Unidade: u, Data: data}
		linhas[k] = l
		return l
	}
	for _, n := range a.Notas {
		l := pegar(n.Unidade, n.Data)
		if l == nil {
			continue
		}
		if n.Verificavel > 0 {
			l.Verificaveis = append(l.Verificaveis, n)
			l.Faturamento += n.Verificavel
		}
		if n.Fora > 0 {
			l.ForaDaRegra = append(l.ForaDaRegra, n)
		}
	}
	for k, v := range averbados {
		unidade, data, ok := strings.Cut(k, "|")
		if t, valida := lerData(data); !ok || !valida || t.Format("2006-01-02") != data {
			continue
		}
		if l := pegar(unidade, data); l != nil {
			v := arred(v)
			l.Averbado = &v
		}
	}
	ordemU := map[string]int{}
	for i, u := range Unidades {
		ordemU[u.Key] = i
	}
	for _, l := range linhas {
		c.Linhas = append(c.Linhas, l)
	}
	sort.Slice(c.Linhas, func(i, j int) bool {
		if c.Linhas[i].Data != c.Linhas[j].Data {
			return c.Linhas[i].Data < c.Linhas[j].Data
		}
		return ordemU[c.Linhas[i].Unidade.Key] < ordemU[c.Linhas[j].Unidade.Key]
	})

	totais := map[string]*TotalUnidade{}
	for _, u := range Unidades {
		totais[u.Key] = &TotalUnidade{U: u}
	}
	motivos := map[string]*Barra{}
	for _, l := range c.Linhas {
		l.Faturamento = arred(l.Faturamento)
		t := totais[l.Unidade.Key]
		c.Faturamento += l.Faturamento
		dif := l.Diferenca()
		switch {
		case dif == nil:
			l.Situacao = SemAverbado
			c.SemAverbado += l.Faturamento
			t.SemAverbado += l.Faturamento
			t.SemAverb++
		case centavos(*dif) == 0:
			l.Situacao = Confere
			t.Conferem++
		case *dif > 0:
			l.Situacao = AMais
			t.AMais++
			l.Explicam, l.Explicada = explicar(l.ForaDaRegra, *dif, func(n Nota) float64 { return n.Fora })
			for _, n := range l.Explicam {
				c.AverbadasFora = append(c.AverbadasFora, n)
				c.TotalAverbadasFora += n.Fora
				t.AverbadoFora += n.Fora
				b := motivos[n.MotivoFora()]
				if b == nil {
					b = &Barra{Rotulo: n.MotivoFora()}
					motivos[b.Rotulo] = b
				}
				b.Valor += n.Fora
				b.Notas++
			}
		default:
			l.Situacao = AMenos
			t.AMenos++
			l.Explicam, l.Explicada = explicar(l.Verificaveis, -*dif, func(n Nota) float64 { return n.Verificavel })
			for _, n := range l.Explicam {
				c.NaoAverbadas = append(c.NaoAverbadas, n)
				c.TotalNaoAverb += n.Verificavel
				t.NaoAverbado += n.Verificavel
			}
		}
		if dif != nil {
			c.Conferido += l.Faturamento
			c.Averbado += *l.Averbado
			t.Faturamento += l.Faturamento
			t.Averbado += *l.Averbado
			if centavos(*dif) != 0 && !l.Explicada {
				c.SemExplicacao = append(c.SemExplicacao, l)
			}
		}
		c.Contagem[l.Situacao]++
	}
	c.Faturamento, c.Conferido, c.Averbado, c.SemAverbado = arred(c.Faturamento), arred(c.Conferido), arred(c.Averbado), arred(c.SemAverbado)
	c.Diferenca = arred(c.Averbado - c.Conferido)
	c.TotalAverbadasFora, c.TotalNaoAverb = arred(c.TotalAverbadasFora), arred(c.TotalNaoAverb)
	for _, u := range Unidades {
		t := totais[u.Key]
		t.Faturamento, t.Averbado, t.SemAverbado = arred(t.Faturamento), arred(t.Averbado), arred(t.SemAverbado)
		t.Diferenca = arred(t.Averbado - t.Faturamento)
		t.AverbadoFora, t.NaoAverbado = arred(t.AverbadoFora), arred(t.NaoAverbado)
		c.PorUnidade = append(c.PorUnidade, *t)
	}
	for _, b := range motivos {
		b.Valor = arred(b.Valor)
		c.PorMotivo = append(c.PorMotivo, *b)
	}
	sort.Slice(c.PorMotivo, func(i, j int) bool { return c.PorMotivo[i].Valor > c.PorMotivo[j].Valor })
	if len(c.PorMotivo) > maxPorMotivo {
		outras := Barra{Rotulo: "Outras categorias"}
		for _, b := range c.PorMotivo[maxPorMotivo-1:] {
			outras.Valor += b.Valor
			outras.Notas += b.Notas
		}
		outras.Valor = arred(outras.Valor)
		c.PorMotivo = append(c.PorMotivo[:maxPorMotivo-1], outras)
	}
	return c
}

// explicar: as notas cujos valores somam exatamente alvo (±1 centavo).
func explicar(notas []Nota, alvo float64, valor func(Nota) float64) ([]Nota, bool) {
	vs := make([]int64, len(notas))
	for i, n := range notas {
		vs[i] = centavos(valor(n))
	}
	idx := combinacao(vs, centavos(alvo), 8)
	if idx == nil {
		return nil, false
	}
	out := make([]Nota, 0, len(idx))
	for _, i := range idx {
		out = append(out, notas[i])
	}
	return out, true
}

// combinacao: os índices de valores cuja soma é alvo (±1 centavo), com o
// menor número de itens até maxItens; nil se não há (ou se a busca passa do
// limite, para não travar a tela com dias de muitas notas).
func combinacao(valores []int64, alvo int64, maxItens int) []int {
	if alvo <= 0 {
		return nil
	}
	type v struct {
		i int
		c int64
	}
	var vs []v
	for i, c := range valores {
		if c > 0 {
			vs = append(vs, v{i, c})
		}
	}
	sort.Slice(vs, func(a, b int) bool { return vs[a].c > vs[b].c })
	resto := make([]int64, len(vs)+1) // soma de vs[k:]
	for k := len(vs) - 1; k >= 0; k-- {
		resto[k] = resto[k+1] + vs[k].c
	}
	nos := 0
	const limite = 2_000_000
	var escolhidos []int
	var busca func(k int, falta int64, cabe int) bool
	busca = func(k int, falta int64, cabe int) bool {
		if falta >= -1 && falta <= 1 {
			return true
		}
		if cabe == 0 || nos > limite {
			return false
		}
		for j := k; j < len(vs); j++ {
			nos++
			if resto[j] < falta-1 {
				return false // nem tudo o que sobra alcança
			}
			if vs[j].c > falta+1 {
				continue
			}
			escolhidos = append(escolhidos, vs[j].i)
			if busca(j+1, falta-vs[j].c, cabe-1) {
				return true
			}
			escolhidos = escolhidos[:len(escolhidos)-1]
		}
		return false
	}
	for n := 1; n <= maxItens && nos <= limite; n++ {
		escolhidos = escolhidos[:0]
		if busca(0, alvo, n) {
			out := append([]int(nil), escolhidos...)
			sort.Ints(out)
			return out
		}
	}
	return nil
}

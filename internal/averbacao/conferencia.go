package averbacao

import (
	"fmt"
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

// TipoOcorrencia: o que uma nota faz na diferença entre o faturado e o
// averbado, pelo relatório do ATM (nota a nota).
type TipoOcorrencia string

const (
	NaoAverbada    TipoOcorrencia = "nao_averbada"    // das categorias e sem averbação
	AverbadaFora   TipoOcorrencia = "averbada_fora"   // fora das categorias e averbada
	OutroDia       TipoOcorrencia = "outro_dia"       // emitida num dia, embarcada (averbada) em outro
	ForaDoPeriodo  TipoOcorrencia = "fora_do_periodo" // averbada, emitida fora do período do relatório do ERP
	SemNotaNoERP   TipoOcorrencia = "sem_nota"        // averbada, emitida no período e fora do relatório do ERP
	NaoTransmitida TipoOcorrencia = "nao_transmitida" // averbada e não transmitida no ERP
	ValorDiferente TipoOcorrencia = "valor"           // averbada por valor diferente do faturado
	SoDDR          TipoOcorrencia = "ddr"             // das categorias e averbada só com R$ 0,01 (DDR)
	EmDobro        TipoOcorrencia = "em_dobro"        // averbada mais de uma vez
)

// tiposOcorrencia na ordem dos resumos.
var tiposOcorrencia = []TipoOcorrencia{NaoAverbada, NaoTransmitida, SoDDR, ValorDiferente, AverbadaFora, EmDobro, SemNotaNoERP, OutroDia, ForaDoPeriodo}

// Nome do tipo nas telas.
func (t TipoOcorrencia) Nome() string {
	switch t {
	case NaoAverbada:
		return "Não averbada"
	case AverbadaFora:
		return "Averbada fora das categorias"
	case OutroDia:
		return "Averbada em outro dia"
	case ForaDoPeriodo:
		return "Emitida fora do período"
	case SemNotaNoERP:
		return "Fora do relatório do ERP"
	case NaoTransmitida:
		return "Não transmitida no ERP"
	case ValorDiferente:
		return "Valor averbado diferente"
	case SoDDR:
		return "Averbada como DDR"
	case EmDobro:
		return "Averbada mais de uma vez"
	}
	return string(t)
}

// Curto: o tipo no resumo da linha.
func (t TipoOcorrencia) Curto() string {
	switch t {
	case NaoAverbada:
		return "não averbada"
	case AverbadaFora:
		return "fora das categorias"
	case OutroDia:
		return "outro dia"
	case ForaDoPeriodo:
		return "emitida fora do período"
	case SemNotaNoERP:
		return "fora do relatório do ERP"
	case NaoTransmitida:
		return "não transmitida"
	case ValorDiferente:
		return "valor diferente"
	case SoDDR:
		return "DDR"
	case EmDobro:
		return "em dobro"
	}
	return string(t)
}

// Sigla: o tipo bem curto (a coluna do PDF).
func (t TipoOcorrencia) Sigla() string {
	switch t {
	case NaoAverbada:
		return "não averb."
	case AverbadaFora:
		return "fora categ."
	case ForaDoPeriodo:
		return "fora período"
	case SemNotaNoERP:
		return "sem nota ERP"
	case NaoTransmitida:
		return "não transm."
	case ValorDiferente:
		return "valor dif."
	}
	return t.Curto()
}

// Tom: a cor do tipo.
func (t TipoOcorrencia) Tom() string {
	switch t {
	case NaoAverbada, NaoTransmitida:
		return "crit"
	case OutroDia, ForaDoPeriodo:
		return "info"
	}
	return "warn"
}

// Ocorrencia: uma nota na diferença de um dia (pelo ATM). A soma das
// ocorrências do dia é a diferença (averbado − faturamento).
type Ocorrencia struct {
	Tipo    TipoOcorrencia
	Nota    Nota    // a do ERP (ou a montada da averbação, quando ela não está no ERP)
	Data    string  // o dia (linha) em que pesa
	Valor   float64 // + averbado a mais, − a menos
	Detalhe string
	listar  bool // entra na lista geral (cada nota aparece uma vez)
}

// Marca: a nota no ATM, nas notas do dia.
type Marca struct{ Texto, Tom string }

// Apontada: uma nota das listas de averbadas fora das categorias e de não
// averbadas.
type Apontada struct {
	Nota
	Valor   float64 // o averbado (fora das categorias) ou o faturado (não averbada)
	Certa   bool    // pelo ATM; sem ele, provável (a soma bate com a diferença do dia)
	Detalhe string
}

// ResumoTipo: as notas de um tipo numa linha ("fora das categorias: 90787, 90817").
type ResumoTipo struct {
	Tipo    TipoOcorrencia
	Numeros string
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
	Explicam     []Nota // notas cuja soma é exatamente a diferença (sem o ATM)
	Explicada    bool
	// Pelo relatório do ATM: o averbado vem dele e a diferença, nota a nota.
	ATM         bool
	Casco       float64 // contêiner averbado no dia (fica fora do averbado)
	Ocorrencias []Ocorrencia
	Marcas      map[string]Marca // por Nota.Chave(): como a nota aparece no ATM
}

// Resumo: as ocorrências do dia por tipo, com os números das notas.
func (l *Linha) Resumo() []ResumoTipo {
	var out []ResumoTipo
	for _, t := range tiposOcorrencia {
		var ns []string
		for _, o := range l.Ocorrencias {
			if o.Tipo == t {
				ns = append(ns, o.Nota.Numero)
			}
		}
		if len(ns) > 6 {
			ns = append(ns[:5], fmt.Sprintf("+%d", len(ns)-5))
		}
		if len(ns) > 0 {
			out = append(out, ResumoTipo{t, strings.Join(ns, ", ")})
		}
	}
	return out
}

// SomaOcorrencias: deve ser a diferença do dia.
func (l *Linha) SomaOcorrencias() float64 {
	s := 0.0
	for _, o := range l.Ocorrencias {
		s += o.Valor
	}
	return arred(s)
}

func (l *Linha) marcar(n Nota, texto, tom string) {
	if l.Marcas == nil {
		l.Marcas = map[string]Marca{}
	}
	l.Marcas[n.Chave()] = Marca{texto, tom}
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
	AverbadasFora                     []Apontada // fora das categorias e averbadas
	NaoAverbadas                      []Apontada // das categorias e não averbadas
	SemExplicacao                     []*Linha   // diferença sem notas que a expliquem
	PorMotivo                         []Barra    // averbadas fora, por categoria
	TotalAverbadasFora, TotalNaoAverb float64
	// Pelo ATM: as demais diferenças nota a nota, o contêiner averbado e as
	// averbações com embarque fora do período do relatório do ERP.
	ComATM         bool
	Ocorrencias    []Ocorrencia
	Casco          float64
	ForaDoPeriodoN int
}

// ComProvaveis: alguma nota das listas veio da soma (sem o ATM).
func (c *Conferencia) ComProvaveis() bool {
	for _, x := range append(append([]Apontada(nil), c.AverbadasFora...), c.NaoAverbadas...) {
		if !x.Certa {
			return true
		}
	}
	return false
}

// maxPorMotivo: barras do gráfico de motivos; o resto vira "Outras".
const maxPorMotivo = 7

// Conferir compara, dia a dia e por unidade, o faturamento das categorias
// com o averbado. Nos dias que um relatório do ATM cobre, o averbado é a
// soma das notas averbadas com embarque no dia, e a diferença é explicada
// nota a nota (conferirATM). Nos outros, vale o averbado informado (chave
// "unidade|data"), e a tela procura as notas cuja soma é a diferença: sobra
// (averbado a mais) entre as notas fora da regra do dia; falta (a menos)
// entre as notas das categorias do dia.
func Conferir(a *Arquivo, averbados map[string]float64) *Conferencia {
	c := &Conferencia{Arquivo: a, Contagem: map[Situacao]int{}, ComATM: len(a.ATM) > 0}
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
	cobre := func(unidade, dia string) bool {
		for _, r := range a.ATM {
			if r.Cobre(unidade, dia) {
				return true
			}
		}
		return false
	}
	// O averbado digitado (ou da aba de controle) vale nos dias sem o ATM.
	for k, v := range averbados {
		unidade, data, ok := strings.Cut(k, "|")
		if t, valida := lerData(data); !ok || !valida || t.Format("2006-01-02") != data || cobre(unidade, data) {
			continue
		}
		if l := pegar(unidade, data); l != nil {
			v := arred(v)
			l.Averbado = &v
		}
	}
	if c.ComATM {
		c.conferirATM(func(unidade, dia string) *Linha {
			if dia < a.De || dia > a.Ate || !cobre(unidade, dia) {
				return nil
			}
			l := pegar(unidade, dia)
			if l != nil && !l.ATM {
				zero := 0.0
				l.ATM, l.Averbado = true, &zero
			}
			return l
		}, linhas)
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
			if !l.ATM {
				l.Explicam, l.Explicada = explicar(l.ForaDaRegra, *dif, func(n Nota) float64 { return n.Fora })
				for _, n := range l.Explicam {
					c.AverbadasFora = append(c.AverbadasFora, Apontada{Nota: n, Valor: n.Fora})
				}
			}
		default:
			l.Situacao = AMenos
			t.AMenos++
			if !l.ATM {
				l.Explicam, l.Explicada = explicar(l.Verificaveis, -*dif, func(n Nota) float64 { return n.Verificavel })
				for _, n := range l.Explicam {
					c.NaoAverbadas = append(c.NaoAverbadas, Apontada{Nota: n, Valor: n.Verificavel})
				}
			}
		}
		if l.ATM && dif != nil {
			d := centavos(l.SomaOcorrencias() - *dif)
			l.Explicada = d >= -1 && d <= 1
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
	ordenar := func(xs []Apontada) {
		sort.SliceStable(xs, func(i, j int) bool {
			if xs[i].Data != xs[j].Data {
				return xs[i].Data < xs[j].Data
			}
			if xs[i].Unidade != xs[j].Unidade {
				return ordemU[xs[i].Unidade] < ordemU[xs[j].Unidade]
			}
			return numeroMenor(xs[i].Numero, xs[j].Numero)
		})
	}
	ordenar(c.AverbadasFora)
	ordenar(c.NaoAverbadas)
	motivos := map[string]*Barra{}
	for _, x := range c.AverbadasFora {
		c.TotalAverbadasFora += x.Valor
		totais[x.Unidade].AverbadoFora += x.Valor
		b := motivos[x.MotivoFora()]
		if b == nil {
			b = &Barra{Rotulo: x.MotivoFora()}
			motivos[b.Rotulo] = b
		}
		b.Valor += x.Valor
		b.Notas++
	}
	for _, x := range c.NaoAverbadas {
		c.TotalNaoAverb += x.Valor
		totais[x.Unidade].NaoAverbado += x.Valor
	}
	c.TotalAverbadasFora, c.TotalNaoAverb, c.Casco = arred(c.TotalAverbadasFora), arred(c.TotalNaoAverb), arred(c.Casco)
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

package averbacao

import (
	"regexp"
	"strconv"
	"strings"
)

// ─────────────────────────────────────────────────────────────
//  RELATÓRIO DO ATM: o "Relatório Analítico Geral com Valores e Cancelados
//  por data de Embarque" do sistema de averbação, uma linha por nota
//  averbada (CNPJ Emissor, Série, Número, Emissão, Embarque, Chancela,
//  Valor Original, Valor Mercadoria, Valor Container...). Normalmente um
//  arquivo .xls por unidade; o que vale para a conferência é o embarque.
// ─────────────────────────────────────────────────────────────

// Averbacao: uma nota averbada no relatório do ATM.
type Averbacao struct {
	Unidade    string  `json:"u"`
	Serie      string  `json:"s,omitempty"`
	Numero     string  `json:"n"`
	Emissao    string  `json:"e,omitempty"` // aaaa-mm-dd
	Embarque   string  `json:"b"`           // aaaa-mm-dd: o dia em que pesa na conferência
	Chancela   string  `json:"h,omitempty"` // "22/10/2026 11:39"
	Destino    string  `json:"uf,omitempty"`
	Original   float64 `json:"vo,omitempty"` // valor da nota
	Mercadoria float64 `json:"vm,omitempty"` // valor averbado da mercadoria
	Container  float64 `json:"vc,omitempty"` // casco (contêiner), averbado à parte
	Cancelada  bool    `json:"x,omitempty"`
}

// DDR: averbada só com o valor simbólico (R$ 0,01) da dispensa do direito
// de regresso, e não pelo valor da nota.
func (a Averbacao) DDR() bool { return centavos(a.Mercadoria) <= 1 && centavos(a.Original) > 1 }

// chaveNota: "sinop|3|90653" (a mesma nota no ERP e no ATM).
func chaveNota(unidade, serie, numero string) string {
	return unidade + "|" + strings.TrimLeft(serie, "0") + "|" + strings.TrimLeft(numero, "0")
}

// Chave da nota averbada (unidade, série e número).
func (a Averbacao) Chave() string { return chaveNota(a.Unidade, a.Serie, a.Numero) }

// RelatorioATM: um relatório do ATM lido (para a tela e o PDF).
type RelatorioATM struct {
	Nome     string   `json:"a"`
	Unidades []string `json:"us"`
	De       string   `json:"de"`  // embarque de (aaaa-mm-dd)
	Ate      string   `json:"ate"` // embarque até
	Lidas    int      `json:"l"`   // averbações das unidades (sem as canceladas)
	// Conferência da leitura com os totais do próprio relatório.
	Doctos          int `json:"dt,omitempty"` // "Total Documentos · Doctos"
	Cancelados      int `json:"ct,omitempty"` // "Total Cancelados · Doctos"
	CanceladasLidas int `json:"cl,omitempty"`
	Ignoradas       int `json:"ig,omitempty"` // de outro CNPJ ou outro tipo de documento
}

// NomesUnidades: "Sinop", "Sinop e Matupá".
func (r RelatorioATM) NomesUnidades() string {
	var ns []string
	for _, k := range r.Unidades {
		if u, ok := UnidadePorKey(k); ok {
			ns = append(ns, u.Nome)
		}
	}
	if len(ns) < 2 {
		return strings.Join(ns, "")
	}
	return strings.Join(ns[:len(ns)-1], ", ") + " e " + ns[len(ns)-1]
}

// Cobre: o relatório traz as averbações da unidade no dia (embarque).
func (r RelatorioATM) Cobre(unidade, dia string) bool {
	if dia < r.De || dia > r.Ate {
		return false
	}
	for _, u := range r.Unidades {
		if u == unidade {
			return true
		}
	}
	return false
}

var (
	reEmbarque = regexp.MustCompile(`EMBARQUE DE (\d{1,2}/\d{1,2}/\d{4}) ATE (\d{1,2}/\d{1,2}/\d{4})`)
	reSegurado = regexp.MustCompile(`SEGURADO:.*\[(\d{11,15})\]`)
	reDoctos   = regexp.MustCompile(`DOCTOS: *(\d+)`)
)

// colunas do cabeçalho do ATM que identificam o relatório.
var cabecalhoATM = []string{"CNPJ EMISSOR", "NUMERO", "EMBARQUE", "VALOR MERCADORIA"}

// leituraATM: uma aba do relatório do ATM em leitura.
type leituraATM struct {
	rel   *RelatorioATM
	cab   colunas
	secao string // o título do bloco ("DOCUMENTOS", "CANCELADOS"...)
	unid  map[string]bool
	deEmb bool // o período veio do cabeçalho ("Embarque de ... até ...")
}

// novoATM: o cabeçalho foi achado; antes são as linhas de cima (título,
// segurado, período).
func novoATM(nome string, cab colunas, antes []string) *leituraATM {
	s := &leituraATM{rel: &RelatorioATM{Nome: nome}, cab: cab, unid: map[string]bool{}}
	for _, t := range antes {
		k := chave(t)
		if m := reEmbarque.FindStringSubmatch(k); m != nil {
			de, ok1 := lerData(m[1])
			ate, ok2 := lerData(m[2])
			if ok1 && ok2 && !ate.Before(de) {
				s.rel.De, s.rel.Ate, s.deEmb = de.Format("2006-01-02"), ate.Format("2006-01-02"), true
			}
		}
		if m := reSegurado.FindStringSubmatch(k); m != nil {
			if u, ok := unidadeDoCNPJ(m[1]); ok {
				s.unid[u.Key] = true
			}
		}
	}
	return s
}

// linha: uma linha depois do cabeçalho (nota, total, título de bloco ou
// o cabeçalho de novo).
func (s *leituraATM) linha(l []string, a *Arquivo) {
	primeira := ""
	cheias := 0
	for j, v := range l {
		if limpar(v) == "" {
			continue
		}
		cheias++
		if j == 0 {
			primeira = chave(v)
		}
	}
	switch {
	case cheias == 0:
		return
	case strings.HasPrefix(primeira, "TOTAL"):
		n := 0
		for _, v := range l {
			if m := reDoctos.FindStringSubmatch(chave(v)); m != nil {
				n, _ = strconv.Atoi(m[1])
			}
		}
		switch {
		case strings.HasPrefix(primeira, "TOTAL DOCUMENTOS"):
			s.rel.Doctos += n
		case strings.HasPrefix(primeira, "TOTAL CANCELADOS"):
			s.rel.Cancelados += n
		}
		return
	case cheias == 1 && primeira != "":
		s.secao = primeira // título de bloco
		return
	}
	if c, ok := lerCabecalho(l, cabecalhoATM...); ok {
		s.cab = c // o cabeçalho de novo (outro bloco)
		return
	}
	num := textoNumero(s.cab.cel(l, "NUMERO"))
	cnpj := s.cab.cel(l, "CNPJ EMISSOR")
	if _, ok := inteiro(num); !ok || cnpj == "" {
		return
	}
	u, ok := unidadeDoCNPJ(cnpj)
	doc := chave(s.cab.cel(l, "DOCUMENTO"))
	if !ok || (doc != "" && !strings.HasPrefix(doc, "NOTA")) {
		s.rel.Ignoradas++
		return
	}
	emb := dataCelula(s.cab.cel(l, "EMBARQUE"))
	if emb == "" {
		s.rel.Ignoradas++
		return
	}
	av := Averbacao{Unidade: u.Key, Serie: textoNumero(s.cab.cel(l, "SERIE")), Numero: num, Emissao: dataCelula(s.cab.cel(l, "EMISSAO")),
		Embarque: emb, Chancela: s.cab.cel(l, "CHANCELA"), Destino: strings.ToUpper(s.cab.cel(l, "DESTINO")),
		Cancelada: strings.Contains(s.secao, "CANCEL")}
	av.Original, _ = numero(s.cab.cel(l, "VALOR ORIGINAL"))
	av.Mercadoria, _ = numero(s.cab.cel(l, "VALOR MERCADORIA"))
	av.Container, _ = numero(s.cab.cel(l, "VALOR CONTAINER"))
	av.Original, av.Mercadoria, av.Container = arred(av.Original), arred(av.Mercadoria), arred(av.Container)
	if len(av.Chancela) > 20 {
		av.Chancela = av.Chancela[:20]
	}
	if av.Cancelada {
		s.rel.CanceladasLidas++
	} else {
		s.rel.Lidas++
	}
	s.unid[u.Key] = true
	a.Averbacoes = append(a.Averbacoes, av)
	if !s.deEmb {
		if s.rel.De == "" || emb < s.rel.De {
			s.rel.De = emb
		}
		if emb > s.rel.Ate {
			s.rel.Ate = emb
		}
	}
}

// fechar: as unidades do relatório, na ordem da tela, e os avisos da
// conferência da leitura com os totais do próprio relatório.
func (s *leituraATM) fechar(a *Arquivo) {
	for _, u := range Unidades {
		if s.unid[u.Key] {
			s.rel.Unidades = append(s.rel.Unidades, u.Key)
		}
	}
	r := s.rel
	// O total pode contar ou não as canceladas: só avisa se não bate de jeito nenhum.
	if lidas := r.Lidas + r.Ignoradas; r.Doctos > 0 && lidas != r.Doctos && lidas+r.CanceladasLidas != r.Doctos {
		a.Avisos = append(a.Avisos, "Relatório do ATM "+r.Nome+": o total diz "+strconv.Itoa(r.Doctos)+" documento(s) e a tela leu "+
			strconv.Itoa(r.Lidas+r.Ignoradas)+". Confira o arquivo.")
	}
	if r.Cancelados > r.CanceladasLidas {
		a.Avisos = append(a.Avisos, "Relatório do ATM "+r.Nome+": "+strconv.Itoa(r.Cancelados)+" averbação(ões) cancelada(s) no total, "+
			strconv.Itoa(r.CanceladasLidas)+" identificada(s) nas linhas. Confira as canceladas no arquivo.")
	}
	if len(r.Unidades) == 0 {
		a.Avisos = append(a.Avisos, "Relatório do ATM "+r.Nome+": nenhuma nota das unidades (CNPJ) foi encontrada.")
		return
	}
	a.ATM = append(a.ATM, *r)
}

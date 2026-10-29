package rastreio

import (
	"fmt"
	"math"
	"strconv"

	"aslam/internal/domain"
	"aslam/internal/relpdf"
)

// PDF do Relatório de Km: o formato do relatório da extensão do Edge (A4
// deitado, título, linha da leitura, legenda de cores e a tabela), com o
// km rodado da OpenTech.

var (
	pdfTexto    = relpdf.Hex("#111111")
	pdfSub      = relpdf.Hex("#444444")
	pdfBorda    = relpdf.Hex("#bbbbbb")
	pdfCabec    = relpdf.Hex("#e8e8e8")
	pdfVermelho = relpdf.Hex("#d00000")
	pdfVerde    = relpdf.Hex("#1b7f2a")
	pdfAmarelo  = relpdf.Hex("#c9a000")
)

const (
	pdfMargem = 28.0
	pdfCorpo  = 8.0  // tamanho do texto da tabela
	pdfLinhaH = 10.0 // altura de cada linha de texto da tabela
	pdfPadX   = 3.0
	pdfPadY   = 2.6
	pdfRodape = 22.0
)

type pdfCol struct {
	titulo  string
	direita bool
	flex    bool // pode estreitar e quebrar o texto
}

type pdfCel struct {
	texto   string
	cor     relpdf.Cor
	negrito bool
}

type pdfRel struct {
	d    *relpdf.Doc
	w, h float64
	y    float64
}

func (r *pdfRel) larg() float64 { return r.w - 2*pdfMargem }

// paragrafo: texto quebrado na largura da página.
func (r *pdfRel) paragrafo(s string, tam float64, cor relpdf.Cor) {
	for _, l := range r.d.Quebrar(s, r.larg(), tam, false) {
		r.d.Texto(pdfMargem, r.y+tam, tam, false, cor, l)
		r.y += tam + 3
	}
}

// legenda: quadrado colorido e texto, lado a lado, quebrando a linha.
func (r *pdfRel) legenda(itens []pdfCel) {
	const tam = 8.5
	x := pdfMargem
	r.y += 2
	for _, it := range itens {
		lw := 10 + r.d.Medida(it.texto, tam, it.negrito) + 14
		if x+lw > pdfMargem+r.larg() && x > pdfMargem {
			x = pdfMargem
			r.y += 13
		}
		r.d.Retangulo(x, r.y+1.5, 7, 7, it.cor)
		r.d.Texto(x+10, r.y+tam, tam, it.negrito, it.cor, it.texto)
		x += lw
	}
	r.y += 18
}

// tabela desenha a grade com o cabeçalho repetido em cada página; as
// colunas flexíveis estreitam (o texto quebra) quando não cabe tudo.
func (r *pdfRel) tabela(cols []pdfCol, linhas [][]pdfCel) {
	d := r.d
	nat := make([]float64, len(cols)) // largura do texto mais longo, com folga
	for i, c := range cols {
		nat[i] = d.Medida(c.titulo, pdfCorpo, true) + 2*pdfPadX + 1
		for _, l := range linhas {
			nat[i] = math.Max(nat[i], d.Medida(l[i].texto, pdfCorpo, l[i].negrito)+2*pdfPadX+1)
		}
	}
	larg := append([]float64(nil), nat...)
	fixas, flex := 0.0, 0.0
	for i, c := range cols {
		if c.flex {
			flex += nat[i]
		} else {
			fixas += nat[i]
		}
	}
	sobra := r.larg() - fixas
	for i, c := range cols {
		if c.flex && flex > 0 {
			// Sobra espaço: as flexíveis crescem; falta: estreitam na proporção.
			larg[i] = math.Max(50, nat[i]*sobra/flex)
		}
	}
	if total := soma(larg); total > r.larg() { // nem as fixas cabem: tudo na proporção
		for i := range larg {
			larg[i] *= r.larg() / total
		}
	}

	cabecalho := func() {
		x := pdfMargem
		altura := pdfLinhaH + 2*pdfPadY
		d.Retangulo(pdfMargem, r.y, soma(larg), altura, pdfCabec)
		for i, c := range cols {
			t := d.Caber(c.titulo, larg[i]-2*pdfPadX, pdfCorpo, true)
			if c.direita {
				d.TextoDireita(x+larg[i]-pdfPadX, r.y+pdfPadY+pdfCorpo, pdfCorpo, true, pdfTexto, t)
			} else {
				d.Texto(x+pdfPadX, r.y+pdfPadY+pdfCorpo, pdfCorpo, true, pdfTexto, t)
			}
			x += larg[i]
		}
		r.grade(larg, r.y, altura)
		r.y += altura
	}
	cabecalho()
	for _, l := range linhas {
		textos := make([][]string, len(cols))
		n := 1
		for i, c := range l {
			caber := larg[i] - 2*pdfPadX
			ts := d.Quebrar(c.texto, caber, pdfCorpo, c.negrito)
			if len(ts) == 0 {
				ts = []string{""}
			}
			for k := range ts {
				ts[k] = d.Caber(ts[k], caber, pdfCorpo, c.negrito)
			}
			textos[i] = ts
			n = max(n, len(ts))
		}
		altura := float64(n)*pdfLinhaH + 2*pdfPadY
		if r.y+altura > r.h-pdfMargem-pdfRodape {
			d.Pagina()
			r.y = pdfMargem
			cabecalho()
		}
		x := pdfMargem
		for i, c := range l {
			for k, t := range textos[i] {
				base := r.y + pdfPadY + pdfCorpo + float64(k)*pdfLinhaH
				if cols[i].direita {
					d.TextoDireita(x+larg[i]-pdfPadX, base, pdfCorpo, c.negrito, c.cor, t)
				} else {
					d.Texto(x+pdfPadX, base, pdfCorpo, c.negrito, c.cor, t)
				}
			}
			x += larg[i]
		}
		r.grade(larg, r.y, altura)
		r.y += altura
	}
}

// grade: as bordas de uma linha da tabela.
func (r *pdfRel) grade(larg []float64, y, altura float64) {
	x := pdfMargem
	fim := pdfMargem + soma(larg)
	r.d.Linha(x, y, fim, y, .4, pdfBorda)
	r.d.Linha(x, y+altura, fim, y+altura, .4, pdfBorda)
	for _, w := range append([]float64{0}, larg...) {
		x += w
		r.d.Linha(x, y, x, y+altura, .4, pdfBorda)
	}
}

func soma(v []float64) float64 {
	t := 0.0
	for _, x := range v {
		t += x
	}
	return t
}

// novaSecao: título de seção, mudando de página se não couber o começo.
func (r *pdfRel) novaSecao(titulo string, minimo float64) {
	if r.y+minimo > r.h-pdfMargem-pdfRodape {
		r.d.Pagina()
		r.y = pdfMargem
	}
	r.d.Texto(pdfMargem, r.y+11, 11, true, pdfTexto, titulo)
	r.y += 17
}

func fmtVel(v *float64) string {
	if v == nil {
		return "-"
	}
	return strconv.Itoa(int(math.Round(*v)))
}

func ouTraco(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// PDF do relatório.
func (rel *Relatorio) PDF() []byte {
	d := relpdf.NovoDeitado("Relatório de Km rodado")
	w, h := d.Tamanho()
	r := &pdfRel{d: d, w: w, h: h, y: pdfMargem}

	d.Texto(pdfMargem, r.y+14, 14, true, pdfTexto, "Relatório de Km rodado")
	r.y += 22
	sub := fmt.Sprintf("Gerado em %s por %s (%d viagens). Km rodado da OpenTech na consulta das %s",
		rel.Em.Format("02/01/2006 15:04"), ouTraco(rel.Nome), len(rel.Linhas), rel.Consulta.In(domain.Loc).Format("02/01 15:04"))
	if rel.PrimeiraDoDia != nil {
		sub += ", comparado com a primeira consulta do dia (" + rel.PrimeiraDoDia.In(domain.Loc).Format("15:04") + ")."
	} else {
		sub += ". Ainda não há consulta anterior hoje: Kms mostra o km rodado total."
	}
	switch {
	case rel.SemOpenTech:
		sub += " Sem acesso à OpenTech ao gerar: a situação das AEs não foi conferida."
	case rel.NaoConferidas > 0:
		sub += fmt.Sprintf(" Situação na OpenTech não confirmada para %d AE(s): ficaram na lista.", rel.NaoConferidas)
	}
	r.paragrafo(sub, 9, pdfSub)
	destaque := FmtKm(KmDestaque)
	r.legenda([]pdfCel{
		{texto: "Vermelho: velocidade 0", cor: pdfVermelho},
		{texto: "Kms verde: " + destaque + " km ou mais", cor: pdfVerde, negrito: true},
		{texto: "Kms amarelo: menos de " + destaque + " km", cor: pdfAmarelo},
		{texto: "Kms na cor da linha: é o km rodado total (sem consulta anterior no dia, sem mudança no km, ou com velocidade 0 e menos de " +
			FmtKm(KmParado) + " km)", cor: pdfTexto},
	})

	cols := []pdfCol{{titulo: "AE"}, {titulo: "Placa veículo"}, {titulo: "Placa carreta"}, {titulo: "Motorista", flex: true},
		{titulo: "Transportadora", flex: true}, {titulo: "Velocidade", direita: true}, {titulo: "Ignição"},
		{titulo: "Próximo destinatário", flex: true}, {titulo: "Previsão de entrega"}, {titulo: "Kms", direita: true}}
	var linhas [][]pdfCel
	for _, l := range rel.Linhas {
		cor := pdfTexto
		if l.Vermelha {
			cor = pdfVermelho
		}
		cel := func(s string) pdfCel { return pdfCel{texto: ouTraco(s), cor: cor} }
		kms := pdfCel{texto: l.TextoKms(), cor: cor}
		switch {
		case l.KmAlto():
			kms.cor, kms.negrito = pdfVerde, true
		case l.KmBaixo():
			kms.cor = pdfAmarelo
		}
		linhas = append(linhas, []pdfCel{cel(l.AE), cel(l.Placa), cel(l.Carreta), cel(l.Motorista), cel(l.Transportadora),
			cel(fmtVel(l.Velocidade)), cel(l.Ignicao), cel(l.Destinatario), cel(l.Previsao), kms})
	}
	if len(linhas) > 0 {
		r.tabela(cols, linhas)
	} else {
		r.paragrafo("Nenhuma viagem em andamento na última consulta.", 9, pdfSub)
	}

	// Viagens concluídas: as encerradas hoje na OpenTech que ainda não
	// saíram num relatório de quem gerou.
	r.y += 12
	r.novaSecao(fmt.Sprintf("Viagens concluídas (%d)", len(rel.Concluidas)), 60)
	switch {
	case rel.SemOpenTech:
		r.paragrafo("Sem acesso à OpenTech: as viagens encerradas não puderam ser conferidas.", 9, pdfSub)
	case len(rel.Concluidas) == 0:
		r.paragrafo("Nenhuma viagem encerrada hoje na OpenTech que ainda não estivesse num relatório seu.", 9, pdfSub)
	default:
		r.paragrafo("Encerradas hoje na OpenTech e ainda não listadas num relatório seu.", 9, pdfSub)
		r.y += 3
		cc := []pdfCol{{titulo: "AE"}, {titulo: "Placa veículo"}, {titulo: "Placa carreta"}, {titulo: "Motorista", flex: true},
			{titulo: "Transportadora", flex: true}, {titulo: "Velocidade", direita: true}, {titulo: "Ignição"},
			{titulo: "Destinatário", flex: true}, {titulo: "Encerrada em"}, {titulo: "Km rodado", direita: true}}
		var ls [][]pdfCel
		for _, l := range rel.Concluidas {
			cel := func(s string) pdfCel { return pdfCel{texto: ouTraco(s), cor: pdfTexto} }
			km := "-"
			if l.KmTotal != nil {
				km = FmtKm(*l.KmTotal)
			}
			ls = append(ls, []pdfCel{cel(l.AE), cel(l.Placa), cel(l.Carreta), cel(l.Motorista), cel(l.Transportadora),
				cel(fmtVel(l.Velocidade)), cel(l.Ignicao), cel(l.Destinatario), cel(domain.FmtDate(l.Fim)), cel(km)})
		}
		r.tabela(cc, ls)
	}

	// Rodapé em todas as páginas.
	n := d.Paginas()
	for i := 0; i < n; i++ {
		d.NaPagina(i)
		d.Linha(pdfMargem, h-pdfMargem-10, w-pdfMargem, h-pdfMargem-10, .4, pdfBorda)
		d.Texto(pdfMargem, h-pdfMargem, 7.5, false, pdfSub, "Aslam · Relatório de Km rodado · "+rel.Em.Format("02/01/2006 15:04"))
		d.TextoDireita(w-pdfMargem, h-pdfMargem, 7.5, false, pdfSub, fmt.Sprintf("Página %d de %d", i+1, n))
	}
	return d.Bytes()
}

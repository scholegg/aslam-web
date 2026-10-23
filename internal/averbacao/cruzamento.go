package averbacao

import (
	"fmt"
	"sort"

	"aslam/internal/domain"
)

// conferirATM cruza, nota a nota, as notas do ERP com as averbações do ATM
// nos dias que ele cobre. linha devolve a linha (unidade, dia) de um dia
// coberto pelo ATM dentro do período do relatório do ERP (nil fora disso);
// o averbado do dia é a soma do valor da mercadoria das notas com embarque
// nele. Cada diferença vira uma ocorrência na linha do dia em que pesa:
//
//   - nota das categorias sem averbação: falta no dia da emissão;
//   - nota fora das categorias averbada: sobra no dia do embarque;
//   - nota emitida num dia e embarcada em outro: falta na emissão e sobra
//     no embarque;
//   - averbação sem a nota no ERP (emitida fora do período, fora do
//     relatório ou não transmitida) ou repetida: sobra no embarque;
//   - valor averbado diferente do faturado (ou só R$ 0,01, DDR).
//
// Assim, a soma das ocorrências de um dia é a diferença dele.
func (c *Conferencia) conferirATM(linha func(unidade, dia string) *Linha, linhas map[string]*Linha) {
	a := c.Arquivo
	// As linhas do ERP nos dias cobertos começam com averbado zero.
	for _, l := range linhas {
		linha(l.Unidade.Key, l.Data)
	}
	// porNota: as averbações que pesam na conferência (embarque num dia
	// coberto); todas: também as de embarque fora do período do ERP, que
	// ainda dizem que a nota foi averbada.
	porNota, todas := map[string][]Averbacao{}, map[string][]Averbacao{}
	cancelada := map[string]bool{}
	var ordem []string
	for _, av := range a.Averbacoes {
		k := av.Chave()
		if av.Cancelada {
			cancelada[k] = true
			continue
		}
		todas[k] = append(todas[k], av)
		l := linha(av.Unidade, av.Embarque)
		if l == nil {
			c.ForaDoPeriodoN++
			continue
		}
		*l.Averbado = arred(*l.Averbado + av.Mercadoria)
		l.Casco = arred(l.Casco + av.Container)
		c.Casco += av.Container
		if porNota[k] == nil {
			ordem = append(ordem, k)
		}
		porNota[k] = append(porNota[k], av)
	}
	for _, m := range []map[string][]Averbacao{porNota, todas} {
		for _, xs := range m {
			sort.SliceStable(xs, func(i, j int) bool { return xs[i].Embarque < xs[j].Embarque })
		}
	}
	add := func(o Ocorrencia) {
		l := linhas[ChaveDia(o.Nota.Unidade, o.Data)]
		if l == nil || !l.ATM {
			return
		}
		o.Valor = arred(o.Valor)
		l.Ocorrencias = append(l.Ocorrencias, o)
		switch {
		case o.Tipo == NaoAverbada:
			c.NaoAverbadas = append(c.NaoAverbadas, Apontada{Nota: o.Nota, Valor: -o.Valor, Certa: true, Detalhe: o.Detalhe})
		case o.Tipo == AverbadaFora:
			c.AverbadasFora = append(c.AverbadasFora, Apontada{Nota: o.Nota, Valor: o.Valor, Certa: true, Detalhe: o.Detalhe})
		case o.listar:
			c.Ocorrencias = append(c.Ocorrencias, o)
		}
	}
	// Até quando o ATM cobre cada unidade (o texto da nota não averbada).
	ate := map[string]string{}
	for _, r := range a.ATM {
		for _, u := range r.Unidades {
			if r.Ate > ate[u] {
				ate[u] = r.Ate
			}
		}
	}

	// ── As notas do ERP ──
	noERP := map[string]bool{}
	for _, n := range a.Notas {
		k := n.Chave()
		noERP[k] = true
		lista := todas[k]
		emissao := linha(n.Unidade, n.Data) // nil: o ATM não cobre o dia da emissão
		if len(lista) == 0 {
			if n.Verificavel > 0 && emissao != nil {
				det := "sem averbação no ATM (embarques até " + FmtData(ate[n.Unidade]) + ")"
				if cancelada[k] {
					det = "a averbação foi cancelada no ATM"
				}
				add(Ocorrencia{Tipo: NaoAverbada, Nota: n, Data: n.Data, Valor: -n.Verificavel, Detalhe: det})
				emissao.marcar(n, "não averbada", "crit")
			}
			continue
		}
		av := lista[0]
		quando := av.Chancela
		if quando == "" {
			quando = FmtData(av.Embarque)
		}
		switch {
		case n.Verificavel > 0 && av.Embarque != n.Data:
			// Pesa nos dois dias: falta na emissão, sobra no embarque. Na lista
			// geral, a nota entra uma vez (pela emissão, se o ATM a cobre).
			det := "embarque em " + FmtData(av.Embarque)
			if av.Embarque < a.De || av.Embarque > a.Ate {
				det += " (depois do relatório do ERP)"
			}
			add(Ocorrencia{Tipo: OutroDia, Nota: n, Data: n.Data, Valor: -n.Verificavel, Detalhe: det, listar: true})
			add(Ocorrencia{Tipo: OutroDia, Nota: n, Data: av.Embarque, Valor: av.Mercadoria, Detalhe: "emitida em " + FmtData(n.Data), listar: emissao == nil})
			if emissao != nil {
				emissao.marcar(n, "embarque em "+FmtData(av.Embarque)[:5], "info")
			}
		case n.Verificavel > 0 && emissao == nil:
			// O ATM não cobre o dia (o relatório veio com período menor).
		case n.Verificavel > 0:
			dif := arred(av.Mercadoria - n.Verificavel)
			switch {
			case centavos(dif) == 0:
				emissao.marcar(n, "averbada · "+quando, "pos")
			case av.DDR():
				add(Ocorrencia{Tipo: SoDDR, Nota: n, Data: n.Data, Valor: dif, listar: true,
					Detalhe: "averbada por R$ 0,01 (dispensa do direito de regresso); a nota tem " + domain.FmtCurrency(n.Valor())})
				emissao.marcar(n, "DDR · R$ 0,01", "warn")
			case n.Fora > 0 && centavos(av.Mercadoria-n.Valor()) == 0:
				add(Ocorrencia{Tipo: AverbadaFora, Nota: n, Data: n.Data, Valor: n.Fora, Detalhe: "parte da nota fora das categorias"})
				emissao.marcar(n, "averbada (com a parte fora)", "warn")
			default:
				add(Ocorrencia{Tipo: ValorDiferente, Nota: n, Data: n.Data, Valor: dif, listar: true,
					Detalhe: fmt.Sprintf("averbada por %s; faturado nas categorias: %s", domain.FmtCurrency(av.Mercadoria), domain.FmtCurrency(n.Verificavel))})
				emissao.marcar(n, "averbada por "+domain.FormatNumberBR(av.Mercadoria, 2), "warn")
			}
		default: // fora das categorias e averbada
			det := ""
			if av.DDR() {
				det = "DDR (R$ 0,01)"
			}
			if av.Embarque != n.Data {
				if det != "" {
					det += " · "
				}
				det += "emitida em " + FmtData(n.Data) + ", embarque em " + FmtData(av.Embarque)
			}
			add(Ocorrencia{Tipo: AverbadaFora, Nota: n, Data: av.Embarque, Valor: av.Mercadoria, Detalhe: det})
			if emissao != nil {
				emissao.marcar(n, "averbada · "+quando, "warn")
			}
		}
		for _, x := range lista[1:] {
			add(Ocorrencia{Tipo: EmDobro, Nota: n, Data: x.Embarque, Valor: x.Mercadoria, listar: true,
				Detalhe: "averbada de novo (chancela " + x.Chancela + "); a primeira em " + quando})
		}
	}

	// ── As averbações sem a nota no relatório do ERP ──
	naoTransmitida := map[string]Nota{}
	for _, n := range a.NaoTransmitidas {
		naoTransmitida[n.Chave()] = n
	}
	for _, k := range ordem {
		if noERP[k] {
			continue
		}
		for i, av := range porNota[k] {
			n := Nota{Unidade: av.Unidade, Data: av.Emissao, Serie: av.Serie, Numero: av.Numero, UF: av.Destino}
			o := Ocorrencia{Nota: n, Data: av.Embarque, Valor: av.Mercadoria, listar: true}
			nt, temNT := naoTransmitida[k]
			switch {
			case i > 0:
				o.Tipo, o.Detalhe = EmDobro, "averbada de novo (chancela "+av.Chancela+")"
			case temNT:
				o.Tipo, o.Nota = NaoTransmitida, nt
				o.Detalhe = "situação no ERP: " + nt.Situacao
			case av.Emissao != "" && av.Emissao < a.De:
				o.Tipo, o.Detalhe = ForaDoPeriodo, "emitida em "+FmtData(av.Emissao)+", antes do relatório do ERP"
			case av.Emissao > a.Ate:
				o.Tipo, o.Detalhe = ForaDoPeriodo, "emitida em "+FmtData(av.Emissao)+", depois do relatório do ERP"
			default:
				o.Tipo, o.Detalhe = SemNotaNoERP, "emitida no período e fora do relatório do ERP"
			}
			add(o)
		}
	}
}

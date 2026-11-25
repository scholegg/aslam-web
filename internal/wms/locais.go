package wms

import "strings"

// Locais de carregamento (24/11/2026): a carga que começa numa unidade e
// complementa o carregamento em mais uma ou duas. O 1º local é a própria
// carga (Unidade, Romaneio e Pedidos); os complementares, até MaxLocais,
// têm cada um a sua unidade, o seu romaneio e os seus pedidos.

// MaxLocais: quantos locais complementares a carga pode ter.
const MaxLocais = 2

// CampoPedidos: os pedidos do 1º local (coluna AF). Quem edita o Romaneio
// edita os Pedidos e os locais complementares (PermissaoDe).
const CampoPedidos = "pedidos"

// PermissaoDe: o campo cuja permissão vale na matriz (Pedidos: Romaneio).
func PermissaoDe(chave string) string {
	if chave == CampoPedidos {
		return "romaneio"
	}
	return chave
}

// Texto: o local numa linha ("Matupá - MT · romaneio RM-1 · pedidos 51001").
func (l Local) Texto() string {
	t := l.Unidade
	if l.Romaneio != "" {
		t += " · romaneio " + l.Romaneio
	}
	if l.Pedidos != "" {
		t += " · pedidos " + l.Pedidos
	}
	return t
}

// Local: um local de carregamento complementar (Seq 2 ou 3).
type Local struct {
	Seq      int
	Unidade  string
	Romaneio string
	Pedidos  string
}

// UnidadeFinal: onde o carregamento termina (o último local); sem locais
// complementares, a própria unidade da carga.
func UnidadeFinal(c *Carga, ls []Local) string {
	if len(ls) > 0 {
		return ls[len(ls)-1].Unidade
	}
	return c.V["unidade"]
}

// TextoBuscaLocais: romaneios, pedidos e unidades dos locais complementares,
// para a busca da tela.
func TextoBuscaLocais(ls []Local) string {
	var b strings.Builder
	for _, l := range ls {
		b.WriteString(" " + l.Unidade + " " + l.Romaneio + " " + l.Pedidos)
	}
	return NormalizarBusca(b.String())
}

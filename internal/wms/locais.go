package wms

import (
	"math"
	"strconv"
	"strings"
	"time"
)

// Locais de carregamento (24/11/2026): a carga que começa numa unidade e
// complementa o carregamento em mais uma ou duas. O 1º local é a própria
// carga (Unidade, Romaneio e Pedidos); os complementares, até MaxLocais,
// têm cada um a sua unidade, o seu romaneio e os seus pedidos.

// MaxLocais: quantos locais complementares a carga pode ter.
const MaxLocais = 2

// CampoPedidos: os pedidos do 1º local (coluna AF). Quem edita o Romaneio
// edita os Pedidos e os locais complementares (PermissaoDe).
const CampoPedidos = "pedidos"

// CampoObservacoes: as observações (AE), comentários por filial desde a
// migração 010.
const CampoObservacoes = "observacoes"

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
	if l.PesoPedido != "" {
		cp, _ := CampoPorChave(CampoPesoPedido)
		t += " · peso pedido " + Exibir(cp, l.PesoPedido) + " kg"
	}
	if l.PesoMaximo != "" {
		cp, _ := CampoPorChave(CampoPesoMaximo)
		t += " · peso máximo " + Exibir(cp, l.PesoMaximo) + " kg"
	}
	return t
}

// Pendente: a unidade do local ainda não preencheu e confirmou a sua parte.
func (l Local) Pendente() bool { return l.ConfirmadoEm.IsZero() }

// Pesos da carga (AD e AG): os da unidade inicial; cada local tem os seus.
const (
	CampoPesoPedido = "volume_previsto"
	CampoPesoMaximo = "peso_maximo"
)

// PesoTotal: o peso (Peso Pedido ou Peso Máximo) da carga toda, a unidade
// inicial e os locais, como valor canônico ("48500.5"); vazio quando
// nenhum deles tem o peso.
func PesoTotal(c *Carga, ls []Local, chave string) string {
	soma, algum := 0.0, false
	somar := func(v string) {
		if n, err := strconv.ParseFloat(v, 64); err == nil && v != "" {
			soma, algum = soma+n, true
		}
	}
	somar(c.V[chave])
	for _, l := range ls {
		if chave == CampoPesoMaximo {
			somar(l.PesoMaximo)
		} else {
			somar(l.PesoPedido)
		}
	}
	if !algum {
		return ""
	}
	return strconv.FormatFloat(math.Round(soma*1000)/1000, 'f', -1, 64)
}

// Local: um local de carregamento complementar (Seq 2 ou 3).
type Local struct {
	Seq      int
	Unidade  string
	Romaneio string
	Pedidos  string
	// Pesos do local (kg, valor canônico), como os da carga (migração 011).
	PesoPedido string
	PesoMaximo string
	// Confirmação da parte do local pelos usuários da unidade (migração
	// 012): zero enquanto pendente.
	ConfirmadoEm  time.Time
	ConfirmadoPor string
	// Obs: a 1ª observação do local, digitada na Nova carga; vira um
	// comentário (Observacao), não fica na tabela locais.
	Obs string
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

// Observacao: um comentário de uma filial (unidade) da carga, gravado à
// parte e nunca sobrescrito (migração 010).
type Observacao struct {
	ID      int64
	CargaID int64
	Unidade string
	Texto   string
	Login   string
	Nome    string
	Em      time.Time
}

// Autor: o nome de quem escreveu (o login, nas observações migradas).
func (o Observacao) Autor() string {
	if o.Nome != "" {
		return o.Nome
	}
	return o.Login
}

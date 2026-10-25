package danfe

import (
	"strings"

	"aslam/internal/domain"
)

// Fora: por que a nota não tem cliente (o cadastro de clientes e a descarga
// usam a mesma regra).
type Fora int

const (
	ComCliente     Fora = iota
	SemCFOP             // a natureza da operação não trouxe o CFOP
	Exportacao          // CFOP 7
	VendaAOrdem         // 5118/5119/6118/6119: o cliente vem na nota de remessa
	NaoVenda            // remessa, transferência, devolução...
	PessoaFisica        // destinatário com CPF
	SemCNPJ             // o CNPJ do destinatário não foi lido
	PropriaEmpresa      // para uma unidade da própria empresa
)

// Motivo: o porquê, para as telas.
func (f Fora) Motivo() string {
	switch f {
	case SemCFOP:
		return "sem a natureza da operação (CFOP)"
	case Exportacao:
		return "exportação"
	case VendaAOrdem:
		return "venda com remessa: o cliente vem na nota de remessa"
	case NaoVenda:
		return "não é venda"
	case PessoaFisica:
		return "pessoa física"
	case SemCNPJ:
		return "sem CNPJ do destinatário"
	case PropriaEmpresa:
		return "para a própria empresa"
	}
	return ""
}

// MotivoCurto: o motivo em poucas palavras (a tabela do Faturamento).
func MotivoCurto(motivo string) string {
	curto := map[Fora]string{SemCFOP: "sem CFOP", Exportacao: "exportação", VendaAOrdem: "venda c/ remessa", NaoVenda: "não é venda",
		PessoaFisica: "pessoa física", SemCNPJ: "sem CNPJ", PropriaEmpresa: "própria empresa"}
	for f, c := range curto {
		if f.Motivo() == motivo {
			return c
		}
	}
	return motivo
}

// Cliente: o CNPJ do cliente da nota, o destinatário das vendas no Brasil
// para pessoa jurídica (pelo CFOP). Na venda com remessa por conta e ordem,
// o cliente é quem recebe a mercadoria (o destinatário da remessa,
// 5923/6923), não quem comprou (o da venda). Sem cliente, o motivo.
func (r *Record) Cliente() (string, Fora) {
	switch {
	case r.Cfop == "":
		return "", SemCFOP
	case !r.MercadoInterno():
		return "", Exportacao
	case r.IsVendaAOrdem():
		return "", VendaAOrdem
	case !r.EhVenda() && !r.IsRemessa():
		return "", NaoVenda
	case r.DestCPF:
		return "", PessoaFisica
	case r.DestCNPJ == "":
		return "", SemCNPJ
	case strings.HasPrefix(r.DestCNPJ, domain.RaizCNPJPropria):
		return "", PropriaEmpresa
	}
	return r.DestCNPJ, ComCliente
}

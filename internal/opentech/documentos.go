package opentech

// Inclusão de documentos (notas fiscais) numa AE da OpenTech, pelo
// sgrIncluirDocumentoAE, e as tabelas de códigos que ele pede (tipo de
// documento, tipo de operação e produto). A estrutura segue o WSDL de
// produção (conferido em 23/11/2026): os campos na ordem da classe
// sgrDocumentoAE, os numéricos sempre presentes (minOccurs 1) e os textos
// em branco quando não há a informação, como a documentação pede.
//
// O sgrIncluirDocumentoAE GRAVA na OpenTech: o Aslam só o chama pelo
// comando "aslam opentech incluir-documento -enviar"; sem o -enviar, o
// comando só mostra o pedido (EnvelopeIncluirDocumentosAE).

import (
	"context"
	"encoding/xml"
	"strconv"
	"strings"
	"time"
)

// Decimal: número decimal do WSDL (valor em reais), com ponto e 2 casas.
type Decimal float64

func (d Decimal) MarshalText() ([]byte, error) {
	return []byte(strconv.FormatFloat(float64(d), 'f', 2, 64)), nil
}

// Coordenada: o float do WSDL (latitude e longitude), sem notação científica.
type Coordenada float64

func (c Coordenada) MarshalText() ([]byte, error) {
	return []byte(strconv.FormatFloat(float64(c), 'f', -1, 64)), nil
}

// DataHora: o dateTime do WSDL, no horário de Brasília
// ("2026-11-24T08:00:00"). A data zero vai como o mínimo do .NET
// ("0001-01-01T00:00:00"), o "não informado".
type DataHora time.Time

func (d DataHora) MarshalText() ([]byte, error) {
	t := time.Time(d)
	if t.IsZero() {
		return []byte("0001-01-01T00:00:00"), nil
	}
	return []byte(fmtValor(t)), nil
}

// Produto: um item da lista de produtos do documento (classe sgrProduto):
// o código do produto na OpenTech (sgrListaProdutos) e o valor em reais.
type Produto struct {
	Codigo        int     `xml:"cdprod"`
	CodigoCliente string  `xml:"cdprodutocliente,omitempty"`
	Valor         Decimal `xml:"valor"`
}

// NovoDocumento: um documento para a AE (classe sgrDocumentoAE), os campos
// na ordem do WSDL. Obrigatórios na documentação: Numero, Tipo, Valor,
// TipoOperacao, Previsao, CidadeIBGE, Rua, NumeroRua, Nome, Volumes, Pecas,
// Latitude e Longitude (0 sem a informação) e ao menos um Produto.
type NovoDocumento struct {
	XMLName                 xml.Name   `xml:"sgrDocumentoAE"`
	Numero                  string     `xml:"nrDoc"`                     // até 20 caracteres
	Tipo                    int        `xml:"tpDoc"`                     // sgrListaTipoDocumento (CDDOC)
	Valor                   Decimal    `xml:"valorDoc"`                  // valor total do documento
	TipoOperacao            int        `xml:"tpOperacao"`                // sgrListaTiposOperacao (CDTPOP)
	Previsao                DataHora   `xml:"dtPrevista"`                // previsão de entrega
	PrevisaoSaida           string     `xml:"dtPrevistaSaida,omitempty"` // "AAAA-MM-DD"
	CidadeIBGE              int        `xml:"cdCidIBGE"`                 // sgrListaCidades (CDIBGE)
	Rua                     string     `xml:"dsRua"`                     // até 50
	NumeroRua               string     `xml:"nrRua"`                     // até 6
	Complemento             string     `xml:"complementoRua"`
	Bairro                  string     `xml:"dsBairro"`
	CEP                     string     `xml:"nrCep"`
	Fone1                   string     `xml:"nrFone1"`
	Fone2                   string     `xml:"nrFone2"`
	CNPJEmbarcador          string     `xml:"nrCnpjCPFEmbarcador"`
	EmbarcadorCliente       string     `xml:"cdEmbarcadorCliente"`
	CNPJEmitente            string     `xml:"nrCnpjCPFEmitente"`
	CNPJDestinatario        string     `xml:"nrCnpjCPFDestinatario"`
	SequenciaDestinatario   string     `xml:"nrCnpjCpfDestinatarioSequencia"`
	Latitude                Coordenada `xml:"Latitude"`
	Longitude               Coordenada `xml:"Longitude"`
	Nome                    string     `xml:"dsNome"` // destinatário, até 50
	Volumes                 int        `xml:"qtVolumes"`
	Pecas                   int        `xml:"qtPecas"`
	Controle1               string     `xml:"nrControleCliente1"`
	Controle2               string     `xml:"nrControleCliente2"`
	Controle3               string     `xml:"nrControleCliente3"`
	Controle4               string     `xml:"nrControleCliente4"`
	Controle5               string     `xml:"nrControleCliente5"`
	Controle6               string     `xml:"nrControleCliente6"`
	Controle7               string     `xml:"nrControleCliente7"`
	Controle8               string     `xml:"nrControleCliente8"`
	Controle9               string     `xml:"nrControleCliente9"`
	Controle10              string     `xml:"nrControleCliente10"`
	Produtos                []Produto  `xml:"produtos>sgrProduto"`
	Cubagem                 int        `xml:"vlCubagem"`
	Peso                    int        `xml:"vlPeso"` // kg, inteiro
	Transportadora          int        `xml:"cdTransp"`
	TrocaNota               int        `xml:"flTrocaNota"`
	CodigoTrocaNota         int        `xml:"cdTrocaNota"`
	ProgramacaoDestinatario int        `xml:"cdProgramacaoDestinatario"`
	Reentrega               int        `xml:"flReentrega"`
}

// paramsIncluir: os parâmetros do sgrIncluirDocumentoAE, na ordem do WSDL
// (o cliente vai em "cdclienteopentech", não em "cdcliente").
func paramsIncluir(chave string, pas, cliente, ae int, docs []NovoDocumento) []Param {
	lista := make(Lista, len(docs))
	for i := range docs {
		lista[i] = docs[i]
	}
	return []Param{{"chaveacesso", chave}, {"cdpas", pas}, {"cdclienteopentech", cliente}, {"cdviagem", ae}, {"documentos", lista}}
}

// EnvelopeIncluirDocumentosAE: o pedido do sgrIncluirDocumentoAE como
// seria enviado (para conferir antes de gravar). A chave é a do sgrLogin.
func EnvelopeIncluirDocumentosAE(chave string, pas, cliente, ae int, docs []NovoDocumento) ([]byte, error) {
	return Envelope("sgrIncluirDocumentoAE", paramsIncluir(chave, pas, cliente, ae, docs)...)
}

// IncluirDocumentosAE inclui os documentos na AE (sgrIncluirDocumentoAE).
// GRAVA na OpenTech. Devolve o sgrData como veio: em caso de sucesso, a
// tabela com o CDVIAG; senão, o ReturnDescription com o erro (Quadro 4 da
// documentação). A chave recusada é renovada uma vez (a chamada recusada
// não gravou nada).
func (c *Cliente) IncluirDocumentosAE(ctx context.Context, ae int, docs []NovoDocumento) (*Resultado, error) {
	for tentativa := 0; ; tentativa++ {
		chave, pas, cli, err := c.contexto(ctx, tentativa > 0)
		if err != nil {
			return nil, err
		}
		r, err := c.Chamar(ctx, "sgrIncluirDocumentoAE", paramsIncluir(chave, pas, cli, ae, docs)...)
		if err != nil {
			return nil, err
		}
		if chaveInvalida(r.Descricao) && tentativa == 0 {
			continue
		}
		return r, nil
	}
}

// TiposDocumento (sgrListaTipoDocumento): CDDOC e DSDOCUMENTO.
func (c *Cliente) TiposDocumento(ctx context.Context) ([]Linha, error) {
	return c.consultarSoChave(ctx, "sgrListaTipoDocumento")
}

// TiposOperacao (sgrListaTiposOperacao): CDTPOP e DSTPOP.
func (c *Cliente) TiposOperacao(ctx context.Context) ([]Linha, error) {
	return c.consultarSoChave(ctx, "sgrListaTiposOperacao")
}

// Produtos (sgrListaProdutos): os produtos do cliente, com o código (CDPROD).
func (c *Cliente) Produtos(ctx context.Context) ([]Linha, error) {
	return c.consultar(ctx, "sgrListaProdutos")
}

// Contexto: o PAS e o cliente em uso (faz o login, se preciso).
func (c *Cliente) Contexto(ctx context.Context) (pas, cliente int, err error) {
	_, pas, cliente, err = c.contexto(ctx, false)
	return pas, cliente, err
}

// consultarSoChave: método de leitura que só recebe a chave de acesso.
func (c *Cliente) consultarSoChave(ctx context.Context, metodo string) ([]Linha, error) {
	for tentativa := 0; ; tentativa++ {
		chave, _, _, err := c.contexto(ctx, tentativa > 0)
		if err != nil {
			return nil, err
		}
		r, err := c.Chamar(ctx, metodo, Param{"chaveacesso", chave})
		if err != nil {
			return nil, err
		}
		if chaveInvalida(r.Descricao) && tentativa == 0 {
			continue
		}
		if len(r.Linhas) == 0 && r.Descricao != "" && !semDados(r.Descricao) && !strings.EqualFold(r.Descricao, "ok") {
			return nil, &Erro{metodo, r.Descricao}
		}
		return r.Linhas, nil
	}
}

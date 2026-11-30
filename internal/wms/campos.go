// Package wms é o domínio do WMS de Expedição (frigorífico): o antigo
// arquivo WMS_Frigorifico_Estrutura.xlsx. Uma carga = um veículo/
// carregamento (uma linha da aba CARGAS). Aqui ficam só as regras, sem
// banco nem HTTP: catálogo de colunas, status, permanência, permissões
// por grupo e validação dos valores.
package wms

// Tipo diz como o valor de um campo é lido, gravado e mostrado.
type Tipo int

const (
	TipoTexto      Tipo = iota // texto livre (romaneio, container, AE)
	TipoLista                  // texto restrito à lista do cadastro (_LISTAS)
	TipoPlaca                  // 7 caracteres, maiúsculas, sem hífen
	TipoData                   // dia (AAAA-MM-DD), a partir de 01/01/2024
	TipoHora                   // carimbo de data e hora (AAAA-MM-DDTHH:MM:SS)
	TipoInteiro                // número inteiro ≥ 0 (NF, CTe)
	TipoCalculado              // status e permanência: nunca editados
	TipoAuditoria              // alterado por / em: postos pelo sistema
	TipoVinculado              // nota fiscal e CTe: vêm do banco fiscal (Faturamento e DACTE), não são digitados na carga
	TipoDecimal                // número ≥ 0 com até 3 casas (peso pedido e peso máximo, em kg)
	TipoObservacao             // texto livre, como digitado (observações), até 500 caracteres
	TipoPedidos                // números de pedido, separados por vírgula ou espaço ("51001, 51002")
	TipoClientes               // um ou mais clientes da carga, digitados num campo só, até 300 caracteres
	TipoMercado                // MI (mercado interno) ou ME (mercado externo)
)

// Mercados: as opções do campo MI/ME.
var Mercados = []string{"MI", "ME"}

// Secao é a cor do cabeçalho na planilha: qual setor preenche o campo.
type Secao string

const (
	SecaoLogistica Secao = "logistica" // azul claro
	SecaoPatio     Secao = "patio"     // amarelo (portaria e balança)
	SecaoEmbarque  Secao = "embarque"  // verde (expedição)
	SecaoFiscal    Secao = "fiscal"    // laranja (faturamento)
	SecaoSanitaria Secao = "sanitaria" // roxo (qualidade / SIF)
	SecaoCalculada Secao = "calculada" // cinza (bloqueada)
)

// Campo é uma coluna da aba CARGAS.
type Campo struct {
	Chave  string // nome interno (e coluna do banco)
	Coluna string // letra na planilha
	Rotulo string // cabeçalho da planilha
	Curto  string // rótulo compacto para a trilha de horários
	Tipo   Tipo
	Secao  Secao
	Lista  string // TipoLista: unidades, transportadores ou motoristas
}

// Editavel: campo que alguém (conforme o grupo) pode preencher.
func (c Campo) Editavel() bool {
	return c.Tipo != TipoCalculado && c.Tipo != TipoAuditoria && c.Tipo != TipoVinculado && c.Chave != "id"
}

// EhHora: carimbo de horário (apontamento).
func (c Campo) EhHora() bool { return c.Tipo == TipoHora }

// Listas do cadastro (_LISTAS).
const (
	ListaUnidades        = "unidades"
	ListaTransportadores = "transportadores"
	ListaMotoristas      = "motoristas"
	// Impressão da programação de carregamentos (30/11/2026): os tipos de
	// carregamento (as seções da folha), os tipos de veículo e os pesos de
	// referência do rodapé ("NOME: PESO", só para a folha).
	ListaTiposCarregamento = "tipos_carregamento"
	ListaTiposVeiculo      = "tipos_veiculo"
	ListaPesosReferencia   = "pesos_referencia"
)

// ListasNomes: rótulo de cada lista.
var ListasNomes = map[string]string{
	ListaUnidades:          "Unidades",
	ListaTransportadores:   "Transportadores",
	ListaMotoristas:        "Motoristas",
	ListaTiposCarregamento: "Tipos de carregamento",
	ListaTiposVeiculo:      "Tipos de veículo",
	ListaPesosReferencia:   "Pesos de referência (impressão)",
}

// ListasOrdem: ordem das listas na administração.
var ListasOrdem = []string{ListaUnidades, ListaTransportadores, ListaMotoristas, ListaTiposCarregamento, ListaTiposVeiculo, ListaPesosReferencia}

// Campos da programação de carregamentos (30/11/2026).
const (
	CampoTipoCarregamento = "tipo_carregamento"
	CampoTipoVeiculo      = "tipo_veiculo"
	CampoDestino          = "destino"
)

// Campos: as 29 colunas A:AC da planilha, na ordem dela, e as que vieram
// depois (AD, AE). NÃO reordenar: a exportação .xlsx e a matriz de
// permissões usam as letras. A ordem da tela é a do template.
var Campos = []Campo{
	{Chave: "id", Coluna: "A", Rotulo: "ID", Tipo: TipoCalculado, Secao: SecaoCalculada},
	{Chave: "unidade", Coluna: "B", Rotulo: "Unidade", Tipo: TipoLista, Secao: SecaoLogistica, Lista: ListaUnidades},
	{Chave: "data_carregamento", Coluna: "C", Rotulo: "Data Carregamento", Tipo: TipoData, Secao: SecaoLogistica},
	{Chave: "data_entrega", Coluna: "D", Rotulo: "Data Entrega", Tipo: TipoData, Secao: SecaoLogistica},
	{Chave: "romaneio", Coluna: "E", Rotulo: "Romaneio", Tipo: TipoTexto, Secao: SecaoLogistica},
	{Chave: "container", Coluna: "F", Rotulo: "Container", Tipo: TipoTexto, Secao: SecaoLogistica},
	{Chave: "placa_cavalo", Coluna: "G", Rotulo: "Placa Cavalo", Tipo: TipoPlaca, Secao: SecaoPatio},
	{Chave: "placa_carreta", Coluna: "H", Rotulo: "Placa Carreta", Tipo: TipoPlaca, Secao: SecaoPatio},
	{Chave: "motorista", Coluna: "I", Rotulo: "Motorista", Tipo: TipoLista, Secao: SecaoPatio, Lista: ListaMotoristas},
	{Chave: "transportador", Coluna: "J", Rotulo: "Transportador", Tipo: TipoLista, Secao: SecaoLogistica, Lista: ListaTransportadores},
	{Chave: "h_chegada", Coluna: "K", Rotulo: "H Chegada", Curto: "Chegada", Tipo: TipoHora, Secao: SecaoPatio},
	{Chave: "h_peso_entrada", Coluna: "L", Rotulo: "H Peso Entrada", Curto: "Peso ent.", Tipo: TipoHora, Secao: SecaoPatio},
	{Chave: "h_inicio_embarque", Coluna: "M", Rotulo: "H Início Embarque", Curto: "Iníc. emb.", Tipo: TipoHora, Secao: SecaoEmbarque},
	{Chave: "h_fim_embarque", Coluna: "N", Rotulo: "H Fim Embarque", Curto: "Fim emb.", Tipo: TipoHora, Secao: SecaoEmbarque},
	{Chave: "h_peso_saida", Coluna: "O", Rotulo: "H Peso Saída", Curto: "Peso saí.", Tipo: TipoHora, Secao: SecaoPatio},
	{Chave: "h_faturamento", Coluna: "P", Rotulo: "H Faturamento", Curto: "Fatur.", Tipo: TipoHora, Secao: SecaoFiscal},
	{Chave: "h_rastreabilidade", Coluna: "Q", Rotulo: "H Rastreabilidade", Curto: "Rastr.", Tipo: TipoHora, Secao: SecaoSanitaria},
	{Chave: "h_dcpoa", Coluna: "R", Rotulo: "H DCPOA", Curto: "DCPOA", Tipo: TipoHora, Secao: SecaoSanitaria},
	{Chave: "h_laudo", Coluna: "S", Rotulo: "H Laudo", Curto: "Laudo", Tipo: TipoHora, Secao: SecaoSanitaria},
	{Chave: "h_csn", Coluna: "T", Rotulo: "H CSN", Curto: "CSN", Tipo: TipoHora, Secao: SecaoSanitaria},
	{Chave: "h_liberacao_viagem", Coluna: "U", Rotulo: "H Liberação Viagem", Curto: "Liber.", Tipo: TipoHora, Secao: SecaoLogistica},
	{Chave: "h_saida", Coluna: "V", Rotulo: "H Saída", Curto: "Saída", Tipo: TipoHora, Secao: SecaoPatio},
	{Chave: "status", Coluna: "W", Rotulo: "Status do Veículo", Tipo: TipoCalculado, Secao: SecaoCalculada},
	// X e Y: as notas importadas no Faturamento da carga (banco fiscal) e
	// o CTe do frete de cada uma, importado do DACTE em PDF por quem o
	// administrador habilita (26/11/2026; antes vinham pela AE). As colunas
	// antigas do wms.db ficam só como histórico.
	{Chave: "nota_fiscal", Coluna: "X", Rotulo: "Nota Fiscal", Tipo: TipoVinculado, Secao: SecaoFiscal},
	{Chave: "numero_cte", Coluna: "Y", Rotulo: "Número CTe", Tipo: TipoVinculado, Secao: SecaoFiscal},
	{Chave: "numero_ae", Coluna: "Z", Rotulo: "Número AE", Tipo: TipoTexto, Secao: SecaoSanitaria},
	{Chave: "permanencia", Coluna: "AA", Rotulo: "Permanência (h)", Tipo: TipoCalculado, Secao: SecaoCalculada},
	{Chave: "alterado_por", Coluna: "AB", Rotulo: "Alterado Por", Tipo: TipoAuditoria, Secao: SecaoCalculada},
	{Chave: "alterado_em", Coluna: "AC", Rotulo: "Alterado Em", Tipo: TipoAuditoria, Secao: SecaoCalculada},
	// Depois da planilha original (22/10/2026): na tela, logo após o
	// Transportador; preenchidas pela Logística.
	// AD era "Volume Previsto" até 26/11/2026 (a importação aceita os dois títulos).
	{Chave: "volume_previsto", Coluna: "AD", Rotulo: "Peso Pedido", Tipo: TipoDecimal, Secao: SecaoLogistica},
	{Chave: "observacoes", Coluna: "AE", Rotulo: "Observações", Tipo: TipoObservacao, Secao: SecaoLogistica},
	// Pedidos do 1º local de carregamento (a própria carga), 24/11/2026; os
	// locais complementares têm os seus (Local). A permissão é a do Romaneio.
	{Chave: "pedidos", Coluna: "AF", Rotulo: "Pedidos", Tipo: TipoPedidos, Secao: SecaoLogistica},
	// Peso máximo da carga, em kg, como o Peso Pedido (26/11/2026).
	{Chave: "peso_maximo", Coluna: "AG", Rotulo: "Peso Máximo", Tipo: TipoDecimal, Secao: SecaoLogistica},
	// Cliente(s) da carga e o mercado (MI/ME), digitados na Nova carga por
	// quem digita o Romaneio (26/11/2026): a coluna Cliente da tela deixa de
	// vir das linhas do painel pela AE.
	{Chave: "cliente", Coluna: "AH", Rotulo: "Cliente", Tipo: TipoClientes, Secao: SecaoLogistica},
	{Chave: "mercado", Coluna: "AI", Rotulo: "MI/ME", Tipo: TipoMercado, Secao: SecaoLogistica},
	// Contato do motorista ou do gestor imediato dele, em texto livre, na
	// janela Transporte e na linha, logo depois do Motorista (26/11/2026).
	{Chave: "contato_motorista", Coluna: "AJ", Rotulo: "Contato Motorista", Tipo: TipoObservacao, Secao: SecaoPatio},
	// Programação de carregamentos (a folha impressa, 30/11/2026): o tipo de
	// carregamento (a seção da folha, obrigatório na Nova carga) e o destino,
	// pelo PCP; o tipo de veículo, pela Mesa de Contratação (janela Transporte).
	{Chave: CampoTipoCarregamento, Coluna: "AK", Rotulo: "Tipo de Carregamento", Tipo: TipoLista, Secao: SecaoLogistica, Lista: ListaTiposCarregamento},
	{Chave: CampoTipoVeiculo, Coluna: "AL", Rotulo: "Tipo de Veículo", Tipo: TipoLista, Secao: SecaoPatio, Lista: ListaTiposVeiculo},
	{Chave: CampoDestino, Coluna: "AM", Rotulo: "Cidade/País Destino", Tipo: TipoClientes, Secao: SecaoLogistica},
}

var porChave, porColuna = func() (map[string]Campo, map[string]Campo) {
	a, b := map[string]Campo{}, map[string]Campo{}
	for _, c := range Campos {
		a[c.Chave], b[c.Coluna] = c, c
	}
	return a, b
}()

// CampoPorChave devolve o campo pela chave interna.
func CampoPorChave(k string) (Campo, bool) { c, ok := porChave[k]; return c, ok }

// CampoPorColuna devolve o campo pela letra da planilha.
func CampoPorColuna(l string) (Campo, bool) { c, ok := porColuna[l]; return c, ok }

// Gravaveis: campos guardados no banco (sem os calculados e a auditoria).
func Gravaveis() []Campo {
	var out []Campo
	for _, c := range Campos {
		if c.Editavel() {
			out = append(out, c)
		}
	}
	return out
}

// HorasOcultas: carimbos fora da tela do WMS (palavra-chave expensao-wms).
// Início e fim do embarque e os 4 documentos sanitários continuam no
// catálogo, no banco e na importação; só não aparecem na tabela, no painel
// da carga nem na matriz de permissões. Para voltarem, esvazie esta lista
// (e veja docs/expensao-wms.md: cards de status e meta de embarque).
var HorasOcultas = map[string]bool{
	"h_inicio_embarque": true,
	"h_fim_embarque":    true,
	"h_rastreabilidade": true,
	"h_dcpoa":           true,
	"h_laudo":           true,
	"h_csn":             true,
}

// HorasNaTela: os carimbos que a tela do WMS mostra, na ordem da operação.
func HorasNaTela() []Campo {
	var out []Campo
	for _, c := range Horas() {
		if !HorasOcultas[c.Chave] {
			out = append(out, c)
		}
	}
	return out
}

// Horas: os 12 carimbos K..V, na ordem da operação.
func Horas() []Campo {
	var out []Campo
	for _, c := range Campos {
		if c.EhHora() {
			out = append(out, c)
		}
	}
	return out
}

// Documentacao: os 4 documentos sanitários (Q..T) que levam ao status 09/10.
var Documentacao = []string{"h_rastreabilidade", "h_dcpoa", "h_laudo", "h_csn"}

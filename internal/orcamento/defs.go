package orcamento

import (
	"strconv"
	"strings"
)

// ─────────────────────────────────────────────────────────────
//  DEFINIÇÕES: unidades, contas, UFs, veículos e as premissas que cada
//  revisão guarda. Ji-Paraná (54) fica fora do orçamento, e com ela o
//  frete fixo do Chile, que era lançado lá.
// ─────────────────────────────────────────────────────────────

// Unidade frigorífica do orçamento.
type Unidade struct {
	Cod    string // código da empresa no ERP
	Nome   string
	Tabela string // tabela de frete que a unidade usa
}

// Unidades, na ordem da planilha (sem Ji-Paraná).
var Unidades = []Unidade{
	{"3", "Matupá", "mtpcan"},
	{"2", "Sinop", "sinop"},
	{"6", "Nova Canaã", "mtpcan"},
}

// UnidadeTransf: origem das carretas de transferência (Nova Canaã → Sinop),
// que entram no frete de venda e no monitoramento dela.
const UnidadeTransf = "6"

// UnidadePorCod devolve a unidade (ok=false se não existe).
func UnidadePorCod(cod string) (Unidade, bool) {
	for _, u := range Unidades {
		if u.Cod == cod {
			return u, true
		}
	}
	return Unidade{}, false
}

// Tabela de frete (Matupá e Nova Canaã usam a mesma).
type Tabela struct{ Cod, Nome string }

// Tabelas de frete.
var Tabelas = []Tabela{{"mtpcan", "Mtp/Can (Matupá e Nova Canaã)"}, {"sinop", "Sinop"}}

func tabelaPorCod(cod string) (Tabela, bool) {
	for _, t := range Tabelas {
		if t.Cod == cod {
			return t, true
		}
	}
	return Tabela{}, false
}

// Conta contábil do orçamento.
type Conta struct{ Cod, Nome, CC, CCNome string }

// Contas, na ordem do Resumo.
var Contas = []Conta{
	{ContaFreteVenda, "Frete s/ venda rodoviário", "1165", "Distribuição"},
	{ContaFreteCompra, "Fretes s/ compras PJ", "1486", "Originação"},
	{ContaPedVenda, "Pedágio s/ vendas", "1165", "Distribuição"},
	{ContaPedCompra, "Pedágio s/ compras", "1486", "Originação"},
	{ContaSeguro, "Seguro de cargas", "1165", "Distribuição"},
	{ContaCargaDesc, "Despesas cargas/descargas e deslocamento", "1165", "Distribuição"},
	{ContaMonit, "Monitoramento de carga", "1165", "Distribuição"},
}

// Códigos das contas.
const (
	ContaFreteVenda  = "803457"
	ContaFreteCompra = "205011"
	ContaPedVenda    = "805526"
	ContaPedCompra   = "805799"
	ContaSeguro      = "3436"
	ContaCargaDesc   = "207012"
	ContaMonit       = "805806"
)

// ContaPorCod devolve a conta (ok=false se não existe).
func ContaPorCod(cod string) (Conta, bool) {
	for _, c := range Contas {
		if c.Cod == cod {
			return c, true
		}
	}
	return Conta{}, false
}

// UFs de destino do frete de venda.
var UFs = []string{"AC", "AL", "AM", "AP", "BA", "CE", "DF", "ES", "GO", "MA", "MG", "MS", "MT", "PA", "PB", "PE", "PI", "PR",
	"RJ", "RN", "RO", "RR", "RS", "SC", "SE", "SP", "TO"}

func ufValida(uf string) bool {
	for _, x := range UFs {
		if x == uf {
			return true
		}
	}
	return false
}

// Veiculo do frete de venda MI. Cap é o parâmetro com a capacidade (t).
type Veiculo struct{ Cod, Nome, Curto, Cap string }

// Veiculos do frete de venda MI.
var Veiculos = []Veiculo{
	{"carreta", "Carreta caixaria", "Carreta", "cap_carreta"},
	{"bitruck", "Bitruck caixaria", "Bitruck", "cap_bitruck"},
	{"cosso", "Carreta carne c/osso", "C/osso", "cap_cosso"},
}

func veiculoValido(v string) bool {
	for _, x := range Veiculos {
		if x.Cod == v {
			return true
		}
	}
	return false
}

// Grupos de premissas (coluna grupo de valores e textos).
const (
	GProd   = "prod"   // produção por unidade e mês
	GTransf = "transf" // transferência Nova Canaã → Sinop, por mês
	GPar    = "par"    // parâmetros (por unidade ou gerais)
	GTar    = "tar"    // tarifas de frete de venda, por tabela
	GMix    = "mix"    // mix de toneladas por UF, por unidade e veículo
	GFC     = "fc"     // frete de compra: faixas por unidade
	GVerba  = "verba"  // verbas (carga/descarga, pedágio)
	GAnt    = "ant"    // orçamento anterior, por conta, unidade e mês
	GReal   = "real"   // realizado, por conta, unidade e mês
)

// Indicador de produção (ou da transferência).
type Indicador struct {
	Key, Nome, Ajuda string
	Dec              int
}

// Producao: o que a área informa por unidade e mês (seção 5.3 do mapa da
// planilha). Os marcados "informativo" não entram no cálculo.
var Producao = []Indicador{
	{"dias_uteis", "Dias úteis", "Informativo.", 0},
	{"cabecas", "Cabeças abatidas", "Frete de compra e pedágio de compra.", 0},
	{"pecas", "Peças desossadas", "Informativo.", 0},
	{"boi_processado", "Boi processado", "Informativo.", 0},
	{"kg_entrada_desossa", "Kg entrada desossa", "Informativo.", 0},
	{"kg_entrada_abate", "Kg entrada abate", "Base dos miúdos e da bucharia.", 0},
	{"kg_desossa", "Kg desossa produzida", "Base das toneladas de desossa (ME e MI).", 0},
	{"kg_cosso", "Kg carne c/osso", "Toneladas e carretas de carne c/osso.", 0},
	{"faturamento", "Faturamento (R$ mil)", "Base do seguro de cargas.", 0},
}

// Transferencia: o que a área informa para as carretas Nova Canaã → Sinop.
var Transferencia = []Indicador{
	{"pecas_dia", "Transf.: peças/dia disponíveis", "Traseiro e dianteiro, boi e vaca.", 0},
	{"dias", "Transf.: dias trabalhados", "", 0},
}

func indicador(lista []Indicador, k string) (Indicador, bool) {
	for _, x := range lista {
		if x.Key == k {
			return x, true
		}
	}
	return Indicador{}, false
}

// Param: parâmetro da revisão. Por unidade (um valor para cada) ou geral.
type Param struct {
	Key, Nome, Unid, Ajuda string
	PorUnidade             bool
	Padrao                 map[string]float64 // código da unidade → valor ("" para o geral)
}

func todas(v float64) map[string]float64 { return map[string]float64{"3": v, "2": v, "6": v} }
func cada(mtp, sinop, canaa float64) map[string]float64 {
	return map[string]float64{"3": mtp, "2": sinop, "6": canaa}
}
func geral(v float64) map[string]float64 { return map[string]float64{"": v} }

// Params, na ordem da aba Parâmetros. Valores padrão: os da planilha RV maio.
var Params = []Param{
	// Rendimentos e destino
	{"pct_miudos", "% miúdos total", "%", "Sobre o kg de entrada do abate (vinha do Modelo Frialto).", true, cada(8.6, 8.9, 11.3)},
	{"pct_bucharia", "% bucharia", "%", "Parte dos miúdos que é bucharia.", true, cada(1.35, 1.5, 1.9)},
	{"desossa_me", "Desossa para ME", "%", "O resto da desossa vai para o MI.", true, todas(49)},
	{"miudos_me", "Miúdos para ME", "%", "O resto dos miúdos (com bucharia) vai para o MI.", true, todas(45)},
	{"mix_carreta", "Caixaria MI em carreta", "%", "O resto vai de bitruck.", true, todas(85)},
	// Capacidades (tabela única)
	{"cap_carreta", "Capacidade carreta caixaria", "t", "R$/t e nº de carretas.", true, todas(28)},
	{"cap_cosso", "Capacidade carreta c/osso", "t", "R$/t e nº de carretas de carne c/osso.", true, todas(28)},
	{"cap_bitruck", "Capacidade bitruck", "t", "R$/t e nº de bitrucks.", true, todas(16)},
	{"cap_container", "Capacidade container", "t", "R$/t do ME e nº de containers.", true, cada(27, 26, 27)},
	// Pedágio
	{"pedagio_viagem", "Pedágio por viagem de venda", "R$", "Carretas MI, bitrucks e containers.", true, cada(1743.33, 1676.20, 1621.00)},
	{"pedagio_cabeca", "Pedágio de compra por cabeça", "R$", "", true, cada(2.31, 7.32, 2.98)},
	// Frete de compra
	{"meta_carreta", "Frete compra: meta carreta", "%", "Parte das cabeças que vem de carreta.", true, cada(35, 35, 12.5)},
	{"meta_julieta", "Frete compra: meta julieta", "%", "", true, cada(15, 15, 12.5)},
	{"meta_truck", "Frete compra: meta truck", "%", "", true, cada(50, 50, 75)},
	{"km_medio", "Frete compra: km médio acima de 200 km", "km", "Multiplica a tarifa em R$/km da última faixa.", true, cada(292, 318, 280)},

	// Gerais
	{"pedagio_taxa", "Taxa sobre o pedágio", "%", "Venda e compra.", false, geral(0.05)},
	{"seguro_pct_carne", "Seguro: parcela carne do faturamento", "%", "", false, geral(97.7)},
	{"seguro_taxa", "Seguro: taxa do prêmio", "%", "", false, geral(0.04)},
	{"seguro_iof", "Seguro: IOF sobre o prêmio", "%", "", false, geral(7.38)},
	{"isca", "Monitoramento: isca por viagem", "R$", "Carreta, bitruck e container.", false, geral(286)},
	{"termo20", "Monitoramento: termógrafo 20 dias", "R$", "Por carreta e bitruck.", false, geral(70.71)},
	{"termo120", "Monitoramento: termógrafo 120 dias", "R$", "Por container.", false, geral(70.74)},
	{"termo120_qtd", "Monitoramento: termógrafos 120 dias por container", "un", "", false, geral(2.5)},
	{"cap_gado_carreta", "Frete compra: cabeças por carreta", "cab", "", false, geral(45)},
	{"cap_gado_julieta", "Frete compra: cabeças por julieta", "cab", "", false, geral(36)},
	{"cap_gado_truck", "Frete compra: cabeças por truck", "cab", "", false, geral(18)},
	{"transf_pecas_carreta", "Transferência: peças por carreta", "pç", "Nova Canaã → Sinop.", false, geral(550)},
	{"transf_frete", "Transferência: frete por viagem", "R$", "Nova Canaã → Sinop.", false, geral(5156.58)},
}

// ParamPorKey devolve o parâmetro (ok=false se não existe).
func ParamPorKey(k string) (Param, bool) {
	for _, p := range Params {
		if p.Key == k {
			return p, true
		}
	}
	return Param{}, false
}

// Frete de compra: frotas e faixas de distância.
type Frota struct{ Cod, Nome, Cap string }

// Frotas do frete de compra (gado).
var Frotas = []Frota{{"carreta", "Carreta", "cap_gado_carreta"}, {"julieta", "Julieta", "cap_gado_julieta"}, {"truck", "Truck", "cap_gado_truck"}}

// NFaixas: faixas de distância do frete de compra; a última é a acima de
// 200 km, com tarifa em R$/km × km médio.
const NFaixas = 9

// NomeFaixaPadrao: o nome da faixa quando a revisão não tem um.
func NomeFaixaPadrao(n int) string {
	if n == NFaixas {
		return "Acima de 200 km (R$/km)"
	}
	return "Faixa " + strconv.Itoa(n)
}

// Base de cálculo de uma verba.
const (
	BaseMensal       = "mensal"        // R$ por mês, rateado pela participação nas carretas MI
	BaseCarretaMI    = "carreta_mi"    // R$ por carreta MI (caixaria + c/osso)
	BaseCarretaCosso = "carreta_cosso" // R$ por carreta de carne c/osso
	BaseContainer    = "container"     // R$ por container
)

// NomeBase: a base como a tela mostra.
func NomeBase(b string) string {
	switch b {
	case BaseMensal:
		return "R$ por mês, rateado pelas carretas MI"
	case BaseCarretaMI:
		return "R$ por carreta MI"
	case BaseCarretaCosso:
		return "R$ por carreta c/osso"
	case BaseContainer:
		return "R$ por container"
	}
	return b
}

// Verba: valor fixo lançado numa conta. Entra diz se soma no total (as que
// a planilha calculava fora dos totais vêm desmarcadas).
type Verba struct {
	Key, Nome, Conta, Base string
	Padrao                 float64
	Entra                  bool
}

// Verbas, na ordem da aba.
var Verbas = []Verba{
	{"desloc_vazio", "Deslocamento vazio", ContaCargaDesc, BaseMensal, 100000, true},
	{"compl_frete", "Complemento de frete", ContaCargaDesc, BaseMensal, 25000, true},
	{"bonif_metas", "Bonificação metas de carregamento", ContaCargaDesc, BaseMensal, 130000, true},
	{"negoc_frete", "Negociação de frete", ContaCargaDesc, BaseMensal, 20500, true},
	{"roteirizacao", "Roteirização", ContaCargaDesc, BaseMensal, 27000, true},
	{"frete_devolucao", "Frete devolução", ContaCargaDesc, BaseMensal, 22000, true},
	{"ganchos", "Bonificação ganchos", ContaCargaDesc, BaseCarretaCosso, 220, true},
	{"diarias_cliente", "Diárias de cliente", ContaCargaDesc, BaseCarretaMI, 595, false},
	{"despesa_descarga", "Despesa de descarga", ContaCargaDesc, BaseCarretaMI, 740, false},
	{"diarias_container", "Diárias de container", ContaCargaDesc, BaseContainer, 325, false},
	{"desloc_container", "Deslocamento vazio de container", ContaCargaDesc, BaseContainer, 665, false},
	{"corp_pedagio", "Mensalidade Corp (pedágio)", ContaPedVenda, BaseMensal, 599, false},
}

func verbaPorKey(k string) (Verba, bool) {
	for _, v := range Verbas {
		if v.Key == k {
			return v, true
		}
	}
	return Verba{}, false
}

// Campos da tarifa de cada UF (por veículo: tabela anterior e reajuste).
var camposTarifa = []string{"km", "carreta_ant", "carreta_reaj", "bitruck_ant", "bitruck_reaj", "cosso_ant", "cosso_reaj"}

// UFExport: a linha da tarifa do container (frete ME, Santos).
const UFExport = "EX"

var camposContainer = []string{"km", "container_ant", "container_reaj"}

var camposFC = func() []string {
	var out []string
	for _, f := range Frotas {
		out = append(out, "viag_"+f.Cod, "tar_"+f.Cod)
	}
	return out
}()

// Chave de uma célula de premissa. M = 0 quando não é mensal.
type Chave struct {
	G, U, I string
	M       int
}

func contem(lista []string, s string) bool {
	for _, x := range lista {
		if x == s {
			return true
		}
	}
	return false
}

func unidadeValida(u string) bool { _, ok := UnidadePorCod(u); return ok }

// ChaveValida: a célula numérica existe nas definições (nada fora delas é
// gravado).
func ChaveValida(k Chave) bool {
	mensal := k.M >= 1 && k.M <= 12
	switch k.G {
	case GProd:
		_, ok := indicador(Producao, k.I)
		return ok && unidadeValida(k.U) && mensal
	case GTransf:
		_, ok := indicador(Transferencia, k.I)
		return ok && k.U == UnidadeTransf && mensal
	case GPar:
		p, ok := ParamPorKey(k.I)
		if !ok || k.M != 0 {
			return false
		}
		if p.PorUnidade {
			return unidadeValida(k.U)
		}
		return k.U == ""
	case GTar:
		if _, ok := tabelaPorCod(k.U); !ok || k.M != 0 {
			return false
		}
		uf, campo, _ := strings.Cut(k.I, "|")
		if uf == UFExport {
			return contem(camposContainer, campo)
		}
		return ufValida(uf) && contem(camposTarifa, campo)
	case GMix:
		uf, v, _ := strings.Cut(k.I, "|")
		return unidadeValida(k.U) && k.M == 0 && ufValida(uf) && veiculoValido(v)
	case GFC:
		f, campo, _ := strings.Cut(k.I, "|")
		n, err := strconv.Atoi(strings.TrimPrefix(f, "f"))
		return unidadeValida(k.U) && k.M == 0 && strings.HasPrefix(f, "f") && err == nil && n >= 1 && n <= NFaixas && contem(camposFC, campo)
	case GVerba:
		key, flag, temFlag := strings.Cut(k.I, "|")
		_, ok := verbaPorKey(key)
		return ok && k.U == "" && k.M == 0 && (!temFlag || flag == "entra")
	case GAnt, GReal:
		_, ok := ContaPorCod(k.I)
		return ok && unidadeValida(k.U) && mensal
	}
	return false
}

// TextoValido: a célula de texto existe nas definições.
func TextoValido(k Chave) bool {
	if k.M != 0 {
		return false
	}
	switch k.G {
	case GTar:
		uf, campo, _ := strings.Cut(k.I, "|")
		_, ok := tabelaPorCod(k.U)
		return ok && campo == "destino" && (uf == UFExport || ufValida(uf))
	case GFC:
		f, campo, _ := strings.Cut(k.I, "|")
		n, err := strconv.Atoi(strings.TrimPrefix(f, "f"))
		return unidadeValida(k.U) && strings.HasPrefix(f, "f") && err == nil && n >= 1 && n <= NFaixas && campo == "nome"
	}
	return false
}

// Padroes: os valores com que uma revisão em branco começa (parâmetros e
// verbas da planilha RV maio). Produção, tarifas, mix e faixas ficam vazios.
func Padroes() map[Chave]float64 {
	out := map[Chave]float64{}
	for _, p := range Params {
		for u, v := range p.Padrao {
			out[Chave{G: GPar, U: u, I: p.Key}] = v
		}
	}
	for _, v := range Verbas {
		out[Chave{G: GVerba, I: v.Key}] = v.Padrao
		e := 0.0
		if v.Entra {
			e = 1
		}
		out[Chave{G: GVerba, I: v.Key + "|entra"}] = e
	}
	return out
}

// Descrever: a célula como o histórico mostra ("Produção · Matupá ·
// Cabeças abatidas · mai").
func Descrever(k Chave) string {
	nomeU := k.U
	if u, ok := UnidadePorCod(k.U); ok {
		nomeU = u.Nome
	} else if t, ok := tabelaPorCod(k.U); ok {
		nomeU = "Tabela " + t.Nome
	}
	mes := ""
	if k.M >= 1 && k.M <= 12 {
		mes = MesCurto(k.M)
	}
	partes := []string{}
	add := func(s ...string) {
		for _, x := range s {
			if x != "" {
				partes = append(partes, x)
			}
		}
	}
	switch k.G {
	case GProd:
		i, _ := indicador(Producao, k.I)
		add("Produção", nomeU, i.Nome, mes)
	case GTransf:
		i, _ := indicador(Transferencia, k.I)
		add("Produção", nomeU, i.Nome, mes)
	case GPar:
		p, _ := ParamPorKey(k.I)
		if p.PorUnidade {
			add("Parâmetros", nomeU, p.Nome)
		} else {
			add("Parâmetros gerais", p.Nome)
		}
	case GTar:
		uf, campo, _ := strings.Cut(k.I, "|")
		if uf == UFExport {
			uf = "Container (exportação)"
		}
		add("Tarifas", nomeU, uf, nomeCampoTarifa(campo))
	case GMix:
		uf, v, _ := strings.Cut(k.I, "|")
		for _, x := range Veiculos {
			if x.Cod == v {
				v = x.Nome
			}
		}
		add("Mix por UF", nomeU, uf, v)
	case GFC:
		f, campo, _ := strings.Cut(k.I, "|")
		add("Frete compra", nomeU, "faixa "+strings.TrimPrefix(f, "f"), nomeCampoFC(campo))
	case GVerba:
		key, flag, _ := strings.Cut(k.I, "|")
		v, _ := verbaPorKey(key)
		if flag == "entra" {
			add("Verbas", v.Nome, "entra no total")
		} else {
			add("Verbas", v.Nome)
		}
	case GAnt, GReal:
		c, _ := ContaPorCod(k.I)
		g := "Orçamento anterior"
		if k.G == GReal {
			g = "Realizado"
		}
		add(g, nomeU, c.Cod+" "+c.Nome, mes)
	default:
		add(k.G, k.U, k.I, mes)
	}
	return strings.Join(partes, " · ")
}

func nomeCampoTarifa(c string) string {
	switch c {
	case "km":
		return "km"
	case "destino":
		return "destino de referência"
	}
	v, tipo, _ := strings.Cut(c, "_")
	nome := v
	for _, x := range Veiculos {
		if x.Cod == v {
			nome = x.Nome
		}
	}
	if v == "container" {
		nome = "Container"
	}
	if tipo == "reaj" {
		return nome + " reajuste %"
	}
	return nome + " tabela anterior"
}

func nomeCampoFC(c string) string {
	if c == "nome" {
		return "nome"
	}
	tipo, f, _ := strings.Cut(c, "_")
	nome := f
	for _, x := range Frotas {
		if x.Cod == f {
			nome = x.Nome
		}
	}
	if tipo == "viag" {
		return "viagens no histórico " + strings.ToLower(nome)
	}
	return "tarifa " + strings.ToLower(nome)
}

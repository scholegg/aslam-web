// Package domain concentra o vocabulário da planilha de viagens: mapa de
// colunas, regras de status, fórmulas, semanas ISO e formatação pt-BR.
//
// É a fonte única dessas regras. No sistema antigo elas existiam em dois
// lugares (FormAslam.cs e js/rules/*.js) e precisavam concordar à mão;
// aqui o servidor decide e a tela só exibe.
package domain

// Kind é o tipo de dado de uma coluna.
type Kind int

const (
	KText     Kind = iota // texto livre ou identificador (CTe, documento)
	KDateTime             // data e hora (dd/mm/yyyy hh:mm:ss)
	KDate                 // só data (dd/mm/yyyy)
	KNumber               // decimal
	KInt                  // inteiro (semana, revisada, caso devolução)
)

// Field descreve uma coluna da aba mensal (A:AU), na mesma ordem e com os
// mesmos cabeçalhos de FIELD_MAPS no FormAslam.cs.
type Field struct {
	Key     string // chave do registro (igual ao frontend antigo)
	Header  string // cabeçalho da coluna na planilha
	Col     int    // coluna 1-based (A = 1)
	Kind    Kind
	Formula bool   // calculada; nunca gravada por painel ou importação
	DB      string // coluna no banco; vazio para fórmula
	Width   float64
}

// Fields é o contrato de colunas. A ordem é a ordem da planilha.
var Fields = []Field{
	{Key: "cidadeOrigem", Header: "Cidade origem", Col: 1, DB: "cidade_origem", Width: 16},
	{Key: "autEmbarque", Header: "Aut. de embarque", Col: 2, DB: "aut_embarque", Width: 16},
	{Key: "situacao", Header: "Situação", Col: 3, DB: "situacao", Width: 18},
	{Key: "situacaoTempoEntregaTratativa", Header: "Situação tempo entrega/tratativa", Col: 4, DB: "situacao_tempo", Width: 28},
	{Key: "documento", Header: "Documento", Col: 5, DB: "documento", Width: 14},
	{Key: "destinatario", Header: "Destinatário", Col: 6, DB: "destinatario", Width: 34},
	{Key: "cidadeDestinatario", Header: "Cidade destinatário", Col: 7, DB: "cidade_destinatario", Width: 22},
	{Key: "estadoDestinatario", Header: "Estado destinatário", Col: 8, DB: "estado_destinatario", Width: 8},
	{Key: "motorista", Header: "Motorista", Col: 9, DB: "motorista", Width: 28},
	{Key: "placaVeiculo", Header: "Placa veículo", Col: 10, DB: "placa_veiculo", Width: 14},
	{Key: "placaCarreta", Header: "Placa da carreta", Col: 11, DB: "placa_carreta", Width: 14},
	{Key: "transportadora", Header: "Transportadora", Col: 12, DB: "transportadora", Width: 34},

	// Preenchimento manual. Não vêm do CSV.
	{Key: "dataPedido", Header: "Data Pedido", Col: 13, Kind: KDate, DB: "data_pedido", Width: 14},
	{Key: "dataHoraNfe", Header: "Data/Horário NFe", Col: 14, Kind: KDateTime, DB: "data_hora_nfe", Width: 21},

	{Key: "previsaoInicio", Header: "Previsão de Início", Col: 15, Kind: KDateTime, DB: "previsao_inicio", Width: 21},
	{Key: "inicioViagem", Header: "Início da Viagem", Col: 16, Kind: KDateTime, DB: "inicio_viagem", Width: 21},
	{Key: "previsaoEntrega", Header: "Previsão de Entrega", Col: 17, Kind: KDateTime, DB: "previsao_entrega", Width: 21},
	{Key: "chegadaCliente", Header: "Chegada no Cliente", Col: 18, Kind: KDateTime, DB: "chegada_cliente", Width: 21},

	// Fórmula: Chegada no Cliente + franquia.
	{Key: "dataHoraInicio", Header: "Data/Hora Início", Col: 19, Kind: KDateTime, Formula: true, Width: 21},

	{Key: "saidaCliente", Header: "Saída do Cliente", Col: 20, Kind: KDateTime, DB: "saida_cliente", Width: 21},

	// Fórmulas: horas além da franquia e valor da diária.
	{Key: "horasNaDiaria", Header: "Horas na Diária", Col: 21, Kind: KNumber, Formula: true, Width: 14},
	{Key: "valorAutorizado", Header: "Valor Autorizado R$", Col: 22, Kind: KNumber, Formula: true, Width: 18},

	// Identificador fiscal: texto, preserva zeros à esquerda.
	{Key: "cteDiarias", Header: "CTe Diárias", Col: 23, DB: "cte_diarias", Width: 16},

	{Key: "gastosDescargas", Header: "Valor Descarga", Col: 24, Kind: KNumber, DB: "gastos_descargas", Width: 18},
	{Key: "valorDifDescarga", Header: "Valor Dif Descarga", Col: 25, Kind: KNumber, DB: "valor_dif_descarga", Width: 18},
	{Key: "peso", Header: "Peso", Col: 26, Kind: KNumber, DB: "peso", Width: 12},

	{Key: "obsValorDescarga", Header: "Obs. Valor Descarga", Col: 27, DB: "obs_valor_descarga", Width: 24},
	{Key: "motivoDescarga", Header: "Motivo Descarga", Col: 28, DB: "motivo_descarga", Width: 26},
	{Key: "local", Header: "Local", Col: 29, DB: "local", Width: 24},
	{Key: "areaResponsavel", Header: "Área Responsável", Col: 30, DB: "area_responsavel", Width: 18},
	{Key: "motivo", Header: "Motivo Diárias", Col: 31, DB: "motivo_diarias", Width: 18},

	{Key: "comercial", Header: "Comercial", Col: 32, DB: "comercial", Width: 22},
	{Key: "pedido", Header: "Pedido", Col: 33, DB: "pedido", Width: 16},

	{Key: "temDiarias", Header: "Diárias?", Col: 34, DB: "tem_diarias", Width: 10},
	{Key: "temDescarga", Header: "Descarga?", Col: 35, DB: "tem_descarga", Width: 10},
	{Key: "mesCompetencia", Header: "Mês de Competência", Col: 36, DB: "mes_competencia", Width: 18},

	{Key: "observacoes", Header: "Observações", Col: 37, DB: "observacoes", Width: 36},

	// Vazio = sem devolução; 1 informada; 2 revendida; 3 entregue.
	{Key: "casoDevolucao", Header: "Caso Devolução", Col: 38, Kind: KInt, DB: "caso_devolucao", Width: 12},
	{Key: "obsDevolucao", Header: "Observações Devolução", Col: 39, DB: "obs_devolucao", Width: 30},
	{Key: "valorFreteDevolucao", Header: "Valor Frete Devolução", Col: 40, Kind: KNumber, DB: "valor_frete_devolucao", Width: 18},
	{Key: "cteFreteDevolucao", Header: "CTe Frete Devolução", Col: 41, DB: "cte_frete_devolucao", Width: 18},

	// Semana ISO da MENOR data da AE (Previsão de Início / de Entrega).
	{Key: "semanaEmbarque", Header: "Semana Embarque", Col: 42, Kind: KInt, DB: "semana_embarque", Width: 14},
	{Key: "semanaEntrega", Header: "Semana Entrega", Col: 43, Kind: KInt, DB: "semana_entrega", Width: 14},

	// 0 = pendente de revisão (toda linha nova), 1 = revisada, vazio = linha antiga.
	{Key: "revisada", Header: "Revisada", Col: 44, Kind: KInt, DB: "revisada", Width: 10},

	// Ajustes da diária só desta linha (janela do Ctrl+Alt+H); vazio = o
	// parâmetro geral (franquia e valor da diária) ou as horas calculadas.
	{Key: "diariaInicioDias", Header: "Início Diária (dias)", Col: 45, Kind: KNumber, DB: "diaria_inicio_dias", Width: 16},
	{Key: "diariaValorHora", Header: "Valor Hora Diária R$", Col: 46, Kind: KNumber, DB: "diaria_valor_hora", Width: 18},
	{Key: "diariaHoras", Header: "Horas Diária (manual)", Col: 47, Kind: KNumber, DB: "diaria_horas", Width: 18},
}

var fieldByKey = func() map[string]*Field {
	m := make(map[string]*Field, len(Fields))
	for i := range Fields {
		m[Fields[i].Key] = &Fields[i]
	}
	return m
}()

// FieldByKey devolve a coluna pela chave, ou nil.
func FieldByKey(key string) *Field { return fieldByKey[key] }

// StoredFields são as colunas gravadas no banco (todas menos as fórmulas).
var StoredFields = func() []Field {
	out := make([]Field, 0, len(Fields))
	for _, f := range Fields {
		if !f.Formula {
			out = append(out, f)
		}
	}
	return out
}()

// PanelEditable são os únicos campos que o painel pode alterar (B07 no C#).
// Documento, AE, Situação e as semanas nunca são sobrescritos pela tela.
var PanelEditable = map[string]bool{
	"observacoes":     true,
	"obsDevolucao":    true,
	"casoDevolucao":   true,
	"gastosDescargas": true,
	"motivoDescarga":  true,
	"previsaoEntrega": true,
	"revisada":        true,
	// Os ajustes da diária da linha (janela do Ctrl+Alt+H).
	"diariaInicioDias": true,
	"diariaValorHora":  true,
	"diariaHoras":      true,
}

// SoLeituraNaTabela: colunas que vêm da importação (CSV do roteamento ou
// planilha) e que Administração → Dados completos mostra sem editar.
var SoLeituraNaTabela = map[string]bool{"previsaoInicio": true, "inicioViagem": true}

// BlankCheckKeys define "linha vazia" (BUSINESS_BLANK_CHECK_KEYS).
var BlankCheckKeys = []string{
	"cidadeOrigem", "autEmbarque", "situacao", "situacaoTempoEntregaTratativa",
	"documento", "destinatario", "cidadeDestinatario", "estadoDestinatario",
	"motorista", "placaVeiculo", "placaCarreta", "transportadora",
	"previsaoInicio", "inicioViagem", "chegadaCliente",
	"horasNaDiaria", "valorAutorizado", "gastosDescargas", "motivoDescarga",
}

// IsMoneyField: colunas exibidas em R$.
func IsMoneyField(key string) bool {
	switch key {
	case "valorAutorizado", "gastosDescargas", "valorDifDescarga", "valorFreteDevolucao", "diariaValorHora":
		return true
	}
	return false
}

// MonthsPtBR é o vocabulário de meses (nomes das antigas abas).
var MonthsPtBR = [12]string{
	"JANEIRO", "FEVEREIRO", "MARÇO", "ABRIL", "MAIO", "JUNHO",
	"JULHO", "AGOSTO", "SETEMBRO", "OUTUBRO", "NOVEMBRO", "DEZEMBRO",
}

// MonthsShortPtBR são as abreviações usadas em gráficos e seletores.
var MonthsShortPtBR = [12]string{
	"JAN", "FEV", "MAR", "ABR", "MAI", "JUN",
	"JUL", "AGO", "SET", "OUT", "NOV", "DEZ",
}

// MonthName devolve o nome pt-BR do mês 1..12.
func MonthName(m int) string {
	if m < 1 || m > 12 {
		return ""
	}
	return MonthsPtBR[m-1]
}

// MonthFromName reconhece "JUNHO", "junho", "JUNHO 2026" (compatível com
// ExtractCanonicalMonthName). Devolve 0 quando não é mês.
func MonthFromName(name string) int {
	n := NormalizeHeader(name)
	for i, m := range MonthsPtBR {
		mn := NormalizeHeader(m)
		if n == mn || len(n) > len(mn) && n[:len(mn)+1] == mn+" " {
			return i + 1
		}
	}
	return 0
}

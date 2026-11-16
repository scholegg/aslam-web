package opentech

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ─────────────────────────────────────────────────────────────
//  MÉTODOS DO PAINEL: as colunas do painel (a exportação "Acompanhamento
//  dos documentos" do portal), conferidas nota a nota em produção
//  (docs/opentech-api.md). Os relatórios trazem o período inteiro numa
//  chamada; o detalhe da AE (sgrRetornaAEV3) é chamado só para AE nova.
// ─────────────────────────────────────────────────────────────

// AEResumo: uma AE do relatório de AEs (sgrRelRelacaoAutorizacaoEmbarqueV2).
type AEResumo struct {
	AE             string
	Situacao       string // "EM ANDAMENTO", "AGUARDANDO", "CONCLUÍDO"... (SITUACAO)
	Origem         string // cidade de origem (DSCIDORIGDEST, antes da "/")
	Transportadora string // DSTRANSPORTADORA (o nome inteiro, como no portal)
	Placa, Carreta string
	PrevInicio     *time.Time
	Inicio         *time.Time
}

// RelacaoAEs: as AEs com a previsão de início no período, aguardando
// início, em andamento ou concluídas (canceladas ficam de fora).
func (c *Cliente) RelacaoAEs(ctx context.Context, desde, ate time.Time) ([]AEResumo, error) {
	ls, err := c.consultar(ctx, "sgrRelRelacaoAutorizacaoEmbarqueV2", Param{"nrAE", 0}, Param{"cdCidadeOrigem", 0}, Param{"cdCidadeDestino", 0},
		Param{"cdMot1", 0}, Param{"cdCavalo", 0}, Param{"cdCarreta1", 0}, Param{"cdCarreta2", 0},
		Param{"flAndamento", true}, Param{"flAguardandoIni", true}, Param{"flConcluida", true}, Param{"flCancelada", false},
		Param{"dtPrevInicio", desde}, Param{"dtPrevFim", ate}, Param{"flVinculo", ""})
	if err != nil {
		return nil, err
	}
	var out []AEResumo
	for _, l := range ls {
		ae := aeDe(l["NRAE"])
		sit := strings.TrimSpace(l["SITUACAO"])
		if ae == "" || strings.Contains(strings.ToUpper(sit), "CANCEL") {
			continue
		}
		a := AEResumo{AE: ae, Situacao: sit, Transportadora: strings.TrimSpace(l["DSTRANSPORTADORA"]),
			Placa: Placa(l["NRPLACACAVALO"]), Carreta: Placa(l["NRPLACACARRETA"])}
		if o, _, ok := strings.Cut(l["DSCIDORIGDEST"], "/"); ok || o != "" {
			a.Origem = strings.TrimSpace(o)
		}
		a.PrevInicio, a.Inicio = dataOuNil(l["DTPREVINIDB"]), dataOuNil(l["DTINIDB"])
		out = append(out, a)
	}
	c.rmu.Lock()
	c.relacao, c.relacaoEm = out, time.Now()
	c.rmu.Unlock()
	return out, nil
}

// AEsCanceladas: as AEs canceladas com a previsão de início no período
// (a mesma relação, só com flCancelada; uns 2 s). A sincronização tira do
// painel as notas delas: a AE que substitui a cancelada traz as mesmas notas.
func (c *Cliente) AEsCanceladas(ctx context.Context, desde, ate time.Time) ([]string, error) {
	ls, err := c.consultar(ctx, "sgrRelRelacaoAutorizacaoEmbarqueV2", Param{"nrAE", 0}, Param{"cdCidadeOrigem", 0}, Param{"cdCidadeDestino", 0},
		Param{"cdMot1", 0}, Param{"cdCavalo", 0}, Param{"cdCarreta1", 0}, Param{"cdCarreta2", 0},
		Param{"flAndamento", false}, Param{"flAguardandoIni", false}, Param{"flConcluida", false}, Param{"flCancelada", true},
		Param{"dtPrevInicio", desde}, Param{"dtPrevFim", ate}, Param{"flVinculo", ""})
	if err != nil {
		return nil, err
	}
	var out []string
	for _, l := range ls {
		if ae := aeDe(l["NRAE"]); ae != "" && strings.Contains(strings.ToUpper(l["SITUACAO"]), "CANCEL") {
			out = append(out, ae)
		}
	}
	return out, nil
}

// DocumentoAE: um documento da AE (sgrRetornaAEV3, tabela sgrDocumentos).
type DocumentoAE struct {
	Numero       string // NRDOC, como o cliente informou ("202885 E 90444")
	CodSituacao  int    // FLSITUACAO: 0 nova, 1 entregue, 5 chegada, 7 pendente, 8 cancelado
	Situacao     string // DSSITUACAO ("EM VIAGEM", "ENTREGUE/COLETADO"...)
	Destinatario string // DSNOME (o local de entrega)
	CNPJ         string
	Cidade, UF   string // DSNOMECID
	Prevista     *time.Time
	Realizada    *time.Time
}

// AEDetalhe: a AE e os documentos (sgrRetornaAEV3).
type AEDetalhe struct {
	AE             string
	CodSituacao    int // AENova, AEEmAndamento, AEEncerrada, AECancelada
	Origem         string
	Motorista      string
	Placa, Carreta string
	Transportadora string // DSNOMETRANSP (às vezes abreviado; o relatório de AEs traz o inteiro)
	PrevInicio     *time.Time
	Inicio         *time.Time
	Documentos     []DocumentoAE
}

// DetalheAE consulta a AE com os documentos (sgrRetornaAEV3).
func (c *Cliente) DetalheAE(ctx context.Context, ae string) (*AEDetalhe, error) {
	n, err := strconv.Atoi(strings.TrimSpace(ae))
	if err != nil || n <= 0 {
		return nil, &Erro{"sgrRetornaAEV3", "AE " + ae + " não é um número de viagem da OpenTech"}
	}
	r, err := c.consultarTudo(ctx, "sgrRetornaAEV3", Param{"cdviag", n})
	if err != nil {
		return nil, err
	}
	vs := r.Tabelas["sgrViagem"]
	if len(vs) == 0 {
		return nil, &Erro{"sgrRetornaAEV3", descOu(r.Descricao, "AE "+ae+" não encontrada")}
	}
	v := vs[0]
	d := &AEDetalhe{AE: aeDe(v["CDVIAG"]), Origem: strings.TrimSpace(v["DSCIDORIGEM"]), Motorista: strings.TrimSpace(v["DSMOTORISTA1"]),
		Placa: Placa(v["NRPLACACAVALO"]), Carreta: Placa(v["NRPLACACARRETA"]), Transportadora: strings.TrimSpace(v["DSNOMETRANSP"]),
		PrevInicio: dataOuNil(v["DTPREVINI"]), Inicio: dataOuNil(v["DTINI"])}
	d.CodSituacao, _ = strconv.Atoi(strings.TrimSpace(v["FLSITUACAO"]))
	for _, l := range r.Tabelas["sgrDocumentos"] {
		doc := DocumentoAE{Numero: strings.TrimSpace(l["NRDOC"]), Situacao: strings.TrimSpace(l["DSSITUACAO"]), Destinatario: strings.TrimSpace(l["DSNOME"]),
			CNPJ: strings.TrimSpace(l["NRCGCCPF"]), Prevista: dataOuNil(l["DTPREVISTA"]), Realizada: dataOuNil(l["DTREALIZADA"])}
		doc.CodSituacao, _ = strconv.Atoi(strings.TrimSpace(l["FLSITUACAO"]))
		doc.Cidade, doc.UF = CidadeUF(l["DSNOMECID"])
		d.Documentos = append(d.Documentos, doc)
	}
	return d, nil
}

// Entrega: um documento do relatório de entregas
// (sgrRelColetaEntregaListaEntregas, previstas no período).
type Entrega struct {
	AE, Documento, Situacao, Destinatario string
	CodSituacao                           int
	Prevista, Realizada                   *time.Time
}

// Entregas: os documentos com a entrega prevista no período, numa chamada
// (o filtro de placa da OpenTech não funciona: vem tudo do cliente).
func (c *Cliente) Entregas(ctx context.Context, desde, ate time.Time) ([]Entrega, error) {
	ls, err := c.consultar(ctx, "sgrRelColetaEntregaListaEntregas", Param{"dtinicial", desde}, Param{"dtfinal", ate}, Param{"cdtransp", 0},
		Param{"cdpaisorigemveic", 0}, Param{"nrplaca", ""}, Param{"tiporelatorio", "P"}, Param{"cddest", 0}, Param{"nrfrota", ""})
	if err != nil {
		return nil, err
	}
	var out []Entrega
	for _, l := range ls {
		e := Entrega{AE: aeDe(l["CDVIAG"]), Documento: strings.TrimSpace(l["NRDOC"]), Situacao: strings.TrimSpace(l["DSSITUACAO"]),
			Destinatario: strings.TrimSpace(l["DSNOME"]), Prevista: dataOuNil(l["DTPREVISTA"]), Realizada: dataOuNil(l["DTREALIZADA"])}
		e.CodSituacao, _ = strconv.Atoi(strings.TrimSpace(l["FLSITUACAO"]))
		if e.AE != "" && e.Documento != "" {
			out = append(out, e)
		}
	}
	return out, nil
}

// ChegadaSaida: chegada e saída no cliente de um documento
// (sgrRelColetaseEntregas). O relatório não traz o número do documento:
// vale a AE, o destinatário, a previsão de chegada e a data realizada (o
// nome do destinatário nem sempre é o da lista de entregas).
type ChegadaSaida struct {
	AE, Destinatario string
	Prevista         *time.Time
	Realizada        *time.Time // a baixa do documento (a mesma data da lista de entregas)
	Chegada, Saida   *time.Time
}

// ChegadasSaidas: as chegadas e saídas dos documentos previstos no
// período, do cavalo da placa. Sem a placa, a OpenTech devolve as viagens
// de todos os clientes (dezenas de milhares de linhas): a placa é
// obrigatória aqui.
func (c *Cliente) ChegadasSaidas(ctx context.Context, desde, ate time.Time, placa string) ([]ChegadaSaida, error) {
	if Placa(placa) == "" {
		return nil, &Erro{"sgrRelColetaseEntregas", "placa obrigatória"}
	}
	ls, err := c.consultar(ctx, "sgrRelColetaseEntregas", Param{"dtinicio", desde}, Param{"dtfim", ate}, Param{"placa", Placa(placa)}, Param{"tipo", "P"})
	if err != nil {
		return nil, err
	}
	var out []ChegadaSaida
	for _, l := range ls {
		// O leitor do dataset põe as colunas em maiúsculas (aqui vêm cdViag, dsNome...).
		cs := ChegadaSaida{AE: aeDe(l["CDVIAG"]), Destinatario: strings.TrimSpace(l["DSNOME"]), Prevista: dataOuNil(l["PREVCHEGADACLI"]),
			Realizada: dataOuNil(l["DTREALIZADA"]), Chegada: dataOuNil(l["DTCHEGADACLI"]), Saida: dataOuNil(l["DTSAIDACLI"])}
		if cs.AE != "" {
			out = append(out, cs)
		}
	}
	return out, nil
}

// Restante: a distância que falta para a entrega de um documento em
// andamento (sgrRetornaDocumentosReferenciaTempo), em km, e a previsão.
type Restante struct {
	AE, Documento string
	Km            float64
	Prevista      *time.Time
	Referencia    string     // REFERENCIAPOSICAO: o texto da posição, como no monitoramento do portal ("Pátio Prodelog Transportes LTDA - JUNDIAI/SP à uma distância de 0,077 km's (L)")
	PosicaoEm     *time.Time // DATAULTIMAPOSICAO
}

// validadeLote: a sincronização do painel e o rastreio usam as distâncias
// e a relação de AEs na mesma consulta; a resposta vale por esse tempo (uma
// chamada só).
const validadeLote = 3 * time.Minute

// DistanciasRestantes: os documentos das viagens em andamento com a
// distância restante, numa chamada.
func (c *Cliente) DistanciasRestantes(ctx context.Context) ([]Restante, error) {
	c.rmu.Lock()
	defer c.rmu.Unlock()
	if c.restantes != nil && time.Since(c.restantesEm) < validadeLote {
		return c.restantes, nil
	}
	ls, err := c.consultar(ctx, "sgrRetornaDocumentosReferenciaTempo")
	if err != nil {
		return nil, err
	}
	out := []Restante{}
	for _, l := range ls {
		km, ok := numero(l["VLDISTANCIARESTANTE"])
		r := Restante{AE: aeDe(l["VIAGEM"]), Documento: strings.TrimSpace(l["DOCUMENTO"]), Km: km, Prevista: dataOuNil(l["DATAPREVENTREGA"]),
			Referencia: strings.Join(strings.Fields(l["REFERENCIAPOSICAO"]), " "), PosicaoEm: dataOuNil(l["DATAULTIMAPOSICAO"])}
		if ok && r.AE != "" && r.Documento != "" {
			out = append(out, r)
		}
	}
	c.restantes, c.restantesEm = out, time.Now()
	return out, nil
}

// cidadeUFRe: "SAO PAULO - SP", "SAO PAULO/SP", "SAO PAULO SP".
var cidadeUFRe = regexp.MustCompile(`^(.*?)[\s/-]+([A-Za-z]{2})$`)

// CidadeUF separa a cidade e a UF do DSNOMECID da OpenTech.
func CidadeUF(s string) (string, string) {
	s = strings.Join(strings.Fields(s), " ")
	if m := cidadeUFRe.FindStringSubmatch(s); m != nil && ufs[strings.ToUpper(m[2])] {
		return strings.TrimSpace(m[1]), strings.ToUpper(m[2])
	}
	return s, ""
}

func aeDe(s string) string {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n <= 0 {
		return ""
	}
	return strconv.Itoa(n)
}

func dataOuNil(s string) *time.Time {
	if t, ok := Data(s); ok {
		return &t
	}
	return nil
}

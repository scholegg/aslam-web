// Package sincronia preenche e atualiza o painel (as notas das viagens)
// pela OpenTech, no lugar do CSV do rastreamento: a cada consulta do
// rastreio (40 minutos, das 05:00 às 19:00), junto com as posições do Mapa
// de Entregas. As colunas e os métodos de cada uma estão em
// docs/opentech-api.md; a gravação segue as regras de sempre
// (ops.ImportarNotas): nota nova entra inteira; na existente, a situação
// atualiza e as datas só preenchem vazio; com saída, fica preservada.
package sincronia

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"aslam/internal/domain"
	"aslam/internal/opentech"
	"aslam/internal/ops"
	"aslam/internal/store"
)

// Fonte: a OpenTech (nos testes, um falso).
type Fonte interface {
	RelacaoAEs(ctx context.Context, desde, ate time.Time) ([]opentech.AEResumo, error)
	AEsCanceladas(ctx context.Context, desde, ate time.Time) ([]string, error)
	DetalheAE(ctx context.Context, ae string) (*opentech.AEDetalhe, error)
	Entregas(ctx context.Context, desde, ate time.Time) ([]opentech.Entrega, error)
	ChegadasSaidas(ctx context.Context, desde, ate time.Time, placa string) ([]opentech.ChegadaSaida, error)
	DistanciasRestantes(ctx context.Context) ([]opentech.Restante, error)
}

// Origem: a ação da auditoria de cada alteração feita pela sincronização.
const Origem = "sincronizar_opentech"

// maxDetalhes: AEs novas detalhadas por consulta (sgrRetornaAEV3, uma
// chamada cada); as que passarem ficam para a próxima. maxPlacas: cavalos
// consultados para chegada e saída (uma chamada cada, de 24 a 32 s em
// produção, 31/10/2026); paralelasPlacas: quantas dessas chamadas correm
// ao mesmo tempo.
const (
	maxDetalhes     = 150
	maxPlacas       = 300
	paralelasPlacas = 4
)

// Resultado de uma sincronização.
type Resultado struct {
	AEs        int            // AEs da OpenTech no período
	Detalhadas int            // AEs novas consultadas uma a uma
	Placas     int            // cavalos consultados para chegada e saída
	Novas      int            // notas que entraram no painel
	Alteradas  int            // notas existentes com alguma coluna mudada
	Excluidas  int            // linhas de AEs canceladas na OpenTech que saíram do painel
	Canceladas map[string]int // as AEs canceladas que tinham linhas no painel e quantas saíram
	Meses      []store.Comp
	Avisos     []string // o que falhou sem impedir o resto
}

// Texto: o resumo para o aviso da consulta.
func (r *Resultado) Texto() string {
	if r == nil {
		return ""
	}
	s := fmt.Sprintf("Painel: %d nota(s) nova(s), %d atualizada(s)", r.Novas, r.Alteradas)
	if r.Excluidas > 0 {
		s += fmt.Sprintf(", %d excluída(s) de AE cancelada", r.Excluidas)
	}
	if len(r.Avisos) > 0 {
		s += fmt.Sprintf(" (%d aviso(s))", len(r.Avisos))
	}
	return s + "."
}

// Periodo: as AEs com a previsão de início do 1º dia do mês anterior até
// 60 dias à frente (as notas, com a entrega prevista até 30 dias depois).
func Periodo(agora time.Time) (desde, ate time.Time) {
	agora = agora.In(domain.Loc)
	desde = time.Date(agora.Year(), agora.Month(), 1, 0, 0, 0, 0, domain.Loc).AddDate(0, -1, 0)
	return desde, agora.AddDate(0, 0, 60)
}

// diasConcluida: na AE já concluída, a nota sem saída com a previsão de
// entrega de até 3 dias atrás ainda pede chegada e saída (a última entrega,
// registrada perto da conclusão); até 15 dias atrás (diasConferencia), só
// na conferência completa do dia; as mais antigas, não mais.
const (
	diasConcluida   = 3
	diasConferencia = 15
)

// camposManuais: as colunas que a sincronização grava numa nota existente
// e que, alteradas à mão por um usuário, ficam como ele deixou (a Previsão
// de Início se edita na janela de edição da linha do painel).
var camposManuais = []string{"situacao", "situacaoTempoEntregaTratativa", "previsaoInicio", "inicioViagem", "chegadaCliente", "saidaCliente"}

// Sincronizar busca as AEs e as notas do período na OpenTech e grava no
// painel. Sem a relação de AEs ou o relatório de entregas, não grava nada
// (erro); chegadas/saídas, distâncias e o detalhe de uma AE que falhem
// viram aviso. completa: confere a chegada e a saída de todas as notas
// sem saída do período, também as das AEs concluídas há mais tempo (uma
// vez por dia basta).
//
// O que foi feito à mão fica: a coluna alterada por um usuário não é
// sobrescrita, a nota excluída não volta e a nota entregue não volta a
// pendente.
func Sincronizar(ctx context.Context, st *store.Store, f Fonte, agora time.Time, completa bool) (*Resultado, error) {
	r := &Resultado{}
	desde, ate := Periodo(agora)
	aes, err := f.RelacaoAEs(ctx, desde, ate)
	if err != nil {
		return nil, fmt.Errorf("relação de AEs: %w", err)
	}
	r.AEs = len(aes)
	entregas, err := f.Entregas(ctx, desde, ate.AddDate(0, 0, 30))
	if err != nil {
		return nil, fmt.Errorf("entregas: %w", err)
	}
	restantes, err := f.DistanciasRestantes(ctx)
	if err != nil {
		r.Avisos = append(r.Avisos, "distâncias restantes: "+err.Error())
	}

	// AE cancelada na OpenTech sai do painel ANTES de ler o que ele tem: a
	// AE que a substitui (o mesmo veículo e as mesmas notas) entra como nova,
	// com o detalhe (cidade, UF, motorista). Sem a lista, nada é excluído.
	canceladas, err := f.AEsCanceladas(ctx, desde, ate)
	if err != nil {
		r.Avisos = append(r.Avisos, "AEs canceladas: "+err.Error())
	} else if len(canceladas) > 0 {
		saidas, err := ops.ExcluirAEsCanceladas(ctx, st, store.Actor{Nome: "OpenTech"}, canceladas)
		if err != nil {
			return nil, fmt.Errorf("excluir AEs canceladas: %w", err)
		}
		for _, n := range saidas {
			r.Excluidas += n
		}
		if len(saidas) > 0 {
			r.Canceladas = saidas
		}
	}

	// O que o painel já tem, desde o mês antes do período (a nota da AE
	// que a previsão de início trocou de mês), e o que foi feito à mão.
	var comps []store.Comp
	for c := store.CompOf(desde.AddDate(0, -1, 0)); !store.CompOf(ate).Before(c); c = c.Next() {
		comps = append(comps, c)
	}
	existentes, err := st.TripsOf(ctx, comps)
	if err != nil {
		return nil, err
	}
	manuais, err := st.EdicoesManuais(ctx)
	if err != nil {
		return nil, err
	}
	p := painel{notas: map[string][]*domain.Trip{}, aes: map[string]bool{}}
	for _, t := range existentes {
		if k := domain.NormalizeDocumentKey(t.Documento); k != "" {
			p.notas[k] = append(p.notas[k], t)
		}
		p.aes[domain.AeKey(t.AutEmbarque)] = true
	}

	porAE := map[string][]opentech.Entrega{}
	for _, e := range entregas {
		porAE[e.AE] = append(porAE[e.AE], e)
	}
	km := map[string]float64{}
	for _, x := range restantes {
		km[x.AE+"|"+domain.NormalizeDocumentKey(x.Documento)] = x.Km
	}

	// 1º as AEs novas (detalhe); depois as chegadas e saídas, por placa;
	// por fim, as notas.
	detalhes := map[string]*opentech.AEDetalhe{}
	adiadas := 0
	for _, a := range aes {
		// AE nova, ou com nota que o painel ainda não tem: o detalhe traz
		// cidade, UF e motorista de cada nota.
		precisa := !p.aes[a.AE] && len(porAE[a.AE]) == 0
		for _, e := range porAE[a.AE] {
			k := domain.NormalizeDocumentKey(e.Documento)
			if k != "" && p.nota(k, a.AE) == nil && !manuais.Excluidos[k] && !cancelada(e.Situacao, e.CodSituacao) {
				precisa = true
			}
		}
		if !precisa {
			continue
		}
		if r.Detalhadas == maxDetalhes {
			adiadas++
			continue
		}
		r.Detalhadas++
		d, err := f.DetalheAE(ctx, a.AE)
		if err != nil {
			r.Avisos = append(r.Avisos, "AE "+a.AE+": "+err.Error())
			continue
		}
		detalhes[a.AE] = d
	}
	if adiadas > 0 {
		r.Avisos = append(r.Avisos, fmt.Sprintf("detalhe: %d AE(s) nova(s) ficaram para a próxima consulta", adiadas))
	}

	// Chegadas e saídas (uma chamada por placa, a mais lenta da consulta):
	// só das placas com nota que já chegou ao cliente na OpenTech e ainda
	// não tem a chegada ou a saída no painel. Nota em viagem não tem chegada
	// a buscar; AE aguardando o início não chegou a cliente nenhum. Nas AEs
	// concluídas, só as notas com a previsão recente (na conferência
	// completa do dia, até 15 dias).
	var placas []string
	vistaPlaca := map[string]bool{}
	recente, conferencia := agora.AddDate(0, 0, -diasConcluida), agora.AddDate(0, 0, -diasConferencia)
	for _, a := range aes {
		det := detalhes[a.AE]
		placa := a.Placa
		if placa == "" && det != nil {
			placa = det.Placa
		}
		sit := domain.NormalizeStatus(a.Situacao)
		if placa == "" || vistaPlaca[placa] || strings.Contains(sit, "AGUARDANDO") {
			continue
		}
		andamento := strings.Contains(sit, "ANDAMENTO")
		for _, doc := range documentos(a, det, porAE[a.AE]) {
			k := domain.NormalizeDocumentKey(doc.Numero)
			if k == "" || cancelada(doc.Situacao, doc.CodSituacao) || !chegou(doc.Situacao) {
				continue
			}
			t := p.nota(k, a.AE)
			var falta bool
			if t == nil {
				falta = det != nil && !manuais.Excluidos[k] // nota nova
			} else {
				// Com a saída, a linha fica preservada; sem ela, falta a
				// chegada ou a saída (a que ninguém mexeu à mão).
				m := manuais.Campos[t.ID]
				falta = t.SaidaCliente == nil && ((t.ChegadaCliente == nil && !m["chegadaCliente"]) || !m["saidaCliente"])
				recentePrev := doc.Prevista != nil && doc.Prevista.After(recente)
				conferir := completa && doc.Prevista != nil && doc.Prevista.After(conferencia)
				falta = falta && (andamento || recentePrev || conferir)
			}
			if falta {
				vistaPlaca[placa] = true
				placas = append(placas, placa)
				break
			}
		}
	}
	r.Placas = len(placas)
	if len(placas) > maxPlacas {
		r.Avisos = append(r.Avisos, fmt.Sprintf("chegadas e saídas: %d placa(s) ficaram para a próxima consulta", len(placas)-maxPlacas))
		placas = placas[:maxPlacas]
	}
	respostas := make([][]opentech.ChegadaSaida, len(placas))
	falhas := make([]error, len(placas))
	var wg sync.WaitGroup
	vez := make(chan struct{}, paralelasPlacas)
	for i, pl := range placas {
		wg.Go(func() {
			vez <- struct{}{}
			defer func() { <-vez }()
			respostas[i], falhas[i] = f.ChegadasSaidas(ctx, desde, ate.AddDate(0, 0, 30), pl)
		})
	}
	wg.Wait()
	var css []opentech.ChegadaSaida
	for i, pl := range placas {
		if falhas[i] != nil {
			r.Avisos = append(r.Avisos, "chegadas e saídas de "+pl+": "+falhas[i].Error())
			continue
		}
		css = append(css, respostas[i]...)
	}
	chegadas := indiceChegadas(css)

	notas := map[store.Comp][]ops.Nota{}
	for _, a := range aes {
		det := detalhes[a.AE]
		docs := documentos(a, det, porAE[a.AE])
		porDest := map[string]int{}
		for _, doc := range docs {
			porDest[chaveNome(doc.Destinatario)]++
		}
		for _, doc := range docs {
			chave := domain.NormalizeDocumentKey(doc.Numero)
			if chave == "" || cancelada(doc.Situacao, doc.CodSituacao) {
				continue
			}
			t := p.nota(chave, a.AE)
			if t == nil && (det == nil || manuais.Excluidos[chave]) {
				continue // nota nova só entra com o detalhe (cidade, UF, motorista); a excluída à mão não volta
			}
			prevIni := a.PrevInicio
			if prevIni == nil && det != nil {
				prevIni = det.PrevInicio
			}
			if prevIni == nil {
				continue
			}
			mes := store.CompOf(*prevIni)
			if t != nil {
				mes = store.Comp{Ano: t.Ano, Mes: t.Mes}
			}
			cs := acharChegada(chegadas, a.AE, doc, porDest[chaveNome(doc.Destinatario)] == 1)
			n := montarNota(a, det, doc, *prevIni, cs)
			var restante *float64
			if v, ok := km[a.AE+"|"+chave]; ok {
				restante = &v
			}
			situacaoTempo(n, t, manuais.Campos, doc, cs, restante, agora)
			notas[mes] = append(notas[mes], n)
		}
	}

	meses := make([]store.Comp, 0, len(notas))
	for c := range notas {
		meses = append(meses, c)
	}
	sort.Slice(meses, func(i, j int) bool { return meses[i].Before(meses[j]) })
	for _, c := range meses {
		res, err := ops.ImportarNotas(ctx, st, store.Actor{Nome: "OpenTech"}, c, notas[c], Origem, "Sincronização com a OpenTech")
		if err != nil {
			return r, fmt.Errorf("gravar %s: %w", c.Label(), err)
		}
		r.Novas += res.Novas
		r.Alteradas += res.Alteradas
		if res.EmOutroMes > 0 {
			r.Avisos = append(r.Avisos, fmt.Sprintf("%s: %d nota(s) que a AE já tem em outro mês (linha movida durante a consulta) não foram criadas de novo; a próxima consulta as atualiza lá",
				c.Label(), res.EmOutroMes))
		}
		if res.Novas+res.Alteradas > 0 {
			r.Meses = append(r.Meses, c)
		}
	}
	return r, nil
}

// painel: as notas que o painel já tem, pela chave do documento, e as AEs.
type painel struct {
	notas map[string][]*domain.Trip
	aes   map[string]bool
}

// nota: a nota do documento, de preferência a da mesma AE (o mesmo número
// pode aparecer em outro mês, de outra viagem).
func (p painel) nota(chave, ae string) *domain.Trip {
	ts := p.notas[chave]
	for _, t := range ts {
		if domain.AeKey(t.AutEmbarque) == ae {
			return t
		}
	}
	if len(ts) > 0 {
		return ts[0]
	}
	return nil
}

// chegou: a nota já passou pela chegada ao cliente na OpenTech (CHEGADA AO
// CLIENTE, EM ENTREGA/COLETA, ENTREGUE/COLETADO): só então há chegada e
// saída a buscar.
func chegou(situacao string) bool {
	s := domain.NormalizeStatus(situacao)
	return strings.Contains(s, "CHEGADA") || strings.Contains(s, "ENTREG")
}

func cancelada(situacao string, cod int) bool {
	return cod == 8 || strings.Contains(strings.ToUpper(situacao), "CANCEL")
}

func entregue(situacao string) bool {
	return strings.Contains(domain.NormalizeStatus(situacao), "ENTREGUE")
}

// situacaoTempo completa a nota com a Situação tempo e, na nota que o
// painel já tem, tira o que não deve ser gravado: as colunas alteradas à
// mão e, se a OpenTech voltou a nota entregue para outra situação, a
// situação e o tempo (a nota fica como está). O tempo é calculado como o
// portal: com a previsão da OpenTech e a chegada da nota (a do painel, que
// a sincronização não troca, ou a da OpenTech).
func situacaoTempo(n ops.Nota, t *domain.Trip, manuais map[int64]map[string]bool, doc opentech.DocumentoAE,
	cs *opentech.ChegadaSaida, restante *float64, agora time.Time) {
	situacao, prevista := doc.Situacao, doc.Prevista
	var chegada *time.Time
	if cs != nil {
		chegada = cs.Chegada
	}
	if t != nil {
		m := manuais[t.ID]
		if entregue(t.Situacao) && !entregue(doc.Situacao) {
			delete(n, "situacao")
			delete(n, "situacaoTempoEntregaTratativa")
			return
		}
		for _, k := range camposManuais {
			if m[k] {
				delete(n, k)
			}
		}
		if m["situacaoTempoEntregaTratativa"] {
			return
		}
		if m["situacao"] {
			situacao = t.Situacao
		}
		if prevista == nil {
			prevista = t.PrevisaoEntrega
		}
		if t.ChegadaCliente != nil || m["chegadaCliente"] {
			chegada = t.ChegadaCliente
		}
	}
	n["situacaoTempoEntregaTratativa"] = SituacaoTempo(situacao, prevista, chegada, doc.Realizada, restante, agora)
}

// documentos: as notas da AE, do detalhe (AE nova) ou do relatório de
// entregas (as que o painel já tem).
func documentos(a opentech.AEResumo, det *opentech.AEDetalhe, es []opentech.Entrega) []opentech.DocumentoAE {
	if det != nil {
		return det.Documentos
	}
	out := make([]opentech.DocumentoAE, 0, len(es))
	for _, e := range es {
		out = append(out, opentech.DocumentoAE{Numero: e.Documento, CodSituacao: e.CodSituacao, Situacao: e.Situacao,
			Destinatario: e.Destinatario, Prevista: e.Prevista, Realizada: e.Realizada})
	}
	return out
}

func montarNota(a opentech.AEResumo, det *opentech.AEDetalhe, doc opentech.DocumentoAE, prevIni time.Time, cs *opentech.ChegadaSaida) ops.Nota {
	n := ops.Nota{
		"autEmbarque":     a.AE,
		"situacao":        doc.Situacao,
		"documento":       doc.Numero,
		"destinatario":    CorrigirNome(doc.Destinatario),
		"cidadeOrigem":    a.Origem,
		"placaVeiculo":    a.Placa,
		"placaCarreta":    a.Carreta,
		"transportadora":  a.Transportadora,
		"previsaoInicio":  texto(&prevIni),
		"inicioViagem":    texto(a.Inicio),
		"previsaoEntrega": texto(doc.Prevista),
	}
	if det != nil {
		n["motorista"] = det.Motorista
		n["cidadeDestinatario"], n["estadoDestinatario"] = doc.Cidade, doc.UF
		for k, v := range map[string]string{"cidadeOrigem": det.Origem, "placaVeiculo": det.Placa, "placaCarreta": det.Carreta, "transportadora": det.Transportadora} {
			if strings.TrimSpace(n[k]) == "" {
				n[k] = v
			}
		}
		if n["inicioViagem"] == "" {
			n["inicioViagem"] = texto(det.Inicio)
		}
	}
	if cs != nil {
		n["chegadaCliente"], n["saidaCliente"] = texto(cs.Chegada), texto(cs.Saida)
	}
	return n
}

// indiceChegadas: as chegadas e saídas por AE e destinatário.
func indiceChegadas(css []opentech.ChegadaSaida) map[string][]opentech.ChegadaSaida {
	out := map[string][]opentech.ChegadaSaida{}
	for _, c := range css {
		out[c.AE] = append(out[c.AE], c)
	}
	return out
}

// minNomeCortado: o relatório de chegadas corta o nome do destinatário (45
// caracteres: "IND.ECOM.DE CARNES E CHARQUE GMA DE ITAPERUNA" para "... DE
// ITAPERUNA LTDA" na lista de entregas); o começo igual vale, com um mínimo
// para não juntar nomes curtos diferentes.
const minNomeCortado = 20

// mesmoDestinatario: o nome da lista de entregas e o do relatório de
// chegadas são do mesmo destinatário (iguais, ou um é o outro cortado).
func mesmoDestinatario(a, b string) bool {
	a, b = chaveNome(a), chaveNome(b)
	if a == b {
		return true
	}
	if len(a) > len(b) {
		a, b = b, a
	}
	return len(a) >= minNomeCortado && strings.HasPrefix(b, a)
}

// acharChegada: o relatório de chegadas não traz o número da nota; vale a
// AE, o destinatário (o nome igual ou cortado) e a previsão (ou, se a nota
// é a única do destinatário na AE, a única chegada dele).
func acharChegada(idx map[string][]opentech.ChegadaSaida, ae string, doc opentech.DocumentoAE, unica bool) *opentech.ChegadaSaida {
	var cs []opentech.ChegadaSaida
	for _, c := range idx[ae] {
		if mesmoDestinatario(c.Destinatario, doc.Destinatario) {
			cs = append(cs, c)
		}
	}
	for i := range cs {
		if doc.Prevista != nil && cs[i].Prevista != nil && cs[i].Prevista.Equal(*doc.Prevista) {
			return &cs[i]
		}
	}
	if unica && len(cs) == 1 {
		return &cs[0]
	}
	return nil
}

func chaveNome(s string) string { return strings.Join(strings.Fields(domain.NormalizeStatus(s)), " ") }

// texto: a data como a importação lê ("02/01/2006 15:04:05", horário de
// Brasília); vazio sem data.
func texto(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.In(domain.Loc).Format("02/01/2006 15:04:05")
}

// CorrigirNome: o erro de digitação do cadastro da OpenTech na Docas
// ("COMPANHIA DOCAS DO ESTADO DE SÃO APULO"): sem a correção, o MI/ME não
// reconhece a entrega como mercado externo.
func CorrigirNome(s string) string {
	return strings.NewReplacer("SÃO APULO", "SÃO PAULO", "SAO APULO", "SAO PAULO").Replace(strings.TrimSpace(s))
}

// Regra do portal para a Situação tempo entrega/tratativa (deduzida da
// exportação do portal; a OpenTech não a devolve em nenhum método).
const (
	toleranciaPrazo     = 30 * time.Minute
	mediaPossivelAtraso = 25.0 // km/h
)

// SituacaoTempo calcula a Situação tempo entrega/tratativa de uma nota:
//   - com chegada no cliente (ou, entregue sem chegada, a data realizada):
//     até 30 min da previsão de entrega = NO PRAZO, antes = ADIANTADA,
//     depois = ATRASADA;
//   - em viagem: previsão vencida = ATRASADA; a média que falta para chegar
//     a tempo (distância restante ÷ horas até a previsão) acima de 25 km/h
//     = POSSÍVEL ATRASO; senão, NO PRAZO.
//
// Sem previsão (ou entregue sem data nenhuma), vazio.
func SituacaoTempo(situacao string, prevista, chegada, realizada *time.Time, kmRestante *float64, agora time.Time) string {
	if prevista == nil {
		return ""
	}
	ref := chegada
	if ref == nil && entregue(situacao) {
		ref = realizada
	}
	if ref != nil {
		switch d := ref.Sub(*prevista); {
		case d < -toleranciaPrazo:
			return "ADIANTADA"
		case d > toleranciaPrazo:
			return "ATRASADA"
		}
		return "NO PRAZO"
	}
	if entregue(situacao) {
		return ""
	}
	if agora.After(*prevista) {
		return "ATRASADA"
	}
	if kmRestante != nil {
		if h := prevista.Sub(agora).Hours(); h > 0 && *kmRestante/h > mediaPossivelAtraso {
			return "POSSÍVEL ATRASO"
		}
	}
	return "NO PRAZO"
}

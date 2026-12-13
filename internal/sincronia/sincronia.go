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
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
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
	// Importação de um mês passado (SincronizarMes):
	Simulacao  bool
	Existentes int // notas que o painel já tem no mês (na simulação; gravando, vão para Alteradas)
	ForaDoMes  int // notas que o painel já tem em outro mês: ficam como estão
	SemDetalhe int // AEs cujo detalhe a OpenTech não devolveu: as notas delas não entram
	Bloqueadas int // AEs com a cidade de origem bloqueada (OrigensBloqueadas): ficam fora
}

// OrigensBloqueadas: as cidades de origem cujas AEs a OpenTech não traz para
// o painel, nem nas consultas de cada 40 minutos nem na importação de um mês
// passado (desde 13/12/2026): nenhuma nota nova, e a linha que o painel já
// tem dessas AEs fica como está (a OpenTech não a atualiza mais). Vale o nome
// exato da cidade, sem acento nem diferença de maiúscula ("SANTOS DUMONT" não
// é "SANTOS"). A importação de planilha e a linha criada à mão não passam
// por aqui.
var OrigensBloqueadas = []string{"SANTOS", "PARANAGUA"}

// OrigemBloqueada: a cidade é uma das OrigensBloqueadas ("Paranaguá",
// "SANTOS - SP" e "SANTOS/SP" também).
func OrigemBloqueada(cidade string) bool {
	c := domain.NormalizeStatus(cidade)
	if antes, _, ok := strings.Cut(c, "/"); ok {
		c = antes
	}
	if antes, _, ok := strings.Cut(c, " - "); ok {
		c = antes
	}
	c = strings.Join(strings.Fields(c), " ")
	for _, b := range OrigensBloqueadas {
		if c == b {
			return true
		}
	}
	return false
}

// semOrigensBloqueadas tira da relação as AEs com a cidade de origem
// bloqueada: a da relação ou, sem ela, a do detalhe (se já consultado).
func semOrigensBloqueadas(aes []opentech.AEResumo, detalhes map[string]*opentech.AEDetalhe) ([]opentech.AEResumo, int) {
	fica := aes[:0:0]
	for _, a := range aes {
		origem := a.Origem
		if strings.TrimSpace(origem) == "" {
			if det := detalhes[a.AE]; det != nil {
				origem = det.Origem
			}
		}
		if OrigemBloqueada(origem) {
			continue
		}
		fica = append(fica, a)
	}
	return fica, len(aes) - len(fica)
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
	return SincronizarCom(ctx, st, f, agora, completa, diasConferencia)
}

// SincronizarCom: a sincronização com a conferência completa voltando
// diasConf dias na previsão de entrega das notas sem saída (o padrão é
// diasConferencia; mais, para recuperar notas antigas que ficaram sem
// chegada ou saída).
func SincronizarCom(ctx context.Context, st *store.Store, f Fonte, agora time.Time, completa bool, diasConf int) (*Resultado, error) {
	if diasConf <= 0 {
		diasConf = diasConferencia
	}
	desde, ate := Periodo(agora)
	return sincronizar(ctx, st, f, agora, opcoes{desde: desde, ate: ate, completa: completa, diasConf: diasConf,
		canceladas: true, distancias: true, maxDetalhes: maxDetalhes, maxPlacas: maxPlacas,
		origem: Origem, detalhe: "Sincronização com a OpenTech"})
}

// OrigemMes: a ação da auditoria das notas gravadas pela importação de um
// mês passado (SincronizarMes). Não é a da sincronização: as chegadas
// antigas não viram notificação de chegada.
const OrigemMes = "importar_opentech"

// SincronizarMes importa pela OpenTech as notas de um mês passado, que as
// consultas não alcançam mais (vão do 1º dia do mês anterior em diante): as
// AEs com a previsão de início no mês, com o detalhe de cada uma (cidade,
// UF, motorista), a chegada e a saída de cada placa, e as regras de sempre
// (ops.ImportarNotas). Só grava no mês pedido: a nota que o painel já tem
// em outro mês fica como está, e nada é excluído (a AE cancelada nem vem
// na relação). Sem limite de AEs detalhadas nem de placas. simular: faz as
// consultas (sem as chegadas e saídas, as mais lentas) e não grava nada:
// Novas e Existentes dizem o que a gravação faria. logf (opcional) mostra o
// andamento.
func SincronizarMes(ctx context.Context, st *store.Store, f Fonte, mes store.Comp, agora time.Time, simular bool, logf func(string, ...any)) (*Resultado, error) {
	if !mes.Valid() {
		return nil, fmt.Errorf("mês inválido")
	}
	if inicio, _ := Periodo(agora); !mes.Before(store.CompOf(inicio)) {
		return nil, fmt.Errorf("%s é atualizado pelas consultas de cada 40 minutos (do 1º dia do mês anterior em diante): não precisa importar", mes.Label())
	}
	desde := time.Date(mes.Ano, time.Month(mes.Mes), 1, 0, 0, 0, 0, domain.Loc)
	ate := desde.AddDate(0, 1, 0).Add(-time.Second)
	dias := int(agora.Sub(desde).Hours()/24) + 45 // a conferência alcança todas as notas do mês (nova importação)
	return sincronizar(ctx, st, f, agora, opcoes{desde: desde, ate: ate, completa: true, diasConf: dias, mes: &mes,
		simular: simular, logf: logf, origem: OrigemMes,
		detalhe: "Importação de " + mes.Label() + " pela OpenTech"})
}

// opcoes: o que muda entre a consulta de cada 40 minutos (SincronizarCom) e
// a importação de um mês passado (SincronizarMes).
type opcoes struct {
	desde, ate             time.Time // a previsão de início das AEs
	completa               bool
	diasConf               int
	canceladas             bool        // tira do painel as linhas das AEs canceladas
	distancias             bool        // as distâncias restantes (Situação tempo de quem está em viagem)
	mes                    *store.Comp // só grava neste mês
	maxDetalhes, maxPlacas int         // 0: sem limite
	simular                bool
	logf                   func(string, ...any)
	origem, detalhe        string // a auditoria
}

func (op opcoes) log(format string, args ...any) {
	if op.logf != nil {
		op.logf(format, args...)
	}
}

func sincronizar(ctx context.Context, st *store.Store, f Fonte, agora time.Time, op opcoes) (*Resultado, error) {
	r := &Resultado{Simulacao: op.simular}
	desde, ate, diasConf, completa := op.desde, op.ate, op.diasConf, op.completa
	aes, err := f.RelacaoAEs(ctx, desde, ate)
	if err != nil {
		return nil, fmt.Errorf("relação de AEs: %w", err)
	}
	r.AEs = len(aes)
	// As AEs das origens bloqueadas ficam fora de tudo (detalhe, placas e
	// notas); a que vem sem a origem na relação é conferida pelo detalhe.
	var bloqueadas int
	aes, bloqueadas = semOrigensBloqueadas(aes, nil)
	r.Bloqueadas += bloqueadas
	entregas, err := f.Entregas(ctx, desde, ate.AddDate(0, 0, 30))
	if err != nil {
		return nil, fmt.Errorf("entregas: %w", err)
	}
	op.log("relação: %d AE(s); relatório de entregas: %d documento(s)", len(aes), len(entregas))
	var restantes []opentech.Restante
	if op.distancias {
		if restantes, err = f.DistanciasRestantes(ctx); err != nil {
			r.Avisos = append(r.Avisos, "distâncias restantes: "+err.Error())
		}
	}

	// AE cancelada na OpenTech sai do painel ANTES de ler o que ele tem: a
	// AE que a substitui (o mesmo veículo e as mesmas notas) entra como nova,
	// com o detalhe (cidade, UF, motorista). Sem a lista, nada é excluído.
	var canceladas []string
	var errCanceladas error
	if op.canceladas {
		canceladas, errCanceladas = f.AEsCanceladas(ctx, desde, ate)
	}
	if errCanceladas != nil {
		r.Avisos = append(r.Avisos, "AEs canceladas: "+errCanceladas.Error())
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
	// que a previsão de início trocou de mês), e o que foi feito à mão. Na
	// importação de um mês passado, também o mês seguinte.
	fim := ate
	if op.mes != nil {
		fim = ate.AddDate(0, 1, 0)
	}
	var comps []store.Comp
	for c := store.CompOf(desde.AddDate(0, -1, 0)); !store.CompOf(fim).Before(c); c = c.Next() {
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
	p := painel{notas: map[string][]*domain.Trip{}, aes: map[string]bool{}, daAE: map[string][]*domain.Trip{}, primeira: map[string]*domain.Trip{}}
	for _, t := range existentes {
		if k := domain.NormalizeDocumentKey(t.Documento); k != "" {
			p.notas[k] = append(p.notas[k], t)
		}
		ae := domain.AeKey(t.AutEmbarque)
		p.aes[ae] = true
		p.daAE[ae] = append(p.daAE[ae], t)
	}

	porAE := map[string][]opentech.Entrega{}
	for _, e := range entregas {
		porAE[e.AE] = append(porAE[e.AE], e)
	}
	for ae, es := range porAE {
		chaves := make([]string, 0, len(es))
		for _, e := range es {
			chaves = append(chaves, domain.NormalizeDocumentKey(e.Documento))
		}
		p.casarPrimeiraNota(ae, chaves)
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
			if k != "" && p.nota(k, a.AE) == nil && !manuais.Excluido(k, a.AE) && !cancelada(e.Situacao, e.CodSituacao) {
				precisa = true
			}
		}
		if !precisa {
			continue
		}
		if op.maxDetalhes > 0 && r.Detalhadas == op.maxDetalhes {
			adiadas++
			continue
		}
		r.Detalhadas++
		if r.Detalhadas%50 == 0 {
			op.log("detalhe das AEs: %d", r.Detalhadas)
		}
		d, err := f.DetalheAE(ctx, a.AE)
		if err != nil {
			r.SemDetalhe++
			r.Avisos = append(r.Avisos, "AE "+a.AE+": "+err.Error())
			continue
		}
		detalhes[a.AE] = d
	}
	if adiadas > 0 {
		r.Avisos = append(r.Avisos, fmt.Sprintf("detalhe: %d AE(s) nova(s) ficaram para a próxima consulta", adiadas))
	}
	op.log("detalhe das AEs: %d consultada(s), %d sem detalhe", r.Detalhadas, r.SemDetalhe)
	aes, bloqueadas = semOrigensBloqueadas(aes, detalhes)
	r.Bloqueadas += bloqueadas

	// Chegadas e saídas (uma chamada por placa, a mais lenta da consulta):
	// só das placas com nota que já chegou ao cliente na OpenTech e ainda
	// não tem a chegada ou a saída no painel. Nota em viagem não tem chegada
	// a buscar; AE aguardando o início não chegou a cliente nenhum. Nas AEs
	// concluídas, só as notas com a previsão recente (na conferência
	// completa do dia, até 15 dias).
	var placas []string
	vistaPlaca := map[string]bool{}
	recente, conferencia := agora.AddDate(0, 0, -diasConcluida), agora.AddDate(0, 0, -diasConf)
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
			if op.mes != nil && !noMes(*op.mes, a, det, t) {
				continue // a importação do mês só grava nele
			}
			var falta bool
			if t == nil {
				falta = det != nil && !manuais.Excluido(k, a.AE) // nota nova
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
	if op.maxPlacas > 0 && len(placas) > op.maxPlacas {
		r.Avisos = append(r.Avisos, fmt.Sprintf("chegadas e saídas: %d placa(s) ficaram para a próxima consulta", len(placas)-op.maxPlacas))
		placas = placas[:op.maxPlacas]
	}
	if op.simular {
		placas = nil // a simulação não consulta as chegadas e saídas (as mais lentas)
	}
	op.log("chegadas e saídas: %d placa(s) a consultar, %d de cada vez", len(placas), paralelasPlacas)
	respostas := make([][]opentech.ChegadaSaida, len(placas))
	falhas := make([]error, len(placas))
	var wg sync.WaitGroup
	var feitas atomic.Int64
	vez := make(chan struct{}, paralelasPlacas)
	for i, pl := range placas {
		wg.Go(func() {
			vez <- struct{}{}
			defer func() { <-vez }()
			respostas[i], falhas[i] = f.ChegadasSaidas(ctx, desde, ate.AddDate(0, 0, 30), pl)
			if n := feitas.Add(1); n%20 == 0 {
				op.log("chegadas e saídas: %d de %d placa(s)", n, len(placas))
			}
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
		// As chegadas e saídas da AE, casadas com as notas dela de uma vez.
		var pedidos []notaChegada
		for i, doc := range docs {
			chave := domain.NormalizeDocumentKey(doc.Numero)
			if chave == "" || cancelada(doc.Situacao, doc.CodSituacao) {
				continue
			}
			nc := notaChegada{i: i, nomes: []string{doc.Destinatario}, prevista: doc.Prevista, realizada: doc.Realizada}
			if t := p.nota(chave, a.AE); t != nil {
				nc.nomes = append(nc.nomes, t.Destinatario)
			}
			pedidos = append(pedidos, nc)
		}
		casadas := casarChegadas(chegadas[a.AE], pedidos)
		for i, doc := range docs {
			chave := domain.NormalizeDocumentKey(doc.Numero)
			if chave == "" || cancelada(doc.Situacao, doc.CodSituacao) {
				continue
			}
			t := p.nota(chave, a.AE)
			if t == nil && (det == nil || manuais.Excluido(chave, a.AE)) {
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
			if op.mes != nil && mes != *op.mes {
				if t != nil {
					r.ForaDoMes++ // a importação do mês não mexe em outro mês
				}
				continue
			}
			if op.simular {
				if t == nil {
					r.Novas++
				} else {
					r.Existentes++
				}
				continue
			}
			cs := casadas[i]
			n := montarNota(a, det, doc, *prevIni, cs)
			if t != nil {
				// A importação acha a linha pelo texto da coluna Documento:
				// vai o da linha (igual ao da OpenTech, ou a linha achada pela
				// primeira nota).
				n["documento"] = t.Documento
			}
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
		res, err := ops.ImportarNotas(ctx, st, store.Actor{Nome: "OpenTech"}, c, notas[c], op.origem, op.detalhe)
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

// noMes: a nota iria para o mês m (o da linha que o painel já tem ou, na
// nota nova, o da previsão de início da AE).
func noMes(m store.Comp, a opentech.AEResumo, det *opentech.AEDetalhe, t *domain.Trip) bool {
	if t != nil {
		return store.Comp{Ano: t.Ano, Mes: t.Mes} == m
	}
	prevIni := a.PrevInicio
	if prevIni == nil && det != nil {
		prevIni = det.PrevInicio
	}
	return prevIni != nil && store.CompOf(*prevIni) == m
}

// painel: as notas que o painel já tem, pela chave do documento, e as AEs.
type painel struct {
	notas    map[string][]*domain.Trip
	aes      map[string]bool
	daAE     map[string][]*domain.Trip // as linhas de cada AE
	primeira map[string]*domain.Trip   // AE|documento da OpenTech -> a linha da AE com a mesma primeira nota
}

// nota: a linha do documento na AE; sem o documento igual nela, a linha da
// AE com a mesma primeira nota (casarPrimeiraNota). A linha de outra AE com
// o mesmo número não serve: cada unidade numera as notas à parte e o número
// se repete em outras viagens, no mesmo mês ou em outro. A nota 93183 da AE
// 38269007 (Sinop, dezembro) nunca entrou porque a 93183 da AE 38140238
// (Nova Canaã, novembro, já com a saída) contava como a linha dela.
func (p painel) nota(chave, ae string) *domain.Trip {
	for _, t := range p.notas[chave] {
		if domain.AeKey(t.AutEmbarque) == domain.AeKey(ae) {
			return t
		}
	}
	return p.primeira[ae+"|"+chave]
}

// rxNota: um número de nota fiscal dentro da coluna Documento.
var rxNota = regexp.MustCompile(`\d{3,}`)

// PrimeiraNota: o primeiro número de nota fiscal da coluna Documento
// ("203567 A 203569" e "91628 203476" → 203567 e 91628; "90572 -
// HLBU9971151" → 90572). Na linha com mais de uma nota, é ela que vale para
// achar o documento na OpenTech.
func PrimeiraNota(documento string) string {
	return strings.TrimLeft(rxNota.FindString(documento), "0")
}

// casarPrimeiraNota liga os documentos da OpenTech de uma AE (as chaves) às
// linhas do painel dela que têm outro texto na coluna Documento, pela
// primeira nota: a linha "84079 199256" (uma nota acrescentada à mão) é o
// documento "84079" da OpenTech. Só vale sem dúvida: o documento não tem
// linha com o texto igual na AE, e há uma só linha e um só documento sem par
// com aquela primeira nota.
func (p painel) casarPrimeiraNota(ae string, chaves []string) {
	daOT := map[string]bool{}
	for _, k := range chaves {
		daOT[k] = true
	}
	linhas := map[string][]*domain.Trip{} // primeira nota -> linhas sem documento igual na OpenTech
	for _, t := range p.daAE[ae] {
		if k := domain.NormalizeDocumentKey(t.Documento); k != "" && !daOT[k] {
			if n := PrimeiraNota(k); n != "" {
				linhas[n] = append(linhas[n], t)
			}
		}
	}
	if len(linhas) == 0 {
		return
	}
	noPainel := map[string]bool{}
	for _, t := range p.daAE[ae] {
		noPainel[domain.NormalizeDocumentKey(t.Documento)] = true
	}
	docs := map[string][]string{} // primeira nota -> documentos da OpenTech sem linha igual
	for k := range daOT {
		if k != "" && !noPainel[k] {
			if n := PrimeiraNota(k); n != "" {
				docs[n] = append(docs[n], k)
			}
		}
	}
	for n, ks := range docs {
		if len(ks) == 1 && len(linhas[n]) == 1 {
			p.primeira[ae+"|"+ks[0]] = linhas[n][0]
		}
	}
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
// a sincronização não troca, ou a da OpenTech). A nota já entregue no painel
// que recebe a chegada depois fica com o tempo que tem: só as datas entram.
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
		// A nota que o painel já tem como entregue e só agora recebe a
		// chegada (a que tinha ficado sem as datas): entram só as datas, nos
		// campos vazios; a Situação tempo, calculada na entrega, fica.
		if entregue(t.Situacao) && t.ChegadaCliente == nil && chegada != nil && !domain.IsBlank(t.SituacaoTempoEntregaTratativa) {
			delete(n, "situacaoTempoEntregaTratativa")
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

// notaChegada: uma nota da AE para casar com o relatório de chegadas. Os
// nomes são o destinatário da lista de entregas e o que o painel gravou (o
// do detalhe da AE): a lista às vezes traz outro nome para a mesma nota
// (AE 37950444, nota 91610: "COSTA MEAT DISTRIBUIDORA DE ALIMENTOS LTDA" na
// lista e "T&C FOODS COMERCIO E DISTRIBUICAO LTDA" no relatório de chegadas
// e no detalhe).
type notaChegada struct {
	i         int // a posição da nota entre os documentos da AE
	nomes     []string
	prevista  *time.Time
	realizada *time.Time
}

func (n notaChegada) mesmoNome(c opentech.ChegadaSaida) bool {
	for _, nome := range n.nomes {
		if strings.TrimSpace(nome) != "" && mesmoDestinatario(c.Destinatario, nome) {
			return true
		}
	}
	return false
}

func mesmaData(a, b *time.Time) bool { return a != nil && b != nil && a.Equal(*b) }

// casarChegadas casa as notas de uma AE com as linhas do relatório de
// chegadas dela (uma linha por nota, sem o número da nota), cada linha para
// uma nota só. Da evidência mais forte para a mais fraca:
//
//  1. o destinatário (igual ou cortado) e a previsão;
//  2. o destinatário, se só há uma nota e uma linha dele (ou as linhas dele
//     têm a mesma chegada e saída);
//  3. a previsão, sem o nome: a lista de entregas e o relatório trazem a
//     mesma previsão para a nota, mesmo com nomes diferentes;
//  4. a data realizada (a baixa), que os dois também trazem igual;
//  5. o que sobra, se sobra uma nota e uma linha e o relatório tem uma linha
//     por nota.
//
// Em 3 e 4, com mais de uma linha candidata, só vale se todas têm a mesma
// chegada e saída (não importa qual) ou se a data realizada desempata.
// Devolve a linha de cada nota, pela posição dela (notaChegada.i).
func casarChegadas(linhas []opentech.ChegadaSaida, notas []notaChegada) map[int]*opentech.ChegadaSaida {
	out := map[int]*opentech.ChegadaSaida{}
	if len(linhas) == 0 || len(notas) == 0 {
		return out
	}
	usada := make([]bool, len(linhas))
	casar := func(n notaChegada, j int) {
		usada[j] = true
		out[n.i] = &linhas[j]
	}
	livre := func(n notaChegada) bool { return out[n.i] == nil }
	// mesmasDatas: as linhas têm todas a mesma chegada e a mesma saída.
	mesmasDatas := func(js []int) bool {
		igual := func(a, b *time.Time) bool { return (a == nil && b == nil) || mesmaData(a, b) }
		for _, j := range js[1:] {
			if !igual(linhas[j].Chegada, linhas[js[0]].Chegada) || !igual(linhas[j].Saida, linhas[js[0]].Saida) {
				return false
			}
		}
		return true
	}
	// candidatas: as linhas livres que servem à nota; concorrentes: as notas
	// livres a que uma dessas linhas também serve.
	candidatas := func(n notaChegada, serve func(notaChegada, opentech.ChegadaSaida) bool) (js []int, concorrentes int) {
		for j := range linhas {
			if !usada[j] && serve(n, linhas[j]) {
				js = append(js, j)
			}
		}
		for _, o := range notas {
			if !livre(o) {
				continue
			}
			for _, j := range js {
				if serve(o, linhas[j]) {
					concorrentes++
					break
				}
			}
		}
		return js, concorrentes
	}
	// escolher: a linha da nota entre as candidatas, se não há dúvida.
	escolher := func(n notaChegada, js []int, concorrentes int) (int, bool) {
		switch {
		case len(js) == 0 || concorrentes > len(js):
			return 0, false
		case len(js) == 1 || mesmasDatas(js):
			return js[0], true
		}
		achada, qtd := 0, 0
		for _, j := range js {
			if mesmaData(n.realizada, linhas[j].Realizada) {
				achada, qtd = j, qtd+1
			}
		}
		return achada, qtd == 1
	}
	porNome := func(n notaChegada, c opentech.ChegadaSaida) bool { return n.mesmoNome(c) }
	porPrevista := func(n notaChegada, c opentech.ChegadaSaida) bool { return mesmaData(n.prevista, c.Prevista) }
	porRealizada := func(n notaChegada, c opentech.ChegadaSaida) bool { return mesmaData(n.realizada, c.Realizada) }

	// 1. Nome e previsão.
	for _, n := range notas {
		for j := range linhas {
			if !usada[j] && n.mesmoNome(linhas[j]) && mesmaData(n.prevista, linhas[j].Prevista) {
				casar(n, j)
				break
			}
		}
	}
	// 2 a 4. Só o nome; só a previsão; só a data realizada.
	for _, serve := range []func(notaChegada, opentech.ChegadaSaida) bool{porNome, porPrevista, porRealizada} {
		for _, n := range notas {
			if !livre(n) {
				continue
			}
			js, concorrentes := candidatas(n, serve)
			if j, ok := escolher(n, js, concorrentes); ok {
				casar(n, j)
			}
		}
	}
	// 5. A última nota e a última linha.
	if len(linhas) == len(notas) {
		var sobraNota *notaChegada
		sobraLinha, notasLivres, linhasLivres := 0, 0, 0
		for k := range notas {
			if livre(notas[k]) {
				sobraNota, notasLivres = &notas[k], notasLivres+1
			}
		}
		for j := range linhas {
			if !usada[j] {
				sobraLinha, linhasLivres = j, linhasLivres+1
			}
		}
		if notasLivres == 1 && linhasLivres == 1 {
			casar(*sobraNota, sobraLinha)
		}
	}
	return out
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

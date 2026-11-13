package rastreio

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"aslam/internal/domain"
	"aslam/internal/opentech"
)

// Intervalo padrão entre as consultas à OpenTech.
const IntervaloPadrao = 40 * time.Minute

// limiteTrilha: até onde a trilha volta no histórico da viagem (a 1ª
// leitura de uma AE pega a viagem desde o início, até este limite).
const limiteTrilha = 7 * 24 * time.Hour

// folgaKm: o km da OpenTech é pedido desde um pouco antes do início da
// viagem do painel (a AE pode ter começado antes do registro).
const folgaKm = 12 * time.Hour

// AE: uma viagem do painel para a consulta.
type AE struct {
	Numero   string    // Aut. de Embarque (CDVIAG na OpenTech)
	Placa    string    // cavalo
	Inicio   time.Time // início da viagem (ou a previsão, ou a emissão da NF)
	Entregue bool      // todas as notas entregues: fora das em andamento na OpenTech, última leitura e encerra
}

// Fonte: de onde vêm as posições e o km (a OpenTech; nos testes, um falso).
type Fonte interface {
	FonteSituacao
	AEsEmAndamento(ctx context.Context) (map[string]bool, error)
	UltimaPosicao(ctx context.Context, placa string) (*opentech.Posicao, error)
	Trilha(ctx context.Context, placa, ae string, desde time.Time) ([]opentech.Posicao, error)
	KmPercorrido(ctx context.Context, placa string, ini, fim time.Time) (map[string]float64, error)
	DistanciasRestantes(ctx context.Context) ([]opentech.Restante, error)
}

// Janela: o horário do dia (Brasília) em que a OpenTech é consultada, em
// tempo desde a meia-noite.
type Janela struct{ Inicio, Fim time.Duration }

// JanelaPadrao: das 05:00 às 19:00.
var JanelaPadrao = Janela{5 * time.Hour, 19 * time.Hour}

// ExtrasPadrao: horários de consulta além da janela, todo dia (23:00).
var ExtrasPadrao = []time.Duration{23 * time.Hour}

// ParseExtras lê os horários extras separados por vírgula ("23:00",
// "12:30, 23:00"); vazio = nenhum.
func ParseExtras(s string) ([]time.Duration, error) {
	var out []time.Duration
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p == "" {
			continue
		}
		t, err := time.Parse("15:04", p)
		if err != nil {
			return nil, fmt.Errorf("horário extra %q: use HH:MM", p)
		}
		out = append(out, time.Duration(t.Hour())*time.Hour+time.Duration(t.Minute())*time.Minute)
	}
	return out, nil
}

// TextoExtras: "23:00" ou "12:30 e 23:00".
func TextoExtras(ds []time.Duration) string {
	var ps []string
	for _, d := range ds {
		ps = append(ps, fmt.Sprintf("%02d:%02d", int(d.Hours()), int(d.Minutes())%60))
	}
	if len(ps) <= 1 {
		return strings.Join(ps, "")
	}
	return strings.Join(ps[:len(ps)-1], ", ") + " e " + ps[len(ps)-1]
}

// ParseJanela lê o início e o fim ("05:00", "19:00").
func ParseJanela(ini, fim string) (Janela, error) {
	var j Janela
	for i, s := range []string{ini, fim} {
		t, err := time.Parse("15:04", strings.TrimSpace(s))
		if err != nil {
			return j, fmt.Errorf("horário %q: use HH:MM", s)
		}
		d := time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute
		if i == 0 {
			j.Inicio = d
		} else {
			j.Fim = d
		}
	}
	if j.Fim <= j.Inicio {
		return j, fmt.Errorf("o fim (%s) precisa ser depois do início (%s)", fim, ini)
	}
	return j, nil
}

func (j Janela) String() string {
	hm := func(d time.Duration) string { return fmt.Sprintf("%02d:%02d", int(d.Hours()), int(d.Minutes())%60) }
	return hm(j.Inicio) + " às " + hm(j.Fim)
}

// Coletor faz a consulta à OpenTech de tempos em tempos.
type Coletor struct {
	b          *Banco
	fonte      Fonte
	aes        func(context.Context) ([]AE, error)
	intervalo  time.Duration
	janela     Janela
	extras     []time.Duration // horários de consulta fora da janela (23:00)
	logf       func(string, ...any)
	agora      func() time.Time
	aoTerminar func(Resumo)
	antes      func(context.Context) (ResumoPainel, error)
	mu         sync.Mutex // uma consulta por vez

	esperaNova   time.Duration // espera até a nova tentativa da consulta que falhou
	esperaInicio time.Duration // a primeira consulta espera o servidor subir

	pmu      sync.Mutex         // a pausa
	cancelar context.CancelFunc // a consulta agendada em andamento (a pausa a interrompe)
	acordar  chan struct{}      // retomada com consulta pendente: roda na hora
}

// NovoColetor monta o coletor. aes devolve as viagens do painel.
func NovoColetor(b *Banco, fonte Fonte, aes func(context.Context) ([]AE, error), intervalo time.Duration, logf func(string, ...any)) *Coletor {
	if intervalo <= 0 {
		intervalo = IntervaloPadrao
	}
	return &Coletor{b: b, fonte: fonte, aes: aes, intervalo: intervalo, janela: JanelaPadrao, extras: ExtrasPadrao, logf: logf, agora: domain.Now,
		esperaNova: EsperaNovaTentativa, esperaInicio: time.Minute, acordar: make(chan struct{}, 1)}
}

// Nova tentativa: a consulta agendada que falhou roda de novo 5 minutos
// depois; falhando de novo, mais uma vez, 5 minutos depois. Depois disso, só
// no próximo horário da grade. Vale também fora da janela (19:05, 23:05).
const (
	EsperaNovaTentativa = 5 * time.Minute
	MaxNovasTentativas  = 2
)

// Falhou: a consulta não serviu e vale uma nova tentativa. Falha é a
// consulta que não terminou, o painel que não foi atualizado (a
// sincronização com a OpenTech falhou) ou a leitura das posições com erro
// em mais da metade das AEs. Avisos soltos (a chegada de uma placa que não
// respondeu) não contam.
func Falhou(r *Resumo, err error) bool {
	if err != nil || r == nil {
		return true
	}
	return r.ErroPainel != "" || (r.AEs > 0 && r.Erros*2 > r.AEs)
}

// planejar: quando roda a próxima consulta e se ela é a nova tentativa
// marcada (retentar). O horário da grade que vier antes dela roda primeiro
// e encerra as novas tentativas.
func (c *Coletor) planejar(ult, agora, retentar time.Time) (time.Time, bool) {
	prox := c.Proxima(ult, agora)
	if !retentar.IsZero() && !prox.Before(retentar) {
		return retentar, true
	}
	return prox, false
}

// novaTentativa: quando roda a nova tentativa depois da consulta que acabou
// em fim (vez: 0 a do horário, 1 e 2 as novas tentativas); zero, nenhuma.
func (c *Coletor) novaTentativa(r *Resumo, err error, vez int, fim time.Time) time.Time {
	if !Falhou(r, err) || vez >= MaxNovasTentativas {
		return time.Time{}
	}
	return fim.Add(c.esperaNova)
}

// ComJanela troca o horário do dia das consultas (o padrão é 05:00 às 19:00).
func (c *Coletor) ComJanela(j Janela) *Coletor { c.janela = j; return c }

// ComExtras troca os horários extras do dia (o padrão é 23:00; nil, nenhum).
func (c *Coletor) ComExtras(ds []time.Duration) *Coletor { c.extras = ds; return c }

// Extras: os horários de consulta fora da janela.
func (c *Coletor) Extras() []time.Duration { return c.extras }

// AoTerminar: fn recebe o resumo de cada consulta agendada (também a que
// falhou), para o aviso nos navegadores.
func (c *Coletor) AoTerminar(fn func(Resumo)) { c.aoTerminar = fn }

// ResumoPainel: o resultado da sincronização do painel na consulta.
type ResumoPainel struct {
	Texto            string // "Painel: 2 nota(s) nova(s), 1 atualizada(s)."
	Novas, Alteradas int
}

// AntesDeLer: fn roda no começo de cada consulta, antes de ler as AEs do
// painel (a sincronização do painel com a OpenTech: as AEs novas já entram
// na leitura das posições). O texto vai no resumo e o resultado fica
// gravado na consulta (o botão de notificação do painel); erro vira aviso
// e a leitura das posições continua.
func (c *Coletor) AntesDeLer(fn func(context.Context) (ResumoPainel, error)) { c.antes = fn }

// Intervalo entre as consultas.
func (c *Coletor) Intervalo() time.Duration { return c.intervalo }

// Janela do dia em que as consultas rodam.
func (c *Coletor) Janela() Janela { return c.janela }

// horario: o primeiro horário da grade do dia (início da janela, depois a
// cada intervalo, até o fim; e os horários extras, como as 23:00) depois de
// t (ou igual a t, com igual).
func (c *Coletor) horario(t time.Time, igual bool) time.Time {
	t = t.In(domain.Loc)
	dia := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, domain.Loc)
	for d := 0; d < 3; d++ {
		base := dia.AddDate(0, 0, d)
		var melhor time.Time
		candidato := func(h time.Time) {
			if (h.After(t) || (igual && h.Equal(t))) && (melhor.IsZero() || h.Before(melhor)) {
				melhor = h
			}
		}
		for h := base.Add(c.janela.Inicio); !h.After(base.Add(c.janela.Fim)); h = h.Add(c.intervalo) {
			candidato(h)
		}
		for _, x := range c.extras {
			candidato(base.Add(x))
		}
		if !melhor.IsZero() {
			return melhor
		}
	}
	return t // não acontece: a janela tem ao menos o horário do início
}

// extra: h é um dos horários extras do dia.
func (c *Coletor) extra(h time.Time) bool {
	h = h.In(domain.Loc)
	d := time.Duration(h.Hour())*time.Hour + time.Duration(h.Minute())*time.Minute
	for _, x := range c.extras {
		if x == d && h.Second() == 0 {
			return true
		}
	}
	return false
}

// dentro: t está na janela do dia.
func (c *Coletor) dentro(t time.Time) bool {
	t = t.In(domain.Loc)
	d := time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute + time.Duration(t.Second())*time.Second
	return d >= c.janela.Inicio && d <= c.janela.Fim
}

// Proxima: quando roda a próxima consulta, depois da última. Segue a grade
// do dia (05:00, 05:40... até 19:00, e as 23:00); o horário perdido com o
// servidor parado roda na hora, se ainda estiver dentro da janela (o extra
// perdido, se não passou um intervalo dele).
func (c *Coletor) Proxima(ult, agora time.Time) time.Time {
	if !ult.IsZero() {
		h := c.horario(ult, false)
		if !h.Before(agora) {
			return h
		}
		if c.extra(h) && agora.Sub(h) <= c.intervalo {
			return agora
		}
	}
	if c.dentro(agora) {
		return agora
	}
	return c.horario(agora, true)
}

// Pausa: o estado da pausa das consultas.
func (c *Coletor) Pausa(ctx context.Context) (Pausa, error) { return c.b.LerPausa(ctx) }

// Pausar pausa as consultas agendadas, mesmo no horário de consulta: a que
// está rodando é interrompida e fica pendente.
func (c *Coletor) Pausar(ctx context.Context, por string) error {
	c.pmu.Lock()
	defer c.pmu.Unlock()
	p, err := c.b.LerPausa(ctx)
	if err != nil {
		return err
	}
	if p.Pausada {
		return nil
	}
	p = Pausa{Pausada: true, Desde: c.agora(), Por: por}
	if c.cancelar != nil {
		c.cancelar()
		p.Pendente = true
	}
	return c.b.GravarPausa(ctx, p)
}

// Retomar volta as consultas; a pendente (horário que passou com a pausa,
// ou a consulta interrompida) roda na hora, mesmo fora da janela. Devolve
// se havia consulta pendente.
func (c *Coletor) Retomar(ctx context.Context) (bool, error) {
	c.pmu.Lock()
	defer c.pmu.Unlock()
	p, err := c.b.LerPausa(ctx)
	if err != nil || !p.Pausada {
		return false, err
	}
	if err := c.b.GravarPausa(ctx, Pausa{Pendente: p.Pendente}); err != nil {
		return false, err
	}
	if p.Pendente {
		select {
		case c.acordar <- struct{}{}:
		default:
		}
	}
	return p.Pendente, nil
}

// iniciarConsulta: a consulta agendada começa, se não estiver pausada (aí
// fica pendente); o contexto dela é o que a pausa interrompe.
func (c *Coletor) iniciarConsulta(ctx context.Context) (context.Context, bool) {
	c.pmu.Lock()
	defer c.pmu.Unlock()
	p, err := c.b.LerPausa(ctx)
	if err != nil {
		c.logf("rastreio: pausa: %v", err)
	}
	if p.Pausada {
		if !p.Pendente {
			p.Pendente = true
			if err := c.b.GravarPausa(ctx, p); err != nil {
				c.logf("rastreio: pausa: %v", err)
			}
		}
		return nil, false
	}
	if p.Pendente {
		p.Pendente = false
		if err := c.b.GravarPausa(ctx, p); err != nil {
			c.logf("rastreio: pausa: %v", err)
		}
	}
	cctx, cancel := context.WithCancel(ctx)
	c.cancelar = cancel
	return cctx, true
}

func (c *Coletor) terminarConsulta() {
	c.pmu.Lock()
	defer c.pmu.Unlock()
	if c.cancelar != nil {
		c.cancelar()
		c.cancelar = nil
	}
}

// Iniciar roda as consultas nos horários da grade, contando da última
// gravada no banco (um reinício do servidor não repete nem pula horário).
// Pausada, o horário passa e a consulta fica pendente; ao retomar, roda na
// hora. A consulta que falhou tem até duas novas tentativas, de 5 em 5
// minutos (novaTentativa).
func (c *Coletor) Iniciar(ctx context.Context) {
	go func() {
		var tentativa time.Time // a última, mesmo a que não chegou a gravar
		var retentar time.Time  // a nova tentativa marcada (zero: nenhuma)
		vezes := 0              // novas tentativas já feitas da consulta que falhou
		for i := 0; ; i++ {
			ult, err := c.b.UltimaConsulta(ctx)
			if err != nil {
				c.logf("rastreio: última consulta: %v", err)
			}
			if tentativa.After(ult) {
				ult = tentativa
			}
			agora := c.agora()
			prox, nova := c.planejar(ult, agora, retentar)
			espera := prox.Sub(agora)
			if p, err := c.b.LerPausa(ctx); err == nil && !p.Pausada && p.Pendente {
				espera, nova = 0, false // retomada (antes de um reinício) com consulta pendente
			}
			if i == 0 && espera < c.esperaInicio {
				espera = c.esperaInicio // dá tempo ao servidor de subir
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(espera):
			case <-c.acordar:
			}
			vez := 0 // 0: a consulta do horário; 1 e 2: as novas tentativas
			if nova {
				vez = vezes + 1
			}
			retentar = time.Time{}
			tentativa = c.agora()
			cctx, ok := c.iniciarConsulta(ctx)
			if !ok {
				vezes = 0
				continue // pausada: fica pendente
			}
			r, err := c.Consultar(cctx)
			interrompida := cctx.Err() != nil && ctx.Err() == nil
			c.terminarConsulta()
			if interrompida {
				vezes = 0
				c.logf("rastreio: consulta interrompida pela pausa")
				continue
			}
			switch {
			case err != nil:
				c.logf("rastreio: consulta à OpenTech falhou: %v", err)
			case r.Erros > 0:
				c.logf("rastreio: %d AE(s) lida(s), %d com erro (o primeiro: %s)", r.AEs, r.Erros, r.PrimeiroErro)
			}
			if ctx.Err() == nil {
				retentar = c.novaTentativa(r, err, vez, c.agora())
				switch {
				case !retentar.IsZero():
					vezes = vez
					c.logf("rastreio: a consulta falhou; nova tentativa às %s (%d de %d)", retentar.In(domain.Loc).Format("15:04"), vez+1, MaxNovasTentativas)
				case vez > 0 && Falhou(r, err):
					vezes = 0
					c.logf("rastreio: a %dª nova tentativa também falhou; a próxima consulta é no horário da grade", vez)
				default:
					vezes = 0
				}
			}
			if c.aoTerminar != nil && ctx.Err() == nil {
				if r == nil {
					r = &Resumo{Em: tentativa}
				}
				if err != nil {
					r.Falha = err.Error()
				}
				r.Tentativa, r.NovaTentativa = vez, retentar
				c.aoTerminar(*r)
			}
		}
	}()
}

// Resumo de uma consulta.
type Resumo struct {
	Consulta      int64
	Em            time.Time
	AEs, Erros    int
	PrimeiroErro  string
	Paradas       []string  // AEs abertas com a Última posição no mesmo horário da consulta anterior
	Painel        string    // resumo da sincronização do painel com a OpenTech
	ErroPainel    string    // a sincronização do painel falhou (o painel não foi atualizado)
	Falha         string    // a consulta não terminou (só no aviso)
	Tentativa     int       // 0: a consulta do horário; 1 e 2: as novas tentativas (só no aviso)
	NovaTentativa time.Time // a consulta falhou: quando roda a nova tentativa (só no aviso)
}

// Consultar faz uma consulta agora: a posição da frota e, para cada AE do
// painel que está em andamento na OpenTech (aberta ou já entregue), a trilha
// desde o último ponto e o km da OpenTech. Grava uma leitura por AE.
func (c *Coletor) Consultar(ctx context.Context) (*Resumo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var painel ResumoPainel
	erroPainel, inicioPainel := "", c.agora()
	if c.antes != nil {
		p, err := c.antes(ctx)
		if err != nil {
			c.logf("rastreio: painel pela OpenTech: %v", err)
			p.Texto, erroPainel = "Painel: a sincronização com a OpenTech falhou ("+err.Error()+").", err.Error()
		}
		painel = p
	}
	aes, err := c.aes(ctx)
	if err != nil {
		return nil, fmt.Errorf("viagens do painel: %w", err)
	}
	inicio := c.agora()
	id, err := c.b.IniciarConsulta(ctx, inicio)
	if err != nil {
		return nil, err
	}
	if c.antes != nil {
		if err := c.b.GravarPainel(context.WithoutCancel(ctx), id, painel, erroPainel, inicioPainel); err != nil {
			return nil, err
		}
	}
	res := &Resumo{Consulta: id, Em: inicio, Painel: painel.Texto, ErroPainel: erroPainel}
	// As viagens em andamento na OpenTech (uma chamada): só elas são lidas.
	// Sem a lista (erro da OpenTech), todas as do painel, como antes.
	andamento, errAndamento := c.fonte.AEsEmAndamento(ctx)
	if errAndamento == nil {
		// O mapa mantém nos cards a entregue do mês anterior ainda em andamento.
		if err := c.b.GravarAndamento(context.WithoutCancel(ctx), id, andamento); err != nil {
			return nil, err
		}
	}
	var numeros []string
	for _, ae := range aes {
		numeros = append(numeros, domain.AeKey(ae.Numero))
	}
	finais, err := c.b.Situacoes(ctx, numeros)
	if err != nil {
		return nil, err
	}
	// O km restante até a próxima entrega de cada AE (uma chamada, a mesma
	// resposta da sincronização do painel).
	restantes, errRestantes := c.fonte.DistanciasRestantes(ctx)
	proxima := ProximaEntrega(restantes)
	if errRestantes == nil {
		// O texto da posição como o monitoramento da OpenTech mostra (o mapa
		// lista os caminhões da Prodelog no pátio dela em Jundiaí/SP).
		if err := c.b.GravarLocais(context.WithoutCancel(ctx), id, LocaisOpenTech(restantes)); err != nil {
			return nil, err
		}
	}
	vistas := map[string]bool{}
	for _, ae := range aes {
		ae.Numero = domain.AeKey(ae.Numero)
		if ae.Numero == "" || vistas[ae.Numero] {
			continue
		}
		vistas[ae.Numero] = true
		v, err := c.b.Viagem(ctx, ae.Numero)
		if err != nil {
			return nil, err
		}
		// A entregue continua sendo lida enquanto a viagem está em andamento
		// na OpenTech (o caminhão fica no mapa até ela ser concluída).
		aberta := errAndamento == nil && andamento[ae.Numero]
		if ae.Entregue && !aberta && (v == nil || v.Encerrada) {
			continue // entregue antes de ser lida, ou já encerrada
		}
		if ctx.Err() != nil {
			break
		}
		var det *detalheAE // o sgrRetornaAEV3 da AE, uma vez por consulta
		if errAndamento == nil {
			if _, final := finais[ae.Numero]; andamento[ae.Numero] && final {
				// Voltou a andar na OpenTech.
				if err := c.b.ApagarSituacao(ctx, ae.Numero); err != nil {
					return nil, err
				}
			} else if !andamento[ae.Numero] {
				if final {
					continue
				}
				det = c.detalhe(ctx, ae.Numero)
				if !c.emAndamento(ctx, ae.Numero, det) {
					continue
				}
			}
		}
		if det == nil {
			det = c.detalhe(ctx, ae.Numero)
		}
		erro, parada := c.lerAE(ctx, id, ae, v, det, proxima, ae.Entregue && !aberta)
		res.AEs++
		if parada && !ae.Entregue {
			res.Paradas = append(res.Paradas, ae.Numero)
		}
		if erro != "" {
			res.Erros++
			if res.PrimeiroErro == "" {
				res.PrimeiroErro = "AE " + ae.Numero + ": " + erro
			}
		}
	}
	var msgs []string
	if errAndamento != nil {
		c.logf("rastreio: viagens em andamento na OpenTech: %v (todas as AEs do painel lidas)", errAndamento)
		msgs = append(msgs, "viagens em andamento: "+errAndamento.Error())
	}
	if errRestantes != nil {
		msgs = append(msgs, "km restante: "+errRestantes.Error())
	}
	msg := strings.Join(msgs, "; ")
	if err := c.b.TerminarConsulta(context.WithoutCancel(ctx), id, c.agora(), res.AEs, msg); err != nil {
		return res, err
	}
	if len(msgs) > 0 && res.AEs > 0 && res.Erros == res.AEs { // a OpenTech fora do ar
		return res, errors.New(msg)
	}
	return res, nil
}

// detalheAE: a resposta do sgrRetornaAEV3 de uma AE na consulta.
type detalheAE struct {
	s   *opentech.SituacaoAE
	err error
}

func (c *Coletor) detalhe(ctx context.Context, ae string) *detalheAE {
	s, err := c.fonte.SituacaoDaAE(ctx, ae)
	return &detalheAE{s, err}
}

// emAndamento confere pelo detalhe (sgrRetornaAEV3) a AE do painel que não
// veio na lista das em andamento. Concluída ou cancelada fica gravada e não
// é mais lida; nova (ainda não iniciada) espera a próxima consulta. Sem a
// situação (erro), é lida, como antes.
func (c *Coletor) emAndamento(ctx context.Context, ae string, det *detalheAE) bool {
	s, err := det.s, det.err
	if err != nil {
		c.logf("rastreio: situação da AE %s: %v", ae, err)
		return true
	}
	switch s.Codigo {
	case opentech.AEEncerrada, opentech.AECancelada:
		if err := c.b.GravarSituacao(context.WithoutCancel(ctx), ae, Situacao{Codigo: s.Codigo, Descricao: s.Descricao, Fim: s.Fim, Em: c.agora()}); err != nil {
			c.logf("rastreio: gravar a situação da AE %s: %v", ae, err)
		}
		return false
	case opentech.AENova:
		return false
	}
	return true
}

// lerAE lê uma AE e grava a leitura; devolve o erro da OpenTech (texto) e
// se a Última posição ficou parada. encerrar: esta é a última leitura da AE
// (entregue no painel e fora das em andamento na OpenTech).
func (c *Coletor) lerAE(ctx context.Context, consulta int64, ae AE, v *Viagem, det *detalheAE, restante map[string]float64, encerrar bool) (string, bool) {
	agora := c.agora()
	var erros []string
	// O detalhe da AE (sgrRetornaAEV3, uma chamada rápida): o km percorrido
	// e o cavalo, se o painel não tem a placa.
	placa := opentech.Placa(ae.Placa)
	if placa == "" && det.err == nil {
		placa = det.s.Placa
	}
	if v == nil {
		v = &Viagem{AE: ae.Numero}
	}
	if placa != "" {
		v.Placa = placa
	}
	l := Leitura{AE: ae.Numero, Placa: v.Placa, LidaEm: agora}

	// Última posição do veículo: o horário é comparado com o da leitura
	// anterior ao gravar.
	var ultima *opentech.Posicao
	if v.Placa != "" {
		p, err := c.fonte.UltimaPosicao(ctx, v.Placa)
		if err != nil {
			erros = append(erros, "última posição: "+err.Error())
		}
		ultima = p
	}
	if ultima != nil {
		em, lat, lng := ultima.Em, ultima.Lat, ultima.Lng
		l.UltimaEm, l.UltimaLat, l.UltimaLng = &em, &lat, &lng
	}

	// Trilha da AE desde o último ponto aceito; na 1ª leitura, desde um
	// pouco antes do início da viagem no painel (a OpenTech filtra pela AE).
	var pontos []opentech.Posicao
	if v.Placa != "" {
		desde := agora.Add(-limiteTrilha)
		switch {
		case v.Ultimo != nil && v.Ultimo.Em.After(desde):
			desde = v.Ultimo.Em
		case v.Ultimo == nil && ae.Inicio.Add(-folgaKm).After(desde):
			desde = ae.Inicio.Add(-folgaKm)
		}
		ps, err := c.fonte.Trilha(ctx, v.Placa, ae.Numero, desde)
		if err != nil {
			erros = append(erros, "trilha: "+err.Error())
		}
		for _, p := range ps {
			// A trilha é do veículo: fica só o que é desta AE (o ponto sem AE
			// vale depois do início da viagem).
			if p.AE == ae.Numero || (p.AE == "" && !p.Em.Before(ae.Inicio)) {
				pontos = append(pontos, p)
				if p.Velocidade != nil {
					vel := *p.Velocidade // a da posição mais recente (trilha em ordem)
					l.Velocidade = &vel
				}
			}
		}
	}
	if v.Ultimo == nil && len(pontos) > 0 {
		desde := pontos[0].Em // o 1º ponto sempre entra
		v.Desde = &desde
	}
	ult, n := Avancar(v.Ultimo, pontos)
	v.Pontos += n
	v.Ultimo = ult
	if km, ok := restante[ae.Numero]; ok {
		l.KmRestante = &km
	}
	if ult != nil {
		lat, lng, em := ult.Lat, ult.Lng, ult.Em
		l.Lat, l.Lng, l.PosicaoEm = &lat, &lng, &em
	}
	// O texto da posição (a cidade de referência do Mapa): o do ponto mais
	// recente que o trouxe.
	for _, p := range pontos {
		if p.Referencia != "" {
			l.Referencia = p.Referencia
		}
	}

	// Km percorrido da viagem pela OpenTech: o do detalhe da AE; sem ele, o
	// do sgrRetornaQuilometragemVeiculo (soma das linhas desta AE, em
	// metros; uns 4 s por chamada). O calculado sai dele, ao gravar.
	if det.err == nil && det.s.KmPercorrido != nil {
		km := *det.s.KmPercorrido
		l.KmPercorrido = &km
	} else if v.Placa != "" {
		ini := agora.Add(-30 * 24 * time.Hour)
		if !ae.Inicio.IsZero() {
			ini = ae.Inicio.Add(-folgaKm)
		}
		kms, err := c.fonte.KmPercorrido(ctx, v.Placa, ini, agora)
		if err != nil {
			erros = append(erros, "km: "+err.Error())
		} else if km, ok := kms[ae.Numero]; ok {
			l.KmPercorrido = &km
		}
	} else {
		erros = append(erros, "sem placa no painel nem na OpenTech")
	}

	v.Encerrada = encerrar
	l.Erro = strings.Join(erros, "; ")
	parada, err := c.b.Gravar(context.WithoutCancel(ctx), consulta, l, *v)
	if err != nil {
		c.logf("rastreio: gravar a AE %s: %v", ae.Numero, err)
		return err.Error(), false
	}
	return l.Erro, parada
}

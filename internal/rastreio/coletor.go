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
	Entregue bool      // todas as notas entregues: última leitura e encerra
}

// Fonte: de onde vêm as posições e o km (a OpenTech; nos testes, um falso).
type Fonte interface {
	FonteSituacao
	AEsEmAndamento(ctx context.Context) (map[string]bool, error)
	PosicaoFrota(ctx context.Context) ([]opentech.Posicao, error)
	UltimaPosicao(ctx context.Context, placa string) (*opentech.Posicao, error)
	Trilha(ctx context.Context, placa, ae string, desde time.Time) ([]opentech.Posicao, error)
	KmPercorrido(ctx context.Context, placa string, ini, fim time.Time) (map[string]float64, error)
}

// Janela: o horário do dia (Brasília) em que a OpenTech é consultada, em
// tempo desde a meia-noite.
type Janela struct{ Inicio, Fim time.Duration }

// JanelaPadrao: das 05:00 às 19:00.
var JanelaPadrao = Janela{5 * time.Hour, 19 * time.Hour}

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
	logf       func(string, ...any)
	agora      func() time.Time
	aoTerminar func(Resumo)
	antes      func(context.Context) (string, error)
	mu         sync.Mutex // uma consulta por vez
}

// NovoColetor monta o coletor. aes devolve as viagens do painel.
func NovoColetor(b *Banco, fonte Fonte, aes func(context.Context) ([]AE, error), intervalo time.Duration, logf func(string, ...any)) *Coletor {
	if intervalo <= 0 {
		intervalo = IntervaloPadrao
	}
	return &Coletor{b: b, fonte: fonte, aes: aes, intervalo: intervalo, janela: JanelaPadrao, logf: logf, agora: domain.Now}
}

// ComJanela troca o horário do dia das consultas (o padrão é 05:00 às 19:00).
func (c *Coletor) ComJanela(j Janela) *Coletor { c.janela = j; return c }

// AoTerminar: fn recebe o resumo de cada consulta agendada (também a que
// falhou), para o aviso nos navegadores.
func (c *Coletor) AoTerminar(fn func(Resumo)) { c.aoTerminar = fn }

// AntesDeLer: fn roda no começo de cada consulta, antes de ler as AEs do
// painel (a sincronização do painel com a OpenTech: as AEs novas já entram
// na leitura das posições). O texto vai no resumo; erro vira aviso e a
// leitura das posições continua.
func (c *Coletor) AntesDeLer(fn func(context.Context) (string, error)) { c.antes = fn }

// Intervalo entre as consultas.
func (c *Coletor) Intervalo() time.Duration { return c.intervalo }

// Janela do dia em que as consultas rodam.
func (c *Coletor) Janela() Janela { return c.janela }

// horario: o primeiro horário da grade do dia (início da janela, depois a
// cada intervalo, até o fim) depois de t (ou igual a t, com igual).
func (c *Coletor) horario(t time.Time, igual bool) time.Time {
	t = t.In(domain.Loc)
	dia := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, domain.Loc)
	for d := 0; d < 3; d++ {
		base := dia.AddDate(0, 0, d)
		for h := base.Add(c.janela.Inicio); !h.After(base.Add(c.janela.Fim)); h = h.Add(c.intervalo) {
			if h.After(t) || (igual && h.Equal(t)) {
				return h
			}
		}
	}
	return t // não acontece: a janela tem ao menos o horário do início
}

// dentro: t está na janela do dia.
func (c *Coletor) dentro(t time.Time) bool {
	t = t.In(domain.Loc)
	d := time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute + time.Duration(t.Second())*time.Second
	return d >= c.janela.Inicio && d <= c.janela.Fim
}

// Proxima: quando roda a próxima consulta, depois da última. Segue a grade
// do dia (05:00, 05:40... até 19:00); o horário perdido com o servidor
// parado roda na hora, se ainda estiver dentro da janela.
func (c *Coletor) Proxima(ult, agora time.Time) time.Time {
	if !ult.IsZero() {
		if h := c.horario(ult, false); !h.Before(agora) {
			return h
		}
	}
	if c.dentro(agora) {
		return agora
	}
	return c.horario(agora, true)
}

// Iniciar roda as consultas nos horários da grade, contando da última
// gravada no banco (um reinício do servidor não repete nem pula horário).
func (c *Coletor) Iniciar(ctx context.Context) {
	go func() {
		var tentativa time.Time // a última, mesmo a que não chegou a gravar
		for i := 0; ; i++ {
			ult, err := c.b.UltimaConsulta(ctx)
			if err != nil {
				c.logf("rastreio: última consulta: %v", err)
			}
			if tentativa.After(ult) {
				ult = tentativa
			}
			agora := c.agora()
			espera := c.Proxima(ult, agora).Sub(agora)
			if i == 0 && espera < time.Minute {
				espera = time.Minute // dá tempo ao servidor de subir
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(espera):
			}
			tentativa = c.agora()
			r, err := c.Consultar(ctx)
			switch {
			case err != nil:
				c.logf("rastreio: consulta à OpenTech falhou: %v", err)
			case r.Erros > 0:
				c.logf("rastreio: %d AE(s) lida(s), %d com erro (o primeiro: %s)", r.AEs, r.Erros, r.PrimeiroErro)
			}
			if c.aoTerminar != nil && ctx.Err() == nil {
				if r == nil {
					r = &Resumo{Em: tentativa}
				}
				if err != nil {
					r.Falha = err.Error()
				}
				c.aoTerminar(*r)
			}
		}
	}()
}

// Resumo de uma consulta.
type Resumo struct {
	Consulta     int64
	Em           time.Time
	AEs, Erros   int
	PrimeiroErro string
	Paradas      []string // AEs abertas com a Última posição no mesmo horário da consulta anterior
	Painel       string   // resumo da sincronização do painel com a OpenTech
	Falha        string   // a consulta não terminou (só no aviso)
}

// Consultar faz uma consulta agora: a posição da frota e, para cada AE
// aberta (ou recém-entregue) que está em andamento na OpenTech, a trilha
// desde o último ponto e o km da OpenTech. Grava uma leitura por AE.
func (c *Coletor) Consultar(ctx context.Context) (*Resumo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	painel := ""
	if c.antes != nil {
		txt, err := c.antes(ctx)
		if err != nil {
			c.logf("rastreio: painel pela OpenTech: %v", err)
			txt = "Painel: a sincronização com a OpenTech falhou (" + err.Error() + ")."
		}
		painel = txt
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
	res := &Resumo{Consulta: id, Em: inicio, Painel: painel}
	// As viagens em andamento na OpenTech (uma chamada): só elas são lidas.
	// Sem a lista (erro da OpenTech), todas as do painel, como antes.
	andamento, errAndamento := c.fonte.AEsEmAndamento(ctx)
	var numeros []string
	for _, ae := range aes {
		numeros = append(numeros, domain.AeKey(ae.Numero))
	}
	finais, err := c.b.Situacoes(ctx, numeros)
	if err != nil {
		return nil, err
	}
	frota, errFrota := c.fonte.PosicaoFrota(ctx)
	porAE, porPlaca := map[string]opentech.Posicao{}, map[string]opentech.Posicao{}
	for _, p := range frota {
		if p.AE != "" {
			porAE[p.AE] = p
		}
		if p.Placa != "" {
			porPlaca[p.Placa] = p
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
		if ae.Entregue && (v == nil || v.Encerrada) {
			continue // entregue antes de ser lida, ou já encerrada
		}
		if ctx.Err() != nil {
			break
		}
		if errAndamento == nil {
			if _, final := finais[ae.Numero]; andamento[ae.Numero] && final {
				// Voltou a andar na OpenTech.
				if err := c.b.ApagarSituacao(ctx, ae.Numero); err != nil {
					return nil, err
				}
			} else if !andamento[ae.Numero] && (final || !c.emAndamento(ctx, ae.Numero)) {
				continue
			}
		}
		erro, parada := c.lerAE(ctx, id, ae, v, porAE, porPlaca)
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
	if errFrota != nil {
		msgs = append(msgs, "posição da frota: "+errFrota.Error())
	}
	msg := strings.Join(msgs, "; ")
	if err := c.b.TerminarConsulta(context.WithoutCancel(ctx), id, c.agora(), res.AEs, msg); err != nil {
		return res, err
	}
	if errFrota != nil && res.AEs > 0 && res.Erros == res.AEs {
		return res, errors.New(msg)
	}
	return res, nil
}

// emAndamento confere na OpenTech (sgrRetornaAEV3) a AE do painel que não
// veio na lista das em andamento. Concluída ou cancelada fica gravada e não
// é mais lida; nova (ainda não iniciada) espera a próxima consulta. Sem a
// situação (erro), é lida, como antes.
func (c *Coletor) emAndamento(ctx context.Context, ae string) bool {
	s, err := c.fonte.SituacaoDaAE(ctx, ae)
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
// se a Última posição ficou parada.
func (c *Coletor) lerAE(ctx context.Context, consulta int64, ae AE, v *Viagem, porAE, porPlaca map[string]opentech.Posicao) (string, bool) {
	agora := c.agora()
	placa := opentech.Placa(ae.Placa)
	atual, temAtual := porAE[ae.Numero]
	if placa == "" && temAtual {
		placa = atual.Placa
	}
	if !temAtual && placa != "" {
		if p, ok := porPlaca[placa]; ok && (p.AE == "" || p.AE == ae.Numero) {
			atual, temAtual = p, true
		}
	}
	if v == nil {
		v = &Viagem{AE: ae.Numero}
	}
	if placa != "" {
		v.Placa = placa
	}
	l := Leitura{AE: ae.Numero, Placa: v.Placa, LidaEm: agora}
	var erros []string

	// Última posição do veículo (sem ela, a da frota): o horário é comparado
	// com o da leitura anterior ao gravar.
	var ultima *opentech.Posicao
	if v.Placa != "" {
		p, err := c.fonte.UltimaPosicao(ctx, v.Placa)
		if err != nil {
			erros = append(erros, "última posição: "+err.Error())
		}
		ultima = p
	}
	if ultima == nil && temAtual {
		ultima = &atual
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
	if temAtual && (len(pontos) == 0 || atual.Em.After(pontos[len(pontos)-1].Em)) {
		pontos = append(pontos, atual)
	}
	if v.Ultimo == nil && len(pontos) > 0 {
		desde := pontos[0].Em // o 1º ponto sempre entra
		v.Desde = &desde
	}
	trecho, ult, n := Somar(v.Ultimo, pontos)
	v.KmCalculado += trecho
	v.Pontos += n
	v.Ultimo = ult
	l.KmCalculado, l.KmTrecho = v.KmCalculado, trecho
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

	// Km da OpenTech para a viagem (soma de todas as linhas desta AE).
	if v.Placa != "" {
		ini := agora.Add(-30 * 24 * time.Hour)
		if !ae.Inicio.IsZero() {
			ini = ae.Inicio.Add(-folgaKm)
		}
		kms, err := c.fonte.KmPercorrido(ctx, v.Placa, ini, agora)
		if err != nil {
			erros = append(erros, "km: "+err.Error())
		} else if km, ok := kms[ae.Numero]; ok {
			l.KmOpenTech = &km
		}
	} else {
		erros = append(erros, "sem placa no painel nem na posição da frota")
	}

	v.Encerrada = ae.Entregue
	l.Erro = strings.Join(erros, "; ")
	parada, err := c.b.Gravar(context.WithoutCancel(ctx), consulta, l, *v)
	if err != nil {
		c.logf("rastreio: gravar a AE %s: %v", ae.Numero, err)
		return err.Error(), false
	}
	return l.Erro, parada
}

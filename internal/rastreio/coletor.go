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

// janelaTrilha: a OpenTech só devolve posições de até 24 h para trás.
const janelaTrilha = 23*time.Hour + 30*time.Minute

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
	PosicaoFrota(ctx context.Context) ([]opentech.Posicao, error)
	UltimaPosicao(ctx context.Context, placa string) (*opentech.Posicao, error)
	Trilha(ctx context.Context, placa string, desde time.Time) ([]opentech.Posicao, error)
	KmPercorrido(ctx context.Context, placa string, ini, fim time.Time) (map[string]float64, error)
}

// Coletor faz a consulta à OpenTech de tempos em tempos.
type Coletor struct {
	b         *Banco
	fonte     Fonte
	aes       func(context.Context) ([]AE, error)
	intervalo time.Duration
	logf      func(string, ...any)
	agora     func() time.Time
	mu        sync.Mutex // uma consulta por vez
}

// NovoColetor monta o coletor. aes devolve as viagens do painel.
func NovoColetor(b *Banco, fonte Fonte, aes func(context.Context) ([]AE, error), intervalo time.Duration, logf func(string, ...any)) *Coletor {
	if intervalo <= 0 {
		intervalo = IntervaloPadrao
	}
	return &Coletor{b: b, fonte: fonte, aes: aes, intervalo: intervalo, logf: logf, agora: domain.Now}
}

// Intervalo entre as consultas.
func (c *Coletor) Intervalo() time.Duration { return c.intervalo }

// Iniciar roda a consulta a cada intervalo, contando da última gravada no
// banco (um reinício do servidor não antecipa nem pula a consulta).
func (c *Coletor) Iniciar(ctx context.Context) {
	go func() {
		for {
			espera := time.Minute // dá tempo ao servidor de subir
			if ult, err := c.b.UltimaConsulta(ctx); err == nil && !ult.IsZero() {
				if d := time.Until(ult.Add(c.intervalo)); d > espera {
					espera = d
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(espera):
			}
			r, err := c.Consultar(ctx)
			switch {
			case err != nil:
				c.logf("rastreio: consulta à OpenTech falhou: %v", err)
			case r.Erros > 0:
				c.logf("rastreio: %d AE(s) lida(s), %d com erro (o primeiro: %s)", r.AEs, r.Erros, r.PrimeiroErro)
			}
		}
	}()
}

// Resumo de uma consulta.
type Resumo struct {
	Consulta     int64
	AEs, Erros   int
	PrimeiroErro string
}

// Consultar faz uma consulta agora: a posição da frota e, para cada AE
// aberta (ou recém-entregue), a trilha desde o último ponto e o km da
// OpenTech. Grava uma leitura por AE.
func (c *Coletor) Consultar(ctx context.Context) (*Resumo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	aes, err := c.aes(ctx)
	if err != nil {
		return nil, fmt.Errorf("viagens do painel: %w", err)
	}
	inicio := c.agora()
	id, err := c.b.IniciarConsulta(ctx, inicio)
	if err != nil {
		return nil, err
	}
	res := &Resumo{Consulta: id}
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
		erro := c.lerAE(ctx, id, ae, v, porAE, porPlaca)
		res.AEs++
		if erro != "" {
			res.Erros++
			if res.PrimeiroErro == "" {
				res.PrimeiroErro = "AE " + ae.Numero + ": " + erro
			}
		}
	}
	msg := ""
	if errFrota != nil {
		msg = "posição da frota: " + errFrota.Error()
	}
	if err := c.b.TerminarConsulta(context.WithoutCancel(ctx), id, c.agora(), res.AEs, msg); err != nil {
		return res, err
	}
	if errFrota != nil && res.AEs > 0 && res.Erros == res.AEs {
		return res, errors.New(msg)
	}
	return res, nil
}

// lerAE lê uma AE e grava a leitura; devolve o erro da OpenTech (texto).
func (c *Coletor) lerAE(ctx context.Context, consulta int64, ae AE, v *Viagem, porAE, porPlaca map[string]opentech.Posicao) string {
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

	// Trilha desde o último ponto aceito (até 24 h para trás).
	var pontos []opentech.Posicao
	if v.Placa != "" {
		desde := agora.Add(-janelaTrilha)
		if v.Ultimo != nil && v.Ultimo.Em.After(desde) {
			desde = v.Ultimo.Em
		} else if v.Ultimo == nil && ae.Inicio.After(desde) {
			desde = ae.Inicio
		}
		ps, err := c.fonte.Trilha(ctx, v.Placa, desde)
		if err != nil {
			erros = append(erros, "trilha: "+err.Error())
		}
		for _, p := range ps {
			// A trilha é do veículo: fica só o que é desta AE (o ponto sem AE
			// vale depois do início da viagem).
			if p.AE == ae.Numero || (p.AE == "" && !p.Em.Before(ae.Inicio)) {
				pontos = append(pontos, p)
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
	if temAtual {
		l.Referencia = atual.Referencia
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
	if err := c.b.Gravar(context.WithoutCancel(ctx), consulta, l, *v); err != nil {
		c.logf("rastreio: gravar a AE %s: %v", ae.Numero, err)
		return err.Error()
	}
	return l.Erro
}

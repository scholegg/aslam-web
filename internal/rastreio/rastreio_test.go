package rastreio

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aslam/internal/domain"
	"aslam/internal/opentech"
)

func TestHaversine(t *testing.T) {
	// Praça da Sé (SP) → Candelária (RJ): ~361 km em linha reta.
	if d := Haversine(-23.5503, -46.6339, -22.9009, -43.1776); math.Abs(d-361) > 3 {
		t.Errorf("SP–RJ: %.1f km", d)
	}
	// 1 grau de latitude: ~111,2 km.
	if d := Haversine(0, 0, 1, 0); math.Abs(d-111.2) > 0.1 {
		t.Errorf("1 grau: %.2f km", d)
	}
}

func pos(min int, lat, lng float64) opentech.Posicao {
	return opentech.Posicao{Em: time.Date(2026, 10, 29, 8, 0, 0, 0, domain.Loc).Add(time.Duration(min) * time.Minute), Lat: lat, Lng: lng}
}

func TestSomar(t *testing.T) {
	// 0,01 grau de latitude ≈ 1,112 km. Toda distância entre uma posição e
	// a anterior soma, por menor ou mais rápida que seja.
	ps := []opentech.Posicao{
		pos(0, -23.00, -47),
		pos(1, -23.0001, -47), // 11 m
		pos(5, -23.01, -47),
		pos(5, -23.02, -47),  // mesmo horário do anterior: já contado
		pos(6, -25.00, -47),  // 221 km em 1 min
		pos(10, -23.02, -47), // 220 km de volta
		pos(3, -23.03, -47),  // anterior ao último: fora
	}
	km, ult, n := Somar(nil, ps)
	if math.Abs(km-442.557) > 0.01 || n != 5 || ult.Lat != -23.02 || !ult.Em.Equal(ps[5].Em) {
		t.Errorf("km=%.3f n=%d ult=%+v", km, n, ult)
	}
	// Continua do último ponto da consulta anterior.
	km2, ult2, _ := Somar(ult, []opentech.Posicao{pos(20, -23.03, -47)})
	if math.Abs(km2-1.112) > 0.01 || ult2.Lat != -23.03 {
		t.Errorf("continuação: %.3f %+v", km2, ult2)
	}
}

type fonteFalsa struct {
	frota      []opentech.Posicao
	trilha     map[string][]opentech.Posicao // placa → pontos
	km         map[string]map[string]float64 // placa → AE → km
	erroKm     error
	desde      map[string]time.Time
	ultima     map[string]*opentech.Posicao // placa → última posição
	andamento  map[string]bool              // AEs em andamento (nil: a lista falha)
	situacoes  situacoesFalsas              // sgrRetornaAEV3
	conferidas []string                     // AEs conferidas no sgrRetornaAEV3
	trilhas    []string                     // AEs com a trilha pedida
}

func (f *fonteFalsa) AEsEmAndamento(context.Context) (map[string]bool, error) {
	if f.andamento == nil {
		return nil, errors.New("OpenTech fora do ar")
	}
	return f.andamento, nil
}

func (f *fonteFalsa) SituacaoDaAE(ctx context.Context, ae string) (*opentech.SituacaoAE, error) {
	f.conferidas = append(f.conferidas, ae)
	return f.situacoes.SituacaoDaAE(ctx, ae)
}

func (f *fonteFalsa) UltimaPosicao(_ context.Context, placa string) (*opentech.Posicao, error) {
	return f.ultima[placa], nil
}

func (f *fonteFalsa) PosicaoFrota(context.Context) ([]opentech.Posicao, error) { return f.frota, nil }

func (f *fonteFalsa) Trilha(_ context.Context, placa, ae string, desde time.Time) ([]opentech.Posicao, error) {
	f.desde[placa] = desde
	f.trilhas = append(f.trilhas, ae)
	var out []opentech.Posicao
	for _, p := range f.trilha[placa] {
		if !p.Em.Before(desde) {
			out = append(out, p)
		}
	}
	return out, nil
}

func (f *fonteFalsa) KmPercorrido(_ context.Context, placa string, _, _ time.Time) (map[string]float64, error) {
	if f.erroKm != nil {
		return nil, f.erroKm
	}
	return f.km[placa], nil
}

func abrir(t *testing.T) *Banco {
	t.Helper()
	b, err := Abrir(filepath.Join(t.TempDir(), "rastreio.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Fechar() })
	return b
}

func TestColetor(t *testing.T) {
	ctx := context.Background()
	b := abrir(t)
	agora := time.Date(2026, 10, 29, 9, 0, 0, 0, domain.Loc)
	inicio := agora.Add(-2 * time.Hour)
	comAE := func(ae string, p opentech.Posicao) opentech.Posicao { p.AE = ae; return p }
	f := &fonteFalsa{
		desde: map[string]time.Time{},
		trilha: map[string][]opentech.Posicao{"ABC1D23": {
			comAE("100", pos(0, -23.00, -47)),
			comAE("100", pos(20, -23.01, -47)),
			comAE("999", pos(30, -24.00, -47)), // outra viagem do mesmo cavalo
			comAE("100", pos(40, -23.02, -47)),
		}},
		km:    map[string]map[string]float64{"ABC1D23": {"100": 2.5, "999": 80}},
		frota: []opentech.Posicao{{AE: "100", Placa: "ABC1D23", Em: pos(50, 0, 0).Em, Lat: -23.03, Lng: -47, Referencia: "Itu/SP"}},
		// Última posição só do cavalo da AE 400; a AE 100 usa a da frota.
		ultima:    map[string]*opentech.Posicao{"LMN2B34": {Placa: "LMN2B34", Em: pos(45, 0, 0).Em, Lat: -22.5, Lng: -45}},
		andamento: map[string]bool{"100": true, "200": true, "300": true, "400": true},
	}
	aes := []AE{
		{Numero: "100", Placa: "ABC-1D23", Inicio: inicio},
		{Numero: "200", Placa: "", Inicio: inicio},                        // sem placa e fora da frota
		{Numero: "300", Placa: "QQQ1A11", Inicio: inicio, Entregue: true}, // entregue antes da 1ª leitura
		{Numero: "400", Placa: "LMN2B34", Inicio: inicio},
	}
	c := NovoColetor(b, f, func(context.Context) ([]AE, error) { return aes, nil }, 0, t.Logf)
	c.agora = func() time.Time { return agora }

	r, err := c.Consultar(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if r.AEs != 3 || r.Erros != 1 {
		t.Errorf("resumo: %+v", r)
	}
	ls, err := b.UltimasLeituras(ctx, []string{"100", "200", "300", "400"})
	if err != nil {
		t.Fatal(err)
	}
	l := ls["100"]
	// Trilha da AE 100 (o ponto da 999 fica de fora) + a posição da frota.
	if math.Abs(l.KmCalculado-3.336) > 0.01 || l.KmOpenTech == nil || *l.KmOpenTech != 2.5 || l.Placa != "ABC1D23" ||
		l.Referencia != "Itu/SP" || *l.Lat != -23.03 || l.Erro != "" {
		t.Errorf("leitura da AE 100: %+v", l)
	}
	// Última posição: a do método, ou a da frota; na 1ª leitura não há com
	// o que comparar.
	if l.UltimaEm == nil || !l.UltimaEm.Equal(pos(50, 0, 0).Em) || *l.UltimaLat != -23.03 || l.UltimaParada {
		t.Errorf("última posição da AE 100 (pela frota): %+v", l)
	}
	if l4 := ls["400"]; l4.UltimaEm == nil || !l4.UltimaEm.Equal(pos(45, 0, 0).Em) || *l4.UltimaLng != -45 || l4.UltimaParada || l4.Erro != "" {
		t.Errorf("última posição da AE 400: %+v", l4)
	}
	if ls["200"].Erro == "" || ls["200"].KmCalculado != 0 || ls["200"].UltimaEm != nil {
		t.Errorf("AE sem placa: %+v", ls["200"])
	}
	if _, ok := ls["300"]; ok {
		t.Error("AE entregue sem leitura anterior não é consultada")
	}
	if d := f.desde["ABC1D23"]; !d.Equal(inicio.Add(-folgaKm)) {
		t.Errorf("1ª trilha desde antes do início da viagem: %v", d)
	}

	// 2ª consulta: continua do último ponto; sem o km da OpenTech nesta,
	// a tela usa o último que veio. Entregue: última leitura e encerra.
	agora = agora.Add(40 * time.Minute)
	f.trilha["ABC1D23"] = append(f.trilha["ABC1D23"], comAE("100", pos(80, -23.04, -47)))
	f.frota = nil
	f.erroKm = errors.New("fora do ar")
	aes[0].Entregue = true
	r2, err := c.Consultar(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(r2.Paradas) != 1 || r2.Paradas[0] != "400" || !r2.Em.Equal(agora) {
		t.Errorf("resumo com as AEs paradas: %+v", r2)
	}
	if d := f.desde["ABC1D23"]; !d.Equal(pos(50, 0, 0).Em) {
		t.Errorf("2ª trilha desde o último ponto: %v", d)
	}
	ls, _ = b.UltimasLeituras(ctx, []string{"100", "400"})
	if l4 := ls["400"]; !l4.UltimaParada {
		t.Errorf("AE 400 com a Última posição no mesmo horário: %+v", l4)
	}
	if ls["100"].UltimaParada || ls["100"].UltimaEm != nil {
		t.Errorf("AE 100 sem Última posição nesta consulta não é comparada: %+v", ls["100"])
	}
	l = ls["100"]
	if math.Abs(l.KmCalculado-4.448) > 0.01 || math.Abs(l.KmTrecho-1.112) > 0.01 || l.KmOpenTech == nil || *l.KmOpenTech != 2.5 || l.Erro == "" {
		t.Errorf("2ª leitura: %+v", l)
	}
	hist, _ := b.Leituras(ctx, "100", 10)
	if len(hist) != 2 || hist[0].KmOpenTech != nil || *hist[1].KmOpenTech != 2.5 {
		t.Errorf("histórico: %+v", hist)
	}
	v, _ := b.Viagem(ctx, "100")
	if !v.Encerrada || v.Pontos != 5 || v.Desde == nil || !v.Desde.Equal(pos(0, 0, 0).Em) {
		t.Errorf("viagem: %+v", v)
	}

	// 3ª consulta: a AE encerrada não é mais lida; a posição da 400 mudou.
	agora = agora.Add(40 * time.Minute)
	f.ultima["LMN2B34"] = &opentech.Posicao{Placa: "LMN2B34", Em: pos(100, 0, 0).Em, Lat: -22.4, Lng: -45}
	if r, _ := c.Consultar(ctx); r.AEs != 2 {
		t.Errorf("AE encerrada lida de novo: %+v", r)
	}
	if ls, _ := b.UltimasLeituras(ctx, []string{"400"}); ls["400"].UltimaParada || !ls["400"].UltimaEm.Equal(pos(100, 0, 0).Em) {
		t.Errorf("AE 400 com a posição atualizada: %+v", ls["400"])
	}
	if ult, _ := b.UltimaConsulta(ctx); !ult.Equal(agora) {
		t.Errorf("última consulta: %v", ult)
	}

	// Backup consistente.
	dest := filepath.Join(t.TempDir(), "copia.db")
	if err := b.Backup(ctx, dest); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(dest); err != nil || st.Size() == 0 {
		t.Errorf("backup: %v", err)
	}
}

// Só as AEs em andamento na OpenTech são lidas. A do painel fora da lista
// é conferida uma vez: concluída ou cancelada fica gravada e não é mais
// lida (nem conferida); nova espera a próxima consulta. Sem a lista, todas
// são lidas.
func TestColetorEmAndamento(t *testing.T) {
	ctx := context.Background()
	b := abrir(t)
	agora := time.Date(2026, 10, 30, 9, 0, 0, 0, domain.Loc)
	fim := agora.Add(-20 * time.Hour)
	f := &fonteFalsa{
		desde:     map[string]time.Time{},
		andamento: map[string]bool{"100": true, "999": true},
		situacoes: situacoesFalsas{
			"200": {Codigo: opentech.AEEncerrada, Descricao: "CONCLUÍDA", Fim: &fim},
			"300": {Codigo: opentech.AECancelada, Descricao: "CANCELADA"},
			"400": {Codigo: opentech.AENova, Descricao: "NOVA"},
			// 500: sem situação (erro da OpenTech): é lida.
		},
	}
	var aes []AE
	for _, n := range []string{"100", "200", "300", "400", "500"} {
		aes = append(aes, AE{Numero: n, Placa: "ABC" + n[:1] + "D23", Inicio: agora.Add(-time.Hour)})
	}
	c := NovoColetor(b, f, func(context.Context) ([]AE, error) { return aes, nil }, 0, t.Logf)
	c.agora = func() time.Time { return agora }
	consultar := func() *Resumo {
		t.Helper()
		f.conferidas, f.trilhas = nil, nil
		r, err := c.Consultar(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	if r := consultar(); r.AEs != 2 || strings.Join(f.trilhas, ",") != "100,500" || strings.Join(f.conferidas, ",") != "200,300,400,500" {
		t.Errorf("1ª consulta: %d AEs lidas (%v), conferidas %v", r.AEs, f.trilhas, f.conferidas)
	}
	ss, err := b.Situacoes(ctx, []string{"100", "200", "300", "400", "500"})
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != 2 || !ss["200"].Concluida() || ss["200"].Fim == nil || !ss["200"].Fim.Equal(fim) || !ss["300"].Cancelada() || ss["300"].Fim != nil {
		t.Errorf("situações gravadas: %+v", ss)
	}
	// 2ª: a concluída e a cancelada nem são conferidas; a nova é de novo.
	agora = agora.Add(40 * time.Minute)
	if consultar(); strings.Join(f.conferidas, ",") != "400,500" || strings.Join(f.trilhas, ",") != "100,500" {
		t.Errorf("2ª consulta: conferidas %v, lidas %v", f.conferidas, f.trilhas)
	}
	// 3ª: a 200 voltou a andar na OpenTech (lida, situação apagada) e a
	// lista falha (todas lidas, sem conferir).
	agora = agora.Add(40 * time.Minute)
	f.andamento["200"] = true
	if consultar(); !strings.Contains(strings.Join(f.trilhas, ","), "200") {
		t.Errorf("AE de volta ao andamento não lida: %v", f.trilhas)
	}
	if ss, _ := b.Situacoes(ctx, []string{"200"}); len(ss) != 0 {
		t.Errorf("situação da AE de volta ao andamento: %+v", ss)
	}
	agora = agora.Add(40 * time.Minute)
	f.andamento = nil
	if r := consultar(); r.AEs != 5 || len(f.conferidas) != 0 {
		t.Errorf("sem a lista: %d AEs lidas, conferidas %v", r.AEs, f.conferidas)
	}
}

// A cidade de referência da última posição: a do último texto gravado;
// texto sem cidade (o nome do cliente) vai inteiro.
func TestUltimasPosicoesCidade(t *testing.T) {
	ctx := context.Background()
	b := abrir(t)
	em := time.Date(2026, 10, 30, 12, 3, 0, 0, domain.Loc)
	lat, lng := -21.7468, -48.135
	for i, ref := range []string{"4882 - AMERICO BRASILIENSE/SP À UMA DISTÂNCIA DE 4,455 KM (SO)", "  MINERVA   S.A ", ""} {
		id, err := b.IniciarConsulta(ctx, em.Add(time.Duration(i)*40*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		for _, ae := range []string{"100", "200"} {
			l := Leitura{AE: ae, LidaEm: em, UltimaEm: &em, UltimaLat: &lat, UltimaLng: &lng}
			if ae == "200" || i == 0 { // a AE 100 só tem o texto da 1ª consulta
				l.Referencia = ref
			}
			if _, err := b.Gravar(ctx, id, l, Viagem{AE: ae}); err != nil {
				t.Fatal(err)
			}
		}
	}
	ps, err := b.UltimasPosicoes(ctx, []string{"100", "200", "300"})
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 2 || ps["100"].Cidade != "AMERICO BRASILIENSE/SP" || ps["200"].Cidade != "MINERVA S.A" || ps["200"].Lat != lat {
		t.Errorf("posições: %+v", ps)
	}
}

// Horários das consultas: das 05:00 às 19:00 (Brasília), de 40 em 40
// minutos (05:00, 05:40... 18:20, 19:00).
func TestProximaConsulta(t *testing.T) {
	c := NovoColetor(nil, nil, nil, 0, t.Logf)
	h := func(dia, hora, min, seg int) time.Time {
		return time.Date(2026, 10, dia, hora, min, seg, 0, domain.Loc)
	}
	casos := []struct {
		nome       string
		ult, agora time.Time
		quer       time.Time
	}{
		{"segue a grade", h(29, 9, 40, 2), h(29, 9, 41, 0), h(29, 10, 20, 0)},
		{"consulta atrasada não desloca a grade", h(29, 9, 41, 0), h(29, 9, 42, 0), h(29, 10, 20, 0)},
		{"a última do dia é às 19:00", h(29, 18, 20, 1), h(29, 18, 21, 0), h(29, 19, 0, 0)},
		{"depois das 19:00, só às 05:00", h(29, 19, 0, 1), h(29, 19, 1, 0), h(30, 5, 0, 0)},
		{"servidor parado: o horário perdido roda na hora, dentro da janela", h(29, 8, 20, 0), h(29, 10, 5, 0), h(29, 10, 5, 0)},
		{"servidor parado à noite: espera as 05:00", h(28, 18, 20, 0), h(29, 3, 0, 0), h(29, 5, 0, 0)},
		{"servidor parado, volta 19:00:30: fora da janela", h(29, 17, 40, 0), h(29, 19, 0, 30), h(30, 5, 0, 0)},
		{"primeira vez, dentro da janela: na hora", time.Time{}, h(29, 12, 0, 0), h(29, 12, 0, 0)},
		{"primeira vez, de madrugada: às 05:00", time.Time{}, h(29, 4, 59, 0), h(29, 5, 0, 0)},
		{"às 05:00 em ponto", time.Time{}, h(29, 5, 0, 0), h(29, 5, 0, 0)},
	}
	for _, cs := range casos {
		if got := c.Proxima(cs.ult, cs.agora); !got.Equal(cs.quer) {
			t.Errorf("%s: %v, quer %v", cs.nome, got, cs.quer)
		}
	}
	// 22 consultas por dia: 05:00 + 21 × 40 min = 19:00.
	n, ult := 0, h(29, 0, 0, 0)
	for {
		p := c.Proxima(ult, ult)
		if p.Day() != 29 {
			break
		}
		n, ult = n+1, p
	}
	if n != 22 || !ult.Equal(h(29, 19, 0, 0)) {
		t.Errorf("consultas no dia: %d, a última às %v", n, ult)
	}

	if j, err := ParseJanela("06:30", "18:00"); err != nil || j.Inicio != 6*time.Hour+30*time.Minute || j.Fim != 18*time.Hour || j.String() != "06:30 às 18:00" {
		t.Errorf("janela: %+v %v", j, err)
	}
	if _, err := ParseJanela("19:00", "05:00"); err == nil {
		t.Error("janela invertida aceita")
	}
	if _, err := ParseJanela("5h", "19:00"); err == nil {
		t.Error("horário inválido aceito")
	}
}

// A sincronização do painel roda no começo da consulta, antes de ler as AEs
// (a AE que ela trouxe já é lida); o texto vai no resumo; erro vira aviso e
// as posições são lidas mesmo assim.
func TestColetorAntesDeLer(t *testing.T) {
	ctx := context.Background()
	b := abrir(t)
	f := &fonteFalsa{desde: map[string]time.Time{}, andamento: map[string]bool{"100": true}}
	var aes []AE
	c := NovoColetor(b, f, func(context.Context) ([]AE, error) { return aes, nil }, 0, t.Logf)
	c.AntesDeLer(func(context.Context) (string, error) {
		aes = []AE{{Numero: "100", Placa: "ABC1D23", Inicio: domain.Now().Add(-time.Hour)}}
		return "Painel: 1 nota(s) nova(s), 0 atualizada(s).", nil
	})
	r, err := c.Consultar(ctx)
	if err != nil || r.AEs != 1 || r.Painel != "Painel: 1 nota(s) nova(s), 0 atualizada(s)." {
		t.Fatalf("consulta: %+v %v", r, err)
	}
	c.AntesDeLer(func(context.Context) (string, error) { return "", errors.New("relação de AEs: fora do ar") })
	r, err = c.Consultar(ctx)
	if err != nil || r.AEs != 1 || !strings.Contains(r.Painel, "falhou (relação de AEs: fora do ar)") {
		t.Errorf("sincronização com erro: %+v %v", r, err)
	}
}

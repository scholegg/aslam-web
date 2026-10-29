package rastreio

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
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

func TestSomarFiltros(t *testing.T) {
	// 0,01 grau de latitude ≈ 1,112 km.
	ps := []opentech.Posicao{
		pos(0, -23.00, -47),
		pos(1, -23.0001, -47), // 11 m: oscilação
		pos(5, -23.01, -47),   // 1,112 km
		pos(5, -23.02, -47),   // mesmo horário: repetido
		pos(6, -25.00, -47),   // 220 km em 1 min: salto impossível
		pos(10, -23.02, -47),  // 1,112 km a partir do último aceito
		pos(3, -23.03, -47),   // anterior ao último: fora
	}
	km, ult, n := Somar(nil, ps)
	if math.Abs(km-2.224) > 0.01 || n != 3 || ult.Lat != -23.02 || !ult.Em.Equal(ps[5].Em) {
		t.Errorf("km=%.3f n=%d ult=%+v", km, n, ult)
	}
	// Continua do último ponto da consulta anterior.
	km2, ult2, _ := Somar(ult, []opentech.Posicao{pos(20, -23.03, -47)})
	if math.Abs(km2-1.112) > 0.01 || ult2.Lat != -23.03 {
		t.Errorf("continuação: %.3f %+v", km2, ult2)
	}
	// Último ponto errado: dois pontos seguidos coerentes recomeçam o cálculo
	// sem somar o salto.
	ruim := &Ponto{Lat: -10, Lng: -47, Em: pos(0, 0, 0).Em}
	km3, ult3, _ := Somar(ruim, []opentech.Posicao{pos(10, -23.00, -47), pos(20, -23.01, -47), pos(30, -23.02, -47)})
	if math.Abs(km3-2.224) > 0.01 || ult3.Lat != -23.02 {
		t.Errorf("recomeço: %.3f %+v", km3, ult3)
	}
}

type fonteFalsa struct {
	frota  []opentech.Posicao
	trilha map[string][]opentech.Posicao // placa → pontos
	km     map[string]map[string]float64 // placa → AE → km
	erroKm error
	desde  map[string]time.Time
}

func (f *fonteFalsa) PosicaoFrota(context.Context) ([]opentech.Posicao, error) { return f.frota, nil }

func (f *fonteFalsa) Trilha(_ context.Context, placa string, desde time.Time) ([]opentech.Posicao, error) {
	f.desde[placa] = desde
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
	}
	aes := []AE{
		{Numero: "100", Placa: "ABC-1D23", Inicio: inicio},
		{Numero: "200", Placa: "", Inicio: inicio},                        // sem placa e fora da frota
		{Numero: "300", Placa: "QQQ1A11", Inicio: inicio, Entregue: true}, // entregue antes da 1ª leitura
	}
	c := NovoColetor(b, f, func(context.Context) ([]AE, error) { return aes, nil }, 0, t.Logf)
	c.agora = func() time.Time { return agora }

	r, err := c.Consultar(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if r.AEs != 2 || r.Erros != 1 {
		t.Errorf("resumo: %+v", r)
	}
	ls, err := b.UltimasLeituras(ctx, []string{"100", "200", "300"})
	if err != nil {
		t.Fatal(err)
	}
	l := ls["100"]
	// Trilha da AE 100 (o ponto da 999 fica de fora) + a posição da frota.
	if math.Abs(l.KmCalculado-3.336) > 0.01 || l.KmOpenTech == nil || *l.KmOpenTech != 2.5 || l.Placa != "ABC1D23" ||
		l.Referencia != "Itu/SP" || *l.Lat != -23.03 || l.Erro != "" {
		t.Errorf("leitura da AE 100: %+v", l)
	}
	if ls["200"].Erro == "" || ls["200"].KmCalculado != 0 {
		t.Errorf("AE sem placa: %+v", ls["200"])
	}
	if _, ok := ls["300"]; ok {
		t.Error("AE entregue sem leitura anterior não é consultada")
	}
	if d := f.desde["ABC1D23"]; !d.Equal(inicio) {
		t.Errorf("1ª trilha desde o início da viagem: %v", d)
	}

	// 2ª consulta: continua do último ponto; sem o km da OpenTech nesta,
	// a tela usa o último que veio. Entregue: última leitura e encerra.
	agora = agora.Add(40 * time.Minute)
	f.trilha["ABC1D23"] = append(f.trilha["ABC1D23"], comAE("100", pos(80, -23.04, -47)))
	f.frota = nil
	f.erroKm = errors.New("fora do ar")
	aes[0].Entregue = true
	if _, err := c.Consultar(ctx); err != nil {
		t.Fatal(err)
	}
	if d := f.desde["ABC1D23"]; !d.Equal(pos(50, 0, 0).Em) {
		t.Errorf("2ª trilha desde o último ponto: %v", d)
	}
	ls, _ = b.UltimasLeituras(ctx, []string{"100"})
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

	// 3ª consulta: a AE encerrada não é mais lida.
	agora = agora.Add(40 * time.Minute)
	if r, _ := c.Consultar(ctx); r.AEs != 1 {
		t.Errorf("AE encerrada lida de novo: %+v", r)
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

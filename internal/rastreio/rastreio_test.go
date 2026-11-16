package rastreio

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"aslam/internal/domain"
	"aslam/internal/opentech"
)

func pos(min int, lat, lng float64) opentech.Posicao {
	return opentech.Posicao{Em: time.Date(2026, 10, 29, 8, 0, 0, 0, domain.Loc).Add(time.Duration(min) * time.Minute), Lat: lat, Lng: lng}
}

func TestAvancar(t *testing.T) {
	ps := []opentech.Posicao{
		pos(0, -23.00, -47),
		pos(1, -23.0001, -47),
		pos(5, -23.01, -47),
		pos(5, -23.02, -47), // mesmo horário do anterior: já lido
		pos(6, -25.00, -47),
		pos(10, -23.02, -47),
		pos(3, -23.03, -47), // anterior ao último: fora
	}
	ult, n := Avancar(nil, ps)
	if n != 5 || ult.Lat != -23.02 || !ult.Em.Equal(ps[5].Em) {
		t.Errorf("n=%d ult=%+v", n, ult)
	}
	// Continua do último ponto da consulta anterior.
	ult2, n2 := Avancar(ult, []opentech.Posicao{pos(10, -23.5, -47), pos(20, -23.03, -47)})
	if n2 != 1 || ult2.Lat != -23.03 {
		t.Errorf("continuação: %d %+v", n2, ult2)
	}
}

// Km restante: o da nota com distância a percorrer de previsão mais cedo.
func TestProximaEntrega(t *testing.T) {
	d := func(dia int) *time.Time { x := time.Date(2026, 10, dia, 8, 0, 0, 0, domain.Loc); return &x }
	km := ProximaEntrega([]opentech.Restante{
		{AE: "100", Documento: "A", Km: 0, Prevista: d(1)}, // já no cliente
		{AE: "100", Documento: "B", Km: 820, Prevista: d(4)},
		{AE: "100", Documento: "C", Km: 310.5, Prevista: d(2)},
		{AE: "200", Documento: "D", Km: 90},
		{AE: "200", Documento: "E", Km: 400, Prevista: d(3)},
		{AE: "300", Documento: "F", Km: 0, Prevista: d(3)},
	})
	if len(km) != 3 || km["100"] != 310.5 || km["200"] != 400 || km["300"] != 0 {
		t.Errorf("km restante: %v", km)
	}
}

type fonteFalsa struct {
	trilha     map[string][]opentech.Posicao // placa → pontos
	km         map[string]map[string]float64 // placa → AE → km
	erroKm     error
	desde      map[string]time.Time
	ultima     map[string]*opentech.Posicao // placa → última posição
	andamento  map[string]bool              // AEs em andamento (nil: a lista falha)
	situacoes  situacoesFalsas              // sgrRetornaAEV3
	conferidas []string                     // AEs conferidas no sgrRetornaAEV3
	trilhas    []string                     // AEs com a trilha pedida
	restantes  []opentech.Restante
	kmPedidos  []string // placas no sgrRetornaQuilometragemVeiculo

	erroRestantes error // sgrRetornaDocumentosReferenciaTempo fora do ar
}

func kmp(v float64) *float64 { return &v }

func (f *fonteFalsa) DistanciasRestantes(context.Context) ([]opentech.Restante, error) {
	if f.erroRestantes != nil {
		return nil, f.erroRestantes
	}
	return f.restantes, nil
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
	f.kmPedidos = append(f.kmPedidos, placa)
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
			comAE("100", opentech.Posicao{Em: pos(40, 0, 0).Em, Lat: -23.02, Lng: -47, Referencia: "Itu/SP"}),
		}},
		// AE 100: o detalhe falha, o km vem do sgrRetornaQuilometragemVeiculo;
		// AE 400: o km vem do detalhe.
		km:        map[string]map[string]float64{"ABC1D23": {"100": 2.5, "999": 80}, "LMN2B34": {"400": 9999}},
		situacoes: situacoesFalsas{"400": {Codigo: opentech.AEEmAndamento, KmPercorrido: kmp(50)}, "200": {Codigo: opentech.AEEmAndamento}},
		restantes: []opentech.Restante{
			{AE: "100", Documento: "N1", Km: 120, Prevista: &agora},
			{AE: "100", Documento: "N2", Km: 480},
		},
		ultima: map[string]*opentech.Posicao{
			"ABC1D23": {Placa: "ABC1D23", Em: pos(50, 0, 0).Em, Lat: -23.03, Lng: -47},
			"LMN2B34": {Placa: "LMN2B34", Em: pos(45, 0, 0).Em, Lat: -22.5, Lng: -45},
		},
		andamento: map[string]bool{"100": true, "200": true, "400": true},
	}
	aes := []AE{
		{Numero: "100", Placa: "ABC-1D23", Inicio: inicio},
		{Numero: "200", Placa: "", Inicio: inicio},                        // sem placa no painel nem no detalhe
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
	// Trilha da AE 100 (o ponto da 999 fica de fora); 1ª leitura do dia:
	// calculado zero; restante até a próxima entrega.
	if l.KmCalculado == nil || *l.KmCalculado != 0 || l.KmPercorrido == nil || *l.KmPercorrido != 2.5 || l.KmRestante == nil || *l.KmRestante != 120 ||
		l.Placa != "ABC1D23" || l.Referencia != "Itu/SP" || *l.Lat != -23.02 || l.Erro != "" {
		t.Errorf("leitura da AE 100: %+v", l)
	}
	// Última posição: a do método; na 1ª leitura não há com o que comparar.
	if l.UltimaEm == nil || !l.UltimaEm.Equal(pos(50, 0, 0).Em) || *l.UltimaLat != -23.03 || l.UltimaParada {
		t.Errorf("última posição da AE 100: %+v", l)
	}
	if l4 := ls["400"]; l4.UltimaEm == nil || !l4.UltimaEm.Equal(pos(45, 0, 0).Em) || *l4.UltimaLng != -45 || l4.UltimaParada || l4.Erro != "" || l4.KmRestante != nil ||
		*l4.KmPercorrido != 50 || strings.Contains(strings.Join(f.kmPedidos, ","), "LMN2B34") {
		t.Errorf("última posição da AE 400: %+v", l4)
	}
	if ls["200"].Erro == "" || ls["200"].KmCalculado != nil || ls["200"].KmPercorrido != nil || ls["200"].UltimaEm != nil {
		t.Errorf("AE sem placa: %+v", ls["200"])
	}
	if _, ok := ls["300"]; ok {
		t.Error("AE entregue sem leitura anterior não é consultada")
	}
	if d := f.desde["ABC1D23"]; !d.Equal(inicio.Add(-folgaKm)) {
		t.Errorf("1ª trilha desde antes do início da viagem: %v", d)
	}

	// 2ª consulta: continua do último ponto; sem o km da OpenTech nesta,
	// a tela usa o último que veio (o percorrido e o calculado do dia).
	// Entregue e fora das em andamento na OpenTech: última leitura e encerra.
	delete(f.andamento, "100")
	agora = agora.Add(40 * time.Minute)
	f.trilha["ABC1D23"] = append(f.trilha["ABC1D23"], comAE("100", pos(80, -23.04, -47)))
	delete(f.ultima, "ABC1D23")
	f.erroKm = errors.New("fora do ar")
	aes[0].Entregue = true
	r2, err := c.Consultar(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(r2.Paradas) != 1 || r2.Paradas[0] != "400" || !r2.Em.Equal(agora) {
		t.Errorf("resumo com as AEs paradas: %+v", r2)
	}
	if d := f.desde["ABC1D23"]; !d.Equal(pos(40, 0, 0).Em) {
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
	if l.KmCalculado == nil || *l.KmCalculado != 0 || l.KmPercorrido == nil || *l.KmPercorrido != 2.5 || l.Erro == "" {
		t.Errorf("2ª leitura: %+v", l)
	}
	hist, _ := b.Leituras(ctx, "100", 10)
	if len(hist) != 2 || hist[0].KmPercorrido != nil || hist[0].KmCalculado != nil || *hist[1].KmPercorrido != 2.5 {
		t.Errorf("histórico: %+v", hist)
	}
	v, _ := b.Viagem(ctx, "100")
	if !v.Encerrada || v.Pontos != 4 || v.Desde == nil || !v.Desde.Equal(pos(0, 0, 0).Em) {
		t.Errorf("viagem: %+v", v)
	}

	// 3ª consulta: a AE encerrada não é mais lida; a posição da 400 mudou
	// e o calculado é o percorrido desde a 1ª leitura do dia (50 → 80).
	agora = agora.Add(40 * time.Minute)
	f.erroKm = nil
	f.situacoes["400"].KmPercorrido = kmp(80)
	f.ultima["LMN2B34"] = &opentech.Posicao{Placa: "LMN2B34", Em: pos(100, 0, 0).Em, Lat: -22.4, Lng: -45}
	if r, _ := c.Consultar(ctx); r.AEs != 2 {
		t.Errorf("AE encerrada lida de novo: %+v", r)
	}
	if ls, _ := b.UltimasLeituras(ctx, []string{"400"}); ls["400"].UltimaParada || !ls["400"].UltimaEm.Equal(pos(100, 0, 0).Em) ||
		ls["400"].KmCalculado == nil || *ls["400"].KmCalculado != 30 || *ls["400"].KmPercorrido != 80 {
		t.Errorf("AE 400 com a posição atualizada: %+v", ls["400"])
	}
	if ult, _ := b.UltimaConsulta(ctx); !ult.Equal(agora) {
		t.Errorf("última consulta: %v", ult)
	}
	// No dia seguinte o calculado zera: conta da 1ª leitura do dia.
	agora = agora.Add(24 * time.Hour)
	f.situacoes["400"].KmPercorrido = kmp(95)
	c.Consultar(ctx)
	f.situacoes["400"].KmPercorrido = kmp(140)
	agora = agora.Add(40 * time.Minute)
	c.Consultar(ctx)
	if h, _ := b.Leituras(ctx, "400", 2); len(h) != 2 || *h[1].KmCalculado != 0 || *h[0].KmCalculado != 45 {
		t.Errorf("calculado do dia seguinte: %+v", h)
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

// A AE entregue no painel continua sendo lida enquanto a viagem está em
// andamento na OpenTech (o caminhão fica no mapa até ela ser concluída): a
// entregue antes da 1ª leitura e a que já tinha sido encerrada voltam a ser
// lidas, sem contar como parada. Fora da lista, a concluída fica gravada e
// não é mais lida.
func TestColetorEntregueEmAndamento(t *testing.T) {
	ctx := context.Background()
	b := abrir(t)
	agora := time.Date(2026, 11, 12, 9, 0, 0, 0, domain.Loc)
	inicio := agora.Add(-48 * time.Hour)
	pos := func(min int, lat float64) *opentech.Posicao {
		return &opentech.Posicao{Placa: "ABC1D23", Em: inicio.Add(time.Duration(min) * time.Minute), Lat: lat, Lng: -47}
	}
	f := &fonteFalsa{
		desde:     map[string]time.Time{},
		andamento: map[string]bool{"100": true},
		situacoes: situacoesFalsas{"100": {Codigo: opentech.AEEmAndamento}},
		ultima:    map[string]*opentech.Posicao{"ABC1D23": pos(10, -23)},
	}
	aes := []AE{{Numero: "100", Placa: "ABC1D23", Inicio: inicio, Entregue: true}}
	c := NovoColetor(b, f, func(context.Context) ([]AE, error) { return aes, nil }, 0, t.Logf)
	c.agora = func() time.Time { return agora }

	// Entregue antes da 1ª leitura, em andamento: é lida e não encerra.
	if r, err := c.Consultar(ctx); err != nil || r.AEs != 1 {
		t.Fatalf("entregue em andamento não lida: %+v %v", r, err)
	}
	if v, _ := b.Viagem(ctx, "100"); v == nil || v.Encerrada {
		t.Fatalf("entregue em andamento encerrada: %+v", v)
	}
	// A posição não mudou: a entregue não entra nas AEs paradas.
	agora = agora.Add(40 * time.Minute)
	if r, _ := c.Consultar(ctx); r.AEs != 1 || len(r.Paradas) != 0 {
		t.Errorf("entregue em andamento: %+v", r)
	}
	// A posição segue atualizada.
	agora = agora.Add(40 * time.Minute)
	f.ultima["ABC1D23"] = pos(90, -22.5)
	c.Consultar(ctx)
	if ps, _ := b.UltimasPosicoes(ctx, []string{"100"}); ps["100"].Lat != -22.5 {
		t.Errorf("posição da entregue em andamento: %+v", ps["100"])
	}
	// Concluída na OpenTech: fica gravada e não é mais lida.
	agora = agora.Add(40 * time.Minute)
	delete(f.andamento, "100")
	fim := agora.Add(-10 * time.Minute)
	f.situacoes["100"] = &opentech.SituacaoAE{Codigo: opentech.AEEncerrada, Descricao: "CONCLUÍDA", Fim: &fim}
	if r, _ := c.Consultar(ctx); r.AEs != 0 {
		t.Errorf("concluída lida: %+v", r)
	}
	if ss, _ := b.Situacoes(ctx, []string{"100"}); !ss["100"].Concluida() {
		t.Errorf("situação da concluída: %+v", ss)
	}
	// Reaberta na OpenTech (de volta à lista): a encerrada volta a ser lida.
	if _, err := b.w.ExecContext(ctx, "UPDATE viagens SET encerrada_em = '2026-11-12T10:00:00-04:00' WHERE ae = '100'"); err != nil {
		t.Fatal(err)
	}
	agora = agora.Add(40 * time.Minute)
	f.andamento["100"] = true
	if r, _ := c.Consultar(ctx); r.AEs != 1 {
		t.Errorf("entregue de volta ao andamento: %+v", r)
	}
	if v, _ := b.Viagem(ctx, "100"); v.Encerrada {
		t.Errorf("de volta ao andamento, ainda encerrada: %+v", v)
	}
	if ss, _ := b.Situacoes(ctx, []string{"100"}); len(ss) != 0 {
		t.Errorf("situação não apagada: %+v", ss)
	}
}

// Só as AEs em andamento na OpenTech são lidas. A do painel fora da lista
// é conferida no detalhe: concluída ou cancelada fica gravada e não é mais
// lida (nem conferida); nova espera a próxima consulta. Sem a lista, todas
// são lidas. O detalhe (sgrRetornaAEV3) é pedido uma vez por AE em cada
// consulta: o da conferência serve à leitura. A lista das em andamento fica
// gravada (o mapa mantém a entregue do mês anterior ainda em andamento); sem
// ela, fica a da consulta anterior.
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

	if r := consultar(); r.AEs != 2 || strings.Join(f.trilhas, ",") != "100,500" || strings.Join(f.conferidas, ",") != "100,200,300,400,500" {
		t.Errorf("1ª consulta: %d AEs lidas (%v), conferidas %v", r.AEs, f.trilhas, f.conferidas)
	}
	ss, err := b.Situacoes(ctx, []string{"100", "200", "300", "400", "500"})
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != 2 || !ss["200"].Concluida() || ss["200"].Fim == nil || !ss["200"].Fim.Equal(fim) || !ss["300"].Cancelada() || ss["300"].Fim != nil {
		t.Errorf("situações gravadas: %+v", ss)
	}
	emAndamento := func() string {
		t.Helper()
		m, err := b.EmAndamento(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var aes []string
		for ae := range m {
			aes = append(aes, ae)
		}
		sort.Strings(aes)
		return strings.Join(aes, ",")
	}
	if got := emAndamento(); got != "100,999" {
		t.Errorf("em andamento gravadas: %s", got)
	}
	// 2ª: a concluída e a cancelada nem são conferidas; a nova é de novo.
	agora = agora.Add(40 * time.Minute)
	if consultar(); strings.Join(f.conferidas, ",") != "100,400,500" || strings.Join(f.trilhas, ",") != "100,500" {
		t.Errorf("2ª consulta: conferidas %v, lidas %v", f.conferidas, f.trilhas)
	}
	// 3ª: a 200 voltou a andar na OpenTech (lida, situação apagada) e a
	// lista falha (todas lidas, cada uma com o seu detalhe).
	agora = agora.Add(40 * time.Minute)
	f.andamento["200"] = true
	if consultar(); !strings.Contains(strings.Join(f.trilhas, ","), "200") {
		t.Errorf("AE de volta ao andamento não lida: %v", f.trilhas)
	}
	if ss, _ := b.Situacoes(ctx, []string{"200"}); len(ss) != 0 {
		t.Errorf("situação da AE de volta ao andamento: %+v", ss)
	}
	if got := emAndamento(); got != "100,200,999" {
		t.Errorf("em andamento depois da 3ª consulta: %s", got)
	}
	agora = agora.Add(40 * time.Minute)
	f.andamento = nil
	if r := consultar(); r.AEs != 5 || strings.Join(f.conferidas, ",") != "100,200,300,400,500" {
		t.Errorf("sem a lista: %d AEs lidas, conferidas %v", r.AEs, f.conferidas)
	}
	if got := emAndamento(); got != "100,200,999" {
		t.Errorf("sem a lista, a anterior se perdeu: %s", got)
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
		{"a última da janela é às 19:00", h(29, 18, 20, 1), h(29, 18, 21, 0), h(29, 19, 0, 0)},
		{"depois das 19:00, a extra das 23:00", h(29, 19, 0, 1), h(29, 19, 1, 0), h(29, 23, 0, 0)},
		{"depois das 23:00, só às 05:00", h(29, 23, 0, 30), h(29, 23, 1, 0), h(30, 5, 0, 0)},
		{"servidor parado às 23:00, volta 23:20: a extra roda na hora", h(29, 19, 0, 10), h(29, 23, 20, 0), h(29, 23, 20, 0)},
		{"servidor parado às 23:00, volta depois de um intervalo: só às 05:00", h(29, 19, 0, 10), h(29, 23, 50, 0), h(30, 5, 0, 0)},
		{"servidor parado: o horário perdido roda na hora, dentro da janela", h(29, 8, 20, 0), h(29, 10, 5, 0), h(29, 10, 5, 0)},
		{"servidor parado à noite: espera as 05:00", h(28, 18, 20, 0), h(29, 3, 0, 0), h(29, 5, 0, 0)},
		{"servidor parado, volta 19:00:30: fora da janela, a extra das 23:00", h(29, 17, 40, 0), h(29, 19, 0, 30), h(29, 23, 0, 0)},
		{"primeira vez, dentro da janela: na hora", time.Time{}, h(29, 12, 0, 0), h(29, 12, 0, 0)},
		{"primeira vez, de madrugada: às 05:00", time.Time{}, h(29, 4, 59, 0), h(29, 5, 0, 0)},
		{"às 05:00 em ponto", time.Time{}, h(29, 5, 0, 0), h(29, 5, 0, 0)},
	}
	for _, cs := range casos {
		if got := c.Proxima(cs.ult, cs.agora); !got.Equal(cs.quer) {
			t.Errorf("%s: %v, quer %v", cs.nome, got, cs.quer)
		}
	}
	// 23 consultas por dia: 05:00 + 21 × 40 min = 19:00, e a das 23:00.
	n, ult := 0, h(29, 0, 0, 0)
	for {
		p := c.Proxima(ult, ult)
		if p.Day() != 29 {
			break
		}
		n, ult = n+1, p
	}
	if n != 23 || !ult.Equal(h(29, 23, 0, 0)) {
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
	// Sem horário extra, depois das 19:00 só às 05:00.
	sem := NovoColetor(nil, nil, nil, 0, t.Logf).ComExtras(nil)
	if got := sem.Proxima(h(29, 19, 0, 1), h(29, 19, 1, 0)); !got.Equal(h(30, 5, 0, 0)) {
		t.Errorf("sem extra: %v", got)
	}
	if xs, err := ParseExtras(" 12:30, 23:00 "); err != nil || len(xs) != 2 || xs[0] != 12*time.Hour+30*time.Minute || TextoExtras(xs) != "12:30 e 23:00" {
		t.Errorf("extras: %v %v", xs, err)
	}
	if xs, err := ParseExtras(""); err != nil || xs != nil || TextoExtras(xs) != "" {
		t.Errorf("sem extras: %v %v", xs, err)
	}
	if _, err := ParseExtras("23h"); err == nil {
		t.Error("horário extra inválido aceito")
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
	if p, err := b.UltimoPainel(ctx); err != nil || p != nil {
		t.Fatalf("painel antes de consultar: %+v %v", p, err)
	}
	c.AntesDeLer(func(context.Context) (ResumoPainel, error) {
		aes = []AE{{Numero: "100", Placa: "ABC1D23", Inicio: domain.Now().Add(-time.Hour)}}
		return ResumoPainel{Texto: "Painel: 1 nota(s) nova(s), 3 atualizada(s).", Novas: 1, Alteradas: 3}, nil
	})
	r, err := c.Consultar(ctx)
	if err != nil || r.AEs != 1 || r.Painel != "Painel: 1 nota(s) nova(s), 3 atualizada(s)." {
		t.Fatalf("consulta: %+v %v", r, err)
	}
	// O resultado fica gravado na consulta (o botão de notificação do painel).
	if p, err := b.UltimoPainel(ctx); err != nil || p == nil || p.ID != r.Consulta || p.Novas != 1 || p.Alteradas != 3 || p.Erro != "" || p.Em.IsZero() {
		t.Errorf("painel da consulta: %+v %v", p, err)
	}
	c.AntesDeLer(func(context.Context) (ResumoPainel, error) {
		return ResumoPainel{}, errors.New("relação de AEs: fora do ar")
	})
	r, err = c.Consultar(ctx)
	if err != nil || r.AEs != 1 || !strings.Contains(r.Painel, "falhou (relação de AEs: fora do ar)") {
		t.Errorf("sincronização com erro: %+v %v", r, err)
	}
	if p, _ := b.UltimoPainel(ctx); p == nil || p.ID != r.Consulta || p.Erro != "relação de AEs: fora do ar" || p.Novas != 0 {
		t.Errorf("painel da consulta com erro: %+v", p)
	}
	// Consulta sem a sincronização (CLI antiga, testes): não conta.
	c.AntesDeLer(nil)
	if r2, _ := c.Consultar(ctx); r2 != nil {
		if p, _ := b.UltimoPainel(ctx); p == nil || p.ID != r.Consulta {
			t.Errorf("consulta sem sincronização virou a última do painel: %+v", p)
		}
	}
}

// Migração 006: o km da OpenTech vira km percorrido; o calculado das
// leituras já gravadas é refeito pela regra nova (desde a 1ª do dia); o
// trecho sai e o restante fica vazio.
func TestMigracaoKm(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rastreio.db")
	db, err := sql.Open("sqlite", dsn(path, true))
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"001_inicial.sql", "002_ultima_posicao.sql", "003_relatorio_km.sql", "004_recalcular_trilha.sql", "005_situacoes.sql"} {
		corpo, _ := migracoesFS.ReadFile("migracoes/" + n)
		if _, err := db.Exec(string(corpo)); err != nil {
			t.Fatal(n, err)
		}
	}
	for _, q := range []string{
		"PRAGMA user_version = 5",
		"INSERT INTO consultas (id, iniciada_em) VALUES (1, '2026-10-29T08:00:00'), (2, '2026-10-29T08:40:00'), (3, '2026-10-30T05:00:00')",
		`INSERT INTO leituras (consulta_id, ae, km_opentech, km_calculado, km_trecho, lida_em) VALUES
			(1, '100', 500, 900, 10, '2026-10-29T08:00:00'), (2, '100', 560.5, 950, 50, '2026-10-29T08:40:00'),
			(3, '100', 700, 1100, 150, '2026-10-30T05:00:00'), (3, '200', NULL, 30, 30, '2026-10-30T05:00:00')`,
		"INSERT INTO viagens (ae, km_calculado, criada_em, alterada_em) VALUES ('100', 1100, '', '')",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	db.Close()
	b, err := Abrir(path)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Fechar()
	h, err := b.Leituras(context.Background(), "100", 10)
	if err != nil || len(h) != 3 || *h[2].KmCalculado != 0 || *h[1].KmCalculado != 60.5 || *h[0].KmCalculado != 0 || *h[0].KmPercorrido != 700 || h[0].KmRestante != nil {
		t.Errorf("leituras migradas: %+v %v", h, err)
	}
	if h, _ := b.Leituras(context.Background(), "200", 1); len(h) != 1 || h[0].KmCalculado != nil {
		t.Errorf("leitura sem km: %+v", h)
	}
	if v, err := b.Viagem(context.Background(), "100"); err != nil || v == nil {
		t.Errorf("viagem migrada: %+v %v", v, err)
	}
}

// Pausa: pausada, o horário passa e a consulta fica pendente; a consulta em
// andamento é interrompida (e fica pendente); ao retomar, a pendente roda na
// hora, sem esperar o próximo horário.
func TestPausa(t *testing.T) {
	ctx := context.Background()
	b := abrir(t)
	f := &fonteFalsa{desde: map[string]time.Time{}, andamento: map[string]bool{}}
	c := NovoColetor(b, f, func(context.Context) ([]AE, error) { return nil, nil }, 0, t.Logf)

	if p, err := c.Pausa(ctx); err != nil || p.Pausada || p.Pendente {
		t.Fatalf("pausa inicial: %+v %v", p, err)
	}
	// Consulta rodando: a pausa a interrompe.
	cctx, ok := c.iniciarConsulta(ctx)
	if !ok {
		t.Fatal("consulta não começou sem pausa")
	}
	if err := c.Pausar(ctx, "Adm"); err != nil {
		t.Fatal(err)
	}
	c.terminarConsulta()
	p, _ := c.Pausa(ctx)
	if cctx.Err() == nil || !p.Pausada || !p.Pendente || p.Por != "Adm" || p.Desde.IsZero() {
		t.Errorf("pausa com consulta rodando: %+v (interrompida? %v)", p, cctx.Err() != nil)
	}
	// Pausada, o horário da grade não roda.
	if _, ok := c.iniciarConsulta(ctx); ok {
		t.Error("consulta rodou pausada")
	}

	// O agendador: retomar com pendente roda na hora (sem esperar o horário).
	feitas := make(chan Resumo, 2)
	c.AoTerminar(func(r Resumo) { feitas <- r })
	c.ComJanela(Janela{Inicio: 0, Fim: time.Minute}) // só de madrugada: o próximo horário fica longe
	c.agora = func() time.Time { return time.Date(2026, 10, 30, 12, 0, 0, 0, domain.Loc) }
	rctx, parar := context.WithCancel(ctx)
	defer parar()
	c.Iniciar(rctx)
	select {
	case <-feitas:
		t.Fatal("consultou pausada")
	case <-time.After(100 * time.Millisecond):
	}
	if pend, err := c.Retomar(ctx); err != nil || !pend {
		t.Fatalf("retomar: %v %v", pend, err)
	}
	select {
	case <-feitas:
	case <-time.After(5 * time.Second):
		t.Fatal("a consulta pendente não rodou ao retomar")
	}
	if p, _ := c.Pausa(ctx); p.Pausada || p.Pendente {
		t.Errorf("depois de retomar: %+v", p)
	}
	// Retomar sem pausa: nada.
	if pend, err := c.Retomar(ctx); err != nil || pend {
		t.Errorf("retomar de novo: %v %v", pend, err)
	}
}

// O texto da posição de cada AE como o monitoramento da OpenTech mostra
// (REFERENCIAPOSICAO, o documento com a posição mais recente) fica gravado a
// cada consulta; com erro da OpenTech, fica o anterior.
func TestColetorLocais(t *testing.T) {
	ctx := context.Background()
	b := abrir(t)
	agora := time.Date(2026, 11, 2, 9, 0, 0, 0, domain.Loc)
	velha, nova := agora.Add(-2*time.Hour), agora.Add(-10*time.Minute)
	f := &fonteFalsa{desde: map[string]time.Time{}, andamento: map[string]bool{"100": true}, restantes: []opentech.Restante{
		{AE: "100", Documento: "1", Km: 10, Referencia: "POSTO GRAAL - CAMPINAS/SP à uma distância de 1,2 km's (N)", PosicaoEm: &velha},
		{AE: "100", Documento: "2", Km: 50, Referencia: "Pátio Prodelog Transportes LTDA - JUNDIAI/SP à uma distância de 0,077 km's (L)", PosicaoEm: &nova},
		{AE: "200", Documento: "3", Km: 5},
	}}
	c := NovoColetor(b, f, func(context.Context) ([]AE, error) {
		return []AE{{Numero: "100", Placa: "ABC1D23", Inicio: agora.Add(-time.Hour)}}, nil
	}, 40*time.Minute, t.Logf)
	c.agora = func() time.Time { return agora }
	if _, err := c.Consultar(ctx); err != nil {
		t.Fatal(err)
	}
	ls, err := b.Locais(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if l := ls["100"]; len(ls) != 1 || l.Referencia != "Pátio Prodelog Transportes LTDA - JUNDIAI/SP à uma distância de 0,077 km's (L)" || l.Em == nil || !l.Em.Equal(nova) {
		t.Errorf("locais: %+v", ls)
	}
	agora = agora.Add(40 * time.Minute)
	f.erroRestantes = errors.New("OpenTech fora do ar")
	if _, err := c.Consultar(ctx); err != nil {
		t.Fatal(err)
	}
	if ls, err := b.Locais(ctx); err != nil || ls["100"].Referencia == "" {
		t.Errorf("com erro, o texto anterior se perdeu: %+v %v", ls, err)
	}
}

// Nova tentativa: a consulta que falhou roda de novo 5 minutos depois e,
// falhando outra vez, mais uma; depois, só no horário da grade. Falha é a
// consulta que não terminou, o painel não atualizado ou mais da metade das
// AEs com erro; avisos soltos não contam.
func TestNovaTentativa(t *testing.T) {
	for _, x := range []struct {
		nome string
		r    *Resumo
		err  error
		quer bool
	}{
		{"terminou bem", &Resumo{AEs: 70, Erros: 1, Painel: "Painel: 0 nota(s) nova(s), 6 atualizada(s) (5 aviso(s))."}, nil, false},
		{"não terminou", nil, errors.New("viagens do painel: banco"), true},
		{"OpenTech fora do ar", &Resumo{AEs: 126, Erros: 126}, errors.New("viagens em andamento: ExecuteReader"), true},
		{"painel não atualizado", &Resumo{AEs: 68, Erros: 1, ErroPainel: "relação de AEs: ExecuteReader requires an open and available Connection"}, nil, true},
		{"mais da metade com erro", &Resumo{AEs: 83, Erros: 82}, nil, true},
		{"metade com erro", &Resumo{AEs: 10, Erros: 5}, nil, false},
		{"nenhuma AE aberta", &Resumo{}, nil, false},
	} {
		if got := Falhou(x.r, x.err); got != x.quer {
			t.Errorf("%s: Falhou = %v", x.nome, got)
		}
	}

	c := NovoColetor(nil, nil, nil, 40*time.Minute, t.Logf)
	h := func(hora, min int) time.Time { return time.Date(2026, 11, 8, hora, min, 0, 0, domain.Loc) }
	falha := &Resumo{AEs: 68, ErroPainel: "relação de AEs: ExecuteReader"}
	bem := &Resumo{AEs: 70}
	// A do horário (17:40) falha: nova tentativa às 17:45 (antes das 18:20).
	ret := c.novaTentativa(falha, nil, 0, h(17, 40))
	if !ret.Equal(h(17, 45)) {
		t.Fatalf("1ª nova tentativa: %v", ret)
	}
	if prox, nova := c.planejar(h(17, 40), h(17, 41), ret); !nova || !prox.Equal(h(17, 45)) {
		t.Errorf("planejar a 1ª: %v %v", prox, nova)
	}
	// A 1ª falha: a 2ª às 17:50; a 2ª falha: nenhuma mais, segue a grade (18:20).
	if ret = c.novaTentativa(falha, nil, 1, h(17, 45)); !ret.Equal(h(17, 50)) {
		t.Errorf("2ª nova tentativa: %v", ret)
	}
	if ret = c.novaTentativa(falha, nil, 2, h(17, 50)); !ret.IsZero() {
		t.Errorf("3ª nova tentativa: %v", ret)
	}
	if prox, nova := c.planejar(h(17, 50), h(17, 51), time.Time{}); nova || !prox.Equal(h(18, 20)) {
		t.Errorf("depois das duas: %v %v", prox, nova)
	}
	// Deu certo: nenhuma nova tentativa.
	if ret = c.novaTentativa(bem, nil, 0, h(17, 40)); !ret.IsZero() {
		t.Errorf("deu certo e marcou nova tentativa: %v", ret)
	}
	if ret = c.novaTentativa(bem, nil, 1, h(17, 45)); !ret.IsZero() {
		t.Errorf("a 1ª deu certo e marcou outra: %v", ret)
	}
	// Fora da janela também: 19:00 → 19:05; 23:00 (extra) → 23:05, e a grade segue no dia seguinte.
	if ret = c.novaTentativa(falha, nil, 0, h(19, 0)); !ret.Equal(h(19, 5)) {
		t.Errorf("19:00: %v", ret)
	}
	if prox, nova := c.planejar(h(19, 0), h(19, 1), ret); !nova || !prox.Equal(h(19, 5)) {
		t.Errorf("planejar 19:05: %v %v", prox, nova)
	}
	ret = c.novaTentativa(nil, errors.New("OpenTech"), 0, h(23, 0))
	if prox, nova := c.planejar(h(23, 0), h(23, 1), ret); !nova || !prox.Equal(h(23, 5)) {
		t.Errorf("planejar 23:05: %v %v", prox, nova)
	}
	if prox, nova := c.planejar(h(23, 10), h(23, 11), time.Time{}); nova || !prox.Equal(time.Date(2026, 11, 9, 5, 0, 0, 0, domain.Loc)) {
		t.Errorf("depois das 23:10: %v %v", prox, nova)
	}
	// O horário da grade que vier antes da nova tentativa roda primeiro (e
	// encerra as novas tentativas): intervalo curto.
	curto := NovoColetor(nil, nil, nil, 3*time.Minute, t.Logf)
	if prox, nova := curto.planejar(h(10, 0), h(10, 1), h(10, 5)); nova || !prox.Equal(h(10, 3)) {
		t.Errorf("grade antes da nova tentativa: %v %v", prox, nova)
	}
}

// O agendador de verdade: a consulta do horário falha (o painel não foi
// atualizado), roda de novo depois da espera e, falhando outra vez, mais uma;
// a terceira falha não marca outra. Se uma nova tentativa der certo, para ali.
func TestNovaTentativaNoAgendador(t *testing.T) {
	for _, x := range []struct {
		nome    string
		falhas  int // consultas seguidas que falham antes de dar certo
		rodadas int // consultas esperadas
	}{
		{"dá certo na 2ª nova tentativa", 2, 3},
		{"falha nas três", 9, 3},
		{"dá certo na 1ª", 0, 1},
	} {
		t.Run(x.nome, func(t *testing.T) {
			b := abrir(t)
			f := &fonteFalsa{desde: map[string]time.Time{}, andamento: map[string]bool{}}
			c := NovoColetor(b, f, func(context.Context) ([]AE, error) { return nil, nil }, 40*time.Minute, t.Logf)
			c.ComJanela(Janela{Inicio: 0, Fim: 23*time.Hour + 59*time.Minute}).ComExtras(nil)
			c.esperaInicio, c.esperaNova = 10*time.Millisecond, 50*time.Millisecond
			agora := time.Date(2026, 11, 8, 12, 0, 0, 0, domain.Loc)
			c.agora = func() time.Time { return agora } // o relógio parado: a grade só volta às 12:40
			n := 0
			c.AntesDeLer(func(context.Context) (ResumoPainel, error) {
				n++
				if n <= x.falhas {
					return ResumoPainel{}, errors.New("relação de AEs: ExecuteReader requires an open and available Connection")
				}
				return ResumoPainel{Texto: "Painel: 0 nota(s) nova(s), 0 atualizada(s)."}, nil
			})
			feitas := make(chan Resumo, 10)
			c.AoTerminar(func(r Resumo) { feitas <- r })
			ctx, parar := context.WithCancel(context.Background())
			defer parar()
			c.Iniciar(ctx)
			var rs []Resumo
			for len(rs) < x.rodadas {
				select {
				case r := <-feitas:
					rs = append(rs, r)
				case <-time.After(5 * time.Second):
					t.Fatalf("só %d consulta(s): %+v", len(rs), rs)
				}
			}
			select {
			case r := <-feitas:
				t.Fatalf("consulta a mais: %+v", r)
			case <-time.After(300 * time.Millisecond):
			}
			for i, r := range rs {
				falhou := i < x.falhas
				marcou := falhou && i < MaxNovasTentativas
				if r.Tentativa != i || (r.ErroPainel != "") != falhou || r.NovaTentativa.IsZero() == marcou {
					t.Errorf("consulta %d: tentativa=%d erroPainel=%q nova=%v", i, r.Tentativa, r.ErroPainel, r.NovaTentativa)
				}
			}
		})
	}
}

// UltimoPainelSemErro: o início da última sincronização do painel sem erro
// (o servidor que reinicia não repete a conferência completa do dia).
func TestUltimoPainelSemErro(t *testing.T) {
	ctx := context.Background()
	b := abrir(t)
	if _, ok, err := b.UltimoPainelSemErro(ctx); err != nil || ok {
		t.Fatalf("sem consultas: %v %v", ok, err)
	}
	t1 := time.Date(2026, 11, 15, 5, 0, 0, 0, domain.Loc)
	t2 := time.Date(2026, 11, 16, 5, 0, 0, 0, domain.Loc)
	for _, c := range []struct {
		em   time.Time
		erro string
	}{{t1, ""}, {t2, "OpenTech fora do ar"}} {
		id, err := b.IniciarConsulta(ctx, c.em.Add(2*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if err := b.GravarPainel(ctx, id, ResumoPainel{}, c.erro, c.em); err != nil {
			t.Fatal(err)
		}
	}
	if em, ok, err := b.UltimoPainelSemErro(ctx); err != nil || !ok || !em.Equal(t1) {
		t.Errorf("a última sem erro: %v %v %v", em, ok, err)
	}
}

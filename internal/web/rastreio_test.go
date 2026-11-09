package web

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aslam/internal/domain"
	"aslam/internal/rastreio"
	"aslam/internal/store"
)

// Os km no Mapa de Entregas: cada tipo só para quem tem o item (Km
// percorrido, calculado e restante; AEs paradas); as AEs do painel
// (competência atual e anterior) vão para a consulta.
func TestMapaKm(t *testing.T) {
	ctx := context.Background()
	a := novoAmbiente(t, Config{})
	rb, err := rastreio.Abrir(filepath.Join(t.TempDir(), "rastreio.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer rb.Fechar()
	a.srv.UsarRastreio(rb)

	agora := domain.Now()
	cur := store.CompOf(agora)
	ini := agora.Add(-5 * time.Hour).Truncate(time.Minute)
	linhas := []*domain.Trip{
		{AutEmbarque: "37794393", Situacao: "EM VIAGEM", Documento: "101", EstadoDestinatario: "SP", PlacaVeiculo: "ABC-1D23", InicioViagem: &ini},
		{AutEmbarque: "37794394", Situacao: "EM VIAGEM", Documento: "201", EstadoDestinatario: "PR", PlacaVeiculo: "DEF4G56", PrevisaoInicio: &ini},
		{AutEmbarque: "37794395", Situacao: "ENTREGUE/COLETADO", Documento: "301", EstadoDestinatario: "SP", PlacaVeiculo: "GHI7J89"},
		{Situacao: "EM VIAGEM", Documento: "401", EstadoDestinatario: "SP"}, // sem AE: fora da consulta
	}
	if err := a.st.Write(ctx, store.Actor{Nome: "t"}, func(tx *store.Tx) error {
		if err := tx.EnsureComp(cur); err != nil {
			return err
		}
		for i, tr := range linhas {
			tr.Ano, tr.Mes, tr.Ordem, tr.CidadeOrigem = cur.Ano, cur.Mes, int64(i+1), "SINOP"
			if err := tx.InsertTrip(tr, "teste"); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	aes, err := rastreio.AEsDoPainel(a.st)(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(aes) != 3 || aes[0].Numero != "37794393" || aes[0].Placa != "ABC-1D23" || !aes[0].Inicio.Equal(ini) || aes[0].Entregue ||
		!aes[1].Inicio.Equal(ini) || !aes[2].Entregue {
		t.Fatalf("AEs do painel: %+v", aes)
	}

	id, err := rb.IniciarConsulta(ctx, agora)
	if err != nil {
		t.Fatal(err)
	}
	km := 1234.5
	pos := agora.Add(-50 * time.Minute).Truncate(time.Minute)
	gravar := func(id int64, ae string, l rastreio.Leitura) {
		t.Helper()
		l.AE, l.LidaEm, l.UltimaEm = ae, agora, &pos
		if _, err := rb.Gravar(ctx, id, l, rastreio.Viagem{AE: ae}); err != nil {
			t.Fatal(err)
		}
	}
	gravar(id, "37794393", rastreio.Leitura{Placa: "ABC1D23", KmPercorrido: &km})
	// A AE 37794395 (entregue) também ficou parada, mas não tem caminhão no mapa.
	gravar(id, "37794395", rastreio.Leitura{})
	// Os km, as AEs paradas e o Relatório de Km são itens do painel do mapa.
	adm := a.usuario("adm", "senha-de-teste-1", store.PerfilAdmin)
	a.itensMapa(adm, "mapa_km_percorrido", "mapa_km_calculado", "mapa_km_restante", "mapa_paradas", "mapa_relatorio")
	if b := a.req(&adm, "GET", "/mapa", "", nil).Body.String(); strings.Contains(b, "mpa-paradas") {
		t.Error("AE em vermelho já na 1ª leitura (sem consulta anterior para comparar)")
	}
	// 2ª consulta com a Última posição no mesmo horário: a AE fica em vermelho.
	id, err = rb.IniciarConsulta(ctx, agora.Add(40*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	km2, resta, vel := 1300.0, 412.3, 71.6
	gravar(id, "37794393", rastreio.Leitura{Placa: "ABC1D23", KmPercorrido: &km2, KmRestante: &resta, Velocidade: &vel})
	gravar(id, "37794395", rastreio.Leitura{})

	vis := a.usuario("vis", "senha-de-teste-1", store.PerfilVisualizacao)
	b := a.req(&adm, "GET", "/mapa", "", nil).Body.String()
	// Calculado: o percorrido desde a 1ª leitura do dia (1.234,5 → 1.300).
	if !strings.Contains(b, "<span>Km percorrido <b>1.300,0 km</b></span><span>Km calculado <b>65,5 km</b></span><span>Km restante <b>412,3 km</b></span>") ||
		!strings.Contains(b, "Km: ainda sem leitura da OpenTech") {
		t.Error("o administrador não vê os km nos cards do mapa")
	}
	// Só o km restante e a velocidade: nem os outros km nem as AEs paradas
	// (a velocidade é item próprio: o administrador não a tem marcada).
	if strings.Contains(b, "Velocidade <b>") {
		t.Error("velocidade sem o item marcado")
	}
	res := a.usuario("res", "senha-de-teste-1", store.PerfilVisualizacao)
	a.itensMapa(res, "mapa_km_restante", "mapa_velocidade")
	if b := a.req(&res, "GET", "/mapa", "", nil).Body.String(); !strings.Contains(b, "<span>Km restante <b>412,3 km</b></span><span>Velocidade <b>72 km/h</b></span>") ||
		strings.Contains(b, "Km percorrido <b>") || strings.Contains(b, "Km calculado <b>") || strings.Contains(b, "mpa-paradas") {
		t.Error("quem só tem o km restante vê outro km ou as AEs paradas")
	}
	i, j := strings.Index(b, `class="mpa-paradas"`), strings.Index(b, `class="mpa-upd"`)
	if i < 0 || j < i || !strings.Contains(b[i:j], `class="mpa-ae"`) || !strings.Contains(b[i:j], `data-mpa-destacar="37794393"`) || !strings.Contains(b[i:j], ">37794393</button>") || strings.Contains(b[i:j], "37794395") || strings.Index(b, `id="mpaBusca"`) > i {
		t.Error("AE com a Última posição parada fora do lugar (entre a busca e o Atualizado) ou com AE entregue")
	}
	if b := a.req(&vis, "GET", "/mapa", "", nil).Body.String(); !strings.Contains(b, `id="mapa"`) || strings.Contains(b, "mpa-t-km") || strings.Contains(b, "mpa-paradas") {
		t.Error("o km percorrido ou as AEs paradas aparecem para quem não tem o acesso")
	}
	// O km saiu da grade de Administração → Usuários: está no painel do mapa.
	if b := a.req(&adm, "GET", "/admin/usuarios", "", nil).Body.String(); strings.Contains(b, `name="n_mapa_km_percorrido"`) || strings.Contains(b, `name="n_mapa_mi"`) {
		t.Error("itens do mapa na grade de Usuários")
	}
	if b := a.req(&adm, "GET", "/mapa/admin", "", nil).Body.String(); !strings.Contains(b, `value="mapa_km_restante" checked`) || !strings.Contains(b, `value="mapa_paradas" checked`) || !strings.Contains(b, `value="mapa_relatorio" checked`) {
		t.Error("painel do mapa sem o km e o Relatório de Km do administrador")
	}

	// Relatório de Km: o botão e o PDF só para quem tem o acesso (sem a
	// OpenTech ligada, sai sem conferir a situação das AEs).
	if !strings.Contains(b, "data-mpa-relatorio-km") {
		t.Error("Mapa sem o botão do Relatório de Km")
	}
	rec := a.req(&adm, "POST", "/mapa/relatorio-km", "", nil)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/pdf" || !strings.HasPrefix(rec.Body.String(), "%PDF-1.4") ||
		!strings.Contains(rec.Header().Get("Content-Disposition"), `filename="relatorio-km-`) {
		t.Errorf("Relatório de Km: %d %q", rec.Code, rec.Header().Get("Content-Disposition"))
	}
	if b := a.req(&vis, "GET", "/mapa", "", nil).Body.String(); strings.Contains(b, "data-mpa-relatorio-km") {
		t.Error("botão do Relatório de Km para quem não tem o acesso")
	}
	if rec := a.req(&vis, "POST", "/mapa/relatorio-km", "", nil); rec.Code == 200 {
		t.Error("Relatório de Km gerado por quem não tem o acesso")
	}
	if rec := a.req(&adm, "GET", "/mapa/relatorio-km", "", nil); rec.Code == 200 {
		t.Error("Relatório de Km por GET (sem CSRF)")
	}
}

// Cada consulta à OpenTech vira um evento de tempo real (a notificação do
// Windows) só para quem tem o item "AEs paradas e notificações" do mapa; o
// botão de ativar fica no menu dessas pessoas.
func TestAvisoRastreio(t *testing.T) {
	a := novoAmbiente(t, Config{})
	adm := a.usuario("adm", "senha-de-teste-1", store.PerfilAdmin)
	a.itensMapa(adm, "mapa_paradas")
	vis := a.usuario("vis", "senha-de-teste-1", store.PerfilVisualizacao)
	if b := a.req(&adm, "GET", "/mapa", "", nil).Body.String(); !strings.Contains(b, "data-notif-rastreio") {
		t.Error("menu sem o botão das notificações para quem tem o acesso")
	}
	if b := a.req(&vis, "GET", "/mapa", "", nil).Body.String(); strings.Contains(b, "data-notif-rastreio") {
		t.Error("botão das notificações para quem não tem o acesso")
	}

	ts := httptest.NewServer(a.h)
	t.Cleanup(ts.Close) // depois de fechar as conexões (Cleanup roda na ordem inversa)
	abrir := func(s sessaoTeste) chan string {
		req, _ := http.NewRequest("GET", ts.URL+"/eventos?tela=mapa", nil)
		req.AddCookie(&http.Cookie{Name: a.srv.cookieSessao(), Value: s.tok})
		resp, err := ts.Client().Do(req)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("eventos: %v", err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		linhas := make(chan string, 64)
		go func() {
			sc := bufio.NewScanner(resp.Body)
			for sc.Scan() {
				linhas <- sc.Text()
			}
		}()
		return linhas
	}
	la, lv := abrir(adm), abrir(vis)
	for i := 0; ; i++ { // as duas conexões inscritas no hub
		a.srv.hub.mu.Lock()
		n := len(a.srv.hub.subs)
		a.srv.hub.mu.Unlock()
		if n == 2 {
			break
		}
		if i > 200 {
			t.Fatal("conexões de tempo real não abriram")
		}
		time.Sleep(10 * time.Millisecond)
	}
	em := time.Date(2026, 10, 29, 10, 20, 5, 0, domain.Loc)
	a.srv.AvisarRastreio(rastreio.Resumo{Consulta: 7, Em: em, AEs: 3, Erros: 1, Paradas: []string{"37794393", "37794394"}, Painel: "Painel: 2 nota(s) nova(s), 5 atualizada(s)."})

	espera := func(ch chan string, ate time.Duration) []string {
		var out []string
		fim := time.After(ate)
		for {
			select {
			case l := <-ch:
				out = append(out, l)
				if strings.HasPrefix(l, "data: {\"id\"") {
					return out
				}
			case <-fim:
				return out
			}
		}
	}
	got := strings.Join(espera(la, 3*time.Second), "\n")
	if !strings.Contains(got, "event: rastreio") || !strings.Contains(got, `"titulo":"Rastreio OpenTech · 10:20"`) ||
		!strings.Contains(got, `Consulta feita: 3 AEs lidas, 1 com erro. Última posição sem atualização: 37794393, 37794394. Painel: 2 nota(s) nova(s), 5 atualizada(s).`) || !strings.Contains(got, `"id":7`) {
		t.Errorf("aviso para quem tem o acesso: %q", got)
	}
	// O fim da consulta: os sinos voltam a ser lidos e o mapa recarrega.
	if !strings.Contains(got, "event: consulta") {
		t.Errorf("sem o evento do fim da consulta para o administrador: %q", got)
	}
	// Quem só vê o mapa: o fim da consulta (o mapa recarrega), sem a
	// notificação do Windows.
	if got := strings.Join(espera(lv, 300*time.Millisecond), "\n"); strings.Contains(got, "rastreio") || !strings.Contains(got, "event: consulta") {
		t.Errorf("eventos de quem só vê o mapa: %q", got)
	}
	// A mesma consulta não é avisada duas vezes (a vigia das consultas de
	// outro processo, aslam rastreio consultar, também avisa).
	if a.srv.marcarAvisada(7) {
		t.Error("consulta 7 avisada de novo")
	}

	// Falha da consulta também avisa.
	a.srv.AvisarRastreio(rastreio.Resumo{Em: em, Falha: "OpenTech sgrLogin: Usuário/Senha incorretos"})
	if got := strings.Join(espera(la, 3*time.Second), "\n"); !strings.Contains(got, "A consulta à OpenTech falhou: OpenTech sgrLogin") {
		t.Errorf("aviso de falha: %q", got)
	}

	// Falhou com nova tentativa marcada: o horário dela no aviso; e a nova
	// tentativa diz qual é no título.
	nova := time.Date(2026, 11, 8, 23, 5, 0, 0, domain.Loc)
	a.srv.AvisarRastreio(rastreio.Resumo{Em: em, Falha: "relação de AEs: ExecuteReader", NovaTentativa: nova})
	if got := strings.Join(espera(la, 3*time.Second), "\n"); !strings.Contains(got, "Nova tentativa às 23:05.") {
		t.Errorf("aviso com nova tentativa: %q", got)
	}
	a.srv.AvisarRastreio(rastreio.Resumo{Consulta: 8, Em: nova, AEs: 3, Tentativa: 1, Painel: "Painel: 1 nota(s) nova(s), 0 atualizada(s)."})
	if got := strings.Join(espera(la, 3*time.Second), "\n"); !strings.Contains(got, "1ª nova tentativa") || strings.Contains(got, "Nova tentativa às") {
		t.Errorf("aviso da nova tentativa: %q", got)
	}
}

// Quem recebe o fim de cada consulta (os sinos e a recarga do mapa): quem
// tem algum sino ou o Mapa de Entregas.
func TestVeConsulta(t *testing.T) {
	for _, c := range []struct {
		acessos string
		quer    bool
	}{
		{"escoltas=1", false}, {"painel=1", false}, {"relatorios=1", false},
		{"painel=3", true}, {"mapa=1", true}, {"mapa=1;mapa_chegadas=1", true},
	} {
		if got := veConsulta(&store.User{Acessos: store.ParseAcessos(c.acessos)}); got != c.quer {
			t.Errorf("%s: %v, quer %v", c.acessos, got, c.quer)
		}
	}
}

// A consulta feita em outro processo (aslam rastreio consultar) também
// avisa as telas, uma vez; as que já existiam ao subir, não.
func TestVigiarConsultas(t *testing.T) {
	ctx := context.Background()
	a := novoAmbiente(t, Config{})
	rb, err := rastreio.Abrir(filepath.Join(t.TempDir(), "rastreio.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rb.Fechar() })
	a.srv.UsarRastreio(rb)
	consulta := func() int64 {
		t.Helper()
		agora := domain.Now()
		id, err := rb.IniciarConsulta(ctx, agora)
		if err == nil {
			err = rb.TerminarConsulta(ctx, id, agora, 0, "")
		}
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	consulta()
	ch := a.srv.hub.subscribe("")
	vctx, parar := context.WithCancel(ctx)
	t.Cleanup(func() { parar(); a.srv.hub.unsubscribe(ch) })
	a.srv.VigiarConsultas(vctx, 10*time.Millisecond)
	avisos := func(ate time.Duration) int {
		n := 0
		fim := time.After(ate)
		for {
			select {
			case m := <-ch:
				if m.consulta {
					n++
				}
			case <-fim:
				return n
			}
		}
	}
	if n := avisos(150 * time.Millisecond); n != 0 {
		t.Errorf("consulta de antes de subir avisada (%d)", n)
	}
	// Uma consulta em andamento (sem fim) ainda não avisa.
	if _, err := rb.IniciarConsulta(ctx, domain.Now()); err != nil {
		t.Fatal(err)
	}
	if n := avisos(150 * time.Millisecond); n != 0 {
		t.Errorf("consulta sem fim avisada (%d)", n)
	}
	id := consulta()
	if n := avisos(500 * time.Millisecond); n != 1 {
		t.Errorf("consulta de outro processo: %d aviso(s), quer 1", n)
	}
	// A do agendador (AvisarRastreio) que a vigia já avisou não avisa de novo.
	a.srv.AvisarRastreio(rastreio.Resumo{Consulta: id, Em: domain.Now()})
	if n := avisos(150 * time.Millisecond); n != 0 {
		t.Errorf("consulta avisada duas vezes (%d)", n)
	}
}

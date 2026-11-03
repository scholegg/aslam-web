package web

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"aslam/internal/domain"
	"aslam/internal/opentech"
	"aslam/internal/rastreio"
	"aslam/internal/store"
	webassets "aslam/web"
)

// noFimDeJunho: o relógio em 30/06/2026 (o mapa mostra o mês atual e as
// abertas do anterior; os testes têm as viagens em junho).
func noFimDeJunho(t *testing.T) {
	t.Helper()
	velho := domain.Now
	domain.Now = func() time.Time { return time.Date(2026, 6, 30, 18, 0, 0, 0, domain.Loc) }
	t.Cleanup(func() { domain.Now = velho })
}

// itensMapa: marca o que o usuário vê no mapa (painel de administração).
func (a *ambiente) itensMapa(s sessaoTeste, itens ...string) {
	a.t.Helper()
	m := map[string]bool{}
	for _, it := range itens {
		m[it] = true
	}
	if err := a.st.DefinirItensMapa(context.Background(), store.Actor{Nome: "t"}, s.u.ID, m); err != nil {
		a.t.Fatal(err)
	}
}

// Mapa de Entregas: contagem por AE e por estado, caminhões das abertas,
// balão das diárias e o acesso (administrador e visualização).
func TestMapa(t *testing.T) {
	noFimDeJunho(t)
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv, err := New(Config{Addr: ":0"}, st, webassets.FS, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	type conta struct {
		tok  string
		csrf string
	}
	entrar := func(login, perfil string) conta {
		u, err := st.CreateUser(ctx, store.Actor{Nome: "t"}, login, login, "senha-de-teste-1", perfil, false)
		if err != nil {
			t.Fatal(err)
		}
		tok, err := st.CreateSession(ctx, u, time.Hour, "", "")
		if err != nil {
			t.Fatal(err)
		}
		sess, _ := st.SessionByToken(ctx, tok)
		return conta{tok, sess.CSRF}
	}
	do := func(c conta, method, path string, body io.Reader, ct string, hx bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, body)
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: c.tok})
		req.Header.Set("X-CSRF-Token", c.csrf)
		if hx {
			req.Header.Set("HX-Request", "true")
		}
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	adm, oper, vis := entrar("adm", store.PerfilAdmin), entrar("oper", store.PerfilOperador), entrar("vis", store.PerfilVisualizacao)
	vr := entrar("vr", store.PerfilVisualizacaoRelatorios)

	// AE1 parada no cliente desde junho (alerta, diária correndo), AE2 em
	// viagem atrasada com notas para SP e PR, AE3 entregue em SP.
	csv := "Cidade origem;Aut. de embarque;Situação;Situação tempo entrega/tratativa;Documento;Destinatário;Cidade destinatário;Estado destinatário;Motorista 1;Placa veículo;Placa carreta;Transportadora;Previsão início(BRA);Inicio da primeira viagem(BRA);Previsão entrega (BRA);Chegada no cliente (BRA);Saída do cliente(BRA)\r\n" +
		"SINOP;AE1;CHEGADA AO CLIENTE;NO PRAZO;101;CLIENTE <b>X</b>;CUIABÁ;MT;JOÃO;ABC1D23;;TRANSP;10/06/2026 08:00;10/06/2026 09:00;12/06/2026 10:00;12/06/2026 11:00;\r\n" +
		"SINOP;AE2;EM VIAGEM;ATRASADA;201;CLIENTE SP;CAJAMAR;SP;ANA;DEF4G56;;TRANSP;10/06/2026 08:00;10/06/2026 09:00;13/06/2026 10:00;;\r\n" +
		"SINOP;AE2;EM VIAGEM;NO PRAZO;202;CLIENTE PR;CURITIBA;Paraná;ANA;DEF4G56;;TRANSP;10/06/2026 08:00;10/06/2026 09:00;14/06/2026 10:00;;\r\n" +
		"MATUPA;AE3;ENTREGUE/COLETADO;NO PRAZO;301;CLIENTE SP2;JUNDIAÍ;SP;RUI;GHI7J89;;TRANSP;10/06/2026 08:00;10/06/2026 09:00;12/06/2026 10:00;12/06/2026 09:00;12/06/2026 15:00\r\n"
	gravarViagensTeste(t, st, csv)

	v, err := srv.buildMapa(ctx, url.Values{})
	if err != nil {
		t.Fatal(err)
	}
	if v.Total != 3 || v.SemUF != 0 {
		t.Fatalf("viagens: total %d, sem UF %d", v.Total, v.SemUF)
	}
	kpi := map[string]int{}
	for _, k := range v.Kpis {
		kpi[k.ID] = k.N
	}
	if kpi["alerta"] != 1 || kpi["em-atraso"] != 1 || kpi["entregue"] != 1 || kpi["em-viagem"] != 0 {
		t.Errorf("status por AE: %v", kpi)
	}
	porUF := map[string]int{}
	for _, u := range v.UFs {
		if u.Total > 0 {
			porUF[u.UF] = u.Total
		}
	}
	if len(porUF) != 3 || porUF["MT"] != 1 || porUF["SP"] != 2 || porUF["PR"] != 1 {
		t.Errorf("AE conta em cada estado com nota: %v", porUF)
	}
	cams := map[string]string{}
	for _, c := range v.Trucks {
		cams[c.V.AE] = c.V.CamUF
	}
	if len(cams) != 2 || cams["AE1"] != "MT" || cams["AE2"] != "SP" {
		t.Errorf("caminhões (só abertas, no estado da próxima entrega): %v", cams)
	}
	var ae1, ae2 *mapaViagem
	for _, mv := range v.Viagens {
		switch mv.AE {
		case "AE1":
			ae1 = mv
		case "AE2":
			ae2 = mv
		}
	}
	// Dica do caminhão: a Previsão de Entrega de cada nota.
	if ae2 == nil || len(ae2.Docs) != 2 || ae2.Docs[0].Entrega != "13/06 10:00" || ae2.Docs[1].Entrega != "14/06 10:00" {
		t.Errorf("previsão de entrega por nota na AE2: %+v", ae2)
	}
	if ae1 == nil || ae1.Balao == nil || ae1.Balao.Sem || ae1.Balao.Ini == 0 || !strings.HasPrefix(ae1.Balao.Valor, "R$") {
		t.Fatalf("balão das diárias da AE1: %+v", ae1)
	}
	// Busca do mapa: AE, placa, motorista, transportadora, origem e as notas.
	if b := ae2.Busca(); !strings.Contains(b, "AE AE2") || !strings.Contains(b, "DEF4G56") || !strings.Contains(b, "ANA") ||
		!strings.Contains(b, "202") || !strings.Contains(b, "CLIENTE PR") || !strings.Contains(b, "CURITIBA") {
		t.Errorf("texto de busca da AE2: %q", b)
	}

	// Página e fragmento renderizam e escapam o dado.
	for _, p := range []struct {
		c  conta
		hx bool
	}{{adm, false}, {vis, false}, {vis, true}, {vr, false}} {
		req := httptest.NewRequest("GET", "/mapa", nil)
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: p.c.tok})
		if p.hx {
			req.Header.Set("HX-Request", "true")
			req.Header.Set("HX-Target", "mapa")
		}
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		b := rr.Body.String()
		if rr.Code != 200 || !strings.Contains(b, `id="mapa"`) || !strings.Contains(b, `data-cam="MT"`) || !strings.Contains(b, `data-ini=`) ||
			!strings.Contains(b, `<td class="mpa-t-data">12/06 10:00</td>`) || !strings.Contains(b, `data-busca="AE AE1 | ABC1D23`) ||
			strings.Contains(b, "Semana de embarque") || strings.Contains(b, "mpa-chip") || !strings.Contains(b, `data-comps="2026-05 2026-06"`) {
			t.Errorf("GET /mapa (hx=%v): %d", p.hx, rr.Code)
		}
		if strings.Contains(b, "<b>X</b>") {
			t.Error("HTML do dado não foi escapado no mapa")
		}
		if p.hx && strings.Contains(b, "<html") {
			t.Error("o fragmento trouxe a página inteira")
		}
		// Menu: Visualização não vê relatórios; Visualização + Relatórios vê.
		if !p.hx && strings.Contains(b, `href="/relatorios"`) != (p.c == adm || p.c == vr) {
			t.Errorf("link de relatórios no menu do mapa (admin=%v, vr=%v)", p.c == adm, p.c == vr)
		}
	}

	// Acesso: operador não abre o mapa (volta para a tela inicial dele);
	// visualização só abre o mapa.
	if rec := do(oper, "GET", "/mapa", nil, "", false); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Errorf("operador no mapa: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	for _, p := range []string{"/", "/relatorios", "/admin/usuarios"} {
		if rec := do(vis, "GET", p, nil, "", false); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/mapa" {
			t.Errorf("visualização em %s: %d %q", p, rec.Code, rec.Header().Get("Location"))
		}
	}
	if rec := do(vis, "GET", "/painel/conteudo?c=2026-06", nil, "", true); rec.Code != http.StatusForbidden {
		t.Errorf("visualização no htmx do painel: %d", rec.Code)
	}
	if rec := do(vis, "POST", "/viagens/1/info", strings.NewReader("observacoes=x"), "application/x-www-form-urlencoded", true); rec.Code != http.StatusForbidden {
		t.Errorf("visualização alterando viagem: %d", rec.Code)
	}
	if rec := do(vis, "GET", "/senha", nil, "", false); rec.Code != 200 {
		t.Errorf("visualização troca a própria senha: %d", rec.Code)
	}
	if rec := do(vis, "POST", "/sair", nil, "", false); rec.Code != http.StatusSeeOther {
		t.Errorf("visualização sai: %d", rec.Code)
	}

	// Visualização + Relatórios: mapa e relatórios; o resto continua fechado.
	rec := do(vr, "GET", "/relatorios?m=2026-06", nil, "", false)
	if b := rec.Body.String(); rec.Code != 200 || !strings.Contains(b, `href="/mapa"`) || strings.Contains(b, "Voltar ao painel") || strings.Contains(b, "data-see-all") {
		t.Errorf("relatórios do perfil visualização + relatórios: %d", rec.Code)
	}
	req := httptest.NewRequest("GET", "/relatorios?m=2026-06&nav=custos", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: vr.tok})
	req.Header.Set("HX-Request", "true")
	req.Header.Set("HX-Target", "dsh")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != 200 || strings.Contains(rr.Body.String(), "<html") {
		t.Errorf("filtro dos relatórios (htmx): %d", rr.Code)
	}
	if b := do(adm, "GET", "/relatorios", nil, "", false).Body.String(); !strings.Contains(b, "Voltar ao painel") {
		t.Error("a equipe continua voltando ao painel pelos relatórios")
	}
	for _, p := range []string{"/", "/admin/usuarios", "/exportar?c=2026-06"} {
		if rec := do(vr, "GET", p, nil, "", false); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/mapa" {
			t.Errorf("visualização + relatórios em %s: %d %q", p, rec.Code, rec.Header().Get("Location"))
		}
	}
	if rec := do(vr, "GET", "/painel/conteudo?c=2026-06", nil, "", true); rec.Code != http.StatusForbidden {
		t.Errorf("visualização + relatórios no htmx do painel: %d", rec.Code)
	}
	if rec := do(vr, "POST", "/viagens/1/info", strings.NewReader("observacoes=x"), "application/x-www-form-urlencoded", true); rec.Code != http.StatusForbidden {
		t.Errorf("visualização + relatórios alterando viagem: %d", rec.Code)
	}
}

// Card Entregues: % no prazo e atrasadas pela Situação tempo da 1ª nota
// da viagem (regra dos Relatórios); viagem sem ela fica fora da conta.
func TestMapaPontualidadeEntregues(t *testing.T) {
	noFimDeJunho(t)
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv, err := New(Config{Addr: ":0"}, st, webassets.FS, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	cab := "Cidade origem;Aut. de embarque;Situação;Situação tempo entrega/tratativa;Documento;Destinatário;Cidade destinatário;Estado destinatário;Motorista 1;Placa veículo;Placa carreta;Transportadora;Previsão início(BRA);Inicio da primeira viagem(BRA);Previsão entrega (BRA);Chegada no cliente (BRA);Saída do cliente(BRA)\r\n"
	linha := func(ae, tempo, doc string) string {
		return "SINOP;" + ae + ";ENTREGUE/COLETADO;" + tempo + ";" + doc + ";CLIENTE;JUNDIAÍ;SP;RUI;GHI7J89;;TRANSP;10/06/2026 08:00;10/06/2026 09:00;12/06/2026 10:00;12/06/2026 09:00;12/06/2026 15:00\r\n"
	}
	csv := cab + linha("AE1", "NO PRAZO", "101") + linha("AE2", "ATRASADA", "201") + linha("AE3", "", "301") +
		linha("AE4", "NO PRAZO", "401") + linha("AE4", "ATRASADA", "402") + // vale a 1ª nota
		"SINOP;AE5;EM VIAGEM;ATRASADA;501;CLIENTE;JUNDIAÍ;SP;RUI;GHI7J89;;TRANSP;10/06/2026 08:00;10/06/2026 09:00;13/06/2026 10:00;;\r\n"
	gravarViagensTeste(t, st, csv)
	v, err := srv.buildMapa(ctx, url.Values{})
	if err != nil {
		t.Fatal(err)
	}
	var ent *mapaKpi
	for i := range v.Kpis {
		if v.Kpis[i].Prazo != nil {
			if v.Kpis[i].ID != "entregue" || ent != nil {
				t.Fatalf("pontualidade fora do card Entregues: %s", v.Kpis[i].ID)
			}
			ent = &v.Kpis[i]
		}
	}
	if ent == nil || ent.N != 4 {
		t.Fatalf("card Entregues: %+v", ent)
	}
	p := ent.Prazo
	if p.NoPrazo != 2 || p.Atrasadas != 1 || p.SemTempo != 1 || p.PctNoPrazo != "67%" || p.PctAtrasadas != "33%" {
		t.Errorf("pontualidade: %+v", p)
	}
}

// Mapa: Possível atraso conta em Em viagem; No cliente se divide em
// Aguardando e Descarregando (por viagem); MI/ME filtram o mercado.
func TestMapaNoClienteEMercado(t *testing.T) {
	noFimDeJunho(t)
	ctx := context.Background()
	a := novoAmbiente(t, Config{})
	jun := store.Comp{Ano: 2026, Mes: 6}
	type doc struct{ ae, sit, tempo, dest, uf string }
	docs := []doc{
		{"A1", "EM VIAGEM", "POSSÍVEL ATRASO", "CLIENTE 1", "SP"},
		{"A2", "EM VIAGEM", "NO PRAZO", "CLIENTE 2", "PR"},
		{"A2", "ENTREGUE/COLETADO", "NO PRAZO", "CLIENTE 2B", "PR"}, // parte entregue: Aguardando
		{"A3", "CHEGADA AO CLIENTE", "NO PRAZO", "CLIENTE 3", "MG"},
		{"A3", "EM VIAGEM", "NO PRAZO", "CLIENTE 3B", "MG"},
		{"A4", "ENTREGUE/COLETADO", "NO PRAZO", "CLIENTE 4", "GO"},
		{"A4", "EM ENTREGA/COLETA", "NO PRAZO", "CLIENTE 4B", "GO"}, // descarregando vence
		{"A5", "EM VIAGEM", "NO PRAZO", "COMPANHIA DOCAS DO ESTADO DE SÃO PAULO", "SP"},
		{"A6", "EM VIAGEM", "NO PRAZO", "TERMINAL CTNRS DE PARANAGUÁ", "PR"},
		{"A7", "EM VIAGEM", "NO PRAZO", "CLIENTE 7", "MT"},
	}
	if err := a.st.Write(ctx, store.Actor{Nome: "t"}, func(tx *store.Tx) error {
		if err := tx.EnsureComp(jun); err != nil {
			return err
		}
		for i, d := range docs {
			if err := tx.InsertTrip(&domain.Trip{Ano: 2026, Mes: 6, Ordem: int64(i + 1), CidadeOrigem: "SINOP", AutEmbarque: d.ae, Situacao: d.sit,
				SituacaoTempoEntregaTratativa: d.tempo, Documento: strconv.Itoa(100 + i), Destinatario: d.dest, EstadoDestinatario: d.uf}, "teste"); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	v, err := a.srv.buildMapa(ctx, url.Values{})
	if err != nil {
		t.Fatal(err)
	}
	kpi := map[string]mapaKpi{}
	for _, k := range v.Kpis {
		kpi[k.ID] = k
	}
	if _, ok := kpi["possivel-atraso"]; ok || len(v.Kpis) != 5 {
		t.Errorf("o card Possível atraso continua no mapa: %d cards", len(v.Kpis))
	}
	if kpi["em-viagem"].N != 4 { // A1 (possível atraso), A5, A6, A7
		t.Errorf("Em viagem: %d", kpi["em-viagem"].N)
	}
	cli := kpi["aguardando-descarga"]
	if cli.N != 3 || len(cli.Subs) != 2 || cli.Subs[0].Label != "Aguardando" || cli.Subs[0].N != 2 || cli.Subs[1].Label != "Descarregando" || cli.Subs[1].N != 1 {
		t.Errorf("No cliente: %+v", cli)
	}
	sub := map[string]string{}
	for _, mv := range v.Viagens {
		sub[mv.AE] = mv.Sub
		if mv.AE == "A1" && mv.St.ID != "em-viagem" {
			t.Errorf("A1 (possível atraso) no mapa como %s", mv.St.ID)
		}
	}
	if sub["A2"] != subAguardando || sub["A3"] != subAguardando || sub["A4"] != subDescarregando || sub["A7"] != "" {
		t.Errorf("divisões do No cliente: %v", sub)
	}

	total := func(q url.Values) int {
		t.Helper()
		v, err := a.srv.buildMapa(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		return v.Total
	}
	if n := total(url.Values{"me": {"0"}}); n != 5 {
		t.Errorf("só MI: %d viagens", n)
	}
	if n := total(url.Values{"mi": {"0"}}); n != 2 {
		t.Errorf("só ME: %d viagens", n)
	}
	if n, m := total(url.Values{}), total(url.Values{"mi": {"0"}, "me": {"0"}}); n != 7 || m != 7 {
		t.Errorf("MI e ME marcados (padrão) / nenhum: %d / %d", n, m)
	}

	// Ao abrir o mapa, MI e ME vêm marcados (para quem tem o item MI e ME).
	adm := a.usuario("adm", "senha-de-teste-1", store.PerfilAdmin)
	a.itensMapa(adm, "mapa_mi", "mapa_me")
	if b := a.req(&adm, "GET", "/mapa", "", nil).Body.String(); !strings.Contains(b, `data-mpa-mercado="mi" checked`) || !strings.Contains(b, `data-mpa-mercado="me" checked`) {
		t.Error("ao abrir o mapa, MI e ME não vieram marcados")
	}
	b := a.req(&adm, "GET", "/mapa?mi=0", "", nil).Body.String()
	if !strings.Contains(b, "Buscar entrega") || !strings.Contains(b, `data-mpa-mercado="me" checked`) || strings.Contains(b, `data-mpa-mercado="mi" checked`) ||
		!strings.Contains(b, `data-mi="0"`) || !strings.Contains(b, `data-mpa-sub="cli-descarregando"`) ||
		!strings.Contains(b, `data-nv-cli-aguardando=`) || strings.Contains(b, "Possível atraso") {
		t.Error("tela do mapa sem a busca de entrega, MI/ME, os filtros do No cliente ou ainda com Possível atraso")
	}
}

// Caminhões na posição real: a última posição da OpenTech (para todos que
// abrem o mapa); sem ela, a cidade de origem; origem desconhecida, o estado
// da próxima entrega.
func TestMapaPosicaoReal(t *testing.T) {
	noFimDeJunho(t)
	ctx := context.Background()
	a := novoAmbiente(t, Config{})
	rb, err := rastreio.Abrir(filepath.Join(t.TempDir(), "rastreio.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer rb.Fechar()
	a.srv.UsarRastreio(rb)
	jun := store.Comp{Ano: 2026, Mes: 6}
	docs := [][3]string{ // AE, origem, UF de destino
		{"37794393", "SINOP", "SP"},  // com posição da OpenTech
		{"37794394", "MATUPÁ", "PR"}, // sem posição: na origem
		{"37794395", "MATUPA", "RS"}, // mesma origem: espalha
		{"37794396", "CUIABÁ", "GO"}, // origem desconhecida: no estado
	}
	if err := a.st.Write(ctx, store.Actor{Nome: "t"}, func(tx *store.Tx) error {
		if err := tx.EnsureComp(jun); err != nil {
			return err
		}
		for i, d := range docs {
			if err := tx.InsertTrip(&domain.Trip{Ano: 2026, Mes: 6, Ordem: int64(i + 1), CidadeOrigem: d[1], AutEmbarque: d[0], Situacao: "EM VIAGEM",
				SituacaoTempoEntregaTratativa: "NO PRAZO", Documento: strconv.Itoa(500 + i), Destinatario: "CLIENTE", EstadoDestinatario: d[2]}, "teste"); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// Três leituras: a 1ª com o texto da posição, a 2ª com posição nova e
	// sem texto (consulta sem ponto novo na trilha), a mais recente sem
	// posição. Vale a última posição e o último texto que vieram.
	em, em2 := time.Date(2026, 6, 10, 9, 30, 0, 0, domain.Loc), time.Date(2026, 6, 10, 10, 10, 0, 0, domain.Loc)
	lat, lng := -23.5505, -46.6333
	for i, l := range []rastreio.Leitura{
		{AE: "37794393", UltimaEm: &em, UltimaLat: &lat, UltimaLng: &lng, LidaEm: em, Referencia: "4964 - SAO PAULO/SP À UMA DISTÂNCIA DE 1,204 KM (S)"},
		{AE: "37794393", UltimaEm: &em2, UltimaLat: &lat, UltimaLng: &lng, LidaEm: em2},
		{AE: "37794393", LidaEm: em2.Add(40 * time.Minute)},
	} {
		id, err := rb.IniciarConsulta(ctx, l.LidaEm)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := rb.Gravar(ctx, id, l, rastreio.Viagem{AE: l.AE}); err != nil {
			t.Fatalf("leitura %d: %v", i, err)
		}
	}

	v, err := a.srv.buildMapa(ctx, url.Values{})
	if err != nil {
		t.Fatal(err)
	}
	cam := map[string]mapaTruck{}
	for _, tr := range v.Trucks {
		cam[tr.V.AE] = tr
	}
	if len(cam) != 4 {
		t.Fatalf("caminhões: %d", len(cam))
	}
	x, y := projetar(lat, lng)
	if c := cam["37794393"]; c.Left != pctDe(x, brMapW) || c.Top != pctDe(y, brMapH) || c.V.Pos == nil || c.V.Pos.Origem || c.V.Pos.Em != "10/06 10:10" || c.V.Pos.Cidade != "SAO PAULO/SP" {
		t.Errorf("caminhão com posição da OpenTech: %+v %+v", c, c.V.Pos)
	}
	ox, oy := projetar(origensMapa["MATUPA"][0], origensMapa["MATUPA"][1])
	c1, c2 := cam["37794394"], cam["37794395"]
	if c1.V.Pos == nil || !c1.V.Pos.Origem || c2.V.Pos == nil || !c2.V.Pos.Origem {
		t.Errorf("sem posição: na origem (%+v, %+v)", c1.V.Pos, c2.V.Pos)
	}
	if (c1.Left != pctDe(ox, brMapW) || c1.Top != pctDe(oy, brMapH)) && (c2.Left != pctDe(ox, brMapW) || c2.Top != pctDe(oy, brMapH)) {
		t.Errorf("nenhum dos dois na cidade de origem: %s,%s e %s,%s (origem %s,%s)", c1.Left, c1.Top, c2.Left, c2.Top, pctDe(ox, brMapW), pctDe(oy, brMapH))
	}
	if c1.Left == c2.Left && c1.Top == c2.Top {
		t.Error("caminhões no mesmo ponto não se espalharam")
	}
	if c := cam["37794396"]; c.V.Pos != nil || c.V.CamUF != "GO" {
		t.Errorf("origem desconhecida: %+v", c.V)
	}
	// A contagem por estado segue o destino.
	for _, u := range v.UFs {
		if u.UF == "SP" && u.Total != 1 || u.UF == "MT" && u.Total != 0 {
			t.Errorf("estado %s com %d viagens", u.UF, u.Total)
		}
	}
	// Todos que abrem o mapa veem a posição real.
	vis := a.usuario("vis", "senha-de-teste-1", store.PerfilVisualizacao)
	b := a.req(&vis, "GET", "/mapa", "", nil).Body.String()
	// O balão não tem mais a linha do horário da posição.
	if strings.Contains(b, "Posição OpenTech de") || strings.Contains(b, "Sem posição da OpenTech") ||
		!strings.Contains(b, "Cidade de referência: <b>SAO PAULO/SP</b>") || strings.Count(b, `class="mpa-t-cid"`) != 1 ||
		!strings.Contains(b, "left:"+pctDe(x, brMapW)+";top:"+pctDe(y, brMapH)) {
		t.Error("a visualização não vê os caminhões na posição real")
	}
}

// Situação na OpenTech gravada pelo rastreio: a viagem cancelada some do
// mapa (cards, estados e caminhões); a concluída fica, com o aviso no
// balão no lugar da cidade, e fora das AEs com a Última posição parada.
func TestMapaSituacaoOpenTech(t *testing.T) {
	noFimDeJunho(t)
	ctx := context.Background()
	a := novoAmbiente(t, Config{})
	rb, err := rastreio.Abrir(filepath.Join(t.TempDir(), "rastreio.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer rb.Fechar()
	a.srv.UsarRastreio(rb)
	jun := store.Comp{Ano: 2026, Mes: 6}
	docs := [][2]string{{"37794393", "SP"}, {"37794394", "PR"}, {"37618703", "SP"}} // em andamento, concluída, cancelada
	if err := a.st.Write(ctx, store.Actor{Nome: "t"}, func(tx *store.Tx) error {
		if err := tx.EnsureComp(jun); err != nil {
			return err
		}
		for i, d := range docs {
			if err := tx.InsertTrip(&domain.Trip{Ano: 2026, Mes: 6, Ordem: int64(i + 1), CidadeOrigem: "SINOP", AutEmbarque: d[0], Situacao: "EM VIAGEM",
				SituacaoTempoEntregaTratativa: "NO PRAZO", Documento: strconv.Itoa(700 + i), Destinatario: "CLIENTE", EstadoDestinatario: d[1]}, "teste"); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// Duas consultas com a Última posição no mesmo horário: as duas AEs
	// ficariam paradas; as duas com o texto da posição.
	em := time.Date(2026, 6, 10, 9, 30, 0, 0, domain.Loc)
	lat, lng := -23.5505, -46.6333
	for i := 0; i < 2; i++ {
		id, err := rb.IniciarConsulta(ctx, em.Add(time.Duration(i)*40*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		for _, ae := range []string{"37794393", "37794394"} {
			l := rastreio.Leitura{AE: ae, LidaEm: em, UltimaEm: &em, UltimaLat: &lat, UltimaLng: &lng, Referencia: "4964 - SAO PAULO/SP À UMA DISTÂNCIA DE 1,204 KM (S)"}
			if _, err := rb.Gravar(ctx, id, l, rastreio.Viagem{AE: ae}); err != nil {
				t.Fatal(err)
			}
		}
	}
	fim := time.Date(2026, 6, 12, 16, 36, 0, 0, domain.Loc)
	if err := rb.GravarSituacao(ctx, "37794394", rastreio.Situacao{Codigo: opentech.AEEncerrada, Descricao: "CONCLUÍDA", Fim: &fim, Em: em}); err != nil {
		t.Fatal(err)
	}
	if err := rb.GravarSituacao(ctx, "37618703", rastreio.Situacao{Codigo: opentech.AECancelada, Descricao: "CANCELADA", Em: em}); err != nil {
		t.Fatal(err)
	}

	v, err := a.srv.buildMapa(ctx, url.Values{})
	if err != nil {
		t.Fatal(err)
	}
	var aes []string
	for _, mv := range v.Viagens {
		aes = append(aes, mv.AE)
	}
	if v.Total != 2 || len(v.Trucks) != 2 || strings.Contains(strings.Join(aes, ","), "37618703") {
		t.Errorf("viagem cancelada no mapa: total %d, %d caminhões, %v", v.Total, len(v.Trucks), aes)
	}
	for _, u := range v.UFs {
		if u.UF == "SP" && u.Total != 1 {
			t.Errorf("SP com %d viagens (a cancelada contou)", u.Total)
		}
	}
	adm := a.usuario("adm", "senha-de-teste-1", store.PerfilAdmin)
	a.itensMapa(adm, "mapa_km_percorrido", "mapa_paradas")
	b := a.req(&adm, "GET", "/mapa", "", nil).Body.String()
	if !strings.Contains(b, "Viagem concluída na OpenTech em <b>12/06 16:36</b>") || strings.Count(b, "Cidade de referência: <b>SAO PAULO/SP</b>") != 1 {
		t.Error("balão da viagem concluída sem o aviso (ou com a cidade)")
	}
	i, j := strings.Index(b, `class="mpa-paradas"`), strings.Index(b, `class="mpa-upd"`)
	if i < 0 || j < i || !strings.Contains(b[i:j], "37794393") || strings.Contains(b[i:j], "37794394") {
		t.Error("AE concluída na lista das paradas (ou a em andamento fora dela)")
	}
}

// Virada do mês: as viagens abertas do mês anterior continuam nos cards; a
// entregue sai só quando também foi concluída na OpenTech (fora da lista das
// em andamento da última consulta), e volta se uma nota voltar à chegada ao
// cliente. A nota PENDENTE conta como Aguardando no card No cliente. O balão
// mostra a carreta a todos e o início da viagem a quem tem o item.
func TestMapaMesAnterior(t *testing.T) {
	velho := domain.Now
	domain.Now = func() time.Time { return time.Date(2026, 11, 1, 15, 0, 0, 0, domain.Loc) }
	t.Cleanup(func() { domain.Now = velho })
	ctx := context.Background()
	a := novoAmbiente(t, Config{})
	rb, err := rastreio.Abrir(filepath.Join(t.TempDir(), "rastreio.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer rb.Fechar()
	a.srv.UsarRastreio(rb)
	out, nov := store.Comp{Ano: 2026, Mes: 10}, store.Comp{Ano: 2026, Mes: 11}
	ini := time.Date(2026, 10, 28, 7, 15, 0, 0, domain.Loc)
	notas := []struct {
		comp     store.Comp
		ae, sit  string
		carreta  string
		inicio   *time.Time
		entregue bool
	}{
		{out, "37000001", "ENTREGUE/COLETADO", "", nil, true}, // entregue, ainda em andamento: fica (Entregues)
		{out, "37000002", "ENTREGUE/COLETADO", "", nil, true}, // entregue e concluída: sai
		{out, "37000003", "EM VIAGEM", "CAR1A23", &ini, false},
		{out, "37000004", "PENDENTE", "", nil, false},         // No cliente, Aguardando
		{out, "37000005", "ENTREGUE/COLETADO", "", nil, true}, // concluída: sai, até voltar à chegada
		{nov, "37000006", "EM VIAGEM", "", nil, false},
	}
	var trips []*domain.Trip
	if err := a.st.Write(ctx, store.Actor{Nome: "t"}, func(tx *store.Tx) error {
		for i, n := range notas {
			if err := tx.EnsureComp(n.comp); err != nil {
				return err
			}
			tr := &domain.Trip{Ano: n.comp.Ano, Mes: n.comp.Mes, Ordem: int64(i + 1), CidadeOrigem: "SINOP", AutEmbarque: n.ae, Situacao: n.sit,
				SituacaoTempoEntregaTratativa: "NO PRAZO", Documento: strconv.Itoa(800 + i), Destinatario: "CLIENTE", EstadoDestinatario: "SP",
				Motorista: "JOAO", PlacaVeiculo: "ABC1D23", PlacaCarreta: n.carreta, InicioViagem: n.inicio}
			if n.entregue {
				tr.SaidaCliente = &ini
			}
			if err := tx.InsertTrip(tr, "teste"); err != nil {
				return err
			}
			trips = append(trips, tr)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	contar := func() (map[string]int, []string) {
		t.Helper()
		v, err := a.srv.buildMapa(ctx, url.Values{})
		if err != nil {
			t.Fatal(err)
		}
		n := map[string]int{"total": v.Total}
		for _, k := range v.Kpis {
			n[k.ID] = k.N
			for _, s := range k.Subs {
				n[s.ID] = s.N
			}
		}
		var aes []string
		for _, mv := range v.Viagens {
			aes = append(aes, mv.AE)
		}
		sort.Strings(aes)
		return n, aes
	}
	// Antes da primeira consulta (sem a lista das em andamento): como antes,
	// as entregues do mês anterior saem.
	if n, aes := contar(); n["total"] != 3 || n["entregue"] != 0 || strings.Join(aes, ",") != "37000003,37000004,37000006" {
		t.Errorf("sem a lista das em andamento: %v %v", n, aes)
	}
	id, err := rb.IniciarConsulta(ctx, domain.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := rb.GravarAndamento(ctx, id, map[string]bool{"37000001": true, "37000003": true, "37000006": true}); err != nil {
		t.Fatal(err)
	}
	n, aes := contar()
	if n["total"] != 4 || n["entregue"] != 1 || n["em-viagem"] != 2 || n["aguardando-descarga"] != 1 || n[subAguardando] != 1 ||
		strings.Join(aes, ",") != "37000001,37000003,37000004,37000006" {
		t.Errorf("mês anterior nos cards: %v %v", n, aes)
	}
	// A nota entregue e concluída volta à chegada ao cliente: a viagem volta
	// aos cards, no cliente (Aguardando).
	chegada := domain.Now().Add(-2 * time.Hour)
	if err := a.st.Write(ctx, store.Actor{Nome: "t"}, func(tx *store.Tx) error {
		antes := *trips[4]
		depois := antes
		depois.Situacao, depois.ChegadaCliente, depois.SaidaCliente = "CHEGADA AO CLIENTE", &chegada, nil
		_, err := tx.UpdateTrip(&antes, &depois, "editar")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if n, aes := contar(); n["total"] != 5 || n["aguardando-descarga"] != 2 || n[subAguardando] != 2 || !strings.Contains(strings.Join(aes, ","), "37000005") {
		t.Errorf("viagem que voltou à chegada ao cliente: %v %v", n, aes)
	}

	// Balão: a carreta para todos; o início da viagem só com o item, no
	// lugar do horário da leitura.
	vis := a.usuario("vis", "senha-de-teste-1", store.PerfilVisualizacao)
	b := a.req(&vis, "GET", "/mapa", "", nil).Body.String()
	if !strings.Contains(b, "JOAO · ABC1D23 · Carreta CAR1A23") || strings.Contains(b, "Início da viagem <b>") {
		t.Error("balão sem a carreta, ou com o início da viagem sem o item")
	}
	a.itensMapa(vis, "mapa_inicio")
	b = a.req(&vis, "GET", "/mapa", "", nil).Body.String()
	if !strings.Contains(b, `<div class="mpa-t-km"><span>Início da viagem <b>28/10 07:15</b></span></div>`) || !strings.Contains(b, "<span>Início da viagem <b>—</b></span>") {
		t.Error("balão sem o início da viagem (ou sem o traço na viagem sem início)")
	}
	adm := a.usuario("adm", "senha-de-teste-1", store.PerfilAdmin)
	a.itensMapa(adm, "mapa_km_percorrido", "mapa_inicio")
	b = a.req(&adm, "GET", "/mapa", "", nil).Body.String()
	if !strings.Contains(b, `<span>Km: ainda sem leitura da OpenTech</span><span>Início da viagem <b>28/10 07:15</b></span>`) {
		t.Error("o início da viagem não fica junto dos km")
	}

}

// Pátio da Prodelog: as viagens abertas da PRODELOG TRANSPORTES LTDA com o
// texto da posição (monitoramento da OpenTech) no pátio da Prodelog em
// JUNDIAI/SP aparecem ao lado das AEs em vermelho, só com o item "Pátio
// Prodelog"; outra transportadora, outro lugar, a entregue e a concluída na
// OpenTech ficam de fora.
func TestMapaPatioProdelog(t *testing.T) {
	noFimDeJunho(t)
	ctx := context.Background()
	a := novoAmbiente(t, Config{})
	rb, err := rastreio.Abrir(filepath.Join(t.TempDir(), "rastreio.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer rb.Fechar()
	a.srv.UsarRastreio(rb)
	jun := store.Comp{Ano: 2026, Mes: 6}
	patio := "Pátio Prodelog Transportes LTDA - JUNDIAI/SP à uma distância de 0,077 km's (L)"
	notas := []struct{ ae, transp, sit, local string }{
		{"37000001", "PRODELOG TRANSPORTES LTDA", "EM VIAGEM", patio},
		{"37000002", "PRODELOG TRANSP LTDA", "EM VIAGEM", "POSTO GRAAL - CAMPINAS/SP à uma distância de 1,2 km's (N)"},
		{"37000003", "OUTRA TRANSPORTADORA LTDA", "EM VIAGEM", patio},
		{"37000004", "PRODELOG TRANSPORTES LTDA", "ENTREGUE/COLETADO", patio},
		{"37000005", "PRODELOG TRANSPORTES LTDA", "EM VIAGEM", patio}, // concluída na OpenTech
		{"37000006", "PRODELOG TRANSPORTES LTDA", "EM VIAGEM", "Pátio Prodelog Transportes LTDA - SINOP/MT à uma distância de 0,1 km's (S)"},
	}
	locais := map[string]rastreio.Local{}
	em := time.Date(2026, 6, 30, 17, 24, 0, 0, domain.Loc)
	if err := a.st.Write(ctx, store.Actor{Nome: "t"}, func(tx *store.Tx) error {
		if err := tx.EnsureComp(jun); err != nil {
			return err
		}
		for i, n := range notas {
			locais[n.ae] = rastreio.Local{Referencia: n.local, Em: &em}
			if err := tx.InsertTrip(&domain.Trip{Ano: 2026, Mes: 6, Ordem: int64(i + 1), CidadeOrigem: "SINOP", AutEmbarque: n.ae, Situacao: n.sit,
				SituacaoTempoEntregaTratativa: "NO PRAZO", Documento: strconv.Itoa(900 + i), Destinatario: "CLIENTE", EstadoDestinatario: "RJ", Transportadora: n.transp}, "teste"); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	id, err := rb.IniciarConsulta(ctx, em)
	if err != nil {
		t.Fatal(err)
	}
	if err := rb.GravarLocais(ctx, id, locais); err != nil {
		t.Fatal(err)
	}
	if err := rb.GravarSituacao(ctx, "37000005", rastreio.Situacao{Codigo: opentech.AEEncerrada, Descricao: "CONCLUÍDA", Em: em}); err != nil {
		t.Fatal(err)
	}
	vis := a.usuario("vis", "senha-de-teste-1", store.PerfilVisualizacao)
	if b := a.req(&vis, "GET", "/mapa", "", nil).Body.String(); strings.Contains(b, "mpa-patio-g") {
		t.Error("pátio da Prodelog sem o item marcado")
	}
	a.itensMapa(vis, "mapa_patio")
	b := a.req(&vis, "GET", "/mapa", "", nil).Body.String()
	i, j := strings.Index(b, `mpa-patio-g`), strings.Index(b, `class="mpa-upd"`)
	if i < 0 || j < i {
		t.Fatal("mapa sem o grupo do pátio da Prodelog")
	}
	p := b[i:j]
	if strings.Count(p, `class="mpa-ae mpa-ae-patio"`) != 1 || !strings.Contains(p, `data-mpa-destacar="37000001"`) || !strings.Contains(p, "(posição de 30/06 17:24)") ||
		!strings.Contains(p, "Pátio Prodelog · Jundiaí/SP") {
		t.Errorf("pátio da Prodelog: %s", p)
	}
	// Sem o rastreio, nada (e sem erro).
	a.srv.UsarRastreio(nil)
	if b := a.req(&vis, "GET", "/mapa", "", nil); b.Code != 200 || strings.Contains(b.Body.String(), "mpa-patio-g") {
		t.Errorf("sem o rastreio: %d", b.Code)
	}
}

// Mapa da viagem (Ctrl+Alt+Q): só o mapa sobre o painel, sem janela, com o
// caminhão da viagem da linha (a AE inteira; sem AE, a linha), com o balão
// do que o usuário vê; viagem fora do mapa: o aviso, sem janela; só para
// quem tem o Mapa de Entregas.
func TestMapaDaLinha(t *testing.T) {
	noFimDeJunho(t)
	ctx := context.Background()
	a := novoAmbiente(t, Config{})
	jun := store.Comp{Ano: 2026, Mes: 6}
	nova := func(ordem int64, ae, sit, doc, dest, uf string) *domain.Trip {
		return &domain.Trip{Ano: 2026, Mes: 6, Ordem: ordem, CidadeOrigem: "SINOP", AutEmbarque: ae, Situacao: sit, SituacaoTempoEntregaTratativa: "NO PRAZO",
			Documento: doc, Destinatario: dest, EstadoDestinatario: uf, Motorista: "MOTORISTA " + doc}
	}
	com := nova(1, "37000001", "EM VIAGEM", "901", "CLIENTE A", "RJ")
	mesmaAE := nova(2, "37000001", "EM VIAGEM", "903", "CLIENTE C", "RJ")
	outra := nova(3, "37000003", "EM VIAGEM", "904", "CLIENTE D", "GO")
	sem := nova(4, "", "EM VIAGEM", "902", "CLIENTE B", "SP")
	entregue := nova(5, "37000005", "ENTREGUE/COLETADO", "905", "CLIENTE E", "PR")
	if err := a.st.Write(ctx, store.Actor{Nome: "t"}, func(tx *store.Tx) error {
		if err := tx.EnsureComp(jun); err != nil {
			return err
		}
		for _, tr := range []*domain.Trip{com, mesmaAE, outra, sem, entregue} {
			if err := tx.InsertTrip(tr, "teste"); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	rota := func(tr *domain.Trip) string { return "/viagens/" + strconv.FormatInt(tr.ID, 10) + "/mapa" }
	hx := map[string]string{"HX-Request": "true"}
	recarga := map[string]string{"HX-Request": "true", "HX-Target": "mapa"}

	u := a.usuario("ver", "senha-de-teste-1", store.PerfilOperador)
	if err := a.st.UpdateUser(ctx, store.Actor{Nome: "t"}, u.u.ID, "Ver", store.PerfilOperador, true, map[string]int{"painel": 1, "mapa": 1}); err != nil {
		t.Fatal(err)
	}
	a.itensMapa(u, "mapa_mi", "mapa_me", "mapa_paradas")
	rec := a.req(&u, "GET", rota(com), "", hx)
	b := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(b, `data-modal="mapaOverlay"`) || !strings.Contains(b, "data-mpa-fixar") || !strings.Contains(b, `aria-label="Mapa da viagem: AE 37000001, nota 901, CLIENTE A"`) ||
		!strings.Contains(b, `data-url="`+rota(com)+`"`) || !strings.Contains(b, `id="mpaTip"`) || strings.Count(b, `class="mpa-truck `) != 1 ||
		!strings.Contains(b, `data-busca="AE 37000001 |`) || !strings.Contains(b, "CLIENTE C") || strings.Contains(b, "37000003") || strings.Contains(b, "CLIENTE B") {
		t.Errorf("janela do mapa da viagem: %d %s", rec.Code, b)
	}
	// Só o mapa, sem janela: sem título nem botão de fechar, cards, busca,
	// MI/ME, AEs em vermelho, relatório nem tela cheia.
	for _, fora := range []string{"mpa-head", "data-close", "mpa-kpis", "mpaBusca", "data-mpa-mercado", "mpa-paradas", "data-mpa-relatorio-km", "data-mpa-tela-cheia", "<html"} {
		if strings.Contains(b, fora) {
			t.Errorf("a janela da viagem tem %q", fora)
		}
	}
	// Linha sem AE: o caminhão dela.
	if b := a.req(&u, "GET", rota(sem), "", hx).Body.String(); !strings.Contains(b, `aria-label="Mapa da viagem: sem AE, nota 902, CLIENTE B"`) || strings.Count(b, `class="mpa-truck `) != 1 ||
		!strings.Contains(b, "| 902 |") || strings.Contains(b, "37000001") {
		t.Errorf("janela da linha sem AE: %s", b)
	}
	// Viagem entregue (sem caminhão no mapa): o aviso, sem janela; na
	// recarga da janela, o aviso no lugar do mapa.
	rec = a.req(&u, "GET", rota(entregue), "", hx)
	if rec.Code != 404 || !strings.Contains(rec.Header().Get("HX-Trigger"), "A viagem da AE 37000005") || strings.Contains(rec.Body.String(), "mapaOverlay") {
		t.Errorf("viagem entregue: %d %s %s", rec.Code, rec.Header().Get("HX-Trigger"), rec.Body.String())
	}
	if b := a.req(&u, "GET", rota(entregue), "", recarga).Body.String(); !strings.Contains(b, "A viagem não está mais no mapa") || strings.Contains(b, "mapaOverlay") {
		t.Errorf("recarga da viagem que saiu do mapa: %s", b)
	}
	// Recarga ao fim da consulta: só o miolo da janela.
	if b := a.req(&u, "GET", rota(com), "", recarga).Body.String(); !strings.Contains(b, `id="mapa"`) || strings.Contains(b, "mapaOverlay") ||
		strings.Count(b, `class="mpa-truck `) != 1 || strings.Contains(b, "não está mais no mapa") {
		t.Errorf("recarga da janela: %s", b)
	}
	// Sem o Mapa de Entregas: recusa, com o aviso.
	op := a.usuario("op", "senha-de-teste-1", store.PerfilOperador)
	if rec := a.req(&op, "GET", rota(com), "", hx); rec.Code != 403 || !strings.Contains(rec.Header().Get("HX-Trigger"), "Mapa de Entregas") {
		t.Errorf("sem o mapa: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	// Sem o painel, nem a rota.
	vis := a.usuario("vis", "senha-de-teste-1", store.PerfilVisualizacao)
	if rec := a.req(&vis, "GET", rota(com), "", hx); rec.Code == 200 {
		t.Errorf("sem o painel: %d", rec.Code)
	}
	if rec := a.req(&u, "GET", "/viagens/999999/mapa", "", hx); rec.Code == 200 {
		t.Errorf("linha que não existe: %d", rec.Code)
	}
	// A tela do mapa continua inteira, com todas as viagens.
	b = a.req(&u, "GET", "/mapa", "", nil).Body.String()
	if !strings.Contains(b, "<html") || strings.Contains(b, "mapaOverlay") || strings.Count(b, `class="mpa-truck `) != 3 || !strings.Contains(b, "mpa-kpis") || !strings.Contains(b, "data-mpa-mercado") {
		t.Errorf("tela do mapa: %s", b)
	}
	if b := a.req(&u, "GET", "/mapa", "", recarga).Body.String(); strings.Contains(b, "<html") || strings.Count(b, `class="mpa-truck `) != 3 {
		t.Errorf("miolo do mapa: %s", b)
	}
}

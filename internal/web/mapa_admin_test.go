package web

import (
	"context"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"aslam/internal/domain"
	"aslam/internal/rastreio"
	"aslam/internal/store"
)

// Período do mapa, sem escolha de mês nem de semana: as viagens do mês
// atual e as do mês anterior ainda não entregues.
func TestMapaPeriodo(t *testing.T) {
	velho := domain.Now
	domain.Now = func() time.Time { return time.Date(2026, 7, 5, 10, 0, 0, 0, domain.Loc) }
	t.Cleanup(func() { domain.Now = velho })
	ctx := context.Background()
	a := novoAmbiente(t, Config{})
	docs := []struct {
		mes      int
		ae, sit  string
		uf       string
		entregue bool
	}{
		{6, "J1", "EM VIAGEM", "SP", false},        // junho, aberta: entra
		{6, "J2", "ENTREGUE/COLETADO", "PR", true}, // junho, entregue: fora
		{7, "L1", "EM VIAGEM", "MG", false},        // julho: entra
		{7, "L2", "ENTREGUE/COLETADO", "GO", true}, // julho, entregue: entra
	}
	if err := a.st.Write(ctx, store.Actor{Nome: "t"}, func(tx *store.Tx) error {
		for i, d := range docs {
			if err := tx.EnsureComp(store.Comp{Ano: 2026, Mes: d.mes}); err != nil {
				return err
			}
			if err := tx.InsertTrip(&domain.Trip{Ano: 2026, Mes: d.mes, Ordem: int64(i + 1), CidadeOrigem: "SINOP", AutEmbarque: d.ae, Situacao: d.sit,
				SituacaoTempoEntregaTratativa: "NO PRAZO", Documento: strconv.Itoa(100 + i), Destinatario: "CLIENTE", EstadoDestinatario: d.uf}, "teste"); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	v, err := a.srv.buildMapa(ctx, url.Values{"c": {"2026-06"}, "sem": {"23"}}) // o endereço antigo não muda o período
	if err != nil {
		t.Fatal(err)
	}
	var aes []string
	for _, mv := range v.Viagens {
		aes = append(aes, mv.AE)
	}
	if strings.Join(aes, ",") != "J1,L1,L2" && strings.Join(aes, ",") != "L1,L2,J1" {
		t.Errorf("viagens do mapa: %v", aes)
	}
	if v.Total != 3 || v.Comps != "2026-06 2026-07" || v.Escopo != "Julho e abertas de junho" {
		t.Errorf("período: total %d, competências %q, escopo %q", v.Total, v.Comps, v.Escopo)
	}
}

// Administração do mapa: só os administradores do sistema (acesso total a
// Usuários) marcam o que cada usuário (ativo, com acesso ao mapa) vê; sem
// marcar, o mapa com a busca, os dois mercados e nada mais.
func TestMapaAdmin(t *testing.T) {
	noFimDeJunho(t)
	ctx := context.Background()
	a := novoAmbiente(t, Config{})
	adm := a.usuario("adm", "senha-de-teste-1", store.PerfilAdmin)
	vis := a.usuario("vis", "senha-de-teste-1", store.PerfilVisualizacao)
	oper := a.usuario("oper", "senha-de-teste-1", store.PerfilOperador)
	inativo := a.usuario("inativo", "senha-de-teste-1", store.PerfilVisualizacao)
	if err := a.st.UpdateUser(ctx, store.Actor{Nome: "t"}, inativo.u.ID, "inativo", store.PerfilVisualizacao, false, map[string]int{"mapa": 1}); err != nil {
		t.Fatal(err)
	}
	// Vê Usuários, mas não é administrador do sistema (sem acesso total).
	consulta := a.usuario("consulta", "senha-de-teste-1", store.PerfilVisualizacao)
	if err := a.st.UpdateUser(ctx, store.Actor{Nome: "t"}, consulta.u.ID, "consulta", store.PerfilVisualizacao, true, map[string]int{"mapa": 1, "admin_usuarios": 1}); err != nil {
		t.Fatal(err)
	}
	if mustTela(t, "mapa").NivelValido(store.AcessoTotal) {
		t.Error("a tela do mapa ainda tem Acesso total")
	}

	// Sem configurar: o mapa com a busca (para todos), sem MI/ME, km nem
	// relatório; o filtro de mercado no endereço não vale (os dois mercados).
	b := a.req(&vis, "GET", "/mapa?mi=0", "", nil).Body.String()
	if !strings.Contains(b, `id="mapa"`) || !strings.Contains(b, `id="mpaBusca"`) || strings.Contains(b, "data-mpa-mercado") || !strings.Contains(b, `data-mi="1"`) ||
		strings.Contains(b, "data-mpa-relatorio-km") || strings.Contains(b, `href="/mapa/admin"`) {
		t.Error("usuário não configurado: busca, mercado ou itens do mapa")
	}
	// O mapa tem a tela cheia e não tem mais o Atualizado nem o botão de
	// recarregar.
	if !strings.Contains(b, "data-mpa-tela-cheia") || strings.Contains(b, "Atualizado às") || strings.Contains(b, "data-mpa-recarregar") {
		t.Error("tela cheia ou Atualizado do mapa")
	}
	if rec := a.req(&vis, "POST", "/mapa/relatorio-km", "", nil); rec.Code == 200 {
		t.Error("Relatório de Km sem o item")
	}
	for _, s := range []sessaoTeste{vis, consulta} {
		if rec := a.req(&s, "GET", "/mapa/admin", "", nil); rec.Code == 200 {
			t.Errorf("administração do mapa aberta para %s (não é administrador do sistema)", s.u.Login)
		}
		if b := a.req(&s, "GET", "/mapa", "", nil).Body.String(); strings.Contains(b, `href="/mapa/admin"`) {
			t.Errorf("engrenagem da administração do mapa para %s", s.u.Login)
		}
	}

	// O painel: só os ativos com acesso ao mapa.
	b = a.req(&adm, "GET", "/mapa/admin", "", nil).Body.String()
	if !strings.Contains(b, "O que cada usuário vê no mapa") || !strings.Contains(b, ">vis<") || !strings.Contains(b, ">adm<") ||
		strings.Contains(b, ">oper<") || strings.Contains(b, ">inativo<") || !strings.Contains(b, `name="i_`+strconv.FormatInt(vis.u.ID, 10)+`" value="mapa_mi"`) || strings.Contains(b, "mapa_busca") || strings.Contains(b, ">Buscar entrega</th>") {
		t.Errorf("painel do mapa: %s", b)
	}
	if mb := a.req(&adm, "GET", "/mapa", "", nil).Body.String(); !strings.Contains(mb, `href="/mapa/admin"`) {
		t.Error("mapa sem o botão da administração para o administrador do sistema")
	}

	// Gravar: MI e ME para vis; item estranho e usuário fora da lista
	// (operador) não passam; quem não é administrador do sistema não grava.
	vid, oid := strconv.FormatInt(vis.u.ID, 10), strconv.FormatInt(oper.u.ID, 10)
	form := url.Values{"csrf": {adm.csrf}, "u": {vid, oid, strconv.FormatInt(adm.u.ID, 10)},
		"i_" + vid: {"mapa_busca", "mapa_mi", "mapa_me", "mapa"}, "i_" + oid: {"mapa_km_percorrido"}} // mapa_busca e mapa: não são itens
	if rec := a.req(&vis, "POST", "/mapa/admin", form.Encode(), nil); rec.Code == 303 && rec.Header().Get("Location") == "/mapa/admin" {
		t.Error("quem só vê o mapa gravou a administração")
	}
	if rec := a.req(&adm, "POST", "/mapa/admin", form.Encode(), nil); rec.Code != 303 || rec.Header().Get("Location") != "/mapa/admin" {
		t.Fatalf("gravar: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	v, _ := a.st.UserByID(ctx, vis.u.ID)
	o, _ := a.st.UserByID(ctx, oper.u.ID)
	ad, _ := a.st.UserByID(ctx, adm.u.ID)
	if !v.Pode("mapa_mi", 1) || !v.Pode("mapa_me", 1) || v.Pode("mapa_km_percorrido", 1) || v.Nivel("mapa") != 1 || o.Pode("mapa_km_percorrido", 1) || ad.Pode("mapa_mi", 1) {
		t.Errorf("gravado: vis %v, oper %v, adm %v", v.Acessos, o.Acessos, ad.Acessos)
	}
	b = a.req(&vis, "GET", "/mapa?mi=0", "", nil).Body.String()
	if !strings.Contains(b, `id="mpaBusca"`) || !strings.Contains(b, `data-mpa-mercado="me" checked`) || !strings.Contains(b, `data-mi="0"`) || strings.Contains(b, "data-mpa-relatorio-km") {
		t.Error("depois de marcar MI e ME, o usuário não vê as caixinhas")
	}
}

func mustTela(t *testing.T, k string) store.Tela {
	t.Helper()
	tl, ok := store.TelaPorKey(k)
	if !ok {
		t.Fatalf("tela %s", k)
	}
	return tl
}

// MI e ME restringem o mercado do usuário: com os dois, as caixinhas
// filtram; com um só, o mapa só tem aquele mercado (sem caixinhas, e o
// endereço não muda); sem nenhum, tudo, sem caixinhas.
func TestMapaMercadoRestrito(t *testing.T) {
	noFimDeJunho(t)
	ctx := context.Background()
	a := novoAmbiente(t, Config{})
	docs := []struct{ ae, dest, uf string }{
		{"A1", "CLIENTE 1", "SP"},
		{"A2", "CLIENTE 2", "MG"},
		{"A3", "COMPANHIA DOCAS DO ESTADO DE SÃO PAULO", "SP"},
	}
	if err := a.st.Write(ctx, store.Actor{Nome: "t"}, func(tx *store.Tx) error {
		if err := tx.EnsureComp(store.Comp{Ano: 2026, Mes: 6}); err != nil {
			return err
		}
		for i, d := range docs {
			if err := tx.InsertTrip(&domain.Trip{Ano: 2026, Mes: 6, Ordem: int64(i + 1), CidadeOrigem: "SINOP", AutEmbarque: d.ae, Situacao: "EM VIAGEM",
				SituacaoTempoEntregaTratativa: "NO PRAZO", Documento: strconv.Itoa(100 + i), Destinatario: d.dest, EstadoDestinatario: d.uf}, "teste"); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	viagens := func(b string) string {
		const marca = `<i></i>Viagens</span><b>`
		i := strings.Index(b, marca)
		if i < 0 {
			return "?"
		}
		b = b[i+len(marca):]
		return b[:strings.Index(b, "<")]
	}
	for _, c := range []struct {
		itens         []string
		url, total    string
		caixas, temME bool
	}{
		{nil, "/mapa?me=0", "3", false, true},                      // nenhum: tudo, o endereço não vale
		{[]string{"mapa_mi"}, "/mapa?mi=0", "2", false, false},     // só MI
		{[]string{"mapa_me"}, "/mapa", "1", false, true},           // só ME
		{[]string{"mapa_mi", "mapa_me"}, "/mapa", "3", true, true}, // os dois: caixinhas
		{[]string{"mapa_mi", "mapa_me"}, "/mapa?mi=0", "1", true, true},
	} {
		u := a.usuario("u"+strconv.Itoa(len(c.itens))+strings.Join(c.itens, "")+strings.ReplaceAll(c.url, "?", ""), "senha-de-teste-1", store.PerfilVisualizacao)
		a.itensMapa(u, c.itens...)
		b := a.req(&u, "GET", c.url, "", nil).Body.String()
		if got := viagens(b); got != c.total || strings.Contains(b, "data-mpa-mercado") != c.caixas || strings.Contains(b, `data-busca="AE A3`) != c.temME {
			t.Errorf("itens %v em %s: %s viagens (quer %s), caixinhas %v", c.itens, c.url, got, c.total, strings.Contains(b, "data-mpa-mercado"))
		}
	}
	// O painel tem as duas colunas, sem a busca (que é de todos).
	adm := a.usuario("adm", "senha-de-teste-1", store.PerfilAdmin)
	if b := a.req(&adm, "GET", "/mapa/admin", "", nil).Body.String(); !strings.Contains(b, ">MI</th>") || !strings.Contains(b, ">ME</th>") || strings.Contains(b, "Buscar entrega") {
		t.Error("painel sem as colunas MI e ME (ou com a busca)")
	}
}

// AEs em vermelho no topo: só as em trânsito (Em viagem e Em atraso) com a
// Última posição parada; no cliente, o caminhão fica parado mesmo.
func TestMapaParadasEmTransito(t *testing.T) {
	noFimDeJunho(t)
	ctx := context.Background()
	a := novoAmbiente(t, Config{})
	rb, err := rastreio.Abrir(filepath.Join(t.TempDir(), "rastreio.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer rb.Fechar()
	a.srv.UsarRastreio(rb)
	docs := []struct{ ae, sit, tempo string }{
		{"37000001", "EM VIAGEM", "NO PRAZO"},          // em viagem
		{"37000002", "EM VIAGEM", "ATRASADA"},          // em atraso
		{"37000003", "CHEGADA AO CLIENTE", "NO PRAZO"}, // no cliente
		{"37000004", "EM VIAGEM", "POSSÍVEL ATRASO"},   // em viagem (possível atraso)
	}
	if err := a.st.Write(ctx, store.Actor{Nome: "t"}, func(tx *store.Tx) error {
		if err := tx.EnsureComp(store.Comp{Ano: 2026, Mes: 6}); err != nil {
			return err
		}
		for i, d := range docs {
			if err := tx.InsertTrip(&domain.Trip{Ano: 2026, Mes: 6, Ordem: int64(i + 1), CidadeOrigem: "SINOP", AutEmbarque: d.ae, Situacao: d.sit,
				SituacaoTempoEntregaTratativa: d.tempo, Documento: strconv.Itoa(100 + i), Destinatario: "CLIENTE", EstadoDestinatario: "SP"}, "teste"); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	em := time.Date(2026, 6, 30, 9, 0, 0, 0, domain.Loc)
	lat, lng := -23.5, -46.6
	for i := 0; i < 2; i++ {
		id, err := rb.IniciarConsulta(ctx, em.Add(time.Duration(i)*40*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range docs {
			if _, err := rb.Gravar(ctx, id, rastreio.Leitura{AE: d.ae, LidaEm: em, UltimaEm: &em, UltimaLat: &lat, UltimaLng: &lng}, rastreio.Viagem{AE: d.ae}); err != nil {
				t.Fatal(err)
			}
		}
	}
	adm := a.usuario("adm", "senha-de-teste-1", store.PerfilAdmin)
	a.itensMapa(adm, "mapa_paradas")
	b := a.req(&adm, "GET", "/mapa", "", nil).Body.String()
	i, j := strings.Index(b, `class="mpa-paradas"`), strings.Index(b, `class="mpa-upd"`)
	if i < 0 || j < i {
		t.Fatal("mapa sem as AEs paradas")
	}
	p := b[i:j]
	if strings.Count(p, `class="mpa-ae"`) != 3 || !strings.Contains(p, `data-mpa-destacar="37000001" title="AE 37000001: a Última posição da OpenTech não mudou desde a consulta anterior (posição de 30/06 09:00). Clique para destacar a viagem no mapa.">37000001</button>`) || !strings.Contains(p, ">37000002</button>") ||
		!strings.Contains(p, ">37000004</button>") || strings.Contains(p, "37000003") || !strings.Contains(b, "Posição sem atualização") {
		t.Errorf("AEs paradas no topo: %s", p)
	}
}

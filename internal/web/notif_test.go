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
	"aslam/internal/ops"
	"aslam/internal/rastreio"
	"aslam/internal/store"
)

// relogio: o relógio do sistema numa hora fixa (a auditoria e as consultas
// usam domain.Now).
func relogio(t *testing.T, h time.Time) {
	t.Helper()
	velho := domain.Now
	domain.Now = func() time.Time { return h }
	t.Cleanup(func() { domain.Now = velho })
}

// sincronizar grava notas como a sincronização com a OpenTech (a mesma ação
// na auditoria), na hora dada.
func sincronizar(t *testing.T, st *store.Store, em time.Time, notas ...ops.Nota) {
	t.Helper()
	relogio(t, em)
	if _, err := ops.ImportarNotas(context.Background(), st, store.Actor{Nome: "OpenTech"}, store.CompOf(em), notas, "sincronizar_opentech", "t"); err != nil {
		t.Fatal(err)
	}
}

func notaSync(ae, doc, sit, dest, cheg string, prevIni time.Time) ops.Nota {
	return ops.Nota{"autEmbarque": ae, "documento": doc, "situacao": sit, "destinatario": dest, "cidadeDestinatario": "SAO PAULO", "estadoDestinatario": "SP",
		"previsaoInicio": prevIni.Format("02/01/2006 15:04:05"), "chegadaCliente": cheg}
}

// O sino do painel: a lista acumulada das consultas que mudaram o painel nos
// últimos 5 dias, o número das não vistas (por pessoa) e os registros de
// cada consulta; só para quem tem acesso total ao painel.
func TestNotifConsulta(t *testing.T) {
	ctx := context.Background()
	a := novoAmbiente(t, Config{})
	adm := a.usuario("adm", "senha-de-teste-1", store.PerfilAdmin)
	edi := a.usuario("edi", "senha-de-teste-1", store.PerfilOperador)
	if err := a.st.UpdateUser(ctx, store.Actor{Nome: "t"}, edi.u.ID, "Edi", store.PerfilOperador, true, map[string]int{"painel": 2}); err != nil {
		t.Fatal(err)
	}
	// Sem o rastreio ligado: o sino some (resposta vazia).
	if rec := a.req(&adm, "GET", "/painel/consulta", "", nil); rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != "" {
		t.Errorf("sino sem o rastreio: %d %q", rec.Code, rec.Body.String())
	}
	rb, err := rastreio.Abrir(filepath.Join(t.TempDir(), "rastreio.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer rb.Fechar()
	a.srv.UsarRastreio(rb)

	dia := time.Date(2026, 10, 30, 0, 0, 0, 0, domain.Loc)
	at := func(h, m int) time.Time { return dia.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute) }
	relogio(t, at(9, 0))
	if b := a.req(&adm, "GET", "/", "", nil).Body.String(); !strings.Contains(b, `id="notifConsulta" hx-get="/painel/consulta"`) {
		t.Error("painel sem o sino para quem tem acesso total")
	}
	if b := a.req(&edi, "GET", "/", "", nil).Body.String(); strings.Contains(b, "notifConsulta") {
		t.Error("sino para quem só edita o painel")
	}
	if rec := a.req(&edi, "GET", "/painel/consulta", "", nil); rec.Code == 200 {
		t.Error("sino lido por quem só edita o painel")
	}
	if b := a.req(&adm, "GET", "/painel/consulta", "", nil).Body.String(); !strings.Contains(b, "Nenhuma consulta incluiu ou atualizou registros") || strings.Contains(b, "data-notif-badge") {
		t.Errorf("sino sem consulta: %s", b)
	}

	consulta := func(inicio, em time.Time, p rastreio.ResumoPainel, erro string) int64 {
		t.Helper()
		id, err := rb.IniciarConsulta(ctx, em)
		if err != nil {
			t.Fatal(err)
		}
		if err := rb.GravarPainel(ctx, id, p, erro, inicio); err != nil {
			t.Fatal(err)
		}
		return id
	}
	// Uma consulta de 6 dias atrás (fora do sino); a das 10:00 incluiu duas
	// notas; a das 10:40 atualizou uma; a das 11:20 não mudou nada (fora);
	// a das 12:00 falhou.
	consulta(at(10, 0).AddDate(0, 0, -6), at(10, 1).AddDate(0, 0, -6), rastreio.ResumoPainel{Novas: 3}, "")
	sincronizar(t, a.st, at(10, 0), notaSync("100", "D1", "EM VIAGEM", "CLIENTE A", "", dia), notaSync("200", "D2", "EM VIAGEM", "CLIENTE B", "", dia))
	c1 := consulta(at(10, 0), at(10, 1), rastreio.ResumoPainel{Novas: 2}, "")
	sincronizar(t, a.st, at(10, 40), notaSync("100", "D1", "CHEGADA AO CLIENTE", "CLIENTE A", "30/10/2026 10:30:00", dia))
	c2 := consulta(at(10, 40), at(10, 41), rastreio.ResumoPainel{Alteradas: 1}, "")
	consulta(at(11, 20), at(11, 21), rastreio.ResumoPainel{}, "")
	c4 := consulta(at(12, 0), at(12, 1), rastreio.ResumoPainel{}, "relação de AEs: fora do ar")
	relogio(t, at(12, 5))

	b := a.req(&adm, "GET", "/painel/consulta", "", nil).Body.String()
	if strings.Count(b, `class="notif-item nova`) != 3 || !strings.Contains(b, `data-notif-badge>3</span>`) || !strings.Contains(b, `data-ultima="`+strconv.FormatInt(c4, 10)+`"`) ||
		!strings.Contains(b, ">2 registros novos incluídos<") || !strings.Contains(b, ">1 registro atualizado<") ||
		!strings.Contains(b, "O painel não foi atualizado") || !strings.Contains(b, `hx-get="/painel/consulta/`+strconv.FormatInt(c1, 10)+`"`) ||
		strings.Contains(b, "3 registros novos") {
		t.Errorf("sino com as consultas: %s", b)
	}
	// Abrir o sino: as vistas não contam mais (por pessoa).
	if rec := a.req(&adm, "POST", "/painel/consulta/vistas", url.Values{"ate": {strconv.FormatInt(c4, 10)}}.Encode(), nil); rec.Code != 204 {
		t.Fatalf("marcar vistas: %d", rec.Code)
	}
	if b := a.req(&adm, "GET", "/painel/consulta", "", nil).Body.String(); strings.Contains(b, "data-notif-badge") || strings.Contains(b, "notif-item nova") || strings.Count(b, `<li><button type="button" class="notif-item`) != 3 {
		t.Errorf("sino depois de visto: %s", b)
	}
	if rec := a.req(&edi, "POST", "/painel/consulta/vistas", "ate=1", nil); rec.Code == 204 {
		t.Error("vistas gravadas por quem não tem o sino")
	}

	// Os registros de cada consulta, pela auditoria.
	b = a.req(&adm, "GET", "/painel/consulta/"+strconv.FormatInt(c1, 10), "", nil).Body.String()
	if strings.Count(b, `tone-pos">Novo`) != 2 || !strings.Contains(b, `href="/?c=2026-10&amp;q=D1"`) || !strings.Contains(b, "Consulta à OpenTech · 30/10 10:01") {
		t.Errorf("registros da 1ª consulta: %s", b)
	}
	b = a.req(&adm, "GET", "/painel/consulta/"+strconv.FormatInt(c2, 10), "", nil).Body.String()
	if !strings.Contains(b, `tone-info">Atualizado`) || strings.Contains(b, ">D2<") || !strings.Contains(b, "Situação") || !strings.Contains(b, "Chegada") {
		t.Errorf("registros da 2ª consulta: %s", b)
	}
	if rec := a.req(&adm, "GET", "/painel/consulta/999", "", nil); rec.Code != 404 {
		t.Errorf("consulta inexistente: %d", rec.Code)
	}
}

// O sino do mapa: as notas que chegaram ao cliente (pela sincronização) nos
// últimos 5 dias, dos mercados que a pessoa vê; só com o item
// "Notificações de chegada".
func TestNotifChegadas(t *testing.T) {
	a := novoAmbiente(t, Config{})
	adm := a.usuario("adm", "senha-de-teste-1", store.PerfilAdmin)
	a.itensMapa(adm, "mapa_chegadas")
	mi := a.usuario("mi", "senha-de-teste-1", store.PerfilVisualizacao)
	a.itensMapa(mi, "mapa_chegadas", "mapa_mi")
	vis := a.usuario("vis", "senha-de-teste-1", store.PerfilVisualizacao)

	dia := time.Date(2026, 10, 30, 0, 0, 0, 0, domain.Loc)
	at := func(h, m int) time.Time { return dia.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute) }
	sincronizar(t, a.st, at(8, 0),
		notaSync("100", "D1", "EM VIAGEM", "CLIENTE A", "", dia),
		notaSync("300", "D3", "EM VIAGEM", "COMPANHIA DOCAS DO ESTADO DE SÃO PAULO", "", dia))
	// A D1 e a D3 (Docas: mercado externo) chegam; a D4 entra já chegada; a
	// D5 tem a chegada digitada à mão (não é notificação).
	sincronizar(t, a.st, at(10, 0),
		notaSync("100", "D1", "CHEGADA AO CLIENTE", "CLIENTE A", "30/10/2026 09:50:00", dia),
		notaSync("300", "D3", "CHEGADA AO CLIENTE", "COMPANHIA DOCAS DO ESTADO DE SÃO PAULO", "30/10/2026 09:40:00", dia),
		notaSync("400", "D4", "CHEGADA AO CLIENTE", "CLIENTE D", "30/10/2026 09:30:00", dia))
	relogio(t, at(10, 5))

	if b := a.req(&adm, "GET", "/mapa", "", nil).Body.String(); !strings.Contains(b, `id="notifChegadas" hx-get="/mapa/chegadas"`) {
		t.Error("mapa sem o sino de chegadas")
	}
	if b := a.req(&vis, "GET", "/mapa", "", nil).Body.String(); strings.Contains(b, "notifChegadas") {
		t.Error("sino de chegadas sem o item")
	}
	if rec := a.req(&vis, "GET", "/mapa/chegadas", "", nil); rec.Code != 403 {
		t.Errorf("chegadas sem o item: %d", rec.Code)
	}
	b := a.req(&adm, "GET", "/mapa/chegadas", "", nil).Body.String()
	if strings.Count(b, "notif-item nova") != 3 || !strings.Contains(b, "Nota D1 chegou ao cliente") || !strings.Contains(b, `data-mapa-ae="100"`) ||
		!strings.Contains(b, "CLIENTE A · SAO PAULO/SP · AE 100") || !strings.Contains(b, "30/10 09:50") || !strings.Contains(b, "Nota D4 chegou ao cliente") ||
		!strings.Contains(b, `data-notif-badge>3</span>`) {
		t.Errorf("sino de chegadas: %s", b)
	}
	// Só com MI: a Docas (mercado externo) fica de fora.
	if b := a.req(&mi, "GET", "/mapa/chegadas", "", nil).Body.String(); strings.Contains(b, "Nota D3") || !strings.Contains(b, "Nota D1") {
		t.Errorf("chegadas de quem só vê o MI: %s", b)
	}
	// Abrir o sino zera o número de quem abriu, só dele.
	m := regexpUltima(b)
	if rec := a.req(&mi, "POST", "/mapa/chegadas/vistas", "ate="+m, nil); rec.Code != 204 {
		t.Fatalf("vistas: %d", rec.Code)
	}
	if b := a.req(&mi, "GET", "/mapa/chegadas", "", nil).Body.String(); strings.Contains(b, "data-notif-badge") {
		t.Error("número no sino depois de visto")
	}
	if b := a.req(&adm, "GET", "/mapa/chegadas", "", nil).Body.String(); !strings.Contains(b, "data-notif-badge") {
		t.Error("vistas de uma pessoa zeraram o sino de outra")
	}
	if rec := a.req(&vis, "POST", "/mapa/chegadas/vistas", "ate=1", nil); rec.Code != 403 {
		t.Errorf("vistas sem o item: %d", rec.Code)
	}
	// Depois de 5 dias, sai do sino.
	relogio(t, at(10, 5).AddDate(0, 0, 6))
	if b := a.req(&adm, "GET", "/mapa/chegadas", "", nil).Body.String(); strings.Contains(b, `class="notif-item`) {
		t.Errorf("chegada de mais de 5 dias no sino: %s", b)
	}
}

func regexpUltima(b string) string {
	i := strings.Index(b, `data-ultima="`)
	if i < 0 {
		return "0"
	}
	b = b[i+len(`data-ultima="`):]
	return b[:strings.Index(b, `"`)]
}

func TestResumoConsulta(t *testing.T) {
	for _, c := range []struct {
		n, a int
		quer string
	}{{3, 0, "3 registros novos incluídos"}, {1, 0, "1 registro novo incluído"}, {0, 1, "1 registro atualizado"}, {2, 5, "2 registros novos · 5 atualizados"}} {
		if got := resumoConsulta(c.n, c.a); got != c.quer {
			t.Errorf("%d novas, %d alteradas: %q", c.n, c.a, got)
		}
	}
}

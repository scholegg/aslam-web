package webui

import (
	"bytes"
	"compress/zlib"
	"context"
	"io"
	"log"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/charmap"

	"aslam/internal/domain"
	"aslam/internal/store"
	"aslam/internal/web"
	"aslam/internal/wms"
	"aslam/internal/wms/banco"
	"aslam/internal/wms/impressao"
	"aslam/internal/wms/ops"
	webassets "aslam/web"
	wmsassets "aslam/web/wms"
)

func textoPDF(t *testing.T, pdf []byte) string {
	t.Helper()
	var sb strings.Builder
	for _, m := range regexp.MustCompile(`(?s)stream\n(.*?)\nendstream`).FindAllSubmatch(pdf, -1) {
		r, err := zlib.NewReader(bytes.NewReader(m[1]))
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r)
		u, _ := charmap.Windows1252.NewDecoder().Bytes(b)
		sb.WriteString(strings.NewReplacer(`\(`, "(", `\)`, ")", `\\`, `\`).Replace(string(u)))
	}
	return sb.String()
}

// Programação de carregamentos (30/11/2026): o Tipo de carregamento é
// obrigatório na Nova carga (PCP), com o Destino; o Tipo de veículo é da
// Mesa de Contratação; o botão Imprimir gera a folha A4 deitada em PDF com
// as cargas da tela, nas seções do tipo, com o status e a última
// observação, as observações do embarque e os pesos de referência.
func TestProgramacaoImpressa(t *testing.T) {
	ctx := context.Background()
	velho := domain.Now
	domain.Now = func() time.Time { return time.Date(2026, 11, 30, 10, 0, 0, 0, domain.Loc) }
	defer func() { domain.Now = velho }()

	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "aslam.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	wb, err := banco.Abrir(filepath.Join(dir, "wms.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer wb.Fechar()
	srv, err := web.New(web.Config{Addr: ":0"}, st, webassets.FS, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	srv.AdicionarModulo(Novo(ops.Novo(wb), st, wmsassets.FS, dir))
	h := srv.Handler()
	entrar := func(login, perfil string) *cliente {
		u, err := st.CreateUser(ctx, store.Actor{Nome: "t"}, login, "Nome "+login, "senha-de-teste-1", perfil, false)
		if err != nil {
			t.Fatal(err)
		}
		tok, _ := st.CreateSession(ctx, u, time.Hour, "", "")
		sess, _ := st.SessionByToken(ctx, tok)
		return &cliente{t: t, h: h, tok: tok, csrf: sess.CSRF}
	}
	adm := entrar("admin", store.PerfilAdmin)
	cadastro := func(login, grupo, unidade string) *cliente {
		c := entrar(login, store.PerfilOperador)
		if rec := adm.post("/wms/admin/usuarios", url.Values{"login": {login}, "grupo": {grupo}, "unidade": {unidade}, "ativo": {"1"}}); rec.Code != http.StatusSeeOther {
			t.Fatalf("cadastro de %s: %d", login, rec.Code)
		}
		nivelWMS(t, st, login, store.Edicao)
		return c
	}
	pcp := cadastro("paula", wms.GrupoPCP, "Sinop - MT")
	mesa := cadastro("marta", wms.GrupoMesa, "Sinop - MT")

	// A Nova carga traz o Tipo de carregamento (lista) e o Destino.
	b := pcp.do("GET", "/wms/cargas/nova", nil, "", true).Body.String()
	if !strings.Contains(b, `name="tipo_carregamento"`) || !strings.Contains(b, `<option value="Carne com osso"`) || !strings.Contains(b, `name="destino"`) ||
		strings.Contains(b, `name="tipo_veiculo"`) {
		t.Fatal("Nova carga sem o tipo e o destino (ou com o tipo de veículo, que é da Mesa)")
	}
	nova := url.Values{"mercado": {"MI"}, "unidade": {"Sinop - MT"}, "romaneio": {"RM-1"}, "data_carregamento": {"30/11/2026"},
		"cliente": {"Frigo Teste"}, "destino": {"governador valadares - mg"}, "observacoes": {"Inicia em Sinop e finaliza em Matupá"}}
	if rec := pcp.post("/wms/cargas", nova); rec.Code == 200 || !strings.Contains(rec.Header().Get("HX-Trigger"), "Tipo de Carregamento") {
		t.Fatalf("carga sem tipo: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	nova.Set("tipo_carregamento", "Caixaria")
	if rec := pcp.post("/wms/cargas", nova); rec.Code != 200 {
		t.Fatalf("nova carga: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	if c, _ := wb.Carga(ctx, 1); c.V["tipo_carregamento"] != "Caixaria" || c.V["destino"] != "GOVERNADOR VALADARES - MG" {
		t.Fatalf("campos novos: %v", c.V)
	}
	// Uma segunda, de carne com osso, e uma terceira sem tipo (de antes).
	nova2 := url.Values{"mercado": {"ME"}, "unidade": {"Sinop - MT"}, "romaneio": {"RM-2"}, "data_carregamento": {"30/11/2026"},
		"cliente": {"Exportadora X"}, "destino": {"Egito"}, "tipo_carregamento": {"Carne com osso"}}
	if rec := pcp.post("/wms/cargas", nova2); rec.Code != 200 {
		t.Fatalf("nova carga 2: %d", rec.Code)
	}
	if err := wb.Escrever(ctx, banco.Autor{Login: "t"}, func(tx *banco.Tx) error {
		_, err := tx.InserirCarga(&wms.Carga{V: map[string]string{"unidade": "Sinop - MT", "data_carregamento": "2026-11-30", "romaneio": "RM-3", "cliente": "ANTIGA"}})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// O Tipo de veículo é da Mesa (janela Transporte); o PCP não o altera.
	if rec := pcp.post("/wms/cargas/1/campo", url.Values{"campo": {"tipo_veiculo"}, "valor": {"Carreta"}, "orig": {""}}); rec.Code == 200 {
		t.Error("PCP alterou o tipo de veículo")
	}
	if b := mesa.do("GET", "/wms/cargas/1/transporte", nil, "", true).Body.String(); !strings.Contains(b, `name="tipo_veiculo"`) {
		t.Error("janela Transporte sem o tipo de veículo")
	}
	if rec := mesa.post("/wms/cargas/1/campo", url.Values{"campo": {"tipo_veiculo"}, "valor": {"carreta"}, "orig": {""}}); rec.Code != 200 {
		t.Fatalf("tipo de veículo pela Mesa: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	if rec := pcp.post("/wms/cargas/1/observacoes", url.Values{"unidade": {"Sinop - MT"}, "texto": {"Ag CTe e DCPOA"}}); rec.Code != 200 {
		t.Fatalf("observação: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	// Carga MI (a 1): o container não se aplica — inativo na janela
	// Transporte, na linha e no painel; "Não aplicável" na folha.
	b = mesa.do("GET", "/wms/cargas/1/transporte", nil, "", true).Body.String()
	if strings.Contains(b, `name="container"`) || !strings.Contains(b, `class="edit-input wms-na" disabled placeholder="Não aplicável"`) {
		t.Error("janela Transporte da carga MI com o container ativo")
	}
	if b := mesa.do("GET", "/wms/cargas/1", nil, "", true).Body.String(); !strings.Contains(b, `placeholder="Não aplicável"`) {
		t.Error("painel da carga MI sem o container inativo")
	}
	if b := mesa.do("GET", "/wms/tabela?u=*", nil, "", true).Body.String(); !strings.Contains(b, `wms-in-ctr na"`) {
		t.Error("linha da carga MI sem o container inativo")
	}
	if rec := mesa.post("/wms/cargas/1/campo", url.Values{"campo": {"container"}, "valor": {"TSTU1234567"}, "orig": {""}}); rec.Code == 200 {
		t.Error("container gravado na carga MI")
	}
	if rec := mesa.post("/wms/cargas/2/campo", url.Values{"campo": {"container"}, "valor": {"TSTU1234567"}, "orig": {""}}); rec.Code != 200 {
		t.Errorf("container na carga ME: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	// Pesos de referência (lista), na ordem em que foram incluídos.
	for _, v := range []string{"CARRETA: 50.925", "MÉXICO: 27.000 LÍQUIDO"} {
		if rec := adm.post("/wms/admin/listas", url.Values{"lista": {"pesos_referencia"}, "valor": {v}}); rec.Code != http.StatusSeeOther {
			t.Fatalf("lista de pesos: %d", rec.Code)
		}
	}

	// A tela tem o botão; a folha é um PDF com as cargas da tela.
	if b := pcp.do("GET", "/wms", nil, "", false).Body.String(); !strings.Contains(b, `id="wmsImprimir"`) {
		t.Error("tela sem o botão Imprimir")
	}
	rec := pcp.do("GET", "/wms/imprimir?u="+url.QueryEscape("Sinop - MT"), nil, "", false)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/pdf" || !strings.HasPrefix(rec.Body.String(), "%PDF") {
		t.Fatalf("imprimir: %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	txt := textoPDF(t, rec.Body.Bytes())
	for _, s := range []string{"PROGRAMAÇÃO DE CARREGAMENTOS UNIDADE SINOP 30/11/2026", "CARREGAMENTO CARNE COM OSSO", "CARREGAMENTO CAIXARIA",
		"CARREGAMENTOS SEM TIPO", "CARRETA", "EGITO", "DCPOA", "APLICÁVEL", "TSTU1234567", "INICIA EM SINOP E FINALIZA EM MATUPÁ", "27.000 LÍQUIDO", "Emitido em 30/11/2026 10:00 por Nome paula"} {
		if !strings.Contains(txt, s) {
			t.Errorf("folha sem %q", s)
		}
	}
	// Carne com osso antes de Caixaria (a ordem da lista), sem tipo no fim.
	if a, c, s := strings.Index(txt, "CARREGAMENTO CARNE COM OSSO"), strings.Index(txt, "CARREGAMENTO CAIXARIA"), strings.Index(txt, "CARREGAMENTOS SEM TIPO"); !(a < c && c < s) {
		t.Errorf("ordem das seções: %d %d %d", a, c, s)
	}
	// Os filtros da tela valem na folha.
	txt = textoPDF(t, pcp.do("GET", "/wms/imprimir?u=*&q=exportadora", nil, "", false).Body.Bytes())
	if !strings.Contains(txt, `busca "exportadora"`) || !strings.Contains(txt, "EGITO") || strings.Contains(txt, "CAIXARIA") {
		t.Error("folha não seguiu a busca da tela")
	}
	if txt := textoPDF(t, pcp.do("GET", "/wms/imprimir?u=*&q=nada-disso", nil, "", false).Body.Bytes()); !strings.Contains(txt, "Nenhuma carga com os filtros da tela.") {
		t.Error("folha vazia sem o aviso")
	}
	if txt := textoPDF(t, pcp.do("GET", "/wms/imprimir?u="+url.QueryEscape("Matupá - MT"), nil, "", false).Body.Bytes()); strings.Contains(txt, "EGITO") {
		t.Error("folha de Matupá com carga de Sinop")
	}
}

// As seções: os tipos na ordem da lista, as transferências depois do
// primeiro com carga, as sem tipo no fim; os pesos de veículo em azul.
func TestOrdemDasSecoesEPesos(t *testing.T) {
	l := []impressao.Linha{{}}
	sec := map[string][]impressao.Linha{"CARREGAMENTO CAIXARIA": l, "CARREGAMENTO CARNE COM OSSO": l, secaoTransferencias: l, secaoSemTipo: l, "CARREGAMENTO MIÚDOS": l}
	got := strings.Join(ordemSecoes([]string{"Carne com osso", "Caixaria"}, sec), " | ")
	want := "CARREGAMENTO CARNE COM OSSO | " + secaoTransferencias + " | CARREGAMENTO CAIXARIA | CARREGAMENTO MIÚDOS | " + secaoSemTipo
	if got != want {
		t.Errorf("ordem:\n%s\nquer\n%s", got, want)
	}
	delete(sec, "CARREGAMENTO CARNE COM OSSO")
	if got := ordemSecoes([]string{"Carne com osso", "Caixaria"}, sec); got[0] != "CARREGAMENTO CAIXARIA" || got[1] != secaoTransferencias {
		t.Errorf("sem carne com osso: %v", got)
	}
	ps := pesosReferencia([]string{"Carreta: 50.925", "MÉXICO: 27.000 LÍQUIDO", "SEM PESO", ": vazio"}, []string{"Carreta", "Container"})
	if len(ps) != 3 || !ps[0].Veiculo || ps[0].Valor != "50.925" || ps[1].Veiculo || ps[2].Nome != "SEM PESO" || ps[2].Valor != "" {
		t.Errorf("pesos: %+v", ps)
	}
}

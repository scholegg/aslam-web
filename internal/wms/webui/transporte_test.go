package webui

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aslam/internal/domain"
	"aslam/internal/store"
	"aslam/internal/web"
	"aslam/internal/wms"
	"aslam/internal/wms/banco"
	"aslam/internal/wms/ops"
	webassets "aslam/web"
	wmsassets "aslam/web/wms"
)

// Nova carga sem os dados do transporte (desde 24/11/2026) e a janela
// Transporte: Container, placas, Motorista e o contato, Transportador e Número AE, pelo
// botão no painel da carga e na linha, gravados juntos (um campo recusado,
// nenhum gravado), com as permissões de cada grupo.
func TestJanelaTransporte(t *testing.T) {
	ctx := context.Background()
	velho := domain.Now
	domain.Now = func() time.Time { return time.Date(2026, 11, 24, 10, 0, 0, 0, domain.Loc) }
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
		tok, err := st.CreateSession(ctx, u, time.Hour, "", "")
		if err != nil {
			t.Fatal(err)
		}
		sess, _ := st.SessionByToken(ctx, tok)
		return &cliente{t: t, h: h, tok: tok, csrf: sess.CSRF}
	}
	adm := entrar("admin", store.PerfilAdmin)
	port := entrar("joao", store.PerfilOperador)
	fat := entrar("ana", store.PerfilOperador)
	for _, u := range []struct{ login, grupo string }{{"joao", wms.GrupoPortaria}, {"ana", wms.GrupoFaturamento}} {
		if rec := adm.post("/wms/admin/usuarios", url.Values{"login": {u.login}, "grupo": {u.grupo}, "unidade": {"Sinop - MT"}, "ativo": {"1"}}); rec.Code != http.StatusSeeOther {
			t.Fatalf("cadastro de %s: %d", u.login, rec.Code)
		}
		nivelWMS(t, st, u.login, store.Edicao)
	}
	carga := func() *wms.Carga {
		t.Helper()
		c, err := wb.Carga(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

	// A Nova carga não tem mais os dados do transporte, nem os horários.
	b := adm.do("GET", "/wms/cargas/nova", nil, "", true).Body.String()
	for _, k := range []string{"unidade", "data_carregamento", "data_entrega", "romaneio", "volume_previsto", "observacoes"} {
		if !strings.Contains(b, `name="`+k+`"`) {
			t.Errorf("Nova carga sem o campo %s", k)
		}
	}
	for _, k := range append(append([]string{}, camposTransporte...), "h_chegada", "numero_ae") {
		if strings.Contains(b, `name="`+k+`"`) {
			t.Errorf("Nova carga com o campo %s", k)
		}
	}
	// Mesmo enviados, os dados do transporte não entram pela Nova carga.
	if rec := adm.post("/wms/cargas", url.Values{"mercado": {"MI"}, "unidade": {"Sinop - MT"}, "romaneio": {"RM-1"}, "data_carregamento": {"24/11/2026"},
		"placa_cavalo": {"QAB1C23"}, "container": {"TSTU1234567"}}); rec.Code != 200 {
		t.Fatalf("nova carga: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	if c := carga(); c.V["romaneio"] != "RM-1" || c.V["placa_cavalo"] != "" || c.V["container"] != "" {
		t.Errorf("nova carga gravou o transporte: %v", c.V)
	}

	// A janela: o administrador altera os seis; a Portaria, as placas e o
	// Motorista (o resto só para leitura); o Faturamento, nenhum.
	b = adm.do("GET", "/wms/cargas/1/transporte", nil, "", true).Body.String()
	for _, k := range camposTransporte {
		if !strings.Contains(b, `name="`+k+`"`) || !strings.Contains(b, `name="orig_`+k+`"`) {
			t.Errorf("janela do administrador sem o campo %s", k)
		}
	}
	if !strings.Contains(b, `data-modal="wmsTransporte"`) || !strings.Contains(b, "Gravar") {
		t.Error("janela do administrador sem o Gravar")
	}
	b = port.do("GET", "/wms/cargas/1/transporte", nil, "", true).Body.String()
	if !strings.Contains(b, `name="placa_cavalo"`) || !strings.Contains(b, `name="motorista"`) || !strings.Contains(b, `name="contato_motorista"`) ||
		strings.Contains(b, `name="container"`) ||
		strings.Contains(b, `name="transportador"`) || !strings.Contains(b, "Container") {
		t.Error("janela da Portaria: campos editáveis errados")
	}
	// O Número AE saiu da janela (26/11/2026), para todos os grupos.
	if b := adm.do("GET", "/wms/cargas/1/transporte", nil, "", true).Body.String(); strings.Contains(b, "numero_ae") || strings.Contains(b, "Número AE") {
		t.Error("janela Transporte com o Número AE")
	}
	if b := fat.do("GET", "/wms/cargas/1/transporte", nil, "", true).Body.String(); strings.Contains(b, "Gravar") || !strings.Contains(b, "não altera os dados do transporte") {
		t.Error("janela do Faturamento com Gravar, ou sem o aviso")
	}

	// O botão Transporte: no painel e na linha, para quem altera algum dado do transporte.
	if b := port.do("GET", "/wms/cargas/1", nil, "", true).Body.String(); !strings.Contains(b, `hx-get="/wms/cargas/1/transporte"`) {
		t.Error("painel da carga sem o botão Transporte")
	}
	if b := port.do("GET", "/wms/tabela?u=*", nil, "", true).Body.String(); !strings.Contains(b, `class="wms-transp"`) {
		t.Error("linha sem o botão Transporte")
	}
	if b := fat.do("GET", "/wms/tabela?u=*", nil, "", true).Body.String(); strings.Contains(b, `class="wms-transp"`) {
		t.Error("botão Transporte para quem não altera o transporte")
	}

	// A Portaria grava as duas placas juntas (o Motorista, sem mudar, fica de fora).
	vazio := url.Values{"orig_placa_cavalo": {""}, "ed_placa_cavalo": {""}, "orig_placa_carreta": {""}, "ed_placa_carreta": {""},
		"orig_motorista": {""}, "ed_motorista": {""}, "motorista": {""}}
	f := url.Values{}
	for k, v := range vazio {
		f[k] = v
	}
	f.Set("placa_cavalo", "qab-1c23")
	f.Set("placa_carreta", "abc1d23")
	rec := port.post("/wms/cargas/1/transporte", f)
	tr := rec.Header().Get("HX-Trigger")
	if rec.Code != 200 || !strings.Contains(tr, "Placa Cavalo, Placa Carreta") || !strings.Contains(tr, `"wms-transporte":1`) || !strings.Contains(tr, "wmsTransporte") {
		t.Fatalf("gravar o transporte: %d %s", rec.Code, tr)
	}
	if c := carga(); c.V["placa_cavalo"] != "QAB1C23" || c.V["placa_carreta"] != "ABC1D23" {
		t.Errorf("placas gravadas: %v", c.V)
	}
	if b := adm.do("GET", "/wms/admin/log", nil, "", false).Body.String(); !strings.Contains(b, "QAB1C23") || !strings.Contains(b, "ABC1D23") {
		t.Error("as placas fora do log")
	}
	// Sem mudança: nada a gravar.
	f = url.Values{"placa_cavalo": {"QAB1C23"}, "ed_placa_cavalo": {"QAB1C23"}, "orig_placa_cavalo": {"QAB1C23"}}
	if rec := port.post("/wms/cargas/1/transporte", f); rec.Code != 200 || !strings.Contains(rec.Header().Get("HX-Trigger"), "Nada mudou") {
		t.Errorf("sem mudança: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}

	// Um campo recusado, nenhum gravado: a Portaria não altera o Container.
	f = url.Values{"placa_cavalo": {"RTE2F45"}, "ed_placa_cavalo": {"QAB1C23"}, "orig_placa_cavalo": {"QAB1C23"},
		"container": {"TSTU1234567"}, "ed_container": {""}, "orig_container": {""}}
	if rec := port.post("/wms/cargas/1/transporte", f); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Header().Get("HX-Trigger"), "Container") {
		t.Errorf("container pela Portaria: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	if c := carga(); c.V["placa_cavalo"] != "QAB1C23" || c.V["container"] != "" {
		t.Errorf("gravação parcial com um campo negado: %v", c.V)
	}
	// Placa inválida: nada gravado.
	f = url.Values{"placa_cavalo": {"RTE2F45"}, "ed_placa_cavalo": {"QAB1C23"}, "orig_placa_cavalo": {"QAB1C23"},
		"placa_carreta": {"12"}, "ed_placa_carreta": {"ABC1D23"}, "orig_placa_carreta": {"ABC1D23"}}
	if rec := port.post("/wms/cargas/1/transporte", f); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("placa inválida: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	if c := carga(); c.V["placa_cavalo"] != "QAB1C23" {
		t.Errorf("gravação parcial com placa inválida: %v", c.V)
	}
	// Janela desatualizada (outra pessoa gravou): recusada.
	f = url.Values{"placa_cavalo": {"RTE2F45"}, "ed_placa_cavalo": {""}, "orig_placa_cavalo": {""}}
	if rec := port.post("/wms/cargas/1/transporte", f); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Header().Get("HX-Trigger"), "alterado por") {
		t.Errorf("janela desatualizada: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	// Contato Motorista (texto livre, do motorista ou do gestor): a Portaria
	// grava pela janela e na linha; o Faturamento, não.
	f = url.Values{"contato_motorista": {"Gestor Carlos  (66) 99999-1234"}, "ed_contato_motorista": {""}, "orig_contato_motorista": {""}}
	if rec := port.post("/wms/cargas/1/transporte", f); rec.Code != 200 || !strings.Contains(rec.Header().Get("HX-Trigger"), "Contato Motorista") {
		t.Errorf("contato pela Portaria: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	if c := carga(); c.V["contato_motorista"] != "Gestor Carlos (66) 99999-1234" {
		t.Errorf("contato gravado: %q", c.V["contato_motorista"])
	}
	if b := port.do("GET", "/wms/tabela?u=*", nil, "", true).Body.String(); !strings.Contains(b, `name="campo" value="contato_motorista"`) ||
		!strings.Contains(b, `value="Gestor Carlos (66) 99999-1234"`) || !strings.Contains(b, "Contato motorista</th>") {
		t.Error("linha sem o Contato Motorista editável")
	}
	if rec := fat.post("/wms/cargas/1/campo", url.Values{"campo": {"contato_motorista"}, "valor": {"x"}, "orig": {"Gestor Carlos (66) 99999-1234"}}); rec.Code == 200 {
		t.Error("o Faturamento alterou o Contato Motorista")
	}

	// O administrador grava o Container; o Número AE, mesmo enviado, não
	// entra pela janela.
	f = url.Values{"container": {"TSTU1234567"}, "ed_container": {""}, "orig_container": {""},
		"numero_ae": {"38026766"}, "ed_numero_ae": {""}, "orig_numero_ae": {""}}
	if rec := adm.post("/wms/cargas/1/transporte", f); rec.Code != 200 || !strings.Contains(rec.Header().Get("HX-Trigger"), `gravado: Container.`) {
		t.Errorf("administrador: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	if c := carga(); c.V["container"] != "TSTU1234567" || c.V["numero_ae"] != "" {
		t.Errorf("container e AE: %v", c.V)
	}
	// Na tabela, o Container fica na coluna Veículo, logo depois da Placa
	// Carreta (e antes do botão Transporte); a coluna própria saiu.
	b = adm.do("GET", "/wms/tabela?u=*", nil, "", true).Body.String()
	iCar, iCtr, iBtn := strings.Index(b, `value="placa_carreta"`), strings.Index(b, `value="container"`), strings.Index(b, `class="wms-transp"`)
	if !(iCar > 0 && iCar < iCtr && iCtr < iBtn) || !strings.Contains(b, "Veículo e container</th>") || strings.Contains(b, "<th>Container</th>") {
		t.Errorf("Container fora do lugar: carreta %d container %d botão %d", iCar, iCtr, iBtn)
	}
}

// novaCargaComAE abre a carga pela Nova carga e informa o Número AE no
// painel da carga (a AE não entra na Nova carga nem na janela Transporte).
func novaCargaComAE(t *testing.T, c *cliente, v url.Values, ae string) {
	t.Helper()
	if v.Get("mercado") == "" {
		v.Set("mercado", "MI")
	}
	rec := c.post("/wms/cargas", v)
	var tr struct {
		Abrir int64 `json:"wms-carga-nova"`
	}
	if rec.Code != 200 || json.Unmarshal([]byte(rec.Header().Get("HX-Trigger")), &tr) != nil || tr.Abrir == 0 {
		t.Fatalf("nova carga: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	f := url.Values{"campo": {"numero_ae"}, "valor": {ae}, "orig": {""}}
	if rec := c.post(fmt.Sprintf("/wms/cargas/%d/campo", tr.Abrir), f); rec.Code != 200 {
		t.Fatalf("Número AE no painel da carga: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
}

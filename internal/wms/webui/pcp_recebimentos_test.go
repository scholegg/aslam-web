package webui

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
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

// PCP e Recebimentos (29/11/2026): só o PCP (e o administrador) abre carga;
// a Logística perdeu a identificação da carga para o PCP; a opção
// Confirmação de carga da matriz (só o PCP) dá o botão Confirmar e o card de
// pendentes; a carga marcada como transferência cria o Recebimento na
// unidade de destino, na aba Recebimentos, com os seus próprios horários.
func TestPCPTransferenciaERecebimentos(t *testing.T) {
	ctx := context.Background()
	velho := domain.Now
	domain.Now = func() time.Time { return time.Date(2026, 11, 29, 10, 0, 0, 0, domain.Loc) }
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
	pcpSinop := entrar("paula", store.PerfilOperador)
	pcpMat := entrar("pedro", store.PerfilOperador)
	logMat := entrar("lia", store.PerfilOperador)
	portMat := entrar("joao", store.PerfilOperador)
	for _, u := range []struct{ login, grupo, unidade string }{{"paula", wms.GrupoPCP, "Sinop - MT"}, {"pedro", wms.GrupoPCP, "Matupá - MT"},
		{"lia", wms.GrupoLogistica, "Matupá - MT"}, {"joao", wms.GrupoPortaria, "Matupá - MT"}} {
		if rec := adm.post("/wms/admin/usuarios", url.Values{"login": {u.login}, "grupo": {u.grupo}, "unidade": {u.unidade}, "ativo": {"1"}}); rec.Code != http.StatusSeeOther {
			t.Fatalf("cadastro %s: %d", u.login, rec.Code)
		}
		nivelWMS(t, st, u.login, store.Edicao)
	}

	// Só o PCP abre carga; a Logística não (nem o botão).
	if b := logMat.do("GET", "/wms", nil, "", false).Body.String(); strings.Contains(b, `id="wmsNovaBtn"`) {
		t.Error("botão Nova carga para a Logística")
	}
	if rec := logMat.post("/wms/cargas", url.Values{"mercado": {"MI"}, "tipo_carregamento": {"Carne com osso"}, "unidade": {"Matupá - MT"}}); rec.Code == 200 || !strings.Contains(rec.Header().Get("HX-Trigger"), "PCP") {
		t.Errorf("Logística abriu carga: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	// A matriz: a identificação da carga e a Confirmação de carga no PCP.
	m, _ := wb.Matriz(ctx)
	for _, k := range []string{"unidade", "data_carregamento", "romaneio", "cliente", "mercado", "volume_previsto", "peso_maximo", "observacoes"} {
		if !m.Pode(wms.GrupoPCP, k) || m.Pode(wms.GrupoLogistica, k) {
			t.Errorf("%s: PCP %v, Logística %v", k, m.Pode(wms.GrupoPCP, k), m.Pode(wms.GrupoLogistica, k))
		}
	}
	if !m.PodeConfirmarCarga(wms.GrupoPCP) || m.PodeConfirmarCarga(wms.GrupoLogistica) {
		t.Error("Confirmação de carga fora do PCP")
	}
	if b := adm.do("GET", "/wms/admin/permissoes", nil, "", false).Body.String(); !strings.Contains(b, "Confirmação de carga") ||
		!strings.Contains(b, `name="p_PCP" value="confirmar_carga" checked`) || !strings.Contains(b, `name="p_LOGISTICA" value="confirmar_carga" aria-label`) {
		t.Error("matriz sem a coluna Confirmação de carga")
	}

	// Carga com local em Matupá: o Confirmar e o card só para o PCP de Matupá.
	if rec := pcpSinop.post("/wms/cargas", url.Values{"mercado": {"MI"}, "tipo_carregamento": {"Carne com osso"}, "unidade": {"Sinop - MT"}, "romaneio": {"RM-1"}, "data_carregamento": {"29/11/2026"},
		"local_unidade": {"Matupá - MT"}}); rec.Code != 200 {
		t.Fatalf("carga com local: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	if b := pcpMat.do("GET", "/wms", nil, "", false).Body.String(); !strings.Contains(b, `data-pend-n="1"`) || !strings.Contains(b, "/locais/2/confirmar") {
		t.Error("PCP de Matupá sem o card ou sem o Confirmar")
	}
	if b := logMat.do("GET", "/wms", nil, "", false).Body.String(); strings.Contains(b, "data-pend-n") || strings.Contains(b, "/locais/2/confirmar") {
		t.Error("Logística com o card ou o Confirmar")
	}
	if rec := logMat.post("/wms/cargas/1/locais/2/confirmar", url.Values{"romaneio": {"X"}, "orig_unidade": {"Matupá - MT"}}); rec.Code == 200 ||
		!strings.Contains(rec.Header().Get("HX-Trigger"), "PCP") {
		t.Errorf("Logística confirmou: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	// O administrador dá a Confirmação de carga à Logística pela matriz.
	v := url.Values{}
	m, _ = wb.Matriz(ctx)
	for _, g := range wms.Grupos[1:] {
		for _, k := range m.CamposDo(g) {
			v.Add("p_"+g, k)
		}
	}
	v.Add("p_LOGISTICA", wms.PermConfirmarCarga)
	if rec := adm.post("/wms/admin/permissoes", v); rec.Code != http.StatusSeeOther {
		t.Fatalf("gravar matriz: %d", rec.Code)
	}
	if m, _ := wb.Matriz(ctx); !m.PodeConfirmarCarga(wms.GrupoLogistica) || !m.PodeConfirmarCarga(wms.GrupoPCP) {
		t.Error("Confirmação de carga não gravada pela matriz")
	}
	if b := logMat.do("GET", "/wms", nil, "", false).Body.String(); !strings.Contains(b, "/locais/2/confirmar") {
		t.Error("Logística com a Confirmação de carga sem o botão")
	}

	// Transferência: a marca pede a unidade de destino, diferente da origem.
	b := pcpSinop.do("GET", "/wms/cargas/nova", nil, "", true).Body.String()
	if !strings.Contains(b, `name="transferencia"`) || !strings.Contains(b, `name="unidade_destino"`) {
		t.Fatal("Nova carga sem a Transferência")
	}
	nova := url.Values{"mercado": {"MI"}, "tipo_carregamento": {"Carne com osso"}, "unidade": {"Sinop - MT"}, "romaneio": {"RM-T"}, "pedidos": {"53001"}, "data_carregamento": {"29/11/2026"},
		"volume_previsto": {"20.000"}, "observacoes": {"Sinop: obs da origem"}, "transferencia": {"1"}}
	if rec := pcpSinop.post("/wms/cargas", nova); rec.Code == 200 || !strings.Contains(rec.Header().Get("HX-Trigger"), "unidade de destino") {
		t.Errorf("transferência sem destino: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	nova.Set("unidade_destino", "Sinop - MT")
	if rec := pcpSinop.post("/wms/cargas", nova); rec.Code == 200 || !strings.Contains(rec.Header().Get("HX-Trigger"), "pr\\u00f3pria unidade") {
		t.Errorf("transferência para a própria unidade: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	// A transferência sai só da unidade inicial: sem locais complementares
	// (a Nova carga some com o botão; o servidor recusa os que vierem).
	nova.Set("unidade_destino", "Matupá - MT")
	comLocal := url.Values{"local_unidade": {"Nova Canaã do Norte - MT"}}
	for k, x := range nova {
		comLocal[k] = x
	}
	if rec := pcpSinop.post("/wms/cargas", comLocal); rec.Code == 200 || !strings.Contains(rec.Header().Get("HX-Trigger"), "locais de carregamento complementares") {
		t.Errorf("transferência com local: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	rec := pcpSinop.post("/wms/cargas", nova)
	if rec.Code != 200 || !strings.Contains(rec.Header().Get("HX-Trigger"), "aba Recebimentos") {
		t.Fatalf("transferência: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	origem, _ := wb.Carga(ctx, 2)
	receb, err := wb.RecebimentoDe(ctx, 2)
	if err != nil || receb == nil {
		t.Fatalf("recebimento: %v", err)
	}
	if !origem.EhTransferencia() || origem.UnidadeDestino != "Matupá - MT" || !receb.EhRecebimento() || receb.CargaOrigem != 2 ||
		receb.UnidadeOrigem != "Sinop - MT" || receb.V["unidade"] != "Matupá - MT" || receb.V["romaneio"] != "RM-T" || receb.V["pedidos"] != "53001" ||
		receb.V["volume_previsto"] != "20000" {
		t.Fatalf("origem %+v / recebimento %+v", origem, receb)
	}
	if obs, _ := wb.ObservacoesDe(ctx, []int64{receb.ID}); len(obs[receb.ID]) != 0 {
		t.Error("o recebimento copiou a observação da origem")
	}

	// Abas: em Sinop, a transferência nos Embarques; em Matupá, o
	// recebimento nos Recebimentos (e a carga com local, nos Embarques).
	b = pcpSinop.do("GET", "/wms/tabela", nil, "", true).Body.String()
	if !strings.Contains(b, "Embarques <b>2</b>") || !strings.Contains(b, "Recebimentos <b>0</b>") || !strings.Contains(b, "transferência → Matupá - MT") {
		t.Errorf("abas de Sinop:\n%s", b)
	}
	b = portMat.do("GET", "/wms/tabela?a=receb", nil, "", true).Body.String()
	if !strings.Contains(b, "Embarques <b>1</b>") || !strings.Contains(b, "Recebimentos <b>1</b>") || !strings.Contains(b, `data-id="`+itoa64(receb.ID)+`"`) ||
		strings.Contains(b, `data-id="1"`) || !strings.Contains(b, "recebimento · de Sinop - MT (carga 2)") {
		t.Errorf("aba Recebimentos de Matupá:\n%s", b)
	}
	if b := portMat.do("GET", "/wms/tabela", nil, "", true).Body.String(); strings.Contains(b, `data-id="`+itoa64(receb.ID)+`"`) || !strings.Contains(b, `data-id="1"`) {
		t.Error("aba Embarques de Matupá com o recebimento, ou sem a carga com local")
	}
	// O recebimento tem os próprios horários: a Chegada em Matupá não é a da origem.
	if rec := portMat.post("/wms/cargas/"+itoa64(receb.ID)+"/apontar", url.Values{"campo": {"h_chegada"}, "origem": {"linha"}}); rec.Code != 200 {
		t.Fatalf("chegada no recebimento: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	if o, _ := wb.Carga(ctx, 2); !o.Vazio("h_chegada") {
		t.Error("a chegada do recebimento foi para a origem")
	}
	if r, _ := wb.Carga(ctx, receb.ID); r.Vazio("h_chegada") {
		t.Error("recebimento sem a chegada")
	}
	// Os painéis dizem de onde vem e para onde vai.
	if b := pcpSinop.do("GET", "/wms/cargas/2", nil, "", true).Body.String(); !strings.Contains(b, "Transferência para <b>Matupá - MT</b>") ||
		!strings.Contains(b, "o recebimento é a carga "+itoa64(receb.ID)) {
		t.Error("painel da origem sem a transferência")
	}
	if b := portMat.do("GET", "/wms/cargas/"+itoa64(receb.ID), nil, "", true).Body.String(); !strings.Contains(b, "Recebimento da transferência da carga <b>2</b>") {
		t.Error("painel do recebimento sem a origem")
	}

	// Sem os códigos do status nem as letras das colunas (30/11/2026): os
	// cards, a linha e o painel mostram só o texto; os indicadores vêm antes
	// dos cards das etapas.
	b = pcpSinop.do("GET", "/wms?u=*", nil, "", false).Body.String()
	if strings.Contains(b, "wms-etapa-cod") || strings.Contains(b, "<b>02</b>") || strings.Contains(b, "<b>03</b>") {
		t.Error("código do status na tela do WMS")
	}
	if k, f := strings.Index(b, `class="wms-kpis`), strings.Index(b, `class="wms-fluxo"`); k < 0 || f < 0 || k > f {
		t.Errorf("indicadores depois das etapas (%d, %d)", k, f)
	}
	for _, u := range []string{"/wms/cargas/2", "/wms/cargas/nova", "/wms/cargas/2/transporte"} {
		if b := pcpSinop.do("GET", u, nil, "", true).Body.String(); strings.Contains(b, "wms-col") {
			t.Errorf("%s com a letra da coluna", u)
		}
	}
}

func itoa64(n int64) string { return strconv.FormatInt(n, 10) }

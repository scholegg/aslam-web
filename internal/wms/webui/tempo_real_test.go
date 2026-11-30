package webui

import (
	"context"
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

// Tempo real linha a linha: a linha de uma carga vem sozinha (marcada se
// saiu dos filtros, vazia se a carga saiu da tela), o resumo vem sem a
// tabela, e a gravação feita na linha pede só o resumo (a tabela fica).
func TestWMSLinhaEResumo(t *testing.T) {
	ctx := context.Background()
	velho := domain.Now
	domain.Now = func() time.Time { return time.Date(2026, 10, 20, 10, 0, 0, 0, domain.Loc) }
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
	port := entrar("joao", store.PerfilOperador)
	if rec := adm.post("/wms/admin/usuarios", url.Values{"login": {"joao"}, "grupo": {wms.GrupoPortaria}, "unidade": {"Sinop - MT"}, "ativo": {"1"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("cadastro: %d", rec.Code)
	}
	nivelWMS(t, st, "joao", store.Edicao)
	if rec := adm.post("/wms/cargas", url.Values{"mercado": {"MI"}, "tipo_carregamento": {"Carne com osso"}, "unidade": {"Sinop - MT"}, "data_carregamento": {"20/10/2026"}}); rec.Code != 200 {
		t.Fatalf("nova carga: %d", rec.Code)
	}

	// A Portaria aponta a chegada pela linha: a resposta pede só o resumo.
	rec := port.post("/wms/cargas/1/apontar", url.Values{"campo": {"h_chegada"}, "origem": {"linha"}})
	if rec.Code != 200 || !strings.Contains(rec.Header().Get("HX-Trigger"), "wms-resumo") || strings.Contains(rec.Header().Get("HX-Trigger"), "wms-recarregar") {
		t.Fatalf("apontar pela linha: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}

	// Linha avulsa (alteração vista por outra pessoa), com a permanência contável na tela.
	rec = adm.do("GET", "/wms/cargas/1/linha?u=*", nil, "", true)
	b := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(b, `<tr data-id="1"`) || !strings.Contains(b, "data-chegada=") || strings.Contains(b, "wms-fora") {
		t.Errorf("linha: %d %s", rec.Code, b[:min(len(b), 200)])
	}
	// Fora do filtro de status da tela: volta marcada (não some na hora).
	if b := adm.do("GET", "/wms/cargas/1/linha?u=*&st=11", nil, "", true).Body.String(); !strings.Contains(b, "wms-fora") {
		t.Error("linha fora do filtro sem a marca")
	}
	// Outra unidade no filtro: também fora.
	if b := adm.do("GET", "/wms/cargas/1/linha?u=Cuiab%C3%A1", nil, "", true).Body.String(); !strings.Contains(b, "wms-fora") {
		t.Error("linha de outra unidade sem a marca")
	}
	// Carga inexistente: resposta vazia (a linha sai da tela).
	if rec := adm.do("GET", "/wms/cargas/999/linha?u=*", nil, "", true); rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != "" {
		t.Errorf("carga inexistente: %d %q", rec.Code, rec.Body.String())
	}

	// Resumo: indicadores e contagem, sem a tabela.
	rec = adm.do("GET", "/wms/resumo?u=*", nil, "", true)
	b = rec.Body.String()
	if rec.Code != 200 || !strings.Contains(b, `id="wmsTotal"`) || !strings.Contains(b, `hx-swap-oob="true"`) || !strings.Contains(b, "wms-kpis") || strings.Contains(b, "<table") {
		t.Errorf("resumo: %d", rec.Code)
	}
	// Quem não tem WMS não lê linha nem resumo.
	semWMS := entrar("maria", store.PerfilOperador)
	if rec := semWMS.do("GET", "/wms/cargas/1/linha?u=*", nil, "", true); rec.Code != http.StatusForbidden {
		t.Errorf("linha sem acesso ao WMS: %d", rec.Code)
	}
}

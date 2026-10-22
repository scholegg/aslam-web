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

// Volume previsto e observações: na linha, depois do Transportador; a
// Logística preenche, a Portaria não.
func TestVolumeEObservacoesNaLinha(t *testing.T) {
	ctx := context.Background()
	velho := domain.Now
	domain.Now = func() time.Time { return time.Date(2026, 10, 22, 10, 0, 0, 0, domain.Loc) }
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
	logi := entrar("lia", store.PerfilOperador)
	port := entrar("joao", store.PerfilOperador)
	for login, grupo := range map[string]string{"lia": wms.GrupoLogistica, "joao": wms.GrupoPortaria} {
		if rec := adm.post("/wms/admin/usuarios", url.Values{"login": {login}, "grupo": {grupo}, "unidade": {"Sinop - MT"}}); rec.Code != http.StatusSeeOther {
			t.Fatalf("cadastro %s: %d", login, rec.Code)
		}
		nivelWMS(t, st, login, store.Edicao)
	}
	// A Nova carga já traz os campos para a Logística.
	if b := logi.do("GET", "/wms/cargas/nova", nil, "", true).Body.String(); !strings.Contains(b, `name="volume_previsto"`) || !strings.Contains(b, `name="observacoes"`) {
		t.Error("nova carga sem volume previsto e observações")
	}
	if rec := logi.post("/wms/cargas", url.Values{"unidade": {"Sinop - MT"}, "data_carregamento": {"22/10/2026"}, "volume_previsto": {"24.500,5"}, "observacoes": {"Descarga às 8h"}}); rec.Code != 200 {
		t.Fatalf("nova carga: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	b := logi.do("GET", "/wms", nil, "", false).Body.String()
	i, j := strings.Index(b, "<th>Transportador</th>"), strings.Index(b, "Volume previsto (kg)")
	if i < 0 || j < i || !strings.Contains(b, "<th>Observações</th>") || !strings.Contains(b, `value="24.500,5"`) || !strings.Contains(b, `value="Descarga às 8h"`) {
		t.Error("colunas na linha (depois do Transportador) com os valores")
	}
	// Logística corrige na linha; Portaria não.
	rec := logi.post("/wms/cargas/1/campo", url.Values{"campo": {"volume_previsto"}, "valor": {"25000"}, "orig": {"24500.5"}, "origem": {"linha"}})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `value="25.000"`) {
		t.Errorf("logística no volume: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	rec = port.post("/wms/cargas/1/campo", url.Values{"campo": {"observacoes"}, "valor": {"x"}, "orig": {"Descarga às 8h"}, "origem": {"linha"}})
	if c, _ := wb.Carga(ctx, 1); c.V["observacoes"] != "Descarga às 8h" {
		t.Errorf("portaria gravou observações: %d %q", rec.Code, c.V["observacoes"])
	}
	if b := port.do("GET", "/wms", nil, "", false).Body.String(); strings.Contains(b, `name="campo" value="observacoes"`) {
		t.Error("portaria com campo de observações aberto")
	}
	// Matriz de permissões: as colunas AD e AE aparecem para o administrador.
	if b := adm.do("GET", "/wms/admin/permissoes", nil, "", false).Body.String(); !strings.Contains(b, ">AD<") || !strings.Contains(b, ">AE<") {
		t.Error("matriz sem AD e AE")
	}
}

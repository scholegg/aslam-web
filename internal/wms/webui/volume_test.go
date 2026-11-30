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
	for login, grupo := range map[string]string{"lia": wms.GrupoPCP, "joao": wms.GrupoPortaria} {
		if rec := adm.post("/wms/admin/usuarios", url.Values{"login": {login}, "grupo": {grupo}, "unidade": {"Sinop - MT"}}); rec.Code != http.StatusSeeOther {
			t.Fatalf("cadastro %s: %d", login, rec.Code)
		}
		nivelWMS(t, st, login, store.Edicao)
	}
	// A Nova carga já traz os campos para a Logística.
	if b := logi.do("GET", "/wms/cargas/nova", nil, "", true).Body.String(); !strings.Contains(b, `name="volume_previsto"`) || !strings.Contains(b, `name="observacoes"`) {
		t.Error("nova carga sem volume previsto e observações")
	}
	// Peso Máximo (AG, 26/11/2026) logo depois do Peso Pedido (AD, o antigo Volume Previsto).
	if b := logi.do("GET", "/wms/cargas/nova", nil, "", true).Body.String(); !strings.Contains(b, "Peso Pedido") || strings.Contains(b, "Volume Previsto") ||
		strings.Index(b, `name="peso_maximo"`) < strings.Index(b, `name="volume_previsto"`) || strings.Index(b, `name="peso_maximo"`) > strings.Index(b, `name="observacoes"`) {
		t.Error("nova carga: Peso Pedido e Peso Máximo fora do lugar")
	}
	if rec := logi.post("/wms/cargas", url.Values{"mercado": {"MI"}, "tipo_carregamento": {"Carne com osso"}, "unidade": {"Sinop - MT"}, "data_carregamento": {"22/10/2026"}, "volume_previsto": {"24.500,5"},
		"peso_maximo": {"30.000 kg"}, "observacoes": {"Descarga às 8h"}}); rec.Code != 200 {
		t.Fatalf("nova carga: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	b := logi.do("GET", "/wms", nil, "", false).Body.String()
	if k := strings.Index(b, "Peso máximo (kg)"); k < strings.Index(b, "Peso pedido (kg)") || !strings.Contains(b, `value="30.000"`) {
		t.Error("coluna Peso máximo depois do Peso pedido, com o valor")
	}
	if c, _ := wb.Carga(ctx, 1); c.V["peso_maximo"] != "30000" {
		t.Errorf("peso máximo gravado: %q", c.V["peso_maximo"])
	}
	// A Portaria não edita o Peso Máximo (os mesmos grupos do Peso Pedido).
	if rec := port.post("/wms/cargas/1/campo", url.Values{"campo": {"peso_maximo"}, "valor": {"1"}, "orig": {"30000"}}); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("portaria no peso máximo: %d", rec.Code)
	}
	i, j := strings.Index(b, "<th>Transportador</th>"), strings.Index(b, "Peso pedido (kg)")
	if i < 0 || j < i || !strings.Contains(b, ">Observações</th>") || !strings.Contains(b, `value="24.500,5"`) ||
		!strings.Contains(b, `<span class="wms-obs-ult">Descarga às 8h</span>`) {
		t.Error("colunas na linha (depois do Transportador) com os valores")
	}
	// Logística corrige na linha; Portaria não.
	rec := logi.post("/wms/cargas/1/campo", url.Values{"campo": {"volume_previsto"}, "valor": {"25000"}, "orig": {"24500.5"}, "origem": {"linha"}})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `value="25.000"`) {
		t.Errorf("logística no volume: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	// Observações (desde 26/11/2026, comentários por filial): a Portaria não
	// grava, e ninguém sobrescreve pelo campo.
	rec = port.post("/wms/cargas/1/observacoes", url.Values{"texto": {"x"}, "origem": {"linha"}})
	if obs, _ := wb.ObservacoesDe(ctx, []int64{1}); rec.Code != http.StatusUnprocessableEntity || len(obs[1]) != 1 {
		t.Errorf("portaria gravou observação: %d %d", rec.Code, len(obs[1]))
	}
	if rec := logi.post("/wms/cargas/1/campo", url.Values{"campo": {"observacoes"}, "valor": {"x"}, "orig": {""}}); rec.Code == 200 {
		t.Error("observação sobrescrita pelo campo")
	}
	if b := port.do("GET", "/wms", nil, "", false).Body.String(); strings.Contains(b, `name="texto"`) {
		t.Error("portaria com o campo de nova observação")
	}
	// Matriz de permissões: as colunas AD e AE aparecem para o administrador.
	if b := adm.do("GET", "/wms/admin/permissoes", nil, "", false).Body.String(); !strings.Contains(b, ">AD<") || !strings.Contains(b, ">AE<") {
		t.Error("matriz sem AD e AE")
	}
}

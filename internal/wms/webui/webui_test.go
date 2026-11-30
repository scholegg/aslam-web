package webui

import (
	"bytes"
	"context"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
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
	"aslam/internal/wms/planilha"
	webassets "aslam/web"
	wmsassets "aslam/web/wms"
)

type cliente struct {
	t    *testing.T
	h    http.Handler
	tok  string
	csrf string
}

func (c *cliente) do(method, path string, body io.Reader, ct string, hx bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, body)
	req.AddCookie(&http.Cookie{Name: "aslam_sessao", Value: c.tok})
	if hx {
		req.Header.Set("HX-Request", "true")
	}
	if c.csrf != "" {
		req.Header.Set("X-CSRF-Token", c.csrf)
	}
	if ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	return rec
}

func (c *cliente) post(path string, v url.Values) *httptest.ResponseRecorder {
	return c.do("POST", path, strings.NewReader(v.Encode()), "application/x-www-form-urlencoded", true)
}

// nivelWMS dá ao usuário o nível da tela WMS na grade do Aslam
// (Administração → Usuários); o grupo continua no cadastro do WMS.
func nivelWMS(t *testing.T, st *store.Store, login string, n int) {
	t.Helper()
	ctx := context.Background()
	u, err := st.UserByLogin(ctx, login)
	if err == nil {
		err = st.DefinirNivel(ctx, store.Actor{Nome: "t"}, u.ID, "wms", n)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestTelasEPermissoes(t *testing.T) {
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
	mod := Novo(ops.Novo(wb), st, wmsassets.FS, dir)
	srv.AdicionarModulo(mod)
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
	mesa := entrar("marta", store.PerfilOperador)
	semCadastro := entrar("maria", store.PerfilOperador)

	// Sem cadastro no WMS, o operador do Aslam não entra (e não vê o menu).
	if rec := semCadastro.do("GET", "/wms", nil, "", false); rec.Code != http.StatusForbidden {
		t.Errorf("sem cadastro: %d", rec.Code)
	}
	if b := semCadastro.do("GET", "/", nil, "", false).Body.String(); strings.Contains(b, `href="/wms"`) {
		t.Error("menu do WMS para quem não tem acesso")
	}
	// O administrador do Aslam entra como ADMIN e vê o atalho no menu.
	if b := adm.do("GET", "/", nil, "", false).Body.String(); !strings.Contains(b, `href="/wms"`) {
		t.Error("menu do WMS para o administrador")
	}

	// Cadastro da Portaria pela administração do WMS.
	if rec := adm.post("/wms/admin/usuarios", url.Values{"login": {"joao"}, "grupo": {wms.GrupoPortaria}, "unidade": {"Sinop - MT"}, "ativo": {"1"}}); rec.Code != http.StatusSeeOther || strings.Contains(rec.Header().Get("Location"), "erro") {
		t.Fatalf("cadastro: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	nivelWMS(t, st, "joao", store.Edicao)
	if rec := adm.post("/wms/admin/usuarios", url.Values{"login": {"marta"}, "grupo": {wms.GrupoMesa}, "unidade": {"Sinop - MT"}, "ativo": {"1"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("cadastro da Mesa: %d", rec.Code)
	}
	nivelWMS(t, st, "marta", store.Edicao)
	// Portaria não entra na administração.
	if rec := port.do("GET", "/wms/admin/usuarios", nil, "", false); rec.Code != http.StatusForbidden {
		t.Errorf("portaria na administração: %d", rec.Code)
	}

	// Carga nova pelo administrador, com HTML no romaneio (tem de sair escapado).
	rec := adm.post("/wms/cargas", url.Values{"mercado": {"MI"}, "tipo_carregamento": {"Carne com osso"}, "unidade": {"Sinop - MT"}, "romaneio": {"<b>X</b>"}, "data_carregamento": {"20/10/2026"}})
	// A carga aberta não abre o painel sozinha (26/11/2026): a tabela recarrega.
	if tr := rec.Header().Get("HX-Trigger"); rec.Code != 200 || strings.Contains(tr, "wms-abrir") || !strings.Contains(tr, "wms-recarregar") {
		t.Fatalf("nova carga: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}

	paginas := []string{"/wms", "/wms/tabela?per=hoje&u=*", "/wms/tabela?per=7d&u=*&st=2", "/wms/tabela?per=periodo&de=01/10/2026&ate=20/10/2026&u=*&f=patio",
		"/wms/tabela?per=todos&u=*&f=meta&q=b", "/wms/cargas/1", "/wms/cargas/nova", "/wms/admin/usuarios", "/wms/admin/permissoes", "/wms/admin/listas",
		"/wms/admin/parametros", "/wms/admin/log", "/wms/admin/log?res=NEGADO", "/wms/admin/importar"}
	for _, p := range paginas {
		rec := adm.do("GET", p, nil, "", strings.Contains(p, "tabela") || strings.Contains(p, "cargas"))
		b := rec.Body.String()
		if rec.Code != 200 || strings.Contains(b, "Não foi possível concluir") {
			t.Errorf("GET %s: %d %s", p, rec.Code, rec.Header().Get("HX-Trigger"))
		}
		if strings.Contains(b, "<b>X</b>") {
			t.Errorf("GET %s: HTML do dado não foi escapado", p)
		}
	}
	// Sem exportação nem seletor de período na tela; sem os carimbos escondidos (expensao-wms).
	if b := adm.do("GET", "/wms", nil, "", false).Body.String(); strings.Contains(b, "/wms/exportar") || strings.Contains(b, "data-periodo") ||
		strings.Contains(b, "Iníc. emb.") || strings.Contains(b, "DCPOA") || strings.Contains(b, "Em embarque") || !strings.Contains(b, "<th>Motorista</th>") {
		t.Error("tela ainda com exportar, período ou colunas escondidas")
	}
	if rec := adm.do("POST", "/wms/admin/backup", nil, "", false); rec.Code != 200 || rec.Body.Len() < 1000 {
		t.Errorf("backup: %d %d bytes", rec.Code, rec.Body.Len())
	}

	// Tempo real: o evento do WMS vai para o hub do WMS.
	ch := mod.hub.assinar("aba-de-quem-olha")
	defer mod.hub.cancelar(ch)

	// Portaria aponta a chegada pela tabela.
	rec = port.post("/wms/cargas/1/apontar", url.Values{"campo": {"h_chegada"}, "origem": {"tabela"}})
	if rec.Code != 200 || !strings.Contains(rec.Header().Get("HX-Trigger"), "apontado") {
		t.Fatalf("apontar: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	select {
	case b := <-ch:
		if !strings.Contains(string(b), `"cargas":[1]`) {
			t.Errorf("evento: %s", b)
		}
	case <-time.After(time.Second):
		t.Error("sem evento de tempo real")
	}
	// Peso de entrada é da Balança: negado e registrado.
	rec = port.post("/wms/cargas/1/apontar", url.Values{"campo": {"h_peso_entrada"}, "origem": {"detalhe"}})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Header().Get("HX-Trigger"), "BALANCA") && !strings.Contains(rec.Header().Get("HX-Trigger"), "PORTARIA") {
		t.Errorf("negado: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	if b := adm.do("GET", "/wms/admin/log?res=NEGADO", nil, "", false).Body.String(); !strings.Contains(b, "joao") {
		t.Error("tentativa negada fora do log")
	}
	// Campo pelo painel: a placa é da Mesa de Contratação (a Portaria não).
	if rec := port.post("/wms/cargas/1/campo", url.Values{"campo": {"placa_cavalo"}, "valor": {"qab-1c23"}, "orig": {""}}); rec.Code == 200 {
		t.Error("portaria preencheu a placa")
	}
	rec = mesa.post("/wms/cargas/1/campo", url.Values{"campo": {"placa_cavalo"}, "valor": {"qab-1c23"}, "orig": {""}})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "QAB1C23") {
		t.Errorf("campo: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}

	// Na linha, a resposta é a linha atualizada (o botão some, a hora fica).
	rec = mesa.post("/wms/cargas/1/campo", url.Values{"campo": {"placa_carreta"}, "valor": {"abc1234"}, "orig": {""}, "origem": {"linha"}})
	if rec.Code != 200 || !strings.HasPrefix(strings.TrimSpace(rec.Body.String()), `<tr data-id="1"`) || !strings.Contains(rec.Body.String(), `value="ABC1234"`) ||
		strings.Contains(rec.Body.String(), `aria-label="Romaneio"`) || strings.Contains(rec.Body.String(), `data-apontar-form="H Chegada"`) {
		t.Errorf("campo na linha: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	// O administrador corrige o horário registrado na própria célula; a Portaria não.
	if b := adm.do("GET", "/wms/tabela?u=*", nil, "", true).Body.String(); !strings.Contains(b, "data-corrigir") || !strings.Contains(b, `data-id="1"`) {
		t.Error("administrador sem correção na célula")
	}
	if b := port.do("GET", "/wms/tabela?u=*", nil, "", true).Body.String(); strings.Contains(b, "data-corrigir") {
		t.Error("portaria com correção de horário")
	}
	// Registrada a Saída sem as notas da AE com CTe, a carga fica na tela
	// (card 12) até a conclusão; a regra completa está em TestNotasDaAEECTe.
	rec = port.post("/wms/cargas/1/apontar", url.Values{"campo": {"h_saida"}, "origem": {"linha"}})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `data-id="1"`) || !strings.Contains(rec.Header().Get("HX-Trigger"), "fica no painel") {
		t.Errorf("saída na linha: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	if b := adm.do("GET", "/wms/tabela?u=*", nil, "", true).Body.String(); !strings.Contains(b, `data-id="1"`) {
		t.Error("carga com saída e sem CTe saiu da tela")
	}

	// Sem o token CSRF, a gravação é recusada.
	sem := &cliente{t: t, h: h, tok: port.tok}
	if rec := sem.post("/wms/cargas/1/apontar", url.Values{"campo": {"h_saida"}}); rec.Code != http.StatusForbidden {
		t.Errorf("sem CSRF: %d", rec.Code)
	}

	// Importação (simulação) pela administração.
	var mb bytes.Buffer
	mw := multipart.NewWriter(&mb)
	fw, _ := mw.CreateFormFile("arquivo", "x.xlsx")
	todas, _ := wb.Todas(ctx)
	xlsx, _ := planilha.Exportar(todas, wms.Metas{})
	fw.Write(xlsx)
	mw.WriteField("simular", "1")
	mw.Close()
	rec = adm.do("POST", "/wms/admin/importar?csrf="+url.QueryEscape(adm.csrf), &mb, mw.FormDataContentType(), false)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Simulação") {
		t.Errorf("importar: %d %s", rec.Code, rec.Header().Get("Location"))
	}
}

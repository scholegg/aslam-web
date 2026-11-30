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

// O nível da tela WMS vem da grade do Aslam; o grupo de quem tem Edição vem
// do cadastro do WMS. Os cadastros antigos viram níveis uma vez, na subida.
func TestNiveisDoWMS(t *testing.T) {
	ctx := context.Background()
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

	ator := store.Actor{Nome: "t"}
	criar := func(login, perfil string) *store.User {
		u, err := st.CreateUser(ctx, ator, login, "Nome "+login, "senha-de-teste-1", perfil, false)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	criar("admin", store.PerfilAdmin)
	for _, l := range []string{"chefe", "olho", "porta", "parado", "novo"} {
		criar(l, store.PerfilOperador)
	}
	// Cadastros de antes da grade.
	if err := wb.Escrever(ctx, banco.Autor{Login: "t"}, func(tx *banco.Tx) error {
		for _, c := range []banco.Usuario{
			{Login: "chefe", Grupo: wms.GrupoAdmin, Ativo: true},
			{Login: "olho", Grupo: wms.GrupoConsulta, Ativo: true},
			{Login: "porta", Grupo: wms.GrupoPortaria, Unidade: "Sinop - MT", Ativo: true},
			{Login: "parado", Grupo: wms.GrupoPortaria, Ativo: false},
		} {
			if err := tx.SalvarUsuario(c); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	subir := func() http.Handler {
		srv, err := web.New(web.Config{Addr: ":0"}, st, webassets.FS, log.New(io.Discard, "", 0))
		if err != nil {
			t.Fatal(err)
		}
		srv.AdicionarModulo(Novo(ops.Novo(wb), st, wmsassets.FS, dir))
		return srv.Handler()
	}
	h := subir()
	nivel := func(login string) int {
		u, err := st.UserByLogin(ctx, login)
		if err != nil {
			t.Fatal(err)
		}
		return u.Nivel("wms")
	}
	for login, quer := range map[string]int{"admin": store.AcessoTotal, "chefe": store.AcessoTotal, "olho": store.Visualizacao,
		"porta": store.Edicao, "parado": store.SemAcesso, "novo": store.SemAcesso} {
		if got := nivel(login); got != quer {
			t.Errorf("migração de %s: nível %d, quer %d", login, got, quer)
		}
	}
	// Uma vez só: o que o administrador mudar depois não volta na subida seguinte.
	nivelWMS(t, st, "chefe", store.Visualizacao)
	h = subir()
	if nivel("chefe") != store.Visualizacao {
		t.Error("a migração dos cadastros rodou de novo")
	}

	entrar := func(login string) *cliente {
		u, _ := st.UserByLogin(ctx, login)
		tok, _ := st.CreateSession(ctx, u, time.Hour, "", "")
		sess, _ := st.SessionByToken(ctx, tok)
		return &cliente{t: t, h: h, tok: tok, csrf: sess.CSRF}
	}
	adm := entrar("admin")
	// Carregamento hoje: carga com mais de 2 dias é só leitura para quem não administra.
	if rec := adm.post("/wms/cargas", url.Values{"mercado": {"MI"}, "tipo_carregamento": {"Carne com osso"}, "unidade": {"Sinop - MT"}, "data_carregamento": {domain.Now().Format("02/01/2006")}}); rec.Code != 200 {
		t.Fatalf("nova carga: %d", rec.Code)
	}
	apontar := func(c *cliente) int {
		return c.post("/wms/cargas/1/apontar", url.Values{"campo": {"h_chegada"}, "origem": {"tabela"}}).Code
	}

	// Sem acesso: nem a tela.
	if rec := entrar("novo").do("GET", "/wms", nil, "", false); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "não tem acesso ao WMS") {
		t.Errorf("sem acesso: %d", rec.Code)
	}
	// Visualização: vê, mas é Consulta (não aponta), mesmo com grupo no cadastro.
	nivelWMS(t, st, "porta", store.Visualizacao)
	porta := entrar("porta")
	if rec := porta.do("GET", "/wms", nil, "", false); rec.Code != 200 || !strings.Contains(rec.Body.String(), "Consulta") {
		t.Errorf("visualização: %d", rec.Code)
	}
	if code := apontar(porta); code == 200 {
		t.Error("visualização apontou")
	}
	// Edição: o grupo do cadastro (Portaria aponta a chegada).
	nivelWMS(t, st, "porta", store.Edicao)
	if code := apontar(porta); code != 200 {
		t.Errorf("edição com Portaria: %d", code)
	}
	// Edição sem cadastro: Consulta, com o aviso de grupo não definido.
	nivelWMS(t, st, "novo", store.Edicao)
	if b := entrar("novo").do("GET", "/wms", nil, "", false).Body.String(); !strings.Contains(b, "grupo não definido") {
		t.Error("edição sem cadastro sem o aviso de grupo")
	}
	// Acesso total: administra o WMS sem precisar de cadastro.
	nivelWMS(t, st, "novo", store.AcessoTotal)
	if rec := entrar("novo").do("GET", "/wms/admin/usuarios", nil, "", false); rec.Code != 200 {
		t.Errorf("acesso total na administração do WMS: %d", rec.Code)
	}

	// O grupo ADMIN não se escolhe mais no cadastro do WMS.
	adm.post("/wms/admin/usuarios", url.Values{"login": {"porta"}, "grupo": {wms.GrupoAdmin}})
	if c, err := wb.Usuario(ctx, "porta"); err != nil || c.Grupo != wms.GrupoPortaria {
		t.Errorf("grupo ADMIN no cadastro: %v %+v", err, c)
	}

	// Excluir o usuário no Aslam apaga o cadastro dele no WMS.
	u, _ := st.UserByLogin(ctx, "porta")
	if rec := adm.post("/admin/usuarios/"+strconv.FormatInt(u.ID, 10)+"/excluir", url.Values{}); rec.Code != http.StatusSeeOther {
		t.Fatalf("excluir: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := wb.Usuario(ctx, "porta"); err == nil {
		t.Error("cadastro do WMS ficou depois da exclusão")
	}
}

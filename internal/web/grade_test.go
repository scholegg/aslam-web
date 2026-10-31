package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"aslam/internal/store"
)

// Usuários: a grade de cada usuário vem da tela, cada tela respeita o
// nível (visualização, edição, acesso total) e o gestor exclui usuários.
func TestGradeDeAcessosNaTela(t *testing.T) {
	a := novoAmbiente(t, Config{})
	ctx := context.Background()
	adm := a.usuario("admin", "senha-de-teste-1", store.PerfilAdmin)
	op := a.usuario("op", "senha-de-teste-1", store.PerfilOperador)
	a.importarViagem()
	opID := strconv.FormatInt(op.u.ID, 10)

	// A tela mostra a grade (só os níveis que cada tela tem) e o botão de
	// excluir, menos para o próprio usuário.
	b := a.req(&adm, "GET", "/admin/usuarios", "", nil).Body.String()
	if !strings.Contains(b, `name="n_painel"`) || !strings.Contains(b, `data-modelo`) || !strings.Contains(b, `/admin/usuarios/`+opID+`/excluir`) ||
		strings.Contains(b, `/admin/usuarios/`+strconv.FormatInt(adm.u.ID, 10)+`/excluir`) {
		t.Error("tela de usuários sem a grade ou com o excluir errado")
	}

	// Grava a grade do operador: painel em edição, mapa, Dados completos e
	// Usuários em visualização.
	grade := func(niveis map[string]string) string {
		v := url.Values{"nome": {"Op"}, "perfil": {store.PerfilOperador}, "ativo": {"1"}}
		for _, t := range store.Telas {
			v.Set("n_"+t.Key, "0")
		}
		for k, n := range niveis {
			v.Set("n_"+k, n)
		}
		return v.Encode()
	}
	rec := a.req(&adm, "POST", "/admin/usuarios/"+opID, grade(map[string]string{"painel": "2", "mapa": "1", "admin_dados": "1", "admin_usuarios": "1"}), nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/usuarios?u="+opID {
		t.Fatalf("gravar grade: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := a.req(&adm, "POST", "/admin/usuarios/"+opID, grade(map[string]string{"mapa": "2"}), nil); !strings.Contains(rec.Body.String(), "nível inválido") {
		t.Errorf("nível que a tela não tem: %d", rec.Code)
	}

	// Painel em edição: abre e grava, mas não importa.
	b = a.req(&op, "GET", "/", "", nil).Body.String()
	if strings.Contains(b, "Importar DANFE") || strings.Contains(b, "Importar CSV") || !strings.Contains(b, `href="/mapa"`) {
		t.Error("painel em edição com importação ou sem o mapa")
	}
	if rec := a.req(&op, "POST", "/importar/danfe", "", map[string]string{"HX-Request": "true"}); rec.Code != http.StatusForbidden {
		t.Errorf("importar com edição: %d", rec.Code)
	}
	if b := a.req(&adm, "GET", "/", "", nil).Body.String(); !strings.Contains(b, "Importar DANFE") || strings.Contains(b, "Importar CSV") {
		t.Error("acesso total sem o Importar DANFE (ou ainda com o Importar CSV)")
	}
	// Os painéis flutuantes só têm o botão de gravar a partir de Edição.
	hx := map[string]string{"HX-Request": "true"}
	if b := a.req(&op, "GET", "/viagens/1/info", "", hx).Body.String(); !strings.Contains(b, `type="submit"`) {
		t.Error("edição sem o botão de gravar no painel flutuante")
	}
	if err := a.st.DefinirNivel(ctx, store.Actor{Nome: "t"}, op.u.ID, "painel", store.Visualizacao); err != nil {
		t.Fatal(err)
	}
	if rec := a.req(&op, "GET", "/viagens/1/info", "", hx); rec.Code != 200 || strings.Contains(rec.Body.String(), `type="submit"`) {
		t.Errorf("visualização com o botão de gravar: %d", rec.Code)
	}
	if rec := a.req(&op, "POST", "/viagens/1/info", "observacoes=x", hx); rec.Code != http.StatusForbidden {
		t.Errorf("visualização gravando: %d", rec.Code)
	}
	if rec := a.req(&op, "GET", "/mapa", "", nil); rec.Code != 200 {
		t.Errorf("mapa liberado: %d", rec.Code)
	}
	if rec := a.req(&op, "GET", "/relatorios", "", nil); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Errorf("relatórios sem acesso: %d %q", rec.Code, rec.Header().Get("Location"))
	}

	// Usuários em visualização: vê a grade, sem formulário; gravar é recusado.
	b = a.req(&op, "GET", "/admin/usuarios", "", nil).Body.String()
	if strings.Contains(b, `name="n_painel"`) || strings.Contains(b, "/excluir") || strings.Contains(b, "Novo usuário") || !strings.Contains(b, "Acesso total") {
		t.Error("Usuários em visualização com formulário")
	}
	if rec := a.req(&op, "POST", "/admin/usuarios/"+opID, grade(map[string]string{"painel": "3", "admin_usuarios": "3"}), map[string]string{"HX-Request": "true"}); rec.Code != http.StatusForbidden {
		t.Errorf("visualização gravando a própria grade: %d", rec.Code)
	}
	// O menu da Administração só mostra as seções liberadas.
	if !strings.Contains(b, `href="/admin/dados"`) || strings.Contains(b, `href="/admin/parametros"`) || strings.Contains(b, `action="/admin/backup"`) {
		t.Error("menu da Administração com seções não liberadas")
	}

	// Dados completos em visualização: sem edição e sem gravar.
	b = a.req(&op, "GET", "/admin/dados?c=2026-06&editar=1", "", nil).Body.String()
	if strings.Contains(b, `data-acao="editar"`) || strings.Contains(b, "data-editar") || strings.Contains(b, "data-del") {
		t.Error("Dados completos em visualização com edição")
	}
	if rec := a.req(&op, "POST", "/admin/dados/gravar", "", map[string]string{"HX-Request": "true"}); rec.Code != http.StatusForbidden {
		t.Errorf("gravar Dados completos em visualização: %d", rec.Code)
	}
	// Em edição: corrige células, mas não inclui nem exclui linhas.
	if err := a.st.DefinirNivel(ctx, store.Actor{Nome: "t"}, op.u.ID, "admin_dados", store.Edicao); err != nil {
		t.Fatal(err)
	}
	b = a.req(&op, "GET", "/admin/dados?c=2026-06", "", nil).Body.String()
	if !strings.Contains(b, `data-acao="editar"`) || strings.Contains(b, `data-acao="nova"`) || strings.Contains(b, "data-del") {
		t.Error("Dados completos em edição: quer editar sem incluir/excluir")
	}
	if rec := a.reqJSON(&op, "/admin/dados/gravar", strings.NewReader(`{"comp":"2026-06","exclusoes":[{"id":1,"versao":1}]}`)); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "acesso total") {
		t.Errorf("excluir linha com edição: %d %s", rec.Code, rec.Body.String())
	}

	// Exclusão: ninguém se exclui; o gestor exclui o outro e a sessão cai.
	if b := a.req(&adm, "POST", "/admin/usuarios/"+strconv.FormatInt(adm.u.ID, 10)+"/excluir", "", nil).Body.String(); !strings.Contains(b, "não pode excluir o seu próprio usuário") {
		t.Error("o gestor se excluiu")
	}
	if rec := a.req(&op, "POST", "/admin/usuarios/"+opID+"/excluir", "", map[string]string{"HX-Request": "true"}); rec.Code != http.StatusForbidden {
		t.Errorf("exclusão por quem só vê Usuários: %d", rec.Code)
	}
	if rec := a.req(&adm, "POST", "/admin/usuarios/"+opID+"/excluir", "", nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("excluir: %d %s", rec.Code, rec.Body.String())
	}
	if rec := a.req(&op, "GET", "/", "", nil); rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/entrar") {
		t.Errorf("sessão do excluído: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if b := a.req(&adm, "GET", "/admin/usuarios", "", nil).Body.String(); strings.Contains(b, `>op<`) {
		t.Error("usuário excluído ainda listado")
	}
}

// Sem nenhuma tela liberada, o usuário entra mas só vê a recusa.
func TestUsuarioSemTelas(t *testing.T) {
	a := novoAmbiente(t, Config{})
	adm := a.usuario("admin", "senha-de-teste-1", store.PerfilAdmin)
	nada := a.usuario("nada", "senha-de-teste-1", store.PerfilVisualizacao)
	if err := a.st.UpdateUser(context.Background(), store.Actor{Nome: "t"}, nada.u.ID, "Nada", store.PerfilVisualizacao, true, nil); err != nil {
		t.Fatal(err)
	}
	if rec := a.req(&nada, "GET", "/", "", nil); rec.Code != http.StatusForbidden {
		t.Errorf("sem telas: %d", rec.Code)
	}
	if rec := a.req(&adm, "GET", "/admin/", "", nil); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/usuarios" {
		t.Errorf("/admin: %d %q", rec.Code, rec.Header().Get("Location"))
	}
}

// Apresentações: a página leva as vistas, o nível e o texto de cada tela;
// POST /apresentacoes grava as vistas do próprio usuário.
func TestApresentacoesNaTela(t *testing.T) {
	a := novoAmbiente(t, Config{})
	op := a.usuario("op", "senha-de-teste-1", store.PerfilOperador)
	b := a.req(&op, "GET", "/", "", nil).Body.String()
	if !strings.Contains(b, `data-tour-vistos=""`) || !strings.Contains(b, `data-acessos="painel=3;relatorios=1"`) ||
		!strings.Contains(b, `/static/js/tour.js`) || !strings.Contains(b, `data-tour-abrir`) {
		t.Fatal("página sem os dados das apresentações")
	}
	i := strings.Index(b, `<script type="application/json" id="tourTelas">`)
	j := strings.Index(b[i:], "</script>")
	var telas map[string]map[string]string
	if i < 0 || j < 0 || json.Unmarshal([]byte(b[i+len(`<script type="application/json" id="tourTelas">`):i+j]), &telas) != nil ||
		telas["painel"]["nome"] != "Painel" || !strings.Contains(telas["painel"]["ajuda"], "Acesso total") {
		t.Fatalf("telas das apresentações: %v", telas)
	}
	if rec := a.req(&op, "POST", "/apresentacoes", "t=painel&t=mapa", map[string]string{"HX-Request": "true"}); rec.Code != http.StatusNoContent {
		t.Fatalf("marcar: %d", rec.Code)
	}
	if b := a.req(&op, "GET", "/", "", nil).Body.String(); !strings.Contains(b, `data-tour-vistos="painel mapa"`) {
		t.Error("apresentações vistas não voltaram na página")
	}
	if rec := a.req(nil, "POST", "/apresentacoes", "t=painel", nil); rec.Code == http.StatusNoContent {
		t.Error("marcar sem login")
	}
	semCSRF := op
	semCSRF.csrf = "x"
	if rec := a.req(&semCSRF, "POST", "/apresentacoes", "t=relatorios", nil); rec.Code == http.StatusNoContent {
		t.Error("marcar sem CSRF")
	}
}

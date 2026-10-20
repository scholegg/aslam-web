package web

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"aslam/internal/domain"
	"aslam/internal/store"
)

// moduloFalso: um módulo (como o WMS) que informa a última ação de cada login.
type moduloFalso struct{ at map[string]Atividade }

func (m moduloFalso) Rotas(*http.ServeMux, *Host)               {}
func (m moduloFalso) Menu(*http.Request, *store.User) *MenuItem { return nil }
func (m moduloFalso) UltimasAtividades(context.Context) (map[string]Atividade, error) {
	return m.at, nil
}

// Administração → Acessos: quem está online e em qual tela, quem entrou
// hoje, o último login e a última alteração (Aslam ou módulo).
func TestAcessos(t *testing.T) {
	a := novoAmbiente(t, Config{})
	adm := a.usuario("adm", "senha-de-teste-1", store.PerfilAdmin)
	op := a.usuario("op", "senha-de-teste-1", store.PerfilOperador)
	if _, err := a.st.CreateUser(context.Background(), store.Actor{Nome: "t"}, "sumido", "Sumido", "senha-de-teste-1", store.PerfilOperador, false); err != nil {
		t.Fatal(err)
	}
	a.importarCSV(&adm)
	hx := map[string]string{"HX-Request": "true"}
	if rec := a.req(&op, "POST", "/viagens/1/info", "observacoes=conferido&orig_observacoes=", hx); rec.Code != 200 {
		t.Fatalf("edição do operador: %d", rec.Code)
	}
	// Módulo informa uma ação do administrador mais nova que a dele no Aslam.
	a.srv.AdicionarModulo(moduloFalso{at: map[string]Atividade{
		"adm": {Em: domain.Now().Add(time.Minute), Tela: "WMS", Descricao: "H Chegada · carga 7"},
	}})
	a.h = a.srv.Handler()

	// O operador tem o painel e duas abas do mapa abertos.
	for _, tela := range []string{"painel", "mapa", "mapa"} {
		liberar, ok := a.srv.reservarSSE(op.u.ID, tela)
		if !ok {
			t.Fatal("vaga de tempo real")
		}
		defer liberar()
	}

	rec := a.req(&adm, "GET", "/admin/acessos", "", nil)
	b := rec.Body.String()
	if rec.Code != 200 {
		t.Fatalf("acessos: %d", rec.Code)
	}
	for _, quer := range []string{"● Online", "Painel", "Mapa de Entregas", "(2 abas)", "Observações · documento 123",
		"WMS", "H Chegada · carga 7", "Entrou hoje", "Sumido", "nunca", `hx-trigger="every 30s"`} {
		if !strings.Contains(b, quer) {
			t.Errorf("acessos sem %q", quer)
		}
	}
	// Online primeiro (procura só na tabela: o menu do topo também tem o nome).
	tab := b[strings.Index(b, `id="acessos"`):]
	if i, j := strings.Index(tab, ">op<"), strings.Index(tab, ">adm<"); i < 0 || j < 0 || i > j {
		t.Errorf("ordem: operador online deveria vir antes (op %d, adm %d)", i, j)
	}
	// A recarga do htmx traz só o corpo.
	if rec := a.req(&adm, "GET", "/admin/acessos", "", hx); rec.Code != 200 || strings.Contains(rec.Body.String(), "<html") || !strings.Contains(rec.Body.String(), `id="acessos"`) {
		t.Errorf("fragmento: %d", rec.Code)
	}
	if rec := a.req(&op, "GET", "/admin/acessos", "", hx); rec.Code != http.StatusForbidden {
		t.Errorf("operador em acessos: %d", rec.Code)
	}
	// Fechar as abas tira o usuário de "online".
	a.srv.sse.mu.Lock()
	n := len(a.srv.sse.telas[op.u.ID])
	a.srv.sse.mu.Unlock()
	if n != 2 {
		t.Errorf("telas abertas do operador: %d", n)
	}
}

func TestTelaValida(t *testing.T) {
	casos := map[string]string{
		"painel": "painel", "wms": "wms", "wms_admin_log": "wms_admin_log", "admin_dados": "admin_dados",
		"<script>": "outra", "": "outra", "wms_admin_<b>": "outra", strings.Repeat("x", 500): "outra",
	}
	for in, quer := range casos {
		if got := telaValida(in); got != quer {
			t.Errorf("telaValida(%q) = %q, quer %q", in, got, quer)
		}
	}
	if nomeTela("wms_admin_log") != "WMS · Administração" || nomeTela("outra") != "Outra tela" {
		t.Error("nomeTela")
	}
}

// Liberar a vaga tira a tela da presença.
func TestPresencaLibera(t *testing.T) {
	s := &Server{}
	l1, _ := s.reservarSSE(1, "painel")
	l2, _ := s.reservarSSE(1, "mapa")
	if on := s.online(); len(on[1]) != 2 {
		t.Fatalf("online: %v", on)
	}
	l1()
	l2()
	if on := s.online(); len(on) != 0 {
		t.Errorf("continuou online: %v", on)
	}
}

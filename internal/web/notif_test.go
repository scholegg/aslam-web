package web

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"aslam/internal/domain"
	"aslam/internal/rastreio"
	"aslam/internal/store"
)

// O sino da última consulta à OpenTech no painel: só para quem tem acesso
// total ao painel, com quantos registros a consulta incluiu e atualizou.
func TestNotifConsulta(t *testing.T) {
	ctx := context.Background()
	a := novoAmbiente(t, Config{})
	adm := a.usuario("adm", "senha-de-teste-1", store.PerfilAdmin)
	edi := a.usuario("edi", "senha-de-teste-1", store.PerfilOperador)
	if err := a.st.UpdateUser(ctx, store.Actor{Nome: "t"}, edi.u.ID, "Edi", store.PerfilOperador, true, map[string]int{"painel": 2}); err != nil {
		t.Fatal(err)
	}
	// Sem o rastreio ligado: o sino some (resposta vazia).
	if rec := a.req(&adm, "GET", "/painel/consulta", "", nil); rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != "" {
		t.Errorf("sino sem o rastreio: %d %q", rec.Code, rec.Body.String())
	}
	rb, err := rastreio.Abrir(filepath.Join(t.TempDir(), "rastreio.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer rb.Fechar()
	a.srv.UsarRastreio(rb)

	if b := a.req(&adm, "GET", "/", "", nil).Body.String(); !strings.Contains(b, `id="notifConsulta" hx-get="/painel/consulta"`) {
		t.Error("painel sem o sino para quem tem acesso total")
	}
	if b := a.req(&edi, "GET", "/", "", nil).Body.String(); strings.Contains(b, "notifConsulta") {
		t.Error("sino para quem só edita o painel")
	}
	if rec := a.req(&edi, "GET", "/painel/consulta", "", nil); rec.Code == 200 {
		t.Error("sino lido por quem só edita o painel")
	}
	if b := a.req(&adm, "GET", "/painel/consulta", "", nil).Body.String(); !strings.Contains(b, "Nenhuma consulta feita ainda.") || !strings.Contains(b, `data-total="0"`) {
		t.Errorf("sino sem consulta: %s", b)
	}

	em := domain.Now()
	id, _ := rb.IniciarConsulta(ctx, em)
	if err := rb.GravarPainel(ctx, id, rastreio.ResumoPainel{Novas: 2, Alteradas: 15}, ""); err != nil {
		t.Fatal(err)
	}
	b := a.req(&adm, "GET", "/painel/consulta", "", nil).Body.String()
	if !strings.Contains(b, `data-consulta="`+strconv.FormatInt(id, 10)+`" data-total="17"`) || !strings.Contains(b, "<b>2</b> registros novos incluídos") ||
		!strings.Contains(b, "<b>15</b> registros atualizados") || !strings.Contains(b, domain.FmtDate(&em)) {
		t.Errorf("sino da consulta: %s", b)
	}
	// A consulta seguinte, sem a sincronização (erro): o aviso, sem número.
	id2, _ := rb.IniciarConsulta(ctx, em)
	if err := rb.GravarPainel(ctx, id2, rastreio.ResumoPainel{}, "relação de AEs: fora do ar"); err != nil {
		t.Fatal(err)
	}
	if b := a.req(&adm, "GET", "/painel/consulta", "", nil).Body.String(); !strings.Contains(b, "O painel não foi atualizado nesta consulta: relação de AEs: fora do ar") ||
		!strings.Contains(b, `data-total="0"`) {
		t.Errorf("sino com a sincronização falha: %s", b)
	}
}

package web

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"aslam/internal/rastreio"
	"aslam/internal/store"
)

// Pausa das consultas à OpenTech: o seletor aparece em Dados completos e
// Dados Fiscais para quem abre as telas; só os administradores do sistema
// mudam; cada mudança vai para a auditoria.
func TestPausaOpenTech(t *testing.T) {
	ctx := context.Background()
	a := novoAmbiente(t, Config{})
	adm := a.usuario("adm", "senha-de-teste-1", store.PerfilAdmin)

	// Sem a consulta ligada, nada de seletor.
	if b := a.req(&adm, "GET", "/admin/opentech/pausa", "", nil).Body.String(); strings.Contains(b, `class="otp`) {
		t.Error("seletor sem a consulta à OpenTech ligada")
	}
	rb, err := rastreio.Abrir(filepath.Join(t.TempDir(), "rastreio.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer rb.Fechar()
	col := rastreio.NovoColetor(rb, nil, nil, 0, t.Logf)
	a.srv.UsarPausa(col)

	for _, p := range []string{"/admin/dados", "/admin/fiscais"} {
		if b := a.req(&adm, "GET", p, "", nil).Body.String(); !strings.Contains(b, `hx-get="/admin/opentech/pausa"`) {
			t.Errorf("%s sem o seletor de pausa", p)
		}
	}
	b := a.req(&adm, "GET", "/admin/opentech/pausa", "", nil).Body.String()
	if !strings.Contains(b, `<form class="otp"`) || !strings.Contains(b, `name="pausar" value="1"`) || strings.Contains(b, "otp-btn off") || !strings.Contains(b, "Nos horários de sempre") {
		t.Errorf("seletor do administrador: %s", b)
	}

	// Quem só vê Dados completos: o bloco sem o botão, e não muda.
	dados := a.usuario("dados", "senha-de-teste-1", store.PerfilOperador)
	if err := a.st.UpdateUser(ctx, store.Actor{Nome: "t"}, dados.u.ID, "Dados", store.PerfilOperador, true, map[string]int{"painel": 3, "admin_dados": 1}); err != nil {
		t.Fatal(err)
	}
	if b := a.req(&dados, "GET", "/admin/opentech/pausa", "", nil).Body.String(); !strings.Contains(b, "otp-btn off") || strings.Contains(b, `name="pausar"`) {
		t.Error("seletor destravado para quem não é administrador do sistema")
	}
	if rec := a.req(&dados, "POST", "/admin/opentech/pausa", "pausar=1", nil); rec.Code != 403 {
		t.Errorf("quem não é administrador pausou: %d", rec.Code)
	}
	vis := a.usuario("vis", "senha-de-teste-1", store.PerfilVisualizacao)
	if rec := a.req(&vis, "GET", "/admin/opentech/pausa", "", nil); rec.Code != 403 {
		t.Errorf("seletor para quem não abre as telas: %d", rec.Code)
	}
	if rec := a.req(&adm, "POST", "/admin/opentech/pausa", "pausar=1", map[string]string{"X-CSRF-Token": "x"}); rec.Code == 200 {
		t.Error("pausa sem CSRF")
	}

	// Pausar e retomar.
	b = a.req(&adm, "POST", "/admin/opentech/pausa", "pausar=1", nil).Body.String()
	if p, _ := col.Pausa(ctx); !p.Pausada || p.Por != "adm" || !strings.Contains(b, `class="otp pausada"`) || !strings.Contains(b, "Desde ") ||
		!strings.Contains(b, "por adm") || !strings.Contains(b, `name="pausar" value="0"`) || !strings.Contains(b, "Retomar consultas") {
		t.Errorf("pausar: %+v %s", p, b)
	}
	b = a.req(&adm, "POST", "/admin/opentech/pausa", "pausar=0", nil).Body.String()
	if p, _ := col.Pausa(ctx); p.Pausada || !strings.Contains(b, "Consultas retomadas.") || strings.Contains(b, "otp pausada") {
		t.Errorf("retomar: %+v %s", p, b)
	}
	log, _, _ := a.st.AuditLog(ctx, store.AuditFilter{Limit: 5})
	if len(log) < 2 || log[0].Acao != AcaoPausa || log[0].Detalhe != "Consultas à OpenTech retomadas" || log[1].Detalhe != "Consultas à OpenTech pausadas" ||
		telaDaAuditoria(AcaoPausa) != "Administração · Consultas OpenTech" {
		t.Errorf("auditoria: %+v", log)
	}
}

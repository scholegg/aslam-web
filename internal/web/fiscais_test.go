package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"aslam/internal/domain"
	"aslam/internal/store"
)

// Administração → Dados Fiscais: só administrador; notas e entregas do
// mês; gravação com validação (unidade, chave da própria nota), conflito
// e auditoria; Dados completos trava peso de linha com várias notas.
func TestDadosFiscais(t *testing.T) {
	a := novoAmbiente(t, Config{})
	ctx := context.Background()
	adm := a.usuario("admin", "senha-de-teste-1", store.PerfilAdmin)
	op := a.usuario("oper", "senha-de-teste-1", store.PerfilOperador)
	if err := a.st.Write(ctx, store.Actor{Nome: "t"}, func(tx *store.Tx) error {
		if err := tx.EnsureComp(store.Comp{Ano: 2026, Mes: 6}); err != nil {
			return err
		}
		for i, doc := range []string{"88607-88608", "90001"} {
			if err := tx.InsertTrip(&domain.Trip{Ano: 2026, Mes: 6, Ordem: int64(i + 1), AutEmbarque: "AE1", Documento: doc, Destinatario: "CLIENTE <b>X</b>"}, "teste"); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	notas, _ := a.st.NotasDaCompetencia(ctx, store.Comp{Ano: 2026, Mes: 6})
	if len(notas) != 3 {
		t.Fatalf("notas: %d", len(notas))
	}
	n1 := notas[0]
	post := func(s *sessaoTeste, body string) (int, string) {
		r := a.reqJSON(s, "/admin/fiscais/gravar", strings.NewReader(body))
		return r.Code, r.Body.String()
	}

	if rec := a.req(&op, "GET", "/admin/fiscais?c=2026-06", "", nil); rec.Code != http.StatusSeeOther && rec.Code != http.StatusForbidden {
		t.Errorf("operador em Dados Fiscais: %d", rec.Code)
	}
	if code, _ := post(&op, `{"comp":"2026-06","visao":"notas","edicoes":[]}`); code != http.StatusForbidden && code != http.StatusSeeOther {
		t.Errorf("operador gravando Dados Fiscais: %d", code)
	}
	rec := a.req(&adm, "GET", "/admin/fiscais?c=2026-06", "", nil)
	b := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(b, `data-id="`+strconv.FormatInt(n1.ID, 10)+`"`) || !strings.Contains(b, "Unidade emitente") || strings.Contains(b, "<b>X</b>") {
		t.Fatalf("página notas: %d", rec.Code)
	}
	if rec := a.req(&adm, "GET", "/admin/fiscais?c=2026-06&v=entregas", "", nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), "2 notas") {
		t.Errorf("página entregas: %d", rec.Code)
	}

	id := strconv.FormatInt(n1.ID, 10)
	ed := func(campo, valor, orig string) string {
		return `{"id":` + id + `,"campo":"` + campo + `","valor":"` + valor + `","orig":"` + orig + `"}`
	}
	// Unidade fora da lista e chave de outra nota: nada é gravado.
	chaveOutra := "51260612345678000190550010000886091012345678" // nº 88609
	code, body := post(&adm, `{"comp":"2026-06","visao":"notas","edicoes":[`+ed("unidade", "Cuiabá", "")+`,`+ed("chave", chaveOutra, "")+`]}`)
	if code != http.StatusUnprocessableEntity || !strings.Contains(body, `"campo":"unidade"`) || !strings.Contains(body, "da nota 88609") {
		t.Fatalf("validação: %d %s", code, body)
	}
	chave := "51260612345678000190550010000886071012345678" // nº 88607
	code, body = post(&adm, `{"comp":"2026-06","visao":"notas","edicoes":[`+ed("unidade", "matupa", "")+`,`+ed("chave", chave, "")+`,`+
		ed("peso", "1.200,5", "")+`,`+ed("autorizacao", "10/06/2026 08:30:00", "")+`,`+ed("cteFrete", "12345", "")+`]}`)
	if code != 200 || !strings.Contains(body, `"ok":true`) {
		t.Fatalf("gravar nota: %d %s", code, body)
	}
	ns, _ := a.st.NotasDe(ctx, []int64{n1.ViagemID})
	if g := ns[n1.ViagemID][0]; g.Unidade != "Matupá" || g.Chave != chave || g.Peso == nil || *g.Peso != 1200.5 || g.CteFrete != "12345" || g.Autorizacao == nil {
		t.Errorf("nota gravada: %+v", g)
	}
	// Quem abriu antes e grava de novo esbarra no conflito.
	if code, body := post(&adm, `{"comp":"2026-06","visao":"notas","edicoes":[`+ed("cteFrete", "999", "")+`]}`); code != http.StatusUnprocessableEntity || !strings.Contains(body, "12345") {
		t.Errorf("conflito: %d %s", code, body)
	}
	// Entregas: valor por linha, auditado.
	vid := strconv.FormatInt(n1.ViagemID, 10)
	code, body = post(&adm, `{"comp":"2026-06","visao":"entregas","edicoes":[{"id":`+vid+`,"campo":"gastosDescargas","valor":"350,00","orig":""},{"id":`+vid+`,"campo":"cteDiarias","valor":"CT-9","orig":""}]}`)
	if code != 200 {
		t.Fatalf("gravar entrega: %d %s", code, body)
	}
	tr, _ := a.st.Trip(ctx, n1.ViagemID)
	if tr.GastosDescargas == nil || *tr.GastosDescargas != 350 || tr.CteDiarias != "CT-9" || *tr.Peso != 1200.5 || !tr.PesoParcial() {
		t.Errorf("linha depois da gravação: %+v", tr)
	}
	if code, _ := post(&adm, `{"comp":"2026-06","visao":"entregas","edicoes":[{"id":`+vid+`,"campo":"observacoes","valor":"x","orig":""}]}`); code != http.StatusUnprocessableEntity {
		t.Errorf("coluna de fora em entregas: %d", code)
	}
	log, _, _ := a.st.AuditLog(ctx, store.AuditFilter{ViagemID: n1.ViagemID})
	campos := map[string]bool{}
	for _, e := range log {
		if e.Acao == "editar_fiscal" {
			campos[e.Campo] = true
		}
	}
	for _, k := range []string{"unidadeNota", "chaveNota", "peso", "dataHoraNfe", "cteFrete", "gastosDescargas", "cteDiarias"} {
		if !campos[k] {
			t.Errorf("auditoria sem %s: %v", k, campos)
		}
	}
	if rec := a.req(&adm, "GET", "/admin/auditoria", "", nil); !strings.Contains(rec.Body.String(), "CTe do frete") {
		t.Error("auditoria sem o rótulo do CTe do frete")
	}

	// Dados completos: peso da linha de duas notas fica travado (e o servidor recusa).
	rec = a.req(&adm, "GET", "/admin/dados?c=2026-06", "", nil)
	if !strings.Contains(rec.Body.String(), `class="bloq" title="Esta linha tem 2 notas`) {
		t.Error("célula de peso travada em Dados completos")
	}
	rr := a.reqJSON(&adm, "/admin/dados/gravar", strings.NewReader(`{"comp":"2026-06","edicoes":[{"id":`+vid+`,"campo":"peso","valor":"5","orig":"1200,5"}]}`))
	if rr.Code != http.StatusUnprocessableEntity || !strings.Contains(rr.Body.String(), "Dados Fiscais") {
		t.Errorf("peso por Dados completos: %d %s", rr.Code, rr.Body.String())
	}
}

// reqJSON: POST com corpo JSON (as tabelas de edição gravam assim).
func (a *ambiente) reqJSON(s *sessaoTeste, path string, body *strings.Reader) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", path, body)
	req.Header.Set("Content-Type", "application/json")
	if s != nil {
		req.AddCookie(&http.Cookie{Name: a.srv.cookieSessao(), Value: s.tok})
		req.Header.Set("X-CSRF-Token", s.csrf)
	}
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	return rec
}

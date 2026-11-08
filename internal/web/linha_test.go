package web

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"aslam/internal/domain"
	"aslam/internal/store"
)

// Janela de edição da linha (Ctrl+Alt+E): abre para quem edita Dados
// completos ou Dados Fiscais, com cada campo pela sua permissão; grava só o
// que mudou; recusada, volta com o que foi digitado e o erro no campo.
func TestJanelaLinha(t *testing.T) {
	ctx := context.Background()
	a := novoAmbiente(t, Config{})
	ini := time.Date(2026, 10, 28, 7, 15, 0, 0, domain.Loc)
	c := store.Comp{Ano: 2026, Mes: 10}
	tr := &domain.Trip{Ano: 2026, Mes: 10, Ordem: 1, Documento: "101", AutEmbarque: "37000001", Motorista: "JOAO", Destinatario: "CLIENTE X",
		CidadeOrigem: "SINOP", PrevisaoInicio: &ini}
	if err := a.st.Write(ctx, store.Actor{Nome: "carga"}, func(tx *store.Tx) error {
		if err := tx.EnsureComp(c); err != nil {
			return err
		}
		return tx.InsertTrip(tr, "teste")
	}); err != nil {
		t.Fatal(err)
	}
	ns, _ := a.st.NotasDe(ctx, []int64{tr.ID})
	nota := ns[tr.ID][0]
	rota := "/viagens/" + strconv.FormatInt(tr.ID, 10) + "/dados"

	// Quem só edita o painel não abre a janela.
	op := a.usuario("op", "senha-de-teste-1", store.PerfilOperador)
	if rec := a.req(&op, "GET", rota, "", map[string]string{"HX-Request": "true"}); rec.Code != 403 {
		t.Errorf("operador abriu a janela: %d", rec.Code)
	}
	// Só Dados Fiscais: as notas editáveis, o motorista só para leitura.
	fis := a.usuario("fis", "senha-de-teste-1", store.PerfilOperador)
	if err := a.st.UpdateUser(ctx, store.Actor{Nome: "t"}, fis.u.ID, "Fis", store.PerfilOperador, true, map[string]int{"painel": 1, "admin_fiscais": 2}); err != nil {
		t.Fatal(err)
	}
	b := a.req(&fis, "GET", rota, "", nil).Body.String()
	if !strings.Contains(b, `data-modal="linhaOverlay"`) || strings.Contains(b, `name="v_motorista"`) || !strings.Contains(b, `name="v_nota_`+strconv.FormatInt(nota.ID, 10)+`_peso"`) ||
		!strings.Contains(b, `name="v_valorDifDescarga"`) {
		t.Errorf("janela de quem só edita Dados Fiscais: %s", b)
	}
	// Unidade emitente: só leitura, sem lista, para todos (vem da DANFE).
	for _, u := range []sessaoTeste{fis, a.usuario("adm2", "senha-de-teste-1", store.PerfilAdmin)} {
		b := a.req(&u, "GET", rota, "", nil).Body.String()
		if strings.Contains(b, `_unidade"`) || strings.Contains(b, ">Matupá</option>") || !strings.Contains(b, `title="A Unidade emitente vem da DANFE e não se edita aqui."`) {
			t.Errorf("unidade emitente editável na janela: %s", b)
		}
	}
	// Administrador: tudo, com a Previsão de Início editável e o Início da
	// Viagem só para leitura; o seletor das consultas no rodapé (sem a
	// consulta ligada neste teste, não).
	adm := a.usuario("adm", "senha-de-teste-1", store.PerfilAdmin)
	b = a.req(&adm, "GET", rota, "", nil).Body.String()
	// Situação tempo entrega/tratativa: a lista; a linha sem valor mostra o
	// vazio selecionado (fica como está se ninguém escolher).
	lista := func(b string) string {
		i := strings.Index(b, `name="v_situacaoTempoEntregaTratativa"`)
		if i < 0 {
			t.Fatalf("sem a lista da Situação tempo: %s", b)
		}
		return b[i : i+strings.Index(b[i:], "</select>")]
	}
	if l := lista(b); !strings.Contains(l, `<option value="" selected>—</option>`) || !strings.Contains(l, `<option value="NO PRAZO">`) ||
		!strings.Contains(l, `<option value="ATRASADA">`) || !strings.Contains(l, `<option value="POSSÍVEL ATRASO">`) || strings.Count(l, "<option") != 4 {
		t.Errorf("lista da Situação tempo (vazia): %s", l)
	}
	// Valor fora da lista (ADIANTADA): continua selecionado, marcado, sem o vazio.
	if err := a.st.Write(ctx, store.Actor{Nome: "t"}, func(tx *store.Tx) error {
		antes, err := tx.TripForUpdate(tr.ID)
		if err != nil {
			return err
		}
		d := antes.Clone()
		d.SituacaoTempoEntregaTratativa = "ADIANTADA"
		_, err = tx.UpdateTrip(antes, d, "teste")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if l := lista(a.req(&adm, "GET", rota, "", nil).Body.String()); !strings.Contains(l, `<option value="ADIANTADA" selected>ADIANTADA (fora da lista)</option>`) ||
		strings.Contains(l, `value=""`) || strings.Count(l, "<option") != 4 {
		t.Errorf("lista da Situação tempo (ADIANTADA): %s", l)
	}
	b = a.req(&adm, "GET", rota, "", nil).Body.String()
	if !strings.Contains(b, `name="v_motorista" class="edit-input" value="JOAO"`) || !strings.Contains(b, `name="v_previsaoInicio"`) ||
		strings.Contains(b, `name="v_inicioViagem"`) || !strings.Contains(b, `data-mascara="datahora"`) || strings.Contains(b, "otp-slot") ||
		strings.Contains(b, `name="v_observacoes"`) || strings.Contains(b, `name="v_obsDevolucao"`) || strings.Contains(b, `name="v_casoDevolucao"`) ||
		strings.Contains(b, `name="v_gastosDescargas"`) || strings.Contains(b, `name="v_motivoDescarga"`) || strings.Contains(b, "Observações Devolução") {
		t.Errorf("janela do administrador: %s", b)
	}

	// Gravar: só o que mudou vai (o destinatário igual não conta).
	form := url.Values{}
	form.Set("v_motorista", "MARIA")
	form.Set("o_motorista", "JOAO")
	form.Set("v_destinatario", "CLIENTE X")
	form.Set("o_destinatario", "CLIENTE X")
	form.Set("v_nota_"+strconv.FormatInt(nota.ID, 10)+"_peso", "1500")
	form.Set("o_nota_"+strconv.FormatInt(nota.ID, 10)+"_peso", "")
	rec := a.req(&adm, "POST", rota, form.Encode(), map[string]string{"HX-Request": "true"})
	if rec.Code != 200 || !strings.Contains(rec.Header().Get("HX-Trigger"), "Gravado: 2 campo(s)") || !strings.Contains(rec.Header().Get("HX-Trigger"), "linhaOverlay") {
		t.Errorf("gravar: %d %s %s", rec.Code, rec.Header().Get("HX-Trigger"), rec.Body.String())
	}
	if got, _ := a.st.Trip(ctx, tr.ID); got.Motorista != "MARIA" || got.Peso == nil || *got.Peso != 1500 {
		t.Errorf("linha depois de gravar: %+v", got)
	}
	// Recusada (data inválida): a janela volta com o digitado e o erro.
	form = url.Values{}
	form.Set("v_previsaoEntrega", "31/02/2026 10:00:00")
	form.Set("o_previsaoEntrega", "")
	form.Set("v_motorista", "PEDRO")
	form.Set("o_motorista", "MARIA")
	rec = a.req(&adm, "POST", rota, form.Encode(), map[string]string{"HX-Request": "true"})
	b = rec.Body.String()
	if rec.Code != 200 || !strings.Contains(b, "Nada foi gravado") || !strings.Contains(b, `value="31/02/2026 10:00:00"`) || !strings.Contains(b, `value="PEDRO"`) ||
		!strings.Contains(b, "lin-com-erro") || !strings.Contains(b, `class="lin-erro"`) {
		t.Errorf("gravação recusada: %d %s", rec.Code, b)
	}
	if got, _ := a.st.Trip(ctx, tr.ID); got.Motorista != "MARIA" {
		t.Errorf("gravou parte da janela recusada: %s", got.Motorista)
	}
	// Quem não edita nada também não grava.
	if rec := a.req(&op, "POST", rota, "v_motorista=X&o_motorista=MARIA", map[string]string{"HX-Request": "true"}); rec.Code != 403 {
		t.Errorf("operador gravou: %d", rec.Code)
	}
}

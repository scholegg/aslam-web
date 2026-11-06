package web

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"aslam/internal/domain"
	"aslam/internal/store"
)

// Janela de datas: o botão Calculadora fica verde quando a Valor Dif
// Descarga já está gravada; gravar um cálculo que registra a diferença avisa
// a janela aberta (evento calc-gravado). Sem Valor Descarga, a diferença não
// é gravada e o botão não muda.
func TestCalculadoraVerde(t *testing.T) {
	a := novoAmbiente(t, Config{})
	ctx := context.Background()
	peso, valor := 30000.0, 600.0
	com := &domain.Trip{Ano: 2026, Mes: 6, Ordem: 1, AutEmbarque: "AE1", Documento: "101", Destinatario: "CLIENTE", Peso: &peso, GastosDescargas: &valor}
	sem := &domain.Trip{Ano: 2026, Mes: 6, Ordem: 2, AutEmbarque: "AE2", Documento: "102", Destinatario: "CLIENTE", Peso: &peso}
	if err := a.st.Write(ctx, store.Actor{Nome: "t"}, func(tx *store.Tx) error {
		if err := tx.EnsureComp(store.Comp{Ano: 2026, Mes: 6}); err != nil {
			return err
		}
		if err := tx.InsertTrip(com, "teste"); err != nil {
			return err
		}
		return tx.InsertTrip(sem, "teste")
	}); err != nil {
		t.Fatal(err)
	}
	adm := a.usuario("adm", "senha-de-teste-1", store.PerfilAdmin)
	hx := map[string]string{"HX-Request": "true"}
	botao := func(tr *domain.Trip) string {
		b := a.req(&adm, "GET", "/viagens/"+strconv.FormatInt(tr.ID, 10)+"/datas", "", hx).Body.String()
		i := strings.Index(b, "data-calc-btn")
		if i < 0 {
			t.Fatalf("janela de datas sem o botão Calculadora: %s", b)
		}
		ini := strings.LastIndex(b[:i], "<button")
		return b[ini : i+strings.Index(b[i:], "</button>")]
	}
	if b := botao(com); !strings.Contains(b, "btn-accent") || strings.Contains(b, "btn-calc-ok") {
		t.Errorf("sem cálculo, o botão não é o vermelho: %s", b)
	}
	salvar := func(tr *domain.Trip) string {
		f := url.Values{"solicitado": {"750,00"}, "obs": {"cliente aceitou"}}
		rec := a.req(&adm, "POST", "/viagens/"+strconv.FormatInt(tr.ID, 10)+"/calculadora", f.Encode(), hx)
		if rec.Code != 200 {
			t.Fatalf("salvar cálculo: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
		}
		return rec.Header().Get("HX-Trigger")
	}
	if h := salvar(com); !strings.Contains(h, `"calc-gravado":`+strconv.FormatInt(com.ID, 10)) {
		t.Errorf("gravar com a diferença não avisa a janela: %s", h)
	}
	if b := botao(com); !strings.Contains(b, "btn-calc-ok") || strings.Contains(b, "btn-accent") || !strings.Contains(b, "Valor Dif Descarga já gravada") {
		t.Errorf("com a Valor Dif Descarga, o botão não ficou verde: %s", b)
	}
	// Sem Valor Descarga: o cálculo grava, a diferença não, o botão não muda.
	if h := salvar(sem); strings.Contains(h, "calc-gravado") {
		t.Errorf("sem Valor Descarga, avisou a janela: %s", h)
	}
	if b := botao(sem); strings.Contains(b, "btn-calc-ok") {
		t.Errorf("sem a Valor Dif Descarga, o botão ficou verde: %s", b)
	}
}

// Obs. Valor Descarga obrigatória: o cálculo com ela vazia é recusado, com
// o aviso, e nada muda na linha.
func TestCalculadoraObsObrigatoria(t *testing.T) {
	a := novoAmbiente(t, Config{})
	ctx := context.Background()
	peso, valor := 30000.0, 600.0
	tr := &domain.Trip{Ano: 2026, Mes: 6, Ordem: 1, AutEmbarque: "AE1", Documento: "101", Destinatario: "CLIENTE", Peso: &peso, GastosDescargas: &valor,
		ObsValorDescarga: "obs anterior"}
	if err := a.st.Write(ctx, store.Actor{Nome: "t"}, func(tx *store.Tx) error {
		if err := tx.EnsureComp(store.Comp{Ano: 2026, Mes: 6}); err != nil {
			return err
		}
		return tx.InsertTrip(tr, "teste")
	}); err != nil {
		t.Fatal(err)
	}
	adm := a.usuario("adm", "senha-de-teste-1", store.PerfilAdmin)
	rota := "/viagens/" + strconv.FormatInt(tr.ID, 10) + "/calculadora"
	for _, obs := range []string{"", "   "} {
		f := url.Values{"solicitado": {"750,00"}, "obs": {obs}}
		rec := a.req(&adm, "POST", rota, f.Encode(), map[string]string{"HX-Request": "true"})
		if rec.Code != 422 || !strings.Contains(rec.Header().Get("HX-Trigger"), "Informe a Obs. Valor Descarga") || strings.Contains(rec.Header().Get("HX-Trigger"), "calcOverlay") {
			t.Errorf("obs %q: %d %s", obs, rec.Code, rec.Header().Get("HX-Trigger"))
		}
	}
	if got, _ := a.st.Trip(ctx, tr.ID); got.ValorDifDescarga != nil || got.ObsValorDescarga != "obs anterior" {
		t.Errorf("a recusa mudou a linha: dif=%v obs=%q", got.ValorDifDescarga, got.ObsValorDescarga)
	}
	// A caixa avisa que é obrigatória.
	b := a.req(&adm, "GET", rota, "", map[string]string{"HX-Request": "true"}).Body.String()
	if !strings.Contains(b, "(obrigatória)") || !strings.Contains(b, `data-obs-erro role="alert" hidden`) {
		t.Errorf("caixa da Obs. Valor Descarga: %s", b)
	}
}

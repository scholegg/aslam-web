package webui

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"aslam/internal/domain"
	"aslam/internal/escoltas"
	"aslam/internal/store"
	"aslam/internal/web"
	webassets "aslam/web"
	escoltasassets "aslam/web/escoltas"
)

type cliente struct {
	h         http.Handler
	tok, csrf string
}

func (c *cliente) do(method, path string, v url.Values) *httptest.ResponseRecorder {
	var body io.Reader
	if v != nil {
		body = strings.NewReader(v.Encode())
	}
	req := httptest.NewRequest(method, path, body)
	req.AddCookie(&http.Cookie{Name: "aslam_sessao", Value: c.tok})
	req.Header.Set("HX-Request", "true")
	req.Header.Set("X-CSRF-Token", c.csrf)
	if v != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	return rec
}

// A tela segue a grade de acessos (tela "escoltas"); a viagem liga a
// escolta às linhas do painel pela AE, e cada documento entregue conta.
func TestControleDeEscoltas(t *testing.T) {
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
	eb, err := escoltas.Abrir(filepath.Join(dir, "escoltas.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer eb.Fechar()
	srv, err := web.New(web.Config{Addr: ":0"}, st, webassets.FS, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	srv.AdicionarModulo(Novo(eb, st, escoltasassets.FS))
	h := srv.Handler()

	ator := store.Actor{Nome: "t"}
	entrar := func(login, perfil string, nivel int) *cliente {
		u, err := st.CreateUser(ctx, ator, login, "Nome "+login, "senha-de-teste-1", perfil, false)
		if err != nil {
			t.Fatal(err)
		}
		if nivel > 0 {
			if err := st.DefinirNivel(ctx, ator, u.ID, "escoltas", nivel); err != nil {
				t.Fatal(err)
			}
		}
		tok, _ := st.CreateSession(ctx, u, time.Hour, "", "")
		sess, _ := st.SessionByToken(ctx, tok)
		return &cliente{h: h, tok: tok, csrf: sess.CSRF}
	}
	semAcesso := entrar("adm", store.PerfilAdmin, 0)
	ver := entrar("ver", store.PerfilOperador, store.Visualizacao)
	edita := entrar("edita", store.PerfilOperador, store.Edicao)
	total := entrar("total", store.PerfilOperador, store.AcessoTotal)

	// Painel: a viagem AE7 com dois documentos.
	if err := st.Write(ctx, ator, func(tx *store.Tx) error {
		if err := tx.EnsureComp(store.Comp{Ano: 2026, Mes: 10}); err != nil {
			return err
		}
		for i, doc := range []string{"500-501", "502"} {
			if err := tx.InsertTrip(&domain.Trip{Ano: 2026, Mes: 10, Ordem: int64(i + 1), AutEmbarque: "AE7", Documento: doc,
				Destinatario: []string{"CLIENTE <b>A</b>", "CLIENTE B"}[i]}, "teste"); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// Escoltas: duas reservadas em outubro.
	slcs, err := eb.Reservar(ctx, escoltas.Autor{Nome: "t"}, 2026, 10, 2)
	if err != nil {
		t.Fatal(err)
	}
	es, _ := eb.DoMes(ctx, 2026, 10)
	id := strconv.FormatInt(es[0].ID, 10)

	// Sem a tela na grade: nem o administrador entra (e não vê no menu).
	if rec := semAcesso.do("GET", "/escoltas", nil); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String()+rec.Header().Get("HX-Trigger"), "acesso ao Controle de Escoltas") {
		t.Errorf("sem acesso: %d", rec.Code)
	}
	if b := semAcesso.do("GET", "/", nil).Body.String(); strings.Contains(b, `href="/escoltas"`) {
		t.Error("menu com a tela para quem não tem acesso")
	}

	// Visualização: vê a tela, sem campos nem reserva; não grava.
	b := ver.do("GET", "/escoltas", nil).Body.String()
	if !strings.Contains(b, "Controle de Escoltas") || !strings.Contains(b, "Reservadas") || strings.Contains(b, `name="valor"`) ||
		strings.Contains(b, "escReservar") || !strings.Contains(b, strconv.FormatInt(slcs[0], 10)) || !strings.Contains(b, `href="/escoltas"`) {
		t.Error("tela em visualização")
	}
	if rec := ver.do("POST", "/escoltas/"+id+"/campo", url.Values{"campo": {"motorista"}, "valor": {"X"}, "orig": {""}}); rec.Code != http.StatusForbidden {
		t.Errorf("visualização gravando: %d", rec.Code)
	}

	// Edição: liga a viagem; a linha volta com os documentos do painel.
	rec := edita.do("POST", "/escoltas/"+id+"/campo", url.Values{"campo": {"viagem"}, "valor": {"ae7"}, "orig": {""}})
	b = rec.Body.String()
	if rec.Code != 200 || !strings.Contains(b, `id="esc-`+id+`"`) || !strings.Contains(b, "500-501") || !strings.Contains(b, "0/2") ||
		!strings.Contains(b, `id="escCards" hx-swap-oob="true"`) || strings.Contains(b, "<b>A</b>") {
		t.Fatalf("viagem ligada: %d", rec.Code)
	}
	// Conflito: volta a linha com o aviso.
	rec = edita.do("POST", "/escoltas/"+id+"/campo", url.Values{"campo": {"viagem"}, "valor": {"AE9"}, "orig": {"AE8"}})
	if rec.Code != 200 || !strings.Contains(rec.Header().Get("HX-Trigger"), "alterado por") {
		t.Errorf("conflito: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	// Entregas: uma põe No cliente; as duas finalizam.
	marcar := func(doc string) string {
		rec := edita.do("POST", "/escoltas/"+id+"/entregue", url.Values{"documento": {doc}, "entregue": {"1"}})
		if rec.Code != 200 {
			t.Fatalf("entregue %s: %d %s", doc, rec.Code, rec.Header().Get("HX-Trigger"))
		}
		return rec.Body.String()
	}
	if b := marcar("502"); !strings.Contains(b, "1/2") || !strings.Contains(b, `value="no_cliente" selected`) {
		t.Error("primeira entrega")
	}
	if b := marcar("500-501"); !strings.Contains(b, "2/2") || !strings.Contains(b, `value="finalizada" selected`) || !strings.Contains(b, "22/10/2026") {
		t.Error("todas entregues")
	}
	if rec := edita.do("POST", "/escoltas/"+id+"/entregue", url.Values{"documento": {"999"}, "entregue": {"1"}}); !strings.Contains(rec.Header().Get("HX-Trigger"), "da viagem desta escolta") {
		t.Error("documento de outra viagem")
	}
	// Situação pelo seletor.
	if rec := edita.do("POST", "/escoltas/"+id+"/situacao", url.Values{"situacao": {"estacionamento"}, "orig": {"finalizada"}}); !strings.Contains(rec.Body.String(), `value="estacionamento" selected`) {
		t.Error("seletor de situação")
	}
	// Reserva: só acesso total.
	if rec := edita.do("POST", "/escoltas/reservar", url.Values{"n": {"1"}, "c": {"2026-10"}}); rec.Code != http.StatusForbidden {
		t.Errorf("reserva com edição: %d", rec.Code)
	}
	if rec := total.do("POST", "/escoltas/reservar", url.Values{"n": {"3"}, "c": {"2026-10"}}); rec.Code != http.StatusNoContent ||
		!strings.Contains(rec.Header().Get("HX-Trigger"), "esc-recarregar") {
		t.Errorf("reserva: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	// Filtro por situação e busca.
	b = total.do("GET", "/escoltas/tabela?c=2026-10&s=reservada", nil).Body.String()
	if strings.Count(b, `class="esc-item"`) != 4 || !strings.Contains(b, `id="escComp" hx-swap-oob="true"`) {
		t.Errorf("filtro reservadas: %d", strings.Count(b, `class="esc-item"`))
	}
	if b := total.do("GET", "/escoltas/tabela?c=2026-10&q=ae7", nil).Body.String(); strings.Count(b, `class="esc-item"`) != 1 {
		t.Errorf("busca pela viagem: %d", strings.Count(b, `class="esc-item"`))
	}
	// Sem as colunas Cliente e Entregas.
	if b := ver.do("GET", "/escoltas", nil).Body.String(); strings.Contains(b, `data-key="cliente"`) || strings.Contains(b, `data-key="qtd_entregas"`) {
		t.Error("colunas Cliente/Entregas ainda na tela")
	}

	// Viagens do painel com entrega no RJ e início a partir de 22/10/2026
	// entram sozinhas (mesmo para quem só consulta): AE20 entra; AE21
	// (início em 21/10) e AE22 (SP) não.
	inicio := func(d int) *time.Time { x := time.Date(2026, 10, d, 8, 0, 0, 0, domain.Loc); return &x }
	if err := st.Write(ctx, ator, func(tx *store.Tx) error {
		for i, l := range []domain.Trip{
			{AutEmbarque: "AE20", Documento: "700", EstadoDestinatario: "SP", PrevisaoInicio: inicio(23)},
			{AutEmbarque: "ae20", Documento: "701", EstadoDestinatario: " rj ", PrevisaoInicio: inicio(23), Motorista: "LUIZ", PlacaVeiculo: "RJA1B23", CidadeOrigem: "SINOP"},
			{AutEmbarque: "AE21", Documento: "702", EstadoDestinatario: "RJ", PrevisaoInicio: inicio(21)},
			{AutEmbarque: "AE22", Documento: "703", EstadoDestinatario: "SP", PrevisaoInicio: inicio(24)},
		} {
			l.Ano, l.Mes, l.Ordem = 2026, 10, int64(10+i)
			if err := tx.InsertTrip(&l, "teste"); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	b = ver.do("GET", "/escoltas/tabela?c=2026-10&q=ae20", nil).Body.String()
	antes, _ := eb.Total(ctx)
	if strings.Count(b, `class="esc-item"`) != 1 || !strings.Contains(b, "LUIZ") || !strings.Contains(b, "RJA1B23") || !strings.Contains(b, "Sinop - MT") ||
		!strings.Contains(b, "0/2") {
		t.Errorf("AE20 do painel: %d", strings.Count(b, `class="esc-item"`))
	}
	ver.do("GET", "/escoltas", nil)
	if depois, _ := eb.Total(ctx); depois != antes {
		t.Errorf("a viagem entrou de novo: %d → %d", antes, depois)
	}
	for _, ae := range []string{"ae21", "ae22"} {
		if b := ver.do("GET", "/escoltas/tabela?c=2026-10&q="+ae, nil).Body.String(); strings.Contains(b, `class="esc-item"`) {
			t.Errorf("%s não devia entrar", ae)
		}
	}
}

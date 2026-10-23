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
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"

	"aslam/internal/averbacao"
	"aslam/internal/domain"
	"aslam/internal/store"
	"aslam/internal/web"
	webassets "aslam/web"
	averbacaoassets "aslam/web/averbacao"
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

// enviar: o formulário de importação (multipart, sem htmx), como o
// navegador: o token na URL.
func (c *cliente) enviar(path string, arquivo []byte, controle bool) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if strings.Contains(path, "?") {
		path += "&csrf=" + url.QueryEscape(c.csrf)
	} else {
		path += "?csrf=" + url.QueryEscape(c.csrf)
	}
	if controle {
		mw.WriteField("controle", "1")
	}
	fw, _ := mw.CreateFormFile("arquivo", "AVERBAÇÃO.xlsx")
	fw.Write(arquivo)
	mw.Close()
	req := httptest.NewRequest("POST", path, &buf)
	req.AddCookie(&http.Cookie{Name: "aslam_sessao", Value: c.tok})
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	return rec
}

// relatorio: o relatório de notas do ERP com duas notas de Sinop em 09/10.
func relatorio(t *testing.T) []byte {
	t.Helper()
	f := excelize.NewFile()
	f.SetSheetName("Sheet1", "DADOS")
	f.SetSheetRow("DADOS", "A1", &[]any{"Código Empresa", "Série", "Documento", "Data Emissão", "Chave de Acesso", "Categoria", "Situação NFe",
		"Razão Social", "UF", "Valor Total"})
	d := domain.ToExcelSerial(time.Date(2026, 10, 9, 0, 0, 0, 0, domain.Loc))
	f.SetSheetRow("DADOS", "A2", &[]any{2, 3, 90100, d, "", 65, "Transmitida", "CLIENTE <b>RJ</b>", "RJ", 1000.5})
	f.SetSheetRow("DADOS", "A3", &[]any{2, 3, 90101, d, "", 67, "Transmitida", "IMPORTADOR", "EX", 2000})
	f.SetSheetRow("DADOS", "A4", &[]any{2, 3, 90102, d, "", 65, "Transmitida", "LOCAL", "MT", 5000})
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// A tela segue a grade de acessos (tela "averbacao"): Visualização consulta,
// Edição lança o averbado e as ocorrências, Acesso total também importa.
func TestControleDeAverbacao(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "aslam.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ab, err := averbacao.Abrir(filepath.Join(dir, "averbacao.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer ab.Fechar()
	srv, err := web.New(web.Config{Addr: ":0"}, st, webassets.FS, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	srv.AdicionarModulo(Novo(ab, averbacaoassets.FS))
	h := srv.Handler()

	ator := store.Actor{Nome: "t"}
	entrar := func(login, perfil string, nivel int) *cliente {
		u, err := st.CreateUser(ctx, ator, login, "Nome "+login, "senha-de-teste-1", perfil, false)
		if err != nil {
			t.Fatal(err)
		}
		if nivel > 0 {
			if err := st.DefinirNivel(ctx, ator, u.ID, "averbacao", nivel); err != nil {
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

	// Sem a tela na grade: nem o administrador entra (e não vê no menu).
	if rec := semAcesso.do("GET", "/averbacao", nil); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String()+rec.Header().Get("HX-Trigger"), "acesso ao Controle de Averba") {
		t.Errorf("sem acesso: %d", rec.Code)
	}
	if b := semAcesso.do("GET", "/", nil).Body.String(); strings.Contains(b, `href="/averbacao"`) {
		t.Error("menu com a tela para quem não tem acesso")
	}

	// Importar: só acesso total; volta para a tela do mês com o resumo.
	if rec := edita.enviar("/averbacao/importar", relatorio(t), false); rec.Code != http.StatusForbidden {
		t.Errorf("importar com edição: %d", rec.Code)
	}
	rec := total.enviar("/averbacao/importar?c=2026-10", relatorio(t), false)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/averbacao?c=2026-10" {
		t.Fatalf("importar: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if d, _ := ab.Dia(ctx, "sinop", "2026-10-09"); d.Faturamento != 3000.5 || d.Notas != 2 || d.Status != averbacao.Pendente {
		t.Fatalf("dia importado: %+v", d)
	}

	// Visualização: vê a tela e as notas, sem campos nem importação; não grava.
	b := ver.do("GET", "/averbacao?c=2026-10", nil).Body.String()
	if !strings.Contains(b, "Controle de Averbação") || !strings.Contains(b, "3.000,50") || strings.Contains(b, `name="valor"`) ||
		strings.Contains(b, "avbImportarBtn") || !strings.Contains(b, `href="/averbacao"`) {
		t.Error("tela em visualização")
	}
	if b := ver.do("GET", "/averbacao/notas?u=sinop&d=2026-10-09", nil).Body.String(); !strings.Contains(b, "90100") || !strings.Contains(b, "90101") ||
		strings.Contains(b, "90102") || strings.Contains(b, "<b>RJ</b>") {
		t.Error("notas do dia")
	}
	lancar := url.Values{"unidade": {"sinop"}, "data": {"2026-10-09"}, "campo": {"averbado"}, "valor": {"3.000,50"}, "orig": {""}, "c": {"2026-10"}}
	if rec := ver.do("POST", "/averbacao/dia", lancar); rec.Code != http.StatusForbidden {
		t.Errorf("visualização gravando: %d", rec.Code)
	}

	// Edição: lança o averbado; volta o dia (e os indicadores fora da posição).
	rec = edita.do("POST", "/averbacao/dia", lancar)
	b = rec.Body.String()
	if rec.Code != 200 || !strings.Contains(b, `id="avb-sinop-20261009"`) || !strings.Contains(b, ">Averbado<") ||
		!strings.Contains(b, `id="avbCards" hx-swap-oob="true"`) || !strings.Contains(b, `id="avbResumo" hx-swap-oob="true"`) {
		t.Fatalf("lançar: %d", rec.Code)
	}
	// Conflito e valor inválido: volta o dia com o aviso.
	for _, v := range []url.Values{
		{"unidade": {"sinop"}, "data": {"2026-10-09"}, "campo": {"averbado"}, "valor": {"10"}, "orig": {""}},
		{"unidade": {"sinop"}, "data": {"2026-10-09"}, "campo": {"averbado"}, "valor": {"abc"}, "orig": {"3.000,50"}},
	} {
		if rec := edita.do("POST", "/averbacao/dia", v); rec.Code != 200 || !strings.Contains(rec.Header().Get("HX-Trigger"), "toast") {
			t.Errorf("aviso de %v: %d %s", v, rec.Code, rec.Header().Get("HX-Trigger"))
		}
	}
	// Ocorrência: incluir, corrigir e excluir.
	edita.do("POST", "/averbacao/dia", url.Values{"unidade": {"sinop"}, "data": {"2026-10-09"}, "campo": {"averbado"}, "valor": {"2000"}, "orig": {"3.000,50"}})
	b = edita.do("POST", "/averbacao/ocorrencias", url.Values{"unidade": {"sinop"}, "data": {"2026-10-09"}, "notas": {"90100"}, "valor": {"1.000,50"},
		"motivo": {"Averbada em outro dia"}}).Body.String()
	if !strings.Contains(b, ">Com ocorrência<") || !strings.Contains(b, "Averbada em outro dia") {
		t.Fatal("ocorrência incluída")
	}
	d, _ := ab.Dia(ctx, "sinop", "2026-10-09")
	oc := strconv.FormatInt(d.Ocorrencias[0].ID, 10)
	if b := edita.do("POST", "/averbacao/ocorrencias/"+oc+"/campo", url.Values{"campo": {"data_averbacao"}, "valor": {"10/10/2026"}, "orig": {""}}).Body.String(); !strings.Contains(b, `value="10/10/2026"`) {
		t.Error("data de averbação")
	}
	if b := edita.do("POST", "/averbacao/ocorrencias/"+oc+"/excluir", url.Values{}).Body.String(); !strings.Contains(b, ">Divergente<") {
		t.Error("excluir ocorrência")
	}
	if rec := edita.do("POST", "/averbacao/ocorrencias/999/excluir", url.Values{}); rec.Code != http.StatusNotFound {
		t.Errorf("ocorrência inexistente: %d", rec.Code)
	}
	// Filtros: status e unidade.
	if b := ver.do("GET", "/averbacao/tabela?c=2026-10&s=divergente", nil).Body.String(); strings.Count(b, `class="avb-item"`) != 1 ||
		!strings.Contains(b, `id="avbComp" hx-swap-oob="true"`) {
		t.Errorf("filtro divergente: %d", strings.Count(b, `class="avb-item"`))
	}
	if b := ver.do("GET", "/averbacao/tabela?c=2026-10&u=matupa", nil).Body.String(); strings.Count(b, `class="avb-item"`) != 1 || strings.Contains(b, "avb-sinop-") {
		t.Errorf("filtro de unidade: %d", strings.Count(b, `class="avb-item"`))
	}
}

package webui

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"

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

func (c *cliente) do(method, path string, v url.Values, htmx bool) *httptest.ResponseRecorder {
	var body io.Reader
	if v != nil {
		body = strings.NewReader(v.Encode())
	}
	req := httptest.NewRequest(method, path, body)
	req.AddCookie(&http.Cookie{Name: "aslam_sessao", Value: c.tok})
	if htmx {
		req.Header.Set("HX-Request", "true")
		req.Header.Set("X-CSRF-Token", c.csrf)
	}
	if v != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	return rec
}

// enviar: o relatório pelo formulário htmx (o token vai no cabeçalho).
func (c *cliente) enviar(arquivo []byte) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("arquivo", "AVERBAÇÃO.xlsx")
	fw.Write(arquivo)
	mw.Close()
	req := httptest.NewRequest("POST", "/averbacao/conferir", &buf)
	req.AddCookie(&http.Cookie{Name: "aslam_sessao", Value: c.tok})
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("HX-Request", "true")
	req.Header.Set("X-CSRF-Token", c.csrf)
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	return rec
}

// relatorio: duas notas de Sinop em 09/10 que entram (1.000,50 + 2.000),
// uma fora (transferência de 300) e o averbado do dia na aba de controle.
func relatorio(t *testing.T, averbado float64) []byte {
	t.Helper()
	f := excelize.NewFile()
	f.SetSheetName("Sheet1", "DADOS")
	f.SetSheetRow("DADOS", "A1", &[]any{"Código Empresa", "Série", "Documento", "Data Emissão", "Chave de Acesso", "Categoria", "Operação", "Situação NFe",
		"Razão Social", "UF", "Valor Total"})
	d := domain.ToExcelSerial(time.Date(2026, 10, 9, 0, 0, 0, 0, domain.Loc))
	f.SetSheetRow("DADOS", "A2", &[]any{2, 3, 90100, d, "", 65, "Venda", "Transmitida", "CLIENTE <b>RJ</b>", "RJ", 1000.5})
	f.SetSheetRow("DADOS", "A3", &[]any{2, 3, 90101, d, "", 67, "Venda", "Transmitida", "IMPORTADOR", "EX", 2000})
	f.SetSheetRow("DADOS", "A4", &[]any{2, 3, 90102, d, "", 385, "Transferência", "Transmitida", "FILIAL", "MT", 300}) // fora das categorias
	f.NewSheet("PLANILHA INFORMAÇÃO")
	f.SetSheetRow("PLANILHA INFORMAÇÃO", "A1", &[]any{"UNIDADE", "DATA", "AVERBADO TOTAL DO DIA"})
	f.SetSheetRow("PLANILHA INFORMAÇÃO", "A2", &[]any{"SINOP", d, averbado})
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

var dadosRe = regexp.MustCompile(`name="dados" value="([^"]+)"`)

// A tela segue a grade de acessos (tela "averbacao", só Visualização: não
// há o que gravar). Conferir, recalcular e baixar o PDF não guardam nada.
func TestConferenciaDaAverbacao(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "aslam.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv, err := web.New(web.Config{Addr: ":0"}, st, webassets.FS, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	srv.AdicionarModulo(Novo(averbacaoassets.FS))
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

	// Sem a tela na grade: nem o administrador entra (e não vê no menu).
	if rec := semAcesso.do("GET", "/averbacao", nil, false); rec.Code != http.StatusForbidden {
		t.Errorf("sem acesso: %d", rec.Code)
	}
	if rec := semAcesso.enviar(relatorio(t, 3300.5)); rec.Code != http.StatusForbidden {
		t.Errorf("sem acesso conferindo: %d", rec.Code)
	}
	if b := semAcesso.do("GET", "/", nil, false).Body.String(); strings.Contains(b, `href="/averbacao"`) {
		t.Error("menu com a tela para quem não tem acesso")
	}
	if b := ver.do("GET", "/averbacao", nil, false).Body.String(); !strings.Contains(b, "Conferência da Averbação") || !strings.Contains(b, `id="avbEnvio"`) ||
		!strings.Contains(b, "Envie o relatório") {
		t.Error("tela vazia")
	}

	// Conferir: o averbado da aba de controle tem a transferência a mais.
	rec := ver.enviar(relatorio(t, 3300.5))
	b := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(b, `id="avbConf"`) || !strings.Contains(b, ">Averbado a mais<") || !strings.Contains(b, "Categoria 385 · Transferência") ||
		strings.Contains(b, "<b>RJ</b>") || !strings.Contains(rec.Header().Get("HX-Trigger"), "toast") {
		t.Fatalf("conferir: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	m := dadosRe.FindStringSubmatch(b)
	if m == nil {
		t.Fatal("sem os dados assinados")
	}
	dados := strings.ReplaceAll(m[1], "&#43;", "+")

	// Recalcular com o averbado corrigido: confere.
	b = ver.do("POST", "/averbacao/recalcular", url.Values{"dados": {dados}, "av:sinop|2026-10-09": {"3.000,50"}}, true).Body.String()
	if !strings.Contains(b, ">Confere<") || strings.Contains(b, ">Averbado a mais<") {
		t.Error("recalcular")
	}
	// Valor inválido: aviso e o campo marcado; o dia fica sem averbado.
	rec = ver.do("POST", "/averbacao/recalcular", url.Values{"dados": {dados}, "av:sinop|2026-10-09": {"abc"}}, true)
	if !strings.Contains(rec.Header().Get("HX-Trigger"), "toast") || !strings.Contains(rec.Body.String(), "avb-in-av erro") || !strings.Contains(rec.Body.String(), ">Sem averbado<") {
		t.Error("averbado inválido")
	}
	// Dados adulterados: recusados (nada a recalcular).
	if rec := ver.do("POST", "/averbacao/recalcular", url.Values{"dados": {dados + "x"}}, true); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("dados adulterados: %d", rec.Code)
	}

	// PDF: formulário comum (o token no corpo), baixa o arquivo.
	rec = ver.do("POST", "/averbacao/pdf", url.Values{"csrf": {ver.csrf}, "dados": {dados}, "av:sinop|2026-10-09": {"3.300,50"}}, false)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/pdf" || !strings.Contains(rec.Header().Get("Content-Disposition"), "conferencia-averbacao-2026-10-09-a-2026-10-09.pdf") ||
		!bytes.HasPrefix(rec.Body.Bytes(), []byte("%PDF")) {
		t.Errorf("pdf: %d %s %s", rec.Code, rec.Header().Get("Content-Type"), rec.Header().Get("Content-Disposition"))
	}
	if rec := ver.do("POST", "/averbacao/pdf", url.Values{"dados": {dados}}, false); rec.Code != http.StatusForbidden {
		t.Errorf("pdf sem token: %d", rec.Code)
	}
}

// enviarVarios: o relatório do ERP no campo "arquivo" e os do ATM em "atm".
func (c *cliente) enviarVarios(erp []byte, atms ...[]byte) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("arquivo", "APURAÇÃO.xlsx")
	fw.Write(erp)
	for i, a := range atms {
		fw, _ := mw.CreateFormFile("atm", fmt.Sprintf("ATM_%d.xlsx", i))
		fw.Write(a)
	}
	mw.Close()
	req := httptest.NewRequest("POST", "/averbacao/conferir", &buf)
	req.AddCookie(&http.Cookie{Name: "aslam_sessao", Value: c.tok})
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("HX-Request", "true")
	req.Header.Set("X-CSRF-Token", c.csrf)
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	return rec
}

// atmSinop: o relatório do ATM de Sinop em 09/10 com as duas notas das
// categorias averbadas (a transferência não).
func atmSinop(t *testing.T) []byte {
	t.Helper()
	f := excelize.NewFile()
	f.SetCellValue("Sheet1", "C3", "Segurado: VALE GRANDE IND[006088741000586]")
	f.SetCellValue("Sheet1", "C4", "Embarque de 09/10/2026 até 09/10/2026")
	f.SetCellValue("Sheet1", "A7", "Documentos")
	f.SetSheetRow("Sheet1", "A8", &[]any{"Filial", "CNPJ Emissor", "Documento", "Série", "Número", "Destino", "Emissão", "Embarque", "Chancela",
		"Valor Original", "Valor Mercadoria", "Valor Container", "Total"})
	f.SetSheetRow("Sheet1", "A9", &[]any{nil, "006088741000586", "Nota Fisc", 3, 90100, "RJ", "09/10/2026", "09/10/2026", "09/10/2026 10:00", 1000.5, 1000.5, 0, 1000.5})
	f.SetSheetRow("Sheet1", "A10", &[]any{nil, "006088741000586", "Nota Fisc", 3, 90101, "EX", "09/10/2026", "09/10/2026", "09/10/2026 11:00", 2000, 2000, 300000, 302000})
	f.SetSheetRow("Sheet1", "A12", &[]any{"Total Documentos", nil, nil, "Doctos: 2"})
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// Com o relatório do ATM junto, o averbado do dia vem dele (sem campo para
// digitar), a aba de controle não vale para esse dia e o PDF sai com ele.
func TestConferenciaComATM(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "aslam.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv, err := web.New(web.Config{Addr: ":0"}, st, webassets.FS, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	srv.AdicionarModulo(Novo(averbacaoassets.FS))
	h := srv.Handler()
	u, err := st.CreateUser(ctx, store.Actor{Nome: "t"}, "ver", "Nome ver", "senha-de-teste-1", store.PerfilOperador, false)
	if err != nil {
		t.Fatal(err)
	}
	st.DefinirNivel(ctx, store.Actor{Nome: "t"}, u.ID, "averbacao", store.Visualizacao)
	tok, _ := st.CreateSession(ctx, u, time.Hour, "", "")
	sess, _ := st.SessionByToken(ctx, tok)
	ver := &cliente{h: h, tok: tok, csrf: sess.CSRF}

	// A aba de controle diz 9.999 para o dia; o ATM manda (3.000,50: confere).
	rec := ver.enviarVarios(relatorio(t, 9999), atmSinop(t))
	b := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(b, `class="avb-tag"`) || strings.Contains(b, `name="av:sinop|2026-10-09"`) || !strings.Contains(b, ">Confere<") ||
		!strings.Contains(b, "Outras diferenças da averbação") || !strings.Contains(b, "Casco (contêiner)") || !strings.Contains(b, "+ casco 300.000,00") ||
		!strings.Contains(rec.Header().Get("HX-Trigger"), "ATM de Sinop") {
		t.Fatalf("conferir com o ATM: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	m := dadosRe.FindStringSubmatch(b)
	if m == nil {
		t.Fatal("sem os dados assinados")
	}
	dados := strings.ReplaceAll(m[1], "&#43;", "+")
	// O averbado digitado para um dia com o ATM é ignorado.
	if b := ver.do("POST", "/averbacao/recalcular", url.Values{"dados": {dados}, "av:sinop|2026-10-09": {"1,00"}}, true).Body.String(); !strings.Contains(b, ">Confere<") {
		t.Error("recalcular mudou o dia do ATM")
	}
	rec = ver.do("POST", "/averbacao/pdf", url.Values{"csrf": {ver.csrf}, "dados": {dados}}, false)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/pdf" {
		t.Errorf("pdf: %d", rec.Code)
	}
	// Só o ATM, sem as notas do ERP: aviso.
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("atm", "ATM.xlsx")
	fw.Write(atmSinop(t))
	mw.Close()
	req := httptest.NewRequest("POST", "/averbacao/conferir", &buf)
	req.AddCookie(&http.Cookie{Name: "aslam_sessao", Value: ver.tok})
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("HX-Request", "true")
	req.Header.Set("X-CSRF-Token", ver.csrf)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusUnprocessableEntity || !strings.Contains(rr.Header().Get("HX-Trigger"), "Falta o relat") {
		t.Errorf("só o ATM: %d %s", rr.Code, rr.Header().Get("HX-Trigger"))
	}
}

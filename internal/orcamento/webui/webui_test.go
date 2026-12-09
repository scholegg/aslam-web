package webui

import (
	"bytes"
	"context"
	"encoding/json"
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

	"aslam/internal/domain"
	"aslam/internal/orcamento"
	"aslam/internal/store"
	"aslam/internal/web"
	webassets "aslam/web"
	orcamentoassets "aslam/web/orcamento"

	"github.com/xuri/excelize/v2"
)

type cliente struct {
	h         http.Handler
	tok, csrf string
	aviso     *http.Cookie // o aviso (flash) da última resposta, levado ao próximo GET
}

func (c *cliente) req(method, path string, body io.Reader, ctype string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, body)
	req.AddCookie(&http.Cookie{Name: "aslam_sessao", Value: c.tok})
	if c.aviso != nil {
		req.AddCookie(c.aviso)
		c.aviso = nil
	}
	req.Header.Set("X-CSRF-Token", c.csrf)
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	for _, ck := range rec.Result().Cookies() {
		if ck.Name != "aslam_sessao" && ck.MaxAge >= 0 && ck.Value != "" {
			c.aviso = &http.Cookie{Name: ck.Name, Value: ck.Value}
		}
	}
	return rec
}

func (c *cliente) get(path string) *httptest.ResponseRecorder { return c.req("GET", path, nil, "") }

func (c *cliente) post(path string, v url.Values) *httptest.ResponseRecorder {
	v.Set("csrf", c.csrf)
	return c.req("POST", path, strings.NewReader(v.Encode()), "application/x-www-form-urlencoded")
}

func (c *cliente) gravar(id int64, alts []orcamento.Alteracao) (*httptest.ResponseRecorder, respGravar) {
	b, _ := json.Marshal(map[string]any{"alteracoes": alts})
	rec := c.req("POST", "/orcamento/"+strconv.FormatInt(id, 10)+"/gravar", bytes.NewReader(b), "application/json")
	var r respGravar
	json.Unmarshal(rec.Body.Bytes(), &r)
	return rec, r
}

func (c *cliente) importar(rev int64, arquivo []byte) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mw.WriteField("rev", strconv.FormatInt(rev, 10))
	fw, _ := mw.CreateFormFile("arquivo", "orcamento.xlsx")
	fw.Write(arquivo)
	mw.Close()
	return c.req("POST", RotaImportar+"?csrf="+url.QueryEscape(c.csrf), &buf, mw.FormDataContentType())
}

// A tela segue a grade de acessos (tela "orcamento"): Visualização consulta
// e exporta, Edição grava as premissas do rascunho e Acesso total cuida das
// revisões e da importação.
func TestTelaOrcamento(t *testing.T) {
	ctx := context.Background()
	velho := domain.Now
	domain.Now = func() time.Time { return time.Date(2026, 5, 20, 10, 0, 0, 0, domain.Loc) }
	defer func() { domain.Now = velho }()

	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "aslam.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ob, err := orcamento.Abrir(filepath.Join(dir, "orcamento.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer ob.Fechar()
	srv, err := web.New(web.Config{Addr: ":0"}, st, webassets.FS, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	srv.AdicionarModulo(Novo(ob, orcamentoassets.FS))
	h := srv.Handler()

	ator := store.Actor{Nome: "t"}
	entrar := func(login, perfil string, nivel int) *cliente {
		u, err := st.CreateUser(ctx, ator, login, "Nome "+login, "senha-de-teste-1", perfil, false)
		if err != nil {
			t.Fatal(err)
		}
		if nivel > 0 {
			if err := st.DefinirNivel(ctx, ator, u.ID, Tela, nivel); err != nil {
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
	if rec := semAcesso.get("/orcamento"); rec.Code != http.StatusForbidden {
		t.Errorf("sem acesso: %d", rec.Code)
	}
	if b := semAcesso.get("/").Body.String(); strings.Contains(b, `href="/orcamento"`) {
		t.Error("menu com a tela para quem não tem acesso")
	}

	// Sem revisões: a tela vazia; só o acesso total vê o botão de criar.
	if b := ver.get("/orcamento").Body.String(); !strings.Contains(b, "Nenhuma revisão") || strings.Contains(b, "Criar revisão") {
		t.Error("vazia em visualização")
	}
	if b := total.get("/orcamento").Body.String(); !strings.Contains(b, "Criar revisão") || !strings.Contains(b, `id="tplNova"`) {
		t.Error("vazia em acesso total")
	}

	// Criar: só o acesso total.
	if rec := edita.post("/orcamento/nova", url.Values{"nome": {"RV maio"}, "ano": {"2026"}, "corte": {"4"}}); rec.Code != http.StatusForbidden {
		t.Errorf("edição criando: %d", rec.Code)
	}
	rec := total.post("/orcamento/nova", url.Values{"nome": {"RV maio"}, "ano": {"2026"}, "corte": {"4"}, "obs": {"Premissas da reunião de maio."}})
	loc := rec.Header().Get("Location")
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(loc, "/orcamento/") {
		t.Fatalf("criar: %d %q", rec.Code, loc)
	}
	id, _ := strconv.ParseInt(strings.TrimPrefix(loc, "/orcamento/"), 10, 64)
	sid := strconv.FormatInt(id, 10)
	if b := total.get(loc).Body.String(); !strings.Contains(b, "Revisão criada") || !strings.Contains(b, "RV maio/2026") || !strings.Contains(b, "Premissas da reunião") {
		t.Error("aviso da criação")
	}
	if rec := total.post("/orcamento/nova", url.Values{"nome": {"RV maio"}, "ano": {"2026"}, "voltar": {sid}}); rec.Header().Get("Location") != loc {
		t.Errorf("nome repetido: %d %q", rec.Code, rec.Header().Get("Location"))
	} else if b := total.get(loc).Body.String(); !strings.Contains(b, "Já existe") {
		t.Error("aviso do nome repetido")
	}
	if rec := ver.get("/orcamento"); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != loc {
		t.Errorf("início sem ir para a revisão: %d", rec.Code)
	}

	// Edição: grava a produção de Matupá de maio a dezembro e o mix de SP.
	var alts []orcamento.Alteracao
	for m := 5; m <= 12; m++ {
		alts = append(alts,
			orcamento.Alteracao{G: orcamento.GProd, U: "3", I: "kg_entrada_abate", M: m, Valor: "2.400.000"},
			orcamento.Alteracao{G: orcamento.GProd, U: "3", I: "kg_desossa", M: m, Valor: "1.500.000"},
			orcamento.Alteracao{G: orcamento.GProd, U: "3", I: "cabecas", M: m, Valor: "9.000"},
			orcamento.Alteracao{G: orcamento.GProd, U: "3", I: "faturamento", M: m, Valor: "60.000.000"},
		)
	}
	alts = append(alts,
		orcamento.Alteracao{G: orcamento.GMix, U: "3", I: "SP|carreta", Valor: "100"},
		orcamento.Alteracao{G: orcamento.GMix, U: "3", I: "SP|bitruck", Valor: "100"},
		orcamento.Alteracao{G: orcamento.GTar, U: "mtpcan", I: "SP|carreta_ant", Valor: "12.000"},
		orcamento.Alteracao{G: orcamento.GTar, U: "mtpcan", I: "SP|bitruck_ant", Valor: "8.000"},
		orcamento.Alteracao{G: orcamento.GTar, U: "mtpcan", I: "SP|destino", Texto: true, Valor: "São Paulo <SP>"},
	)
	if rec, _ := ver.gravar(id, alts); rec.Code != http.StatusForbidden {
		t.Errorf("visualização gravando: %d", rec.Code)
	}
	rec, rg := edita.gravar(id, alts)
	if rec.Code != 200 || !rg.Ok || rg.N != len(alts) {
		t.Fatalf("gravar: %d %+v", rec.Code, rg)
	}
	// Célula com problema: nada grava e a resposta aponta a célula.
	rec, rg = edita.gravar(id, []orcamento.Alteracao{
		{G: orcamento.GProd, U: "3", I: "cabecas", M: 6, Valor: "9.500", Orig: "9.000"},
		{G: orcamento.GProd, U: "3", I: "cabecas", M: 7, Valor: "-3", Orig: "9.000"},
	})
	if rec.Code != http.StatusUnprocessableEntity || rg.Ok || len(rg.Erros) != 1 || rg.Erros[0].N != 1 {
		t.Fatalf("célula negativa: %d %+v", rec.Code, rg)
	}
	// Conflito: outra pessoa mudou a célula depois que a tela abriu.
	rec, rg = edita.gravar(id, []orcamento.Alteracao{{G: orcamento.GProd, U: "3", I: "cabecas", M: 6, Valor: "9.500", Orig: "8.000"}})
	if rec.Code != http.StatusUnprocessableEntity || len(rg.Erros) != 1 || !strings.Contains(rg.Erros[0].Msg, "9.000") {
		t.Fatalf("conflito: %d %+v", rec.Code, rg)
	}
	if rec, _ := edita.gravar(id, nil); rec.Code != 200 {
		t.Errorf("gravar vazio: %d", rec.Code)
	}
	if rec := edita.req("POST", "/orcamento/"+sid+"/gravar", strings.NewReader("{"), "application/json"); rec.Code != http.StatusBadRequest {
		t.Errorf("json inválido: %d", rec.Code)
	}
	edita.aviso = nil

	// Todas as abas abrem; as grades editáveis só para quem edita.
	for _, a := range orcamento.Abas {
		for _, c := range []*cliente{ver, edita} {
			rec := c.get("/orcamento/" + sid + "?aba=" + a.Key)
			b := rec.Body.String()
			if rec.Code != 200 || !strings.Contains(b, `class="orc-aba on"`) || !strings.Contains(b, ">"+a.Nome) {
				t.Fatalf("aba %s: %d", a.Key, rec.Code)
			}
			editavel := strings.Contains(b, `class="orc-in`) || strings.Contains(b, `class="orc-flag"`)
			grade := false
			for _, g := range orcamento.AbasGrade {
				grade = grade || g == a.Key
			}
			if editavel != (grade && c == edita) {
				t.Errorf("aba %s, %p: editável = %v", a.Key, c, editavel)
			}
			if strings.Contains(b, "<SP>") {
				t.Errorf("aba %s: texto sem escape", a.Key)
			}
		}
	}
	b := ver.get("/orcamento/" + sid).Body.String()
	for _, quer := range []string{"Frete Venda", "Matupá", "Nova Canaã", "orc-graf", "/orcamento/" + sid + "/erp", `hx-get="/orcamento/` + sid + `/memoria?`} {
		if !strings.Contains(b, quer) {
			t.Errorf("resumo sem %q", quer)
		}
	}
	if strings.Contains(b, "Ji-Paran") || strings.Contains(b, `id="orcAcoes"`) {
		t.Error("resumo com Ji-Paraná ou com o menu de revisão para visualização")
	}
	if b := ver.get("/orcamento/" + sid + "?p=ano").Body.String(); !strings.Contains(b, `class="orc-seg on"`) {
		t.Error("período do ano")
	}
	if b := ver.get("/orcamento/" + sid + "?aba=historico").Body.String(); !strings.Contains(b, "Nome edita") || !strings.Contains(b, "Criação") {
		t.Error("histórico")
	}
	if b := ver.get("/orcamento/" + sid + "?aba=premissas").Body.String(); !strings.Contains(b, "9.000") || !strings.Contains(b, "Consulta: o seu acesso") {
		t.Error("produção gravada")
	}

	// Memória de cálculo do frete de venda de Matupá em junho.
	rec = ver.get("/orcamento/" + sid + "/memoria?c=" + orcamento.ContaFreteVenda + "&u=3&m=6")
	if b := rec.Body.String(); rec.Code != 200 || !strings.Contains(b, "junho/2026") || !strings.Contains(b, "SP") || !strings.Contains(b, "Carretas MI") {
		t.Errorf("memória: %d\n%s", rec.Code, b)
	}
	if rec := ver.get("/orcamento/" + sid + "/memoria?c=999&u=3&m=6"); rec.Code != http.StatusBadRequest {
		t.Errorf("memória inválida: %d", rec.Code)
	}
	if rec := ver.get("/orcamento/9999"); rec.Code != http.StatusNotFound {
		t.Errorf("revisão inexistente: %d", rec.Code)
	}

	// Saídas (.xlsx) para quem vê.
	var premissas []byte
	for _, s := range []string{"planilha", "erp", "frete-venda"} {
		rec := ver.get("/orcamento/" + sid + "/" + s)
		if rec.Code != 200 || !strings.Contains(rec.Header().Get("Content-Disposition"), "Orcamento-Logistica-RV-maio-2026-") {
			t.Fatalf("%s: %d %q", s, rec.Code, rec.Header().Get("Content-Disposition"))
		}
		if _, err := excelize.OpenReader(bytes.NewReader(rec.Body.Bytes())); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
		if s == "planilha" {
			premissas = rec.Body.Bytes()
		}
	}

	// Importação: só o acesso total; volta a planilha com uma célula mudada.
	f, _ := excelize.OpenReader(bytes.NewReader(premissas))
	f.SetCellValue("Produção Matupá", "G3", 9100) // cabeças em junho
	var xb bytes.Buffer
	f.Write(&xb)
	if rec := edita.importar(id, xb.Bytes()); rec.Code != http.StatusForbidden {
		t.Errorf("edição importando: %d", rec.Code)
	}
	if rec := total.importar(id, xb.Bytes()); rec.Code != http.StatusSeeOther {
		t.Fatalf("importar: %d %s", rec.Code, rec.Body.String())
	}
	if b := total.get(loc).Body.String(); !strings.Contains(b, "Planilha importada: 1 célula(s) alterada(s)") {
		t.Error("aviso da importação")
	}
	if d, _ := ob.Dados(ctx, id); d.Val(orcamento.GProd, "3", "cabecas", 6) != 9100 {
		t.Errorf("cabeças importadas: %v", d.Val(orcamento.GProd, "3", "cabecas", 6))
	}
	if rec := total.importar(id, []byte("não é xlsx")); rec.Code != http.StatusSeeOther {
		t.Errorf("arquivo inválido: %d", rec.Code)
	} else if b := total.get(loc).Body.String(); !strings.Contains(b, "alert-err") {
		t.Error("aviso do arquivo inválido")
	}

	// Revisão: editar o corte; fechar congela; fechada não grava; reabrir.
	rev, _ := ob.Revisao(ctx, id)
	if rec := total.post("/orcamento/"+sid+"/editar", url.Values{"versao": {strconv.Itoa(rev.Versao)}, "nome": {"RV maio"}, "corte": {"5"}, "obs": {""}, "aba": {"realizado"}}); rec.Header().Get("Location") != loc+"?aba=realizado" {
		t.Fatalf("editar: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	total.aviso = nil
	rev, _ = ob.Revisao(ctx, id)
	if rev.MesCorte != 5 {
		t.Fatalf("corte: %d", rev.MesCorte)
	}
	if rec := total.post("/orcamento/"+sid+"/fechar", url.Values{"versao": {strconv.Itoa(rev.Versao - 1)}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("fechar desatualizado: %d", rec.Code)
	} else if b := total.get(loc).Body.String(); !strings.Contains(b, "alert-err") {
		t.Error("fechar com versão velha passou")
	}
	if rec := total.post("/orcamento/"+sid+"/fechar", url.Values{"versao": {strconv.Itoa(rev.Versao)}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("fechar: %d", rec.Code)
	}
	b = total.get(loc).Body.String()
	if !strings.Contains(b, "Revisão fechada") || !strings.Contains(b, "Reabrir revisão") || strings.Contains(b, "Excluir revisão") {
		t.Error("fechada")
	}
	if b := edita.get("/orcamento/" + sid + "?aba=premissas").Body.String(); strings.Contains(b, `class="orc-in`) {
		t.Error("fechada editável")
	}
	if rec, _ := edita.gravar(id, []orcamento.Alteracao{{G: orcamento.GProd, U: "3", I: "cabecas", M: 7, Valor: "1"}}); rec.Code != http.StatusConflict {
		t.Errorf("gravou na fechada: %d", rec.Code)
	}
	if rec := total.post("/orcamento/"+sid+"/excluir", url.Values{"versao": {strconv.Itoa(rev.Versao + 1)}}); rec.Code != http.StatusSeeOther {
		t.Errorf("excluir fechada: %d", rec.Code)
	}
	total.aviso = nil
	if _, err := ob.Revisao(ctx, id); err != nil {
		t.Fatal("excluiu a revisão fechada")
	}

	// Nova revisão a partir da fechada, com o anterior = resultado dela.
	rec = total.post("/orcamento/nova", url.Values{"nome": {"RV setembro"}, "ano": {"2026"}, "corte": {"8"}, "origem": {sid}, "anterior": {"1"}})
	loc2 := rec.Header().Get("Location")
	id2, _ := strconv.ParseInt(strings.TrimPrefix(loc2, "/orcamento/"), 10, 64)
	if id2 == 0 || id2 == id {
		t.Fatalf("nova a partir da fechada: %q", loc2)
	}
	total.aviso = nil
	if b := ver.get(loc2).Body.String(); !strings.Contains(b, "lg-ant") || !strings.Contains(b, "RV setembro/2026") || !strings.Contains(b, `<option value="`+sid+`">RV maio/2026 · fechada`) {
		t.Error("nova com anterior")
	}
	rev2, _ := ob.Revisao(ctx, id2)
	if rec := total.post("/orcamento/"+strconv.FormatInt(id2, 10)+"/excluir", url.Values{"versao": {strconv.Itoa(rev2.Versao)}}); rec.Header().Get("Location") != "/orcamento" {
		t.Fatalf("excluir: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if _, err := ob.Revisao(ctx, id2); err == nil {
		t.Fatal("rascunho não excluído")
	}
	rev, _ = ob.Revisao(ctx, id)
	if rec := total.post("/orcamento/"+sid+"/reabrir", url.Values{"versao": {strconv.Itoa(rev.Versao)}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("reabrir: %d", rec.Code)
	}
	if b := total.get(loc).Body.String(); !strings.Contains(b, "Revisão reaberta") || !strings.Contains(b, "Excluir revisão") {
		t.Error("reaberta")
	}

	// CSRF: formulário sem o token é recusado.
	semToken := &cliente{h: h, tok: total.tok}
	if rec := semToken.req("POST", "/orcamento/"+sid+"/fechar", strings.NewReader("versao=1"), "application/x-www-form-urlencoded"); rec.Code != http.StatusForbidden {
		t.Errorf("sem CSRF: %d", rec.Code)
	}
}

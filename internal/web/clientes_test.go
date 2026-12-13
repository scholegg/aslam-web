package web

import (
	"bytes"
	"context"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"aslam/internal/clientes"
	"aslam/internal/domain"
	"aslam/internal/store"
)

// pdfDanfe: um PDF com uma página de DANFE (texto simples, sem acento), na
// ordem do texto das notas da Vale Grande: o CNPJ/CPF do destinatário (doc;
// vazio na exportação) colado à data da emissão, antes do título do bloco.
func pdfDanfe(nf, natureza, doc string) []byte {
	linhas := []string{"NATUREZA DA OPERACAO", "CHAVE DE ACESSO", "NO " + nf, natureza, "136084842 06.088.741/0005-86", "DANFE",
		"NOME/RAZAO SOCIAL CNPJ/CPF DATA DA EMISSAO", "CLIENTE", strings.TrimSpace(doc + " 23/10/2026"), "DESTINATARIO/REMETENTE",
		"CALCULO DO IMPOSTO", "TRANSPORTADOR/VOLUMES TRANSPORTADOS", "TRANSPORTES TESTE LTDA 07.520.949/0001-61"}
	var content strings.Builder
	content.WriteString("BT /F1 11 Tf 14 TL 50 760 Td\n")
	for _, l := range linhas {
		fmt.Fprintf(&content, "(%s) Tj T*\n", l)
	}
	content.WriteString("ET")
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", content.Len(), content.String()),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	return b.Bytes()
}

func (a *ambiente) importarClientes(s *sessaoTeste, pdfs map[string][]byte) *httptest.ResponseRecorder {
	return a.enviarDanfes(s, "/admin/clientes/importar", pdfs)
}

// enviarDanfes: os PDFs no campo "arquivos" de rota (como o htmx manda).
func (a *ambiente) enviarDanfes(s *sessaoTeste, rota string, pdfs map[string][]byte) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for nome, d := range pdfs {
		fw, _ := mw.CreateFormFile("arquivos", nome)
		fw.Write(d)
	}
	mw.Close()
	req := httptest.NewRequest("POST", rota, &buf)
	req.AddCookie(&http.Cookie{Name: a.srv.cookieSessao(), Value: s.tok})
	req.Header.Set("X-CSRF-Token", s.csrf)
	req.Header.Set("HX-Request", "true")
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	return rec
}

// Administração → Clientes: as DANFEs de venda no Brasil trazem os CNPJs
// (os novos abrem a janela de vendedor, representante e descarga); só
// quem tem acesso total importa e grava.
func TestClientes(t *testing.T) {
	if testing.Short() {
		t.Skip("PDFium WASM: pulado em -short")
	}
	a := novoAmbiente(t, Config{})
	hx := map[string]string{"HX-Request": "true"}
	// Sem o banco de clientes ligado: aviso, não pânico.
	adm := a.usuario("admin", "senha-de-teste-1", store.PerfilAdmin)
	if rec := a.req(&adm, "GET", "/admin/clientes", "", nil); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "não está ligado") {
		t.Errorf("sem o banco: %d %s", rec.Code, rec.Body.String())
	}
	cb, err := clientes.Abrir(filepath.Join(t.TempDir(), "clientes.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer cb.Fechar()
	a.srv.UsarClientes(cb)

	b := a.req(&adm, "GET", "/admin/clientes", "", nil).Body.String()
	if !strings.Contains(b, `id="cliImportar"`) || !strings.Contains(b, `href="/admin/clientes"`) || !strings.Contains(b, "Nenhum cliente ainda") {
		t.Fatal("tela de clientes sem o importar, sem a seção no menu ou com clientes")
	}

	// Venda para Krolow (duas notas), pessoa física, transferência e venda
	// para a própria empresa, exportação e a venda com remessa: dela entra
	// quem recebe (o destinatário da remessa), não quem comprou.
	const recebe, comprou = "11222333000181", "11444777000161"
	rec := a.importarClientes(&adm, map[string][]byte{
		"a.pdf": pdfDanfe("000.090.783", "6101 VENDAS", "01.060.735/0004-16"),
		"b.pdf": pdfDanfe("000.090.784", "6101 VENDAS", "01.060.735/0004-16"),
		"c.pdf": pdfDanfe("000.090.829", "6101 VENDAS", "015.298.931-51"),
		"d.pdf": pdfDanfe("000.090.789", "5151 TRANSF.PRODUCAO ESTABELEC.", "06.088.741/0004-03"),
		"e.pdf": pdfDanfe("000.090.790", "6101 VENDAS", "06.088.741/0004-03"),
		"f.pdf": pdfDanfe("000.090.810", "7101 VENDA EXPORTACAO", ""),
		"h.pdf": pdfDanfe("000.090.853", "6118 VENDA C/REM.P/CONTA E ORDEM TERC.", "11.444.777/0001-61"),
		"i.pdf": pdfDanfe("000.090.854", "6923 REMESSA P/CONTA E ORDEM DE TERC.", "11.222.333/0001-81"),
		"g.pdf": []byte("não é pdf"),
	})
	b = rec.Body.String()
	trig := rec.Header().Get("HX-Trigger")
	if rec.Code != 200 || !strings.Contains(b, `data-modal="clientesOverlay"`) || !strings.Contains(b, `name="v_01060735000416"`) ||
		!strings.Contains(b, "01.060.735/0004-16") || !strings.Contains(b, "NF 90783, 90784") || !strings.Contains(b, `name="v_`+recebe+`"`) ||
		!strings.Contains(b, "NF 90854") || strings.Contains(b, comprou) || strings.Contains(b, "06088741000403") ||
		!strings.Contains(trig, "clientes-changed") || !strings.Contains(trig, "2 novo") || !strings.Contains(trig, "pessoa f") ||
		!strings.Contains(trig, "pr\\u00f3pria empresa") || !strings.Contains(trig, "1 n\\u00e3o \\u00e9 venda") || !strings.Contains(trig, "1 exporta") ||
		!strings.Contains(trig, "1 venda com remessa") || !strings.Contains(trig, "1 arquivo(s) ileg") {
		t.Fatalf("importar: %d %s\n%s", rec.Code, trig, b)
	}
	if cs, _ := cb.PorCNPJ(context.Background(), []string{"01060735000416", recebe, comprou}); len(cs) != 2 || cs[recebe] == nil || !cs[recebe].Pendente() ||
		cs["01060735000416"] == nil || !cs["01060735000416"].Pendente() {
		t.Fatalf("cadastro depois de importar: %+v", cs)
	}

	// A janela grava vendedor, representante e descarga.
	v := url.Values{"cnpj": {"01060735000416", recebe}, "v_01060735000416": {"João"}, "r_01060735000416": {"Rep Sul"}, "d_01060735000416": {"12,50"},
		"v_" + recebe: {"Maria"}, "r_" + recebe: {"Rep Norte"}, "d_" + recebe: {"8"}}
	rec = a.req(&adm, "POST", "/admin/clientes/gravar", v.Encode(), hx)
	if rec.Code != 200 || !strings.Contains(rec.Header().Get("HX-Trigger"), "clientesOverlay") {
		t.Fatalf("gravar: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	v.Set("d_01060735000416", "abc")
	if rec := a.req(&adm, "POST", "/admin/clientes/gravar", v.Encode(), hx); rec.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(rec.Header().Get("HX-Trigger"), "01.060.735/0004-16") {
		t.Errorf("descarga inválida: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	if b := a.req(&adm, "GET", "/admin/clientes/tabela", "", hx).Body.String(); !strings.Contains(b, "João") || !strings.Contains(b, "12,50") || strings.Contains(b, "cli-pendente") {
		t.Error("tabela depois de gravar")
	}
	if b := a.req(&adm, "GET", "/admin/clientes/editar?cnpj=01.060.735/0004-16", "", hx).Body.String(); !strings.Contains(b, `value="João"`) {
		t.Error("editar sem os dados")
	}

	// De novo a mesma DANFE: o CNPJ já tem os dados, não abre janela, e o
	// aviso (amarelo) diz que ele já está cadastrado.
	rec = a.importarClientes(&adm, map[string][]byte{"a.pdf": pdfDanfe("000.090.783", "6101 VENDAS", "01.060.735/0004-16")})
	trig = rec.Header().Get("HX-Trigger")
	if rec.Code != 200 || rec.Header().Get("HX-Reswap") != "none" || strings.Contains(rec.Body.String(), "clientesOverlay") ||
		!strings.Contains(trig, "Nenhum CNPJ novo") || !strings.Contains(trig, "1 j\\u00e1 cadastrado(s): 01.060.735/0004-16.") || !strings.Contains(trig, `"warning"`) {
		t.Errorf("reimportar: %d %q %s", rec.Code, rec.Header().Get("HX-Reswap"), trig)
	}

	// Só a remessa (6923), sem a venda: entra quem recebe. Junto, uma nota
	// de um CNPJ já cadastrado: o aviso traz o novo e o já cadastrado.
	const soRemessa = "22333444000181"
	rec = a.importarClientes(&adm, map[string][]byte{"r.pdf": pdfDanfe("000.090.861", "6923 REMESSA P/CONTA E ORDEM DE TERC.", "22.333.444/0001-81"),
		"a.pdf": pdfDanfe("000.090.783", "6101 VENDAS", "01.060.735/0004-16")})
	trig = rec.Header().Get("HX-Trigger")
	if b := rec.Body.String(); rec.Code != 200 || !strings.Contains(b, `name="v_`+soRemessa+`"`) || !strings.Contains(b, "NF 90861") ||
		strings.Contains(b, `name="v_01060735000416"`) || !strings.Contains(trig, "1 novo(s), 1 j\\u00e1 cadastrado(s): 01.060.735/0004-16.") ||
		strings.Contains(trig, "Nenhum CNPJ novo") || !strings.Contains(trig, `"success"`) || !strings.Contains(b, "já cadastrado(s), fora da janela: 01.060.735/0004-16") {
		t.Errorf("só a remessa: %d %s\n%s", rec.Code, trig, b)
	}

	// A mesma remessa de novo, com o CNPJ ainda sem dados: a verificação vem
	// antes da janela, que não abre; o aviso diz que ele já está cadastrado.
	rec = a.importarClientes(&adm, map[string][]byte{"r.pdf": pdfDanfe("000.090.861", "6923 REMESSA P/CONTA E ORDEM DE TERC.", "22.333.444/0001-81")})
	trig = rec.Header().Get("HX-Trigger")
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "clientesOverlay") || !strings.Contains(trig, "Nenhum CNPJ novo") ||
		!strings.Contains(trig, "1 j\\u00e1 cadastrado(s): 22.333.444/0001-81 (1 sem dados: complete em Editar).") || !strings.Contains(trig, `"warning"`) {
		t.Errorf("já cadastrado sem dados: %d %s", rec.Code, trig)
	}

	// Tabela: o filtro em cada coluna e o Editar em cada linha.
	b = a.req(&adm, "GET", "/admin/clientes/tabela", "", hx).Body.String()
	if strings.Count(b, "data-filtro") != 5 || strings.Count(b, "/admin/clientes/editar?cnpj=") != 3 {
		t.Error("tabela sem os filtros ou sem o Editar em cada linha")
	}

	// Visualização: vê a lista, sem importar nem editar.
	op := a.usuario("op", "senha-de-teste-1", store.PerfilOperador)
	if err := a.st.DefinirNivel(context.Background(), store.Actor{Nome: "t"}, op.u.ID, "admin_clientes", store.Visualizacao); err != nil {
		t.Fatal(err)
	}
	if b := a.req(&op, "GET", "/admin/clientes", "", nil).Body.String(); strings.Contains(b, `id="cliImportar"`) || strings.Contains(b, "/admin/clientes/editar") || !strings.Contains(b, "João") {
		t.Error("visualização com importar/editar ou sem a lista")
	}
	if b := a.req(&op, "GET", "/admin/clientes/tabela", "", hx).Body.String(); strings.Count(b, "data-filtro") != 5 {
		t.Error("visualização sem os filtros")
	}
	if rec := a.req(&op, "POST", "/admin/clientes/gravar", v.Encode(), hx); rec.Code != http.StatusForbidden {
		t.Errorf("visualização gravando: %d", rec.Code)
	}
	if rec := a.importarClientes(&op, map[string][]byte{"a.pdf": pdfDanfe("1", "6101 VENDAS", "01.060.735/0004-16")}); rec.Code != http.StatusForbidden {
		t.Errorf("visualização importando: %d", rec.Code)
	}
	// Sem a tela na grade: nem vê.
	vis := a.usuario("vis", "senha-de-teste-1", store.PerfilVisualizacao)
	if rec := a.req(&vis, "GET", "/admin/clientes", "", nil); rec.Code != http.StatusSeeOther && rec.Code != http.StatusForbidden {
		t.Errorf("sem acesso: %d", rec.Code)
	}
}

// O botão Importar DANFE da tela principal faz também a parte de Clientes
// (a mesma do botão de Administração → Clientes), só para quem tem acesso
// total em Clientes; para os demais, e sem o banco de clientes, só preenche
// as viagens.
func TestDanfePainelClientes(t *testing.T) {
	if testing.Short() {
		t.Skip("PDFium WASM: pulado em -short")
	}
	a := novoAmbiente(t, Config{})
	adm := a.usuario("admin", "senha-de-teste-1", store.PerfilAdmin)
	op := a.usuario("op", "senha-de-teste-1", store.PerfilOperador)
	venda := map[string][]byte{"v.pdf": pdfDanfe("000.090.900", "6101 VENDAS", "11.222.333/0001-81"),
		"x.pdf": pdfDanfe("000.090.901", "7101 VENDA EXPORTACAO", "")}

	// Sem o banco de clientes: só as viagens.
	rec := a.enviarDanfes(&adm, "/importar/danfe", venda)
	if trig := rec.Header().Get("HX-Trigger"); rec.Code != 200 || !strings.Contains(trig, "viagens-changed") || !strings.Contains(trig, "DANFEs lidas: 2") ||
		strings.Contains(trig, "Clientes:") {
		t.Fatalf("sem o banco de clientes: %d %s", rec.Code, trig)
	}

	cb, err := clientes.Abrir(filepath.Join(t.TempDir(), "clientes.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer cb.Fechar()
	a.srv.UsarClientes(cb)

	// Operador (acesso total ao Painel, sem Clientes): só as viagens.
	rec = a.enviarDanfes(&op, "/importar/danfe", venda)
	if trig := rec.Header().Get("HX-Trigger"); rec.Code != 200 || strings.Contains(trig, "Clientes:") || strings.Contains(rec.Body.String(), "clientesOverlay") {
		t.Errorf("operador: %d %s", rec.Code, trig)
	}
	if cs, _ := cb.Lista(context.Background()); len(cs) != 0 {
		t.Errorf("operador cadastrou clientes: %+v", cs)
	}

	// Administrador: as viagens e, depois, o CNPJ novo na janela.
	rec = a.enviarDanfes(&adm, "/importar/danfe", venda)
	trig := rec.Header().Get("HX-Trigger")
	if b := rec.Body.String(); rec.Code != 200 || !strings.Contains(trig, "viagens-changed") || !strings.Contains(b, `data-modal="clientesOverlay"`) ||
		!strings.Contains(b, `name="v_11222333000181"`) || !strings.Contains(b, "NF 90900") ||
		!strings.Contains(trig, "Clientes: 1 CNPJ(s) de clientes, 1 novo(s).") || !strings.Contains(trig, "Fora do cadastro de clientes: 1 exporta") {
		t.Fatalf("administrador: %d %s\n%s", rec.Code, trig, b)
	}
	if cs, _ := cb.Lista(context.Background()); len(cs) != 1 || cs[0].CNPJ != "11222333000181" {
		t.Errorf("cadastro depois da tela principal: %+v", cs)
	}

	// As mesmas notas de novo: o CNPJ já está cadastrado, a janela não abre.
	rec = a.enviarDanfes(&adm, "/importar/danfe", venda)
	trig = rec.Header().Get("HX-Trigger")
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "clientesOverlay") || rec.Header().Get("HX-Reswap") != "none" ||
		!strings.Contains(trig, "Clientes: nenhum CNPJ novo; 1 CNPJ(s) de clientes, 1 j\\u00e1 cadastrado(s): 11.222.333/0001-81 (1 sem dados: complete em Editar).") ||
		!strings.Contains(trig, `"warning"`) {
		t.Errorf("de novo: %d %s", rec.Code, trig)
	}
}

// O Importar DANFE da tela principal grava a descarga das notas gravadas no
// painel (a regra do Faturamento do WMS, com o R$/t do cadastro de
// clientes), sem mostrar nada novo no aviso: o resultado vai para a
// auditoria. A nota sem linha não entra.
func TestDanfePainelDescarga(t *testing.T) {
	if testing.Short() {
		t.Skip("PDFium WASM: pulado em -short")
	}
	ctx := context.Background()
	a := novoAmbiente(t, Config{})
	op := a.usuario("op", "senha-de-teste-1", store.PerfilOperador)
	cb, err := clientes.Abrir(filepath.Join(t.TempDir(), "clientes.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer cb.Fechar()
	autor := clientes.Autor{Login: "admin", Nome: "Admin"}
	if _, err := cb.Incluir(ctx, autor, []string{"11222333000181"}, "teste"); err != nil {
		t.Fatal(err)
	}
	if _, err := cb.Gravar(ctx, autor, []clientes.Alteracao{{CNPJ: "11222333000181", Descarga: "40,00"}}); err != nil {
		t.Fatal(err)
	}
	a.srv.UsarClientes(cb)
	jun := store.Comp{Ano: 2026, Mes: 10}
	if err := a.srv.st.Write(ctx, store.Actor{Nome: "teste"}, func(tx *store.Tx) error {
		if err := tx.EnsureComp(jun); err != nil {
			return err
		}
		return tx.InsertTrip(&domain.Trip{Ano: 2026, Mes: 10, Ordem: 1, CidadeOrigem: "SINOP", Documento: "90900"}, "teste")
	}); err != nil {
		t.Fatal(err)
	}
	rec := a.enviarDanfes(&op, "/importar/danfe", map[string][]byte{"v.pdf": pdfDanfe("000.090.900", "6101 VENDAS", "11.222.333/0001-81"),
		"s.pdf": pdfDanfe("000.090.950", "6101 VENDAS", "11.222.333/0001-81")})
	trig := rec.Header().Get("HX-Trigger")
	if rec.Code != 200 || !strings.Contains(trig, "viagens-changed") || strings.Contains(strings.ToLower(trig), "descarga") {
		t.Fatalf("importação: %d %s", rec.Code, trig)
	}
	es, _, err := a.srv.st.AuditLog(ctx, store.AuditFilter{Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	var detalhe string
	for _, e := range es {
		if e.Acao == "importar_danfe" && e.Documento == "" {
			detalhe = e.Detalhe
			break
		}
	}
	if !strings.Contains(detalhe, "descarga de 1 nota(s) gravada") {
		t.Errorf("auditoria da importação: %q", detalhe)
	}
}

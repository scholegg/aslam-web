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
	"aslam/internal/store"
)

// pdfDanfe: um PDF com uma página de DANFE (texto simples, sem acento).
func pdfDanfe(nf, natureza, destinatario string) []byte {
	linhas := []string{"DANFE", "NO " + nf, "NATUREZA DA OPERACAO", natureza, "CNPJ 06.088.741/0005-86", "DESTINATARIO / REMETENTE",
		"NOME / RAZAO SOCIAL", "CLIENTE", "CNPJ / CPF", destinatario, "FATURA / DUPLICATA", "TRANSPORTADOR / VOLUMES TRANSPORTADOS",
		"CNPJ / CPF 07.520.949/0001-61"}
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
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for nome, d := range pdfs {
		fw, _ := mw.CreateFormFile("arquivos", nome)
		fw.Write(d)
	}
	mw.Close()
	req := httptest.NewRequest("POST", "/admin/clientes/importar", &buf)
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

	// Venda para Krolow (duas notas), pessoa física, transferência para a
	// própria empresa, remessa e exportação: só Krolow entra.
	rec := a.importarClientes(&adm, map[string][]byte{
		"a.pdf": pdfDanfe("000.090.783", "VENDA DE PRODUCAO DO ESTABELECIMENTO", "01.060.735/0004-16"),
		"b.pdf": pdfDanfe("000.090.784", "VENDA DE PRODUCAO DO ESTABELECIMENTO", "01.060.735/0004-16"),
		"c.pdf": pdfDanfe("000.090.829", "VENDA DE PRODUCAO DO ESTABELECIMENTO", "015.298.931-51"),
		"d.pdf": pdfDanfe("000.090.789", "TRANSFERENCIA DE PRODUCAO DO ESTABELECIMENTO", "06.088.741/0004-03"),
		"e.pdf": pdfDanfe("000.090.790", "VENDA DE PRODUCAO DO ESTABELECIMENTO", "06.088.741/0004-03"),
		"f.pdf": pdfDanfe("000.090.810", "VENDA DE PRODUCAO DO ESTABELECIMENTO PARA O EXTERIOR", "EXTERIOR"),
		"g.pdf": []byte("não é pdf"),
	})
	b = rec.Body.String()
	trig := rec.Header().Get("HX-Trigger")
	if rec.Code != 200 || !strings.Contains(b, `data-modal="clientesOverlay"`) || !strings.Contains(b, `name="v_01060735000416"`) ||
		!strings.Contains(b, "01.060.735/0004-16") || !strings.Contains(b, "NF 90783, 90784") || strings.Contains(b, "06088741000403") ||
		!strings.Contains(trig, "clientes-changed") || !strings.Contains(trig, "1 novo") || !strings.Contains(trig, "pessoa f") ||
		!strings.Contains(trig, "pr\\u00f3pria empresa") || !strings.Contains(trig, "1 arquivo(s) ileg") {
		t.Fatalf("importar: %d %s\n%s", rec.Code, trig, b)
	}
	if cs, _ := cb.Lista(context.Background()); len(cs) != 1 || cs[0].CNPJ != "01060735000416" || !cs[0].Pendente() {
		t.Fatalf("cadastro depois de importar: %+v", cs)
	}

	// A janela grava vendedor, representante e descarga.
	v := url.Values{"cnpj": {"01060735000416"}, "v_01060735000416": {"João"}, "r_01060735000416": {"Rep Sul"}, "d_01060735000416": {"12,50"}}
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

	// De novo a mesma DANFE: o CNPJ já tem os dados, não abre janela.
	rec = a.importarClientes(&adm, map[string][]byte{"a.pdf": pdfDanfe("000.090.783", "VENDA DE PRODUCAO DO ESTABELECIMENTO", "01.060.735/0004-16")})
	if rec.Code != 200 || rec.Header().Get("HX-Reswap") != "none" || strings.Contains(rec.Body.String(), "clientesOverlay") {
		t.Errorf("reimportar: %d %q", rec.Code, rec.Header().Get("HX-Reswap"))
	}

	// Visualização: vê a lista, sem importar nem editar.
	op := a.usuario("op", "senha-de-teste-1", store.PerfilOperador)
	if err := a.st.DefinirNivel(context.Background(), store.Actor{Nome: "t"}, op.u.ID, "admin_clientes", store.Visualizacao); err != nil {
		t.Fatal(err)
	}
	if b := a.req(&op, "GET", "/admin/clientes", "", nil).Body.String(); strings.Contains(b, `id="cliImportar"`) || strings.Contains(b, "/admin/clientes/editar") || !strings.Contains(b, "João") {
		t.Error("visualização com importar/editar ou sem a lista")
	}
	if rec := a.req(&op, "POST", "/admin/clientes/gravar", v.Encode(), hx); rec.Code != http.StatusForbidden {
		t.Errorf("visualização gravando: %d", rec.Code)
	}
	if rec := a.importarClientes(&op, map[string][]byte{"a.pdf": pdfDanfe("1", "VENDA", "01.060.735/0004-16")}); rec.Code != http.StatusForbidden {
		t.Errorf("visualização importando: %d", rec.Code)
	}
	// Sem a tela na grade: nem vê.
	vis := a.usuario("vis", "senha-de-teste-1", store.PerfilVisualizacao)
	if rec := a.req(&vis, "GET", "/admin/clientes", "", nil); rec.Code != http.StatusSeeOther && rec.Code != http.StatusForbidden {
		t.Errorf("sem acesso: %d", rec.Code)
	}
}

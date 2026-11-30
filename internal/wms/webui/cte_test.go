package webui

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"aslam/internal/danfe"
	"aslam/internal/domain"
	"aslam/internal/store"
	"aslam/internal/web"
	"aslam/internal/wms"
	"aslam/internal/wms/banco"
	"aslam/internal/wms/ops"
	webassets "aslam/web"
	wmsassets "aslam/web/wms"
)

// chaveDeTeste: uma chave de acesso (modelo 55 ou 57) com o dígito certo.
func chaveDeTeste(modelo, cnpj string, numero int) string {
	base := "5126" + "11" + cnpj + modelo + "001" + fmt.Sprintf("%09d", numero) + "1" + "87654321"
	for dv := 0; dv <= 9; dv++ {
		if k := base + strconv.Itoa(dv); danfe.ChaveValida(k) {
			return k
		}
	}
	panic("sem dígito")
}

// dactePDF: o DACTE com a chave do CT-e (em grupos de 4) e as NF-e citadas.
func dactePDF(numero int, nfs ...int) []byte {
	cte := chaveDeTeste("57", "12345678000199", numero)
	var g []string
	for i := 0; i < 44; i += 4 {
		g = append(g, cte[i:i+4])
	}
	linhas := []string{"DACTE", "DOCUMENTO AUXILIAR DO CONHECIMENTO DE TRANSPORTE ELETRONICO", "CHAVE DE ACESSO", strings.Join(g, " "),
		"NUMERO " + strconv.Itoa(numero), "DOCUMENTOS ORIGINARIOS", "TIPO DOC CNPJ/CHAVE"}
	for _, nf := range nfs {
		linhas = append(linhas, "NF-E "+chaveDeTeste("55", "06088741000586", nf))
	}
	return pdfDeLinhas(linhas)
}

func (c *cliente) enviarCTes(carga string, pdfs map[string][]byte) *httptestResposta {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for nome, d := range pdfs {
		fw, _ := mw.CreateFormFile("arquivos", nome)
		fw.Write(d)
	}
	mw.Close()
	rec := c.do("POST", "/wms/cte?carga="+carga, &buf, mw.FormDataContentType(), true)
	return &httptestResposta{code: rec.Code, body: rec.Body.String(), trig: rec.Header().Get("HX-Trigger")}
}

// As colunas Nota Fiscal e Número CTe vêm do Faturamento da carga (não da
// AE): as notas entram com as DANFEs do horário do Faturamento, e o CTe com
// os DACTEs do botão da coluna, só para quem o administrador liberou. O
// CT-e que não cita nota da carga é avisado e não grava; o botão some com
// todas as notas com CTe; a Saída não conclui mais a carga; o painel
// principal recebe o CTe e não manda mais tempo real para o WMS. A coluna
// Cliente e o MI/ME são os digitados na Nova carga.
func TestNotasDoFaturamentoECTeImportado(t *testing.T) {
	if testing.Short() {
		t.Skip("PDFium WASM: pulado em -short")
	}
	ctx := context.Background()
	velho := domain.Now
	domain.Now = func() time.Time { return time.Date(2026, 11, 26, 10, 0, 0, 0, domain.Loc) }
	defer func() { domain.Now = velho }()

	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "aslam.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	wb, err := banco.Abrir(filepath.Join(dir, "wms.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer wb.Fechar()
	srv, err := web.New(web.Config{Addr: ":0"}, st, webassets.FS, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	mod := Novo(ops.Novo(wb), st, wmsassets.FS, dir)
	srv.AdicionarModulo(mod)
	h := srv.Handler()
	entrar := func(login, perfil string) *cliente {
		u, err := st.CreateUser(ctx, store.Actor{Nome: "t"}, login, "Nome "+login, "senha-de-teste-1", perfil, false)
		if err != nil {
			t.Fatal(err)
		}
		tok, _ := st.CreateSession(ctx, u, time.Hour, "", "")
		sess, _ := st.SessionByToken(ctx, tok)
		return &cliente{t: t, h: h, tok: tok, csrf: sess.CSRF}
	}
	adm := entrar("admin", store.PerfilAdmin)
	fat := entrar("ana", store.PerfilOperador)
	sem := entrar("beto", store.PerfilOperador)
	for login, cte := range map[string]string{"ana": "1", "beto": ""} {
		v := url.Values{"login": {login}, "grupo": {wms.GrupoFaturamento}, "ativo": {"1"}}
		if cte != "" {
			v.Set("pode_cte", cte)
		}
		if rec := adm.post("/wms/admin/usuarios", v); rec.Code != http.StatusSeeOther {
			t.Fatalf("cadastro %s: %d", login, rec.Code)
		}
		nivelWMS(t, st, login, store.Edicao)
	}

	// Painel: a linha das NFs 90792 e 90793, com outra AE e outro destinatário
	// (a carga do WMS não depende mais deles).
	if err := st.Write(ctx, store.Actor{Nome: "t"}, func(tx *store.Tx) error {
		if err := tx.EnsureComp(store.Comp{Ano: 2026, Mes: 11}); err != nil {
			return err
		}
		return tx.InsertTrip(&domain.Trip{Ano: 2026, Mes: 11, Ordem: 1, AutEmbarque: "AE-PAINEL", CidadeOrigem: "SINOP", Documento: "90792-90793",
			Destinatario: "DESTINATARIO DO PAINEL"}, "teste")
	}); err != nil {
		t.Fatal(err)
	}

	// Nova carga: MI/ME obrigatório; Cliente e MI/ME digitados.
	if rec := adm.post("/wms/cargas", url.Values{"unidade": {"Sinop - MT"}, "data_carregamento": {"26/11/2026"}}); rec.Code == 200 ||
		!strings.Contains(rec.Header().Get("HX-Trigger"), "escolha MI") {
		t.Fatalf("Nova carga sem MI/ME: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	if rec := adm.post("/wms/cargas", url.Values{"unidade": {"Sinop - MT"}, "data_carregamento": {"26/11/2026"}, "cliente": {"Frigo A, Mercado B"},
		"mercado": {"me"}, "tipo_carregamento": {"Carne com osso"}}); rec.Code != 200 {
		t.Fatalf("Nova carga: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	cargas, _ := wb.EmAndamento(ctx, "")
	c0 := cargas[0]
	id := strconv.FormatInt(c0.ID, 10)
	if c0.V["cliente"] != "FRIGO A, MERCADO B" || c0.V["mercado"] != "ME" || c0.V["numero_ae"] != "" {
		t.Errorf("carga: %+v", c0.V)
	}
	b := adm.do("GET", "/wms", nil, "", false).Body.String()
	if !strings.Contains(b, `<span class="wms-l1">FRIGO A, MERCADO B</span>`) || strings.Contains(b, "DESTINATARIO DO PAINEL") ||
		!strings.Contains(b, `<option value="ME" selected>ME</option>`) || strings.Contains(b, "sem AE") || strings.Contains(b, `data-cte="`+id+`"`) {
		t.Fatal("linha: Cliente digitado, MI/ME e sem notas antes do Faturamento")
	}
	if b := adm.do("GET", "/wms/cargas/nova", nil, "", true).Body.String(); !strings.Contains(b, `<select name="mercado" class="edit-input" required>`) ||
		strings.Index(b, `name="cliente"`) < strings.Index(b, `name="pedidos"`) {
		t.Error("Nova carga sem o MI/ME obrigatório ou com o Cliente fora do lugar")
	}

	// Antes do Faturamento, o CTe não entra.
	if r := fat.enviarCTes(id, map[string][]byte{"c.pdf": dactePDF(1234, 90792)}); r.code == 200 || !strings.Contains(r.trig, "registre o Faturamento") {
		t.Errorf("CTe antes do Faturamento: %d %s", r.code, r.trig)
	}
	// O Faturamento traz as notas para as colunas X e Y.
	if r := fat.enviarNotas(id, map[string][]byte{
		"a.pdf": danfePDF("000.090.792", "6101 VENDAS", "01.060.735/0004-16", "12.113,790"),
		"b.pdf": danfePDF("000.090.793", "6101 VENDAS", "01.060.735/0004-16", "5.258,080"),
	}); r.code != 200 {
		t.Fatalf("Faturamento: %d %s", r.code, r.trig)
	}
	b = fat.do("GET", "/wms", nil, "", false).Body.String()
	if !strings.Contains(b, `title="Notas do Faturamento: 90792, 90793">90792, 90793</span>`) || !strings.Contains(b, `data-cte="`+id+`"`) {
		t.Fatal("linha sem as notas do Faturamento ou sem o botão de importar o CTe")
	}
	if b := sem.do("GET", "/wms", nil, "", false).Body.String(); strings.Contains(b, `data-cte="`+id+`"`) {
		t.Error("botão de CTe sem a liberação")
	}
	if r := sem.enviarCTes(id, map[string][]byte{"c.pdf": dactePDF(1234, 90792)}); r.code != http.StatusForbidden {
		t.Errorf("CTe sem liberação: %d", r.code)
	}
	if l, _ := wb.Log(ctx, banco.FiltroLog{CargaID: c0.ID, Limite: 5}); len(l) == 0 || l[0].Resultado != banco.ResNegado {
		t.Errorf("tentativa negada fora do log: %+v", l)
	}

	// Outra aba do WMS recebe a troca da linha; o painel principal não manda
	// mais tempo real para o WMS.
	ch := mod.hub.assinar("outra-aba")
	defer mod.hub.cancelar(ch)

	// 1º CTe: só a 90792. Os números aparecem e o botão fica (falta a 90793).
	r := fat.enviarCTes(id, map[string][]byte{"cte-1234.pdf": dactePDF(1234, 90792)})
	if r.code != 200 || !strings.Contains(r.trig, "CTe 1234 importado na carga "+id) || !strings.Contains(r.trig, "1 de 2 nota(s) com CTe; falta para a(s) nota(s) 90793") ||
		!strings.Contains(r.trig, `"warning"`) || !strings.Contains(r.trig, `"wms-cte":`+id) {
		t.Fatalf("1º CTe: %d %s", r.code, r.trig)
	}
	select {
	case msg := <-ch:
		if !strings.Contains(string(msg), `"tipo":"notas"`) || !strings.Contains(string(msg), `"cargas":[`+id+`]`) {
			t.Errorf("evento: %s", msg)
		}
	case <-time.After(3 * time.Second):
		t.Error("sem tempo real para a outra aba")
	}
	linha := fat.do("GET", "/wms/cargas/"+id+"/linha?u=*", nil, "", true).Body.String()
	if !strings.Contains(linha, ">1234</span>") || !strings.Contains(linha, `data-cte="`+id+`"`) || !strings.Contains(linha, "1/2</button>") {
		t.Errorf("linha depois do 1º CTe:\n%s", linha)
	}
	// O painel principal recebe o CTe do frete na nota 90792.
	notas, _ := st.NotasDaCompetencia(ctx, store.Comp{Ano: 2026, Mes: 11})
	cteDe := map[string]string{}
	for _, n := range notas {
		cteDe[n.Numero] = n.CteFrete
	}
	if cteDe["90792"] != "1234" || cteDe["90793"] != "" {
		t.Errorf("CTe no painel: %v", cteDe)
	}
	if audit, _, _ := st.AuditLog(ctx, store.AuditFilter{Texto: "cte_wms"}); len(audit) == 0 {
		t.Error("sem auditoria do CTe no Aslam")
	}
	if l, _ := wb.Log(ctx, banco.FiltroLog{CargaID: c0.ID, Limite: 5}); len(l) == 0 || l[0].Campo != "CTe do frete · nota 90792" || l[0].Novo != "1234" {
		t.Errorf("log do WMS: %+v", l)
	}

	// CT-e que não cita nota da carga: conferido, avisado e não gravado. PDF
	// sem CT-e: nada lido.
	if r := fat.enviarCTes(id, map[string][]byte{"outro.pdf": dactePDF(7777, 55555)}); r.code != 200 ||
		!strings.Contains(r.trig, "CTe 7777 (outro.pdf) n\\u00e3o cita nenhuma nota fiscal desta carga e n\\u00e3o foi gravado") ||
		!strings.Contains(r.trig, `"warning"`) {
		t.Errorf("CT-e de outra carga: %d %s", r.code, r.trig)
	}
	if r := fat.enviarCTes(id, map[string][]byte{"nf.pdf": danfePDF("000.090.792", "6101 VENDAS", "01.060.735/0004-16", "1,000")}); r.code == 200 ||
		!strings.Contains(r.trig, "Nenhum CT-e foi lido") {
		t.Errorf("PDF sem CT-e: %d %s", r.code, r.trig)
	}
	// PDF escaneado (imagem, sem texto): o aviso diz o porquê.
	if r := fat.enviarCTes(id, map[string][]byte{"scan.pdf": pdfDeLinhas(nil)}); r.code == 200 || !strings.Contains(r.trig, "imagem escaneada") {
		t.Errorf("PDF escaneado: %d %s", r.code, r.trig)
	}
	select {
	case msg := <-ch:
		t.Errorf("evento sem mudança: %s", msg)
	case <-time.After(300 * time.Millisecond):
	}

	// 2º CTe: a 90793. Todas com CTe: o botão some.
	r = fat.enviarCTes(id, map[string][]byte{"cte-5678.pdf": dactePDF(5678, 90793)})
	if r.code != 200 || !strings.Contains(r.trig, "Todas as 2 nota(s) t\\u00eam CTe.") || !strings.Contains(r.trig, `"success"`) {
		t.Fatalf("2º CTe: %d %s", r.code, r.trig)
	}
	<-ch
	linha = fat.do("GET", "/wms/cargas/"+id+"/linha?u=*", nil, "", true).Body.String()
	if !strings.Contains(linha, "wms-cte-num ok") || !strings.Contains(linha, ">1234, 5678</span>") || strings.Contains(linha, `data-cte="`) {
		t.Errorf("linha com todos os CTe:\n%s", linha)
	}
	if b := fat.do("GET", "/wms/cargas/"+id, nil, "", true).Body.String(); !strings.Contains(b, "Notas fiscais da carga") ||
		!strings.Contains(b, `<td class="font-mono">5678</td>`) || strings.Contains(b, "Importar CTe do frete") {
		t.Error("painel da carga com as notas e os CTe")
	}

	// Alteração no painel principal: nada chega ao WMS.
	if err := st.Write(ctx, store.Actor{Nome: "x", ClientID: "aba-x"}, func(tx *store.Tx) error {
		n, _ := tx.NotaForUpdate(notas[0].ID)
		d := n
		d.CteFrete = "999"
		return tx.AlterarNota(n, d, "teste")
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case msg := <-ch:
		t.Errorf("o painel principal mandou tempo real ao WMS: %s", msg)
	case <-time.After(300 * time.Millisecond):
	}

	// Saída com todas as notas com CTe: a carga fica (conclusão suspensa).
	rec := adm.post("/wms/cargas/"+id+"/apontar", url.Values{"campo": {"h_saida"}, "origem": {"linha"}})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `data-id="`+id+`"`) || !strings.Contains(rec.Header().Get("HX-Trigger"), "suspensa") {
		t.Fatalf("Saída: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	if c, _ := wb.Carga(ctx, c0.ID); c.Concluida() {
		t.Error("carga concluída com a conclusão automática suspensa")
	}
}

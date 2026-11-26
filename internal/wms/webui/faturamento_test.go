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

	"aslam/internal/clientes"
	"aslam/internal/domain"
	aslamops "aslam/internal/ops"
	"aslam/internal/store"
	"aslam/internal/web"
	"aslam/internal/wms"
	"aslam/internal/wms/banco"
	"aslam/internal/wms/ops"
	webassets "aslam/web"
	wmsassets "aslam/web/wms"
)

// danfePDF: um PDF de uma página com a DANFE na ordem do texto das notas da
// Vale Grande (natureza com o CFOP, CNPJ do destinatário colado à data da
// emissão, peso bruto e líquido no bloco de volumes).
func danfePDF(nf, natureza, doc, peso string) []byte {
	linhas := []string{"NATUREZA DA OPERACAO", "NO " + nf, natureza, "136084842 06.088.741/0005-86", "SINOP - MT",
		"PROTOCOLO DE AUTORIZACAO DE USO", "151260000123456 - 20/10/2026 09:30:00",
		"NOME/RAZAO SOCIAL CNPJ/CPF DATA DA EMISSAO", "CLIENTE", strings.TrimSpace(doc + " 20/10/2026"), "DESTINATARIO/REMETENTE",
		"CALCULO DO IMPOSTO", "TRANSPORTADOR/VOLUMES TRANSPORTADOS", "QUANTIDADE ESPECIE MARCA NUMERACAO PESO BRUTO PESO LIQUIDO",
		"108 CX FRIALTO " + peso + " 1,000", "Nro pedido: 51" + strings.ReplaceAll(nf, ".", "")[3:] + "."}
	return pdfDeLinhas(linhas)
}

// pdfDeLinhas: um PDF de uma página com as linhas de texto, uma embaixo da outra.
func pdfDeLinhas(linhas []string) []byte {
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

func (c *cliente) enviarNotas(carga string, pdfs map[string][]byte) *httptestResposta {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for nome, d := range pdfs {
		fw, _ := mw.CreateFormFile("arquivos", nome)
		fw.Write(d)
	}
	mw.Close()
	rec := c.do("POST", "/wms/faturamento?carga="+carga, &buf, mw.FormDataContentType(), true)
	return &httptestResposta{code: rec.Code, body: rec.Body.String(), trig: rec.Header().Get("HX-Trigger")}
}

type httptestResposta struct {
	code       int
	body, trig string
}

// O relógio do Faturamento importa as notas fiscais da carga: com ao menos
// uma nota lida, carimba o horário, grava no painel e devolve a tabela
// CALCULO DESCARGA; o cliente sem R$/t vira pedido de cadastro na tela
// principal, e o valor cadastrado depois chega às notas.
func TestFaturamentoComNotas(t *testing.T) {
	if testing.Short() {
		t.Skip("PDFium WASM: pulado em -short")
	}
	ctx := context.Background()
	velho := domain.Now
	domain.Now = func() time.Time { return time.Date(2026, 10, 20, 10, 0, 0, 0, domain.Loc) }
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
	cb, err := clientes.Abrir(filepath.Join(dir, "clientes.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer cb.Fechar()
	srv, err := web.New(web.Config{Addr: ":0"}, st, webassets.FS, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	srv.UsarClientes(cb)
	srv.AdicionarModulo(Novo(ops.Novo(wb), st, wmsassets.FS, dir))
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
	cons := entrar("caio", store.PerfilOperador)
	for login, grupo := range map[string]string{"ana": wms.GrupoFaturamento, "caio": wms.GrupoConsulta} {
		if rec := adm.post("/wms/admin/usuarios", url.Values{"login": {login}, "grupo": {grupo}, "ativo": {"1"}}); rec.Code != http.StatusSeeOther {
			t.Fatalf("cadastro %s: %d", login, rec.Code)
		}
		nivelWMS(t, st, login, store.Edicao)
	}

	// Cliente A com R$ 40,00/t; o B, sem cadastro.
	const clienteA, clienteB = "01060735000416", "11222333000181"
	autor := clientes.Autor{Login: "admin", Nome: "Admin"}
	if _, err := cb.Incluir(ctx, autor, []string{clienteA}, "teste"); err != nil {
		t.Fatal(err)
	}
	if _, err := cb.Gravar(ctx, autor, []clientes.Alteracao{{CNPJ: clienteA, Vendedor: "V", Representante: "R", Descarga: "40"}}); err != nil {
		t.Fatal(err)
	}
	// Painel: a AE9 com a linha das NFs 90792 e 90793 (a 90794 ainda não chegou).
	if err := st.Write(ctx, store.Actor{Nome: "t"}, func(tx *store.Tx) error {
		if err := tx.EnsureComp(store.Comp{Ano: 2026, Mes: 10}); err != nil {
			return err
		}
		return tx.InsertTrip(&domain.Trip{Ano: 2026, Mes: 10, Ordem: 1, AutEmbarque: "AE9", CidadeOrigem: "SINOP", Documento: "90792-90793"}, "teste")
	}); err != nil {
		t.Fatal(err)
	}
	novaCargaComAE(t, adm, url.Values{"unidade": {"Sinop - MT"}, "data_carregamento": {"20/10/2026"}}, "AE9")
	cargas, _ := wb.EmAndamento(ctx, "")
	id := strconv.FormatInt(cargas[0].ID, 10)

	// O relógio do Faturamento pede as notas (os outros horários, não).
	b := fat.do("GET", "/wms", nil, "", false).Body.String()
	if !strings.Contains(b, `data-faturamento="`+id+`"`) || !strings.Contains(b, `id="wmsFatAvisoTpl"`) || !strings.Contains(b, "Importe as Notas Fiscais") ||
		!strings.Contains(b, "Escolha as DANFEs em PDF do carregamento, para consulta e cálculo de descarga.") {
		t.Fatal("relógio do Faturamento sem a importação das notas")
	}
	if strings.Contains(b, `name="campo" value="h_faturamento"`) {
		t.Error("o Faturamento ainda carimba sem as notas")
	}
	faturado := func() bool {
		c, _ := wb.Carga(ctx, cargas[0].ID)
		return !c.Vazio("h_faturamento")
	}

	// Consulta não registra; sem nota lida, nada é gravado.
	if r := cons.enviarNotas(id, map[string][]byte{"a.pdf": danfePDF("000.090.792", "6101 VENDAS", "01.060.735/0004-16", "12.113,790")}); r.code == 200 || faturado() {
		t.Errorf("consulta registrou: %d", r.code)
	}
	if r := fat.enviarNotas(id, map[string][]byte{"x.pdf": []byte("não é pdf")}); r.code != http.StatusUnprocessableEntity ||
		!strings.Contains(r.trig, "o Faturamento n\\u00e3o foi registrado") || faturado() {
		t.Errorf("sem nota lida: %d %s", r.code, r.trig)
	}

	// As três notas: carimba e grava no painel; o cliente B não tem R$/t, e o
	// resultado espera o cadastro (a janela de espera consulta sozinha).
	r := fat.enviarNotas(id, map[string][]byte{
		"a.pdf": danfePDF("000.090.792", "6101 VENDAS", "01.060.735/0004-16", "12.113,790"),
		"b.pdf": danfePDF("000.090.793", "6101 VENDAS", "01.060.735/0004-16", "5.258,080"),
		"c.pdf": danfePDF("000.090.794", "6101 VENDAS", "11.222.333/0001-81", "10.114,590"),
	})
	if r.code != 200 || !faturado() || strings.Contains(r.body, "CALCULO DESCARGA") || !strings.Contains(r.body, "Aguardando o cadastro do Valor de Descarga") ||
		!strings.Contains(r.body, "11.222.333/0001-81") || !strings.Contains(r.body, `hx-get="/wms/faturamento/resultado?carga=`+id+`&espera=1"`) ||
		!strings.Contains(r.trig, `"warning"`) || !strings.Contains(r.trig, "wms-recarregar") || !strings.Contains(r.trig, "Aguardando o cadastro do Valor de Descarga.") {
		t.Fatalf("faturamento: %d %s\n%s", r.code, r.trig, r.body)
	}
	// A consulta da espera: enquanto o cadastro não chega, nada muda na tela.
	resultado := func(espera bool) (int, string, string, string) {
		u := "/wms/faturamento/resultado?carga=" + id
		if espera {
			u += "&espera=1"
		}
		rec := fat.do("GET", u, nil, "", true)
		return rec.Code, rec.Header().Get("HX-Reswap"), rec.Header().Get("HX-Trigger"), rec.Body.String()
	}
	if code, swap, _, _ := resultado(true); code != 200 || swap != "none" {
		t.Errorf("espera antes do cadastro: %d %q", code, swap)
	}
	if b := adm.do("GET", "/wms/cargas/"+id, nil, "", true).Body.String(); !strings.Contains(b, `hx-get="/wms/faturamento/resultado?carga=`+id+`"`) {
		t.Error("detalhe da carga sem o Cálculo da descarga")
	}
	trips, _ := st.Trips(ctx, store.Comp{Ano: 2026, Mes: 10})
	if l := trips[0]; l.GastosDescargas == nil || *l.GastosDescargas != 694.87 || l.Peso == nil || *l.Peso != 17371.87 || l.DataHoraNfe == nil {
		t.Errorf("linha do painel: descarga %v peso %v autorização %v", l.GastosDescargas, l.Peso, l.DataHoraNfe)
	}
	if cs, _ := cb.PorCNPJ(ctx, []string{clienteB}); cs[clienteB] == nil {
		t.Error("o cliente B devia entrar no cadastro (sem dados)")
	}
	// De novo: o Faturamento já está registrado.
	if r := fat.enviarNotas(id, map[string][]byte{"a.pdf": danfePDF("000.090.792", "6101 VENDAS", "01.060.735/0004-16", "12.113,790")}); r.code == 200 {
		t.Error("registrou o Faturamento duas vezes")
	}

	// Tela principal: quem tem acesso total em Clientes vê o pedido de
	// cadastro do cliente B; o operador, não.
	b = adm.do("GET", "/", nil, "", false).Body.String()
	if !strings.Contains(b, `hx-get="/admin/clientes/pedidos"`) {
		t.Error("tela principal sem o pedido de cadastro para o administrador")
	}
	if b := fat.do("GET", "/", nil, "", false).Body.String(); strings.Contains(b, "/admin/clientes/pedidos") {
		t.Error("pedido de cadastro para quem não cadastra")
	}
	b = adm.do("GET", "/admin/clientes/pedidos", nil, "", true).Body.String()
	if !strings.Contains(b, "Cadastro de Valor de Descarga") || !strings.Contains(b, `name="d_`+clienteB+`"`) || !strings.Contains(b, "NF 90794") ||
		strings.Contains(b, clienteA) {
		t.Fatalf("janela de pedidos:\n%s", b)
	}
	// O administrador grava o B sem descarga (vazio): a espera continua.
	v := url.Values{"cnpj": {clienteB}, "v_" + clienteB: {"V"}, "r_" + clienteB: {"R"}, "d_" + clienteB: {""}}
	if rec := adm.post("/admin/clientes/gravar", v); rec.Code != 200 {
		t.Fatalf("gravar sem descarga: %d", rec.Code)
	}
	if _, swap, _, _ := resultado(true); swap != "none" {
		t.Error("a espera terminou sem o valor da descarga")
	}
	// Agora com 0: a espera vira a tabela, com "Sem Valor de Descarga!"; a
	// nota do B (sem valor) não vira linha nem entra no peso total.
	v.Set("d_"+clienteB, "0")
	if rec := adm.post("/admin/clientes/gravar", v); rec.Code != 200 || !strings.Contains(rec.Header().Get("HX-Trigger"), "Descarga de 1 nota(s) do Faturamento") {
		t.Errorf("gravar o R$/t 0: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	code, swap, trig, b := resultado(true)
	if code != 200 || swap == "none" || !strings.Contains(b, "CALCULO DESCARGA") || !strings.Contains(b, "<th>NFe</th><th>PESO (KG)</th><th>R$/Ton</th><th>VALOR DESCARGA</th>") ||
		!strings.Contains(b, `R$</span>484,55`) || !strings.Contains(b, `R$</span>210,32`) || !strings.Contains(b, "40,000") ||
		!strings.Contains(b, "17.371,87") || !strings.Contains(b, "R$ 694,87") || !strings.Contains(b, aslamops.MsgSemValor) ||
		strings.Contains(b, "90794") || strings.Contains(b, "10.114,59") || strings.Contains(b, `>0,000<`) ||
		strings.Contains(b, "Copiar dados") || strings.Contains(b, "aguarda painel") || strings.Contains(b, "ainda não estão na tela principal") ||
		!strings.Contains(trig, "Sem Valor de Descarga!") || !strings.Contains(trig, `"warning"`) {
		t.Fatalf("tabela depois do cadastro: %d %q %s\n%s", code, swap, trig, b)
	}
	// Do detalhe da carga, a mesma tabela.
	if _, _, _, b := resultado(false); !strings.Contains(b, "CALCULO DESCARGA") {
		t.Error("o detalhe não abre a tabela")
	}
	if rec := adm.do("GET", "/admin/clientes/pedidos", nil, "", true); rec.Header().Get("HX-Reswap") != "none" {
		t.Error("o pedido continua depois do cadastro")
	}
	// A 90794 chega ao painel: a nova tentativa grava a DANFE e a descarga.
	if err := st.Write(ctx, store.Actor{Nome: "t"}, func(tx *store.Tx) error {
		return tx.InsertTrip(&domain.Trip{Ano: 2026, Mes: 10, Ordem: 2, AutEmbarque: "AE9", CidadeOrigem: "SINOP", Documento: "90794"}, "teste")
	}); err != nil {
		t.Fatal(err)
	}
	ton := func(ctx context.Context, cnpjs []string) (map[string]*float64, error) { return nil, nil }
	if err := aslamops.ReaplicarFaturamento(ctx, st, ton); err != nil {
		t.Fatal(err)
	}
	trips, _ = st.Trips(ctx, store.Comp{Ano: 2026, Mes: 10})
	if l := trips[1]; l.GastosDescargas == nil || *l.GastosDescargas != 0 || l.Peso == nil || *l.Peso != 10114.59 {
		t.Errorf("a nota que chegou depois: descarga %v peso %v", l.GastosDescargas, l.Peso)
	}

	// O administrador apaga o horário do Faturamento: o Cálculo da descarga
	// deixa de existir (e a janela de espera, se aberta, fecha).
	c1, _ := wb.Carga(ctx, cargas[0].ID)
	if rec := adm.post("/wms/cargas/"+id+"/campo", url.Values{"campo": {"h_faturamento"}, "valor": {""}, "orig": {c1.V["h_faturamento"]}}); rec.Code != 200 || faturado() {
		t.Fatalf("apagar o Faturamento: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
	}
	if code, _, trig, _ := resultado(false); code == 200 || !strings.Contains(trig, "n\\u00e3o est\\u00e1 registrado") {
		t.Errorf("resultado sem Faturamento: %d %s", code, trig)
	}
	if code, swap, trig, _ := resultado(true); code != 200 || swap != "none" || !strings.Contains(trig, `"modal-fechar":"wmsDescarga"`) {
		t.Errorf("espera sem Faturamento: %d %q %s", code, swap, trig)
	}
	// Novo registro: só as notas importadas agora (nada das de antes); a
	// venda à ordem (6118) do lote não é registrada.
	r = fat.enviarNotas(id, map[string][]byte{
		"d.pdf": danfePDF("000.090.799", "6101 VENDAS", "01.060.735/0004-16", "1.000,000"),
		"e.pdf": danfePDF("000.090.800", "6118 VENDA DE PRODUCAO", "11.222.333/0001-81", "500,000"),
	})
	if r.code != 200 || !faturado() || !strings.Contains(r.body, `>90799<`) || strings.Contains(r.body, `>90792<`) ||
		strings.Contains(r.body, "90800") || !strings.Contains(r.trig, "1 nota(s) fiscal(is) importada(s). NF 90800: venda \\u00e0 ordem (CFOP 6118)") {
		t.Fatalf("Faturamento refeito: %d %s\n%s", r.code, r.trig, r.body)
	}
	if _, _, _, b := resultado(false); !strings.Contains(b, `>90799<`) || strings.Contains(b, `>90792<`) || strings.Contains(b, `>90793<`) {
		t.Errorf("Cálculo da descarga com notas de antes:\n%s", b)
	}
}

// A tabela só tem as notas com valor de descarga: exportação, venda com
// remessa e cliente com R$/t 0 ficam de fora (o 0 vira o aviso).
func TestTabelaDescargaSoComValor(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	c := &wms.Carga{ID: 5, V: map[string]string{"numero_ae": "AE5"}}
	fat := &aslamops.Faturamento{
		Notas: []aslamops.NotaFaturamento{
			{Numero: "1", Peso: f(1695.8), Ton: f(15), Valor: f(25.44), CNPJ: "x", NoPainel: true},
			{Numero: "2", Peso: f(28893.46), Fora: "exportação"},
			{Numero: "3", Peso: f(1720.36), Fora: "venda com remessa: o cliente vem na nota de remessa"},
			{Numero: "4", Peso: f(2727.51), Ton: f(0), Valor: f(0), CNPJ: "y", Zero: true},
			{Numero: "5", Peso: f(1720.36), Ton: f(10), Valor: f(17.2), CNPJ: "z"},
		},
		TotalPeso: 3416.16, TotalValor: 42.64, Zerados: []string{"y"}, ForaDoPainel: []string{"2", "4", "5"},
	}
	tab := montarTabelaDescarga(c, fat)
	var nums []string
	for _, l := range tab.Linhas {
		nums = append(nums, l.Numero+"="+l.Valor)
	}
	if strings.Join(nums, " ") != "1=25,44 5=17,20" || tab.TotalPeso != "3.416,16" || !tab.SemValor {
		t.Errorf("tabela: %v peso %s semValor %v", nums, tab.TotalPeso, tab.SemValor)
	}
	// Todas sem valor: nenhuma linha.
	fat.Notas = fat.Notas[1:4]
	if tab := montarTabelaDescarga(c, fat); len(tab.Linhas) != 0 {
		t.Errorf("sem notas com valor: %+v", tab.Linhas)
	}
}

package web

import (
	"context"
	"io/fs"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"aslam/internal/domain"
	"aslam/internal/ops"
	"aslam/internal/planilha"
	"aslam/internal/store"
	webassets "aslam/web"
)

// Cálculo de diárias (painel, Ctrl+Alt+H): a janela lista as diárias do mês
// (mais de 0,1 hora na diária); na linha selecionada, o início da diária (em
// dias), o valor da hora e as horas digitadas valem só nela e em todo o
// sistema (o Valor Autorizado), ficam na auditoria e não são desfeitos pela
// sincronização; o botão Gerar traz a planilha da linha com os cabeçalhos
// do Exportar .xlsx. Quem só visualiza não grava.
func TestCalculoDeDiarias(t *testing.T) {
	ctx := context.Background()
	a := novoAmbiente(t, Config{})
	c := store.Comp{Ano: 2026, Mes: 6}
	h := func(dia, hora, min int) *time.Time {
		v := time.Date(2026, 6, dia, hora, min, 0, 0, domain.Loc)
		return &v
	}
	linha := func(ordem int64, doc, tempo string, cheg, saida *time.Time) *domain.Trip {
		return &domain.Trip{Ano: 2026, Mes: 6, Ordem: ordem, CidadeOrigem: "SINOP", AutEmbarque: "3700000" + strconv.FormatInt(ordem, 10), Documento: doc,
			Destinatario: "CLIENTE " + doc, CidadeDestinatario: "CURITIBA", EstadoDestinatario: "PR", Motorista: "JOAO", PlacaVeiculo: "ABC1D23",
			Transportadora: "TRANSP LTDA", Situacao: "ENTREGUE/COLETADO", SituacaoTempoEntregaTratativa: tempo, PrevisaoInicio: h(1, 6, 0),
			ChegadaCliente: cheg, SaidaCliente: saida}
	}
	com := linha(1, "DOCA", "NO PRAZO", h(1, 8, 0), h(3, 20, 0))  // 12 h na diária: R$ 400,00
	pouco := linha(2, "DOCB", "NO PRAZO", h(1, 8, 0), h(3, 8, 5)) // 0,08 h: fora da lista
	atras := linha(3, "DOCC", "ATRASADA", h(2, 8, 0), h(5, 8, 0)) // 24 h, ATRASADA: na lista, sem diárias
	viagem := linha(4, "DOCD", "NO PRAZO", nil, nil)              // sem chegada
	viagem.Situacao = "EM VIAGEM"
	cedo := linha(5, "DOCE", "NO PRAZO", h(1, 8, 0), h(2, 14, 0)) // 30 h: saída antes do início da diária, fora da lista
	if err := a.st.Write(ctx, store.Actor{Nome: "carga"}, func(tx *store.Tx) error {
		if err := tx.EnsureComp(c); err != nil {
			return err
		}
		for _, n := range []*domain.Trip{com, pouco, atras, viagem, cedo} {
			if err := tx.InsertTrip(n, "teste"); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	adm := a.usuario("adm", "senha-de-teste-1", store.PerfilAdmin)
	hx := map[string]string{"HX-Request": "true"}
	id := func(tr *domain.Trip) string { return strconv.FormatInt(tr.ID, 10) }
	abrir := func(sel string) string {
		t.Helper()
		rec := a.req(&adm, "GET", "/diarias?c=2026-06&sel="+sel, "", hx)
		if rec.Code != 200 {
			t.Fatalf("GET /diarias: %d %s", rec.Code, rec.Header().Get("HX-Trigger"))
		}
		return rec.Body.String()
	}

	// Sem linha selecionada: só a lista, com a DOCA e a ATRASADA; o Gerar
	// espera a seleção.
	b := abrir("")
	if strings.Count(b, `class="dia-linha`) != 2 || !strings.Contains(b, ">DOCA<") || !strings.Contains(b, ">DOCC<") ||
		strings.Contains(b, ">DOCB<") || strings.Contains(b, ">DOCD<") {
		t.Errorf("lista das diárias do mês: %d linha(s)", strings.Count(b, `class="dia-linha`))
	}
	if !strings.Contains(b, "Cálculo de diárias • JUNHO/2026") || !strings.Contains(b, ">R$\u00a0400,00</td>") || !strings.Contains(b, "dia-sem\">Sem diárias<") ||
		!strings.Contains(b, "2 linha(s) com horas na diária") || strings.Contains(b, `hx-post="/viagens/`) || !strings.Contains(b, `disabled title="Selecione uma linha primeiro"`) {
		t.Error("janela sem seleção: título, valores, total ou o Gerar parado")
	}

	// Linha selecionada: os três campos com o padrão no lugar do valor.
	b = abrir(id(com))
	for _, s := range []string{`hx-post="/viagens/` + id(com) + `/diarias"`, `placeholder="2 (padrão)"`, `placeholder="33,33 (padrão)"`, `placeholder="12,00 (calculado)"`,
		`hx-post="/viagens/` + id(com) + `/diarias/planilha"`, `class="dia-linha sel"`, "Início da diária <b>03/06/2026 08:00:00</b>", "Valor da diária <b>R$\u00a0400,00</b>"} {
		if !strings.Contains(b, s) {
			t.Errorf("janela da linha selecionada sem %q", s)
		}
	}
	// A linha selecionada fica no topo da lista: sem seleção a ordem é a de
	// entrega (DOCA, DOCC); com a DOCC selecionada, ela vem primeiro.
	ordem := func(b string) []string {
		t.Helper()
		i := strings.Index(b, "<tbody>")
		if i < 0 {
			t.Fatal("janela sem a lista")
		}
		return regexp.MustCompile(`class="dia-linha[^"]*" data-id="(\d+)"`).FindAllString(b[i:], -1)
	}
	if o := ordem(abrir("")); len(o) != 2 || !strings.Contains(o[0], `data-id="`+id(com)+`"`) {
		t.Errorf("sem seleção, a lista na ordem de entrega: %v", o)
	}
	if o := ordem(abrir(id(atras))); len(o) != 2 || !strings.Contains(o[0], `class="dia-linha sel" data-id="`+id(atras)+`"`) ||
		!strings.Contains(o[1], `data-id="`+id(com)+`"`) {
		t.Errorf("a linha selecionada não ficou no topo: %v", o)
	}
	// A linha fora da lista (0,08 h) também pode ser ajustada.
	if b := abrir(id(pouco)); !strings.Contains(b, `hx-post="/viagens/`+id(pouco)+`/diarias"`) || !strings.Contains(b, "não está na lista abaixo") || strings.Contains(b, `class="dia-linha sel"`) {
		t.Error("linha fora da lista: sem os campos ou sem o aviso")
	}

	rxOrig := regexp.MustCompile(`name="orig_(diaria\w+)" value="([^"]*)"`)
	gravar := func(tr *domain.Trip, de string, campos url.Values) (int, string, string) {
		t.Helper()
		campos.Set("c", "2026-06")
		for _, m := range rxOrig.FindAllStringSubmatch(de, -1) {
			campos.Set("orig_"+m[1], m[2])
		}
		rec := a.req(&adm, "POST", "/viagens/"+id(tr)+"/diarias", campos.Encode(), hx)
		return rec.Code, rec.Body.String(), rec.Header().Get("HX-Trigger")
	}
	valor := func(tr *domain.Trip) (string, string) {
		t.Helper()
		x, err := a.st.Trip(ctx, tr.ID)
		if err != nil {
			t.Fatal(err)
		}
		v := domain.SemDiariasText
		if x.ValorAutorizado != nil {
			v = domain.FmtCurrency(*x.ValorAutorizado)
		}
		return domain.FmtNumber2(*x.HorasNaDiaria), v
	}

	// Início em 1 dia e a hora a 62,5: 36 h × 62,5.
	code, b2, tr := gravar(com, b, url.Values{"inicioDias": {"1"}, "valorHora": {"62,5"}, "horas": {""}})
	if code != 200 || !strings.Contains(tr, `"viagens-changed":`+id(com)) || !strings.Contains(b2, "Valor da diária <b>R$\u00a02.250,00</b>") ||
		!strings.Contains(b2, "Início da diária <b>02/06/2026 08:00:00</b>") || !strings.Contains(b2, `value="62,5"`) || !strings.Contains(b2, `placeholder="36,00 (calculado)"`) ||
		!strings.Contains(b2, `class="pill tone-warn">ajustada<`) {
		t.Fatalf("gravar o início e a hora: %d %s", code, tr)
	}
	if hs, v := valor(com); hs != "36,00" || v != "R$\u00a02.250,00" {
		t.Errorf("o Valor Autorizado da linha: %s h, %s", hs, v)
	}
	// As outras linhas não mudam.
	if hs, v := valor(pouco); hs != "0,08" || v != domain.FmtCurrency(5.0/60*800/24) {
		t.Errorf("outra linha mudou: %s %s", hs, v)
	}
	// Horas digitadas: 10 h × 62,5.
	code, b3, _ := gravar(com, b2, url.Values{"inicioDias": {"1"}, "valorHora": {"62,5"}, "horas": {"10"}})
	if code != 200 || !strings.Contains(b3, "Valor da diária <b>R$\u00a0625,00</b>") || !strings.Contains(b3, "Horas na diária <b>10,00</b>") {
		t.Fatalf("gravar as horas: %d", code)
	}
	// A sincronização (importação das notas) não desfaz o ajuste nem as horas.
	if _, err := ops.ImportarNotas(ctx, a.st, store.Actor{Nome: "OpenTech"}, c, []ops.Nota{{"autEmbarque": com.AutEmbarque, "documento": "DOCA",
		"situacao": "ENTREGUE/COLETADO", "situacaoTempoEntregaTratativa": "NO PRAZO", "previsaoInicio": "01/06/2026 06:00:00",
		"chegadaCliente": "01/06/2026 09:00:00", "saidaCliente": "04/06/2026 20:00:00"}}, "sincronizar_opentech", "t"); err != nil {
		t.Fatal(err)
	}
	if hs, v := valor(com); hs != "10,00" || v != "R$\u00a0625,00" {
		t.Errorf("a sincronização mexeu nas horas digitadas: %s %s", hs, v)
	}
	// O painel de datas (o balão do olho) e a planilha mostram o valor ajustado.
	plan := a.req(&adm, "POST", "/viagens/"+id(com)+"/diarias/planilha", "", hx).Body.String()
	pos := -1
	for _, k := range planilha.ColunasPainel {
		i := strings.Index(plan, "<th>"+domain.FieldByKey(k).Header+"</th>")
		if i < pos || i < 0 {
			t.Fatalf("planilha sem o cabeçalho %q do Exportar .xlsx, ou fora da ordem", domain.FieldByKey(k).Header)
		}
		pos = i
	}
	if strings.Count(plan, "<th>") != len(planilha.ColunasPainel) || strings.Count(plan, "<tr>") != 2 {
		t.Errorf("planilha: %d cabeçalho(s), %d linha(s)", strings.Count(plan, "<th>"), strings.Count(plan, "<tr>"))
	}
	for _, s := range []string{"<td>SINOP</td>", "<td>DOCA</td>", "<td>CLIENTE DOCA</td>", "<td>01/06/2026 08:00:00</td>", "<td>02/06/2026 08:00:00</td>", "<td>03/06/2026 20:00:00</td>",
		`<td class="plan-n">10,00</td>`, `<td class="plan-n plan-rs"><span class="rs">R$</span>625,00</td>`, `data-copiar-tabela="#diariasPlanilhaTabela"`} {
		if !strings.Contains(plan, s) {
			t.Errorf("planilha da linha sem %q", s)
		}
	}
	// A ATRASADA sai na planilha como na exportação: Sem diárias.
	if p := a.req(&adm, "POST", "/viagens/"+id(atras)+"/diarias/planilha", "", hx).Body.String(); !strings.Contains(p, "<td>Sem diárias</td>") {
		t.Error("planilha da ATRASADA sem o Sem diárias")
	}

	// As linhas geradas ficam verdes na lista (e só elas).
	if b := abrir(""); !strings.Contains(b, `class="dia-linha gerada" data-id="`+id(com)+`"`) || !strings.Contains(b, `class="dia-linha gerada" data-id="`+id(atras)+`"`) ||
		strings.Count(b, "dia-linha gerada") != 2 {
		i := strings.Index(b, `class="dia-linha`)
		t.Errorf("linhas geradas sem o verde na lista: %s", b[i:i+min(len(b)-i, 300)])
	}
	if rec := a.req(&adm, "POST", "/viagens/"+id(pouco)+"/diarias/planilha", "", hx); !strings.Contains(rec.Header().Get("HX-Trigger"), `"diaria-gerada":`+id(pouco)) {
		t.Error("o Gerar não avisa a lista")
	}

	// A auditoria tem cada ajuste.
	log, _, err := a.st.AuditLog(ctx, store.AuditFilter{})
	if err != nil {
		t.Fatal(err)
	}
	campos := map[string]string{}
	for _, e := range log {
		if e.ViagemID == com.ID && strings.HasPrefix(e.Campo, "diaria") {
			campos[e.Campo] = e.Depois
		}
	}
	if campos["diariaInicioDias"] == "" || campos["diariaValorHora"] == "" || campos["diariaHoras"] == "" {
		t.Errorf("auditoria dos ajustes: %v", campos)
	}

	// Valores recusados; a janela desatualizada (outra pessoa gravou) também.
	for _, f := range []url.Values{{"valorHora": {"abc"}}, {"valorHora": {"0"}}, {"inicioDias": {"-1"}}, {"horas": {"99999"}}, {"inicioDias": {"61"}}} {
		if code, _, tr := gravar(com, b3, f); code != http.StatusUnprocessableEntity || !strings.Contains(tr, `"toast"`) {
			t.Errorf("valor %v aceito: %d", f, code)
		}
	}
	if code, _, _ := gravar(com, b, url.Values{"inicioDias": {"3"}}); code == 200 {
		t.Error("janela desatualizada gravou por cima")
	}
	if hs, v := valor(com); hs != "10,00" || v != "R$\u00a0625,00" {
		t.Errorf("valor recusado mudou a linha: %s %s", hs, v)
	}

	// Quem só visualiza abre a janela (campos parados, sem Salvar) e não grava.
	vis := a.usuario("vis", "senha-de-teste-1", store.PerfilOperador)
	if err := a.st.UpdateUser(ctx, store.Actor{Nome: "t"}, vis.u.ID, "Vis", store.PerfilOperador, true, map[string]int{"painel": 1}); err != nil {
		t.Fatal(err)
	}
	bv := a.req(&vis, "GET", "/diarias?c=2026-06&sel="+id(com), "", hx).Body.String()
	if !strings.Contains(bv, `name="inicioDias"`) || strings.Count(bv, " disabled") < 3 || strings.Contains(bv, `type="submit"`) || !strings.Contains(bv, "/diarias/planilha") {
		t.Error("visualização: campos editáveis, com Salvar, ou sem o Gerar")
	}
	f := url.Values{"c": {"2026-06"}, "inicioDias": {"5"}}
	for _, m := range rxOrig.FindAllStringSubmatch(b3, -1) {
		f.Set("orig_"+m[1], m[2])
	}
	if rec := a.req(&vis, "POST", "/viagens/"+id(com)+"/diarias", f.Encode(), hx); rec.Code != http.StatusForbidden {
		t.Errorf("visualização gravou o ajuste: %d", rec.Code)
	}

	// Voltar ao padrão apaga os três ajustes.
	code, b4, _ := gravar(com, b3, url.Values{"padrao": {"1"}, "inicioDias": {"1"}, "valorHora": {"62,5"}, "horas": {"10"}})
	if code != 200 || !strings.Contains(b4, "Valor da diária <b>R$\u00a0400,00</b>") || strings.Contains(b4, ">ajustada<") {
		t.Errorf("voltar ao padrão: %d", code)
	}
	if hs, v := valor(com); hs != "12,00" || v != "R$\u00a0400,00" {
		t.Errorf("depois de voltar ao padrão: %s %s", hs, v)
	}

	// Linha fora da lista (a saída foi antes do início da diária): com o
	// início em 1 dia ela passa de 0,1 hora e entra na lista, em primeiro;
	// de volta ao padrão, sai de novo.
	be := abrir(id(cedo))
	// Sem diária, os campos de ajuste vêm logo abaixo do motivo; com diária,
	// acima do resumo (Chegada, Início, Saída...).
	if i, j := strings.Index(be, "A saída foi antes do início da diária."), strings.Index(be, `name="inicioDias"`); i < 0 || j < i ||
		strings.Count(be, `name="inicioDias"`) != 1 {
		t.Error("linha sem diária: os campos não estão abaixo do motivo")
	}
	if b := abrir(id(atras)); strings.Index(b, `name="inicioDias"`) < strings.Index(b, "ATRASADA não gera diária") {
		t.Error("linha ATRASADA: os campos não estão abaixo do motivo")
	}
	if b := abrir(id(com)); strings.Index(b, `name="inicioDias"`) > strings.Index(b, "Chegada <b>") || strings.Contains(b, "não gera diária") {
		t.Error("linha com diária: os campos não estão acima do resumo")
	}
	if o := ordem(be); len(o) != 2 || strings.Contains(strings.Join(o, " "), `data-id="`+id(cedo)+`"`) {
		t.Errorf("a linha sem diária já está na lista: %v", o)
	}
	code, be2, _ := gravar(cedo, be, url.Values{"inicioDias": {"1"}})
	if o := ordem(be2); code != 200 || len(o) != 3 || !strings.Contains(o[0], `class="dia-linha sel" data-id="`+id(cedo)+`"`) {
		t.Errorf("com o início em 1 dia, a linha não entrou na lista em primeiro: %d %v", code, o)
	}
	if hs, _ := valor(cedo); hs != "6,00" {
		t.Errorf("horas da linha com o início em 1 dia: %s", hs)
	}
	code, be3, _ := gravar(cedo, be2, url.Values{"padrao": {"1"}})
	if o := ordem(be3); code != 200 || len(o) != 2 || strings.Contains(strings.Join(o, " "), `data-id="`+id(cedo)+`"`) {
		t.Errorf("de volta ao padrão, a linha continuou na lista: %d %v", code, o)
	}

	// Mês inválido: aviso, sem janela.
	if rec := a.req(&adm, "GET", "/diarias?c=xx", "", hx); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("mês inválido: %d", rec.Code)
	}

	// O atalho e a planilha no navegador (conferidos lá; aqui, que o app.js
	// e o CSS mantêm as peças).
	js, err := fs.ReadFile(webassets.FS, "static/js/app.js")
	if err != nil {
		t.Fatal(err)
	}
	css, err := fs.ReadFile(webassets.FS, "static/css/app.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"e.code === 'KeyH'", "'/diarias?c=' + encodeURIComponent(api.comp())", "overlayByName('diariasOverlay')", "[data-copiar-tabela]", "[data-enter-click]", "'diaria-gerada'"} {
		if !strings.Contains(string(js), s) {
			t.Errorf("o app.js não tem %q", s)
		}
	}
	for _, s := range []string{".plan-tab", ".dia-linha.sel", ".dia-campos", ".dia-linha.gerada td", "background:#5b9bd5"} {
		if !strings.Contains(string(css), s) {
			t.Errorf("o CSS não tem %q", s)
		}
	}
}

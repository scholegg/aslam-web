package webui

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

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

// Notas da AE na carga (X e Y vêm do banco fiscal), janela de CTe do frete
// por nota só para quem o administrador habilitou, log do WMS e auditoria
// do Aslam, tempo real nas outras abas e as unidades habilitadas.
func TestNotasDaAEECTe(t *testing.T) {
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

	// Unidades habilitadas: as três que emitem notas.
	ativos, _ := wb.Ativos(ctx)
	if got := strings.Join(ativos[wms.ListaUnidades], "|"); got != "Matupá - MT|Nova Canaã do Norte - MT|Sinop - MT" {
		t.Errorf("unidades ativas: %s", got)
	}

	// Painel: AE7 com duas linhas (três notas); a carga do WMS aponta a AE7.
	if err := st.Write(ctx, store.Actor{Nome: "t"}, func(tx *store.Tx) error {
		if err := tx.EnsureComp(store.Comp{Ano: 2026, Mes: 10}); err != nil {
			return err
		}
		for i, doc := range []string{"500-501", "502"} {
			if err := tx.InsertTrip(&domain.Trip{Ano: 2026, Mes: 10, Ordem: int64(i + 1), AutEmbarque: "ae7", Documento: doc, Destinatario: []string{"CLIENTE A", "CLIENTE B"}[i]}, "teste"); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if rec := adm.post("/wms/cargas", url.Values{"unidade": {"Sinop - MT"}, "data_carregamento": {"20/10/2026"}, "numero_ae": {"AE7"}}); rec.Code != 200 {
		t.Fatalf("nova carga: %d %s", rec.Code, rec.Body.String())
	}
	cargas, _ := wb.EmAndamento(ctx, "")
	id := strconv.FormatInt(cargas[0].ID, 10)

	b := adm.do("GET", "/wms", nil, "", false).Body.String()
	if !strings.Contains(b, "500, 501 &#43;1") || !strings.Contains(b, `hx-get="/wms/cargas/`+id+`/cte"`) || !strings.Contains(b, "0/3") {
		t.Errorf("linha sem as notas da AE ou sem o botão de CTe")
	}
	if b := adm.do("GET", "/wms/cargas/"+id, nil, "", true).Body.String(); !strings.Contains(b, "Notas da AE AE7") || !strings.Contains(b, "Inserir CTe do frete") {
		t.Error("painel da carga sem as notas")
	}

	// Faturamento sem a liberação: vê as notas, mas não abre nem grava o CTe.
	if rec := adm.post("/wms/admin/usuarios", url.Values{"login": {"ana"}, "grupo": {wms.GrupoFaturamento}, "ativo": {"1"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("cadastro: %d", rec.Code)
	}
	nivelWMS(t, st, "ana", store.Edicao)
	if b := fat.do("GET", "/wms", nil, "", false).Body.String(); strings.Contains(b, "/cte\"") || !strings.Contains(b, "500, 501 &#43;1") {
		t.Error("sem liberação: não devia ter o botão de CTe (mas vê as notas)")
	}
	if rec := fat.do("GET", "/wms/cargas/"+id+"/cte", nil, "", true); rec.Code == 200 {
		t.Error("janela de CTe sem liberação")
	}
	ns, _ := st.NotasDasAEs(ctx, []string{"AE7"})
	notas := ns["AE7"]
	if len(notas) != 3 {
		t.Fatalf("notas da AE: %d", len(notas))
	}
	cte := func(c *cliente, valores map[int]string) int {
		v := url.Values{}
		for i, x := range valores {
			n := notas[i]
			v.Set("cte_"+strconv.FormatInt(n.ID, 10), x)
			v.Set("orig_"+strconv.FormatInt(n.ID, 10), n.CteFrete)
		}
		return c.post("/wms/cargas/"+id+"/cte", v).Code
	}
	if code := cte(fat, map[int]string{0: "111"}); code != http.StatusForbidden {
		t.Errorf("CTe sem liberação: %d", code)
	}
	if l, _ := wb.Log(ctx, banco.FiltroLog{CargaID: cargas[0].ID, Limite: 10}); len(l) == 0 || l[0].Resultado != banco.ResNegado {
		t.Errorf("tentativa negada fora do log: %+v", l)
	}

	// O administrador habilita: a janela abre e grava nota a nota.
	if rec := adm.post("/wms/admin/usuarios", url.Values{"login": {"ana"}, "grupo": {wms.GrupoFaturamento}, "ativo": {"1"}, "pode_cte": {"1"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("liberar CTe: %d", rec.Code)
	}
	rec := fat.do("GET", "/wms/cargas/"+id+"/cte", nil, "", true)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `name="cte_`+strconv.FormatInt(notas[2].ID, 10)+`"`) || !strings.Contains(rec.Body.String(), "Nota 502") {
		t.Fatalf("janela de CTe: %d", rec.Code)
	}
	if code := cte(fat, map[int]string{0: "111", 2: "333"}); code != 200 {
		t.Fatalf("gravar CTe: %d", code)
	}
	ns, _ = st.NotasDasAEs(ctx, []string{"AE7"})
	if g := ns["AE7"]; g[0].CteFrete != "111" || g[1].CteFrete != "" || g[2].CteFrete != "333" {
		t.Errorf("CTe por nota: %q %q %q", g[0].CteFrete, g[1].CteFrete, g[2].CteFrete)
	}
	if b := fat.do("GET", "/wms", nil, "", false).Body.String(); !strings.Contains(b, "2/3") {
		t.Error("contagem de CTe na linha")
	}
	// Valor inválido e conflito (a janela via um CTe que já mudou).
	if code := cte(fat, map[int]string{1: "12<script>"}); code == 200 {
		t.Error("CTe inválido aceito")
	}
	if code := cte(fat, map[int]string{0: "999"}); code == 200 { // orig vazio, mas já é 111
		t.Error("conflito de CTe não apontado")
	}
	audit, _, _ := st.AuditLog(ctx, store.AuditFilter{Texto: "wms_cte"})
	if len(audit) != 2 || audit[0].Campo != "cteFrete" || audit[0].UsuarioNome != "Nome ana" {
		t.Errorf("auditoria do Aslam: %+v", audit)
	}
	if l, _ := wb.Log(ctx, banco.FiltroLog{CargaID: cargas[0].ID, Limite: 10}); len(l) < 2 || !strings.Contains(l[0].Campo, "CTe do frete · nota") {
		t.Errorf("log do WMS: %+v", l)
	}

	// Tempo real: CTe gravado avisa as outras abas do WMS com a carga.
	ch := mod.hub.assinar("outra-aba")
	defer mod.hub.cancelar(ch)
	if err := st.Write(ctx, store.Actor{Nome: "x", ClientID: "aba-x"}, func(tx *store.Tx) error {
		n, _ := tx.NotaForUpdate(notas[1].ID)
		d := n
		d.CteFrete = "222"
		return tx.AlterarNota(n, d, "teste")
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case msg := <-ch:
		if !strings.Contains(string(msg), `"tipo":"notas"`) || !strings.Contains(string(msg), `"cargas":[`+id+`]`) {
			t.Errorf("evento: %s", msg)
		}
	case <-time.After(3 * time.Second):
		t.Error("sem evento de tempo real para a carga da AE")
	}
	// Cliente: os destinatários das linhas da AE, empilhados.
	if b := adm.do("GET", "/wms", nil, "", false).Body.String(); !strings.Contains(b, `<span class="wms-l1">CLIENTE A</span><span class="wms-l1">CLIENTE B</span>`) {
		t.Error("coluna Cliente sem os destinatários da AE")
	}

	// Todas as notas com CTe e a Saída registrada: a carga sai do WMS.
	rec = adm.post("/wms/cargas/"+id+"/apontar", url.Values{"campo": {"h_saida"}, "origem": {"linha"}})
	if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != "" || !strings.Contains(rec.Header().Get("HX-Trigger"), "deixa o painel") {
		t.Fatalf("saída com CTe completo: %d %q %s", rec.Code, rec.Body.String(), rec.Header().Get("HX-Trigger"))
	}
	if b := adm.do("GET", "/wms/tabela?u=*", nil, "", true).Body.String(); strings.Contains(b, `data-id="`+id+`"`) {
		t.Error("carga concluída continua na tela")
	}
	c, _ := wb.Carga(ctx, cargas[0].ID)
	if !c.Concluida() {
		t.Fatal("carga não ficou concluída")
	}
	// Concluída: no WMS ninguém edita (nem o ADMIN), e a janela de CTe não abre.
	if rec := adm.post("/wms/cargas/"+id+"/campo", url.Values{"campo": {"romaneio"}, "valor": {"RM-1"}, "orig": {""}}); rec.Code == 200 {
		t.Error("carga concluída editada no WMS")
	}
	if rec := fat.do("GET", "/wms/cargas/"+id+"/cte", nil, "", true); rec.Code == 200 {
		t.Error("janela de CTe de carga concluída")
	}
	achou := false
	l, _ := wb.Log(ctx, banco.FiltroLog{CargaID: c.ID, Limite: 10})
	for _, x := range l {
		achou = achou || strings.Contains(x.Novo, "concluída")
	}
	if !achou || l[0].Resultado != banco.ResNegado {
		t.Errorf("log da conclusão e da edição negada: %+v", l)
	}

	// Outra carga: Saída antes do CTe; ela espera na tela (card 12) e sai
	// sozinha quando o último CTe é gravado (pelo evento do banco fiscal).
	if err := st.Write(ctx, store.Actor{Nome: "t"}, func(tx *store.Tx) error {
		return tx.InsertTrip(&domain.Trip{Ano: 2026, Mes: 10, Ordem: 9, AutEmbarque: "AE8", Documento: "800", Destinatario: "CLIENTE C"}, "teste")
	}); err != nil {
		t.Fatal(err)
	}
	if rec := adm.post("/wms/cargas", url.Values{"unidade": {"Sinop - MT"}, "data_carregamento": {"20/10/2026"}, "numero_ae": {"AE8"}}); rec.Code != 200 {
		t.Fatalf("segunda carga: %d", rec.Code)
	}
	todas, _ := wb.EmAndamento(ctx, "")
	id2 := strconv.FormatInt(todas[len(todas)-1].ID, 10)
	if rec := adm.post("/wms/cargas/"+id2+"/apontar", url.Values{"campo": {"h_saida"}, "origem": {"linha"}}); !strings.Contains(rec.Body.String(), `data-id="`+id2+`"`) {
		t.Fatalf("saída sem CTe tirou a carga da tela")
	}
	if b := adm.do("GET", "/wms", nil, "", false).Body.String(); !strings.Contains(b, "Saiu da unidade") {
		t.Error("card 12 com a carga que espera o CTe")
	}
	n8, _ := st.NotasDasAEs(ctx, []string{"AE8"})
	if _, err := aslamops.GravarCTesFrete(ctx, st, store.Actor{Nome: "x"}, []string{"AE8"}, map[int64]string{n8["AE8"][0].ID: "888"}, "teste"); err != nil {
		t.Fatal(err)
	}
	id2n, _ := strconv.ParseInt(id2, 10, 64)
	for i := 0; i < 50; i++ {
		if c2, _ := wb.Carga(ctx, id2n); c2.Concluida() {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if c2, _ := wb.Carga(ctx, id2n); !c2.Concluida() {
		t.Error("carga com Saída não saiu depois do último CTe")
	}
}

// Dados completos mostra os horários do WMS pela AE (sem copiar para o
// painel) e o administrador corrige ali, inclusive em carga concluída.
func TestHorariosDoWMSEmDadosCompletos(t *testing.T) {
	ctx := context.Background()
	velho := domain.Now
	domain.Now = func() time.Time { return time.Date(2026, 10, 20, 12, 0, 0, 0, domain.Loc) }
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
	srv.AdicionarModulo(Novo(ops.Novo(wb), st, wmsassets.FS, dir))
	h := srv.Handler()
	u, _ := st.CreateUser(ctx, store.Actor{Nome: "t"}, "admin", "Admin", "senha-de-teste-1", store.PerfilAdmin, false)
	tok, _ := st.CreateSession(ctx, u, time.Hour, "", "")
	sess, _ := st.SessionByToken(ctx, tok)
	adm := &cliente{t: t, h: h, tok: tok, csrf: sess.CSRF}

	var vid int64
	if err := st.Write(ctx, store.Actor{Nome: "t"}, func(tx *store.Tx) error {
		if err := tx.EnsureComp(store.Comp{Ano: 2026, Mes: 10}); err != nil {
			return err
		}
		for i, ae := range []string{"AE9", "AE9", "AE-SEM-CARGA"} {
			tr := &domain.Trip{Ano: 2026, Mes: 10, Ordem: int64(i + 1), AutEmbarque: ae, Documento: strconv.Itoa(900 + i)}
			if err := tx.InsertTrip(tr, "teste"); err != nil {
				return err
			}
			if i == 0 {
				vid = tr.ID
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if rec := adm.post("/wms/cargas", url.Values{"unidade": {"Sinop - MT"}, "data_carregamento": {"20/10/2026"}, "numero_ae": {"ae9"}}); rec.Code != 200 {
		t.Fatalf("carga: %d", rec.Code)
	}
	cs, _ := wb.EmAndamento(ctx, "")
	cid := strconv.FormatInt(cs[0].ID, 10)
	adm.post("/wms/cargas/"+cid+"/apontar", url.Values{"campo": {"h_chegada"}, "origem": {"linha"}})

	b := adm.do("GET", "/admin/dados?c=2026-10", nil, "", false).Body.String()
	iPed, iCheg, iNfe, iSai, iPrev := strings.Index(b, `data-key="dataPedido"`), strings.Index(b, `data-key="wms_h_chegada"`),
		strings.Index(b, `data-key="dataHoraNfe"`), strings.Index(b, `data-key="wms_h_saida"`), strings.Index(b, `data-key="previsaoInicio"`)
	if iPed < 0 || !(iPed < iCheg && iCheg < iNfe && iNfe < iSai && iSai < iPrev) {
		t.Errorf("ordem das colunas do WMS: pedido %d chegada %d nfe %d saída %d previsão %d", iPed, iCheg, iNfe, iSai, iPrev)
	}
	if strings.Contains(b, `data-key="wms_h_inicio_embarque"`) || strings.Count(b, "20/10/2026 12:00:00") != 2 {
		t.Errorf("chegada do WMS nas duas linhas da AE9 (e sem os carimbos escondidos): %d", strings.Count(b, "20/10/2026 12:00:00"))
	}
	if !strings.Contains(b, "Nenhuma carga no WMS com a AE AE-SEM-CARGA") {
		t.Error("célula travada para AE sem carga no WMS")
	}
	var nada float64
	if err := st.Write(ctx, store.Actor{Nome: "t"}, func(tx *store.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM pragma_table_info('viagens') WHERE name LIKE 'h_%'").Scan(&nada)
	}); err != nil || nada != 0 {
		t.Errorf("horários do WMS copiados para o painel: %v %v", nada, err)
	}

	gravar := func(campo, valor, orig string) (int, string) {
		body := `{"comp":"2026-10","edicoes":[{"id":` + strconv.FormatInt(vid, 10) + `,"campo":"` + campo + `","valor":"` + valor + `","orig":"` + orig + `"}]}`
		rec := adm.do("POST", "/admin/dados/gravar", strings.NewReader(body), "application/json", false)
		return rec.Code, rec.Body.String()
	}
	if code, body := gravar("wms_h_peso_entrada", "20/10/2026 11:30", ""); code != 200 || !strings.Contains(body, "horário(s) do WMS") {
		t.Fatalf("corrigir pelo Dados completos: %d %s", code, body)
	}
	c, _ := wb.Carga(ctx, cs[0].ID)
	if c.V["h_peso_entrada"] != "2026-10-20T11:30:00" || c.AlteradoPor != "admin" {
		t.Errorf("carga no WMS: %+v", c.V)
	}
	if code, body := gravar("wms_h_peso_entrada", "20/10/2026 11:40", ""); code != http.StatusUnprocessableEntity || !strings.Contains(body, `"campo":"wms_h_peso_entrada"`) {
		t.Errorf("conflito: %d %s", code, body)
	}
	if code, _ := gravar("wms_h_chegada", "21/10/2026 23:00", "20/10/2026 12:00:00"); code != http.StatusUnprocessableEntity {
		t.Error("horário no futuro aceito")
	}
	// Carga concluída (fora do WMS) continua corrigível aqui.
	if err := wb.Escrever(ctx, banco.Autor{Login: "t"}, func(tx *banco.Tx) error {
		d := c.Clone()
		d.V["h_saida"] = "2026-10-20T11:50:00"
		if err := tx.AtualizarCarga(c, d); err != nil {
			return err
		}
		_, err := tx.ConcluirCarga(c.ID, "teste")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if code, body := gravar("wms_h_saida", "20/10/2026 11:55", "20/10/2026 11:50:00"); code != 200 {
		t.Errorf("corrigir carga concluída: %d %s", code, body)
	}
	audit, _, _ := st.AuditLog(ctx, store.AuditFilter{Texto: "editar_wms"})
	l, _ := wb.Log(ctx, banco.FiltroLog{CargaID: c.ID, Limite: 5})
	if len(audit) != 2 || len(l) == 0 || l[0].Detalhe != "correção do administrador em Dados completos" {
		t.Errorf("auditoria %d / log do WMS %+v", len(audit), l)
	}
}

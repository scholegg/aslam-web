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
	"aslam/internal/store"
	"aslam/internal/web"
	"aslam/internal/wms/banco"
	"aslam/internal/wms/ops"
	webassets "aslam/web"
	wmsassets "aslam/web/wms"
)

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
	novaCargaComAE(t, adm, url.Values{"unidade": {"Sinop - MT"}, "data_carregamento": {"20/10/2026"}}, "ae9")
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

package webui

import (
	"bytes"
	"context"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aslam/internal/domain"
	"aslam/internal/store"
	"aslam/internal/web"
	"aslam/internal/wms"
	"aslam/internal/wms/banco"
	"aslam/internal/wms/ops"
	webassets "aslam/web"
	wmsassets "aslam/web/wms"
)

// Tentativas negadas: o log guarda só o começo do valor e no máximo
// algumas dezenas por minuto e usuário (antes, 8 POSTs de 15 MB levavam o
// wms.db a 137 MB). Multipart só na importação; caractere invisível não entra.
func TestWMSAbusos(t *testing.T) {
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
	port := entrar("joao", store.PerfilOperador)
	if rec := adm.post("/wms/admin/usuarios", url.Values{"login": {"joao"}, "grupo": {wms.GrupoPortaria}, "unidade": {"Sinop - MT"}, "ativo": {"1"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("cadastro: %d", rec.Code)
	}
	nivelWMS(t, st, "joao", store.Edicao)
	if rec := adm.post("/wms/cargas", url.Values{"mercado": {"MI"}, "tipo_carregamento": {"Carne com osso"}, "unidade": {"Sinop - MT"}, "data_carregamento": {"20/10/2026"}}); rec.Code != 200 {
		t.Fatalf("nova carga: %d", rec.Code)
	}

	// Portaria não escreve romaneio: cada tentativa é negada; o valor enorme
	// é recusado pelo teto do formulário ou cortado no log.
	grande := strings.Repeat("A", 100_000)
	for i := 0; i < 50; i++ {
		port.post("/wms/cargas/1/campo", url.Values{"campo": {"romaneio"}, "valor": {grande}, "orig": {""}})
	}
	linhas, err := wb.Log(ctx, banco.FiltroLog{Resultado: banco.ResNegado, Limite: 500})
	if err != nil {
		t.Fatal(err)
	}
	if len(linhas) == 0 || len(linhas) > 30 {
		t.Errorf("negados gravados: %d (quer entre 1 e 30)", len(linhas))
	}
	for _, l := range linhas {
		if len(l.Novo) > 1000 || len(l.Anterior) > 1000 || len(l.Detalhe) > 1000 {
			t.Fatalf("valor inteiro no log: %d bytes", len(l.Novo))
		}
	}

	// Multipart fora da importação: recusado antes de ler o corpo.
	var mb bytes.Buffer
	mw := multipart.NewWriter(&mb)
	mw.WriteField("campo", "romaneio")
	mw.WriteField("valor", "X")
	mw.Close()
	if rec := port.do("POST", "/wms/cargas/1/campo", &mb, mw.FormDataContentType(), true); rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("multipart no campo: %d", rec.Code)
	}

	// Caractere invisível (U+200B) num texto: recusado.
	if rec := adm.post("/wms/cargas/1/campo", url.Values{"campo": {"romaneio"}, "valor": {"\u200b"}, "orig": {""}}); rec.Code == 200 && !strings.Contains(rec.Header().Get("HX-Trigger"), "inválido") {
		c, _ := wb.Carga(ctx, 1)
		if c.V["romaneio"] != "" {
			t.Errorf("romaneio invisível gravado: %q", c.V["romaneio"])
		}
	}

	// Tela de acessos do Aslam: a última ação de cada usuário no WMS. Só
	// tentativas negadas (a Portaria) não contam como atualização.
	at, err := mod.UltimasAtividades(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if a, ok := at["admin"]; !ok || a.Tela != "WMS" || !strings.Contains(a.Descricao, "carga 1") {
		t.Errorf("última ação do admin no WMS: %+v", at["admin"])
	}
	if a, ok := at["joao"]; ok {
		t.Errorf("negados contaram como atualização: %+v", a)
	}

	// Aviso das páginas de administração não vem da URL.
	if b := adm.do("GET", "/wms/admin/usuarios?erro="+url.QueryEscape("Reenvie a senha em https://evil.example"), nil, "", false).Body.String(); strings.Contains(b, "evil.example") {
		t.Error("aviso da URL exibido na administração do WMS")
	}
}

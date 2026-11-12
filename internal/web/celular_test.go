package web

import (
	"io/fs"
	"strings"
	"testing"

	"aslam/internal/store"
	webassets "aslam/web"
)

// No celular, as telas de topo fixo (cabeçalho e cards parados, os dados numa
// área própria) rolam inteiras: o invólucro leva .rola-topo e o bloco de dados
// .rola-livre (painel) ou .rola-dados (grades), e o CSS só age até 760 px.
func TestTelasRolamNoCelular(t *testing.T) {
	a := novoAmbiente(t, Config{})
	a.importarViagem()
	adm := a.usuario("admin", "senha-de-teste-1", store.PerfilAdmin)
	casos := map[string][]string{
		"/?c=2026-06":              {`id="screen" class="rola-topo `, `class="rola-livre glass `},
		"/admin/dados?c=2026-06":   {`class="rola-topo absolute inset-0 `, `id="dados" class="rola-dados `},
		"/admin/fiscais?c=2026-06": {`class="rola-topo absolute inset-0 `, `id="dados" class="rola-dados `},
	}
	for rota, marcas := range casos {
		rec := a.req(&adm, "GET", rota, "", nil)
		if rec.Code != 200 {
			t.Fatalf("GET %s: %d", rota, rec.Code)
		}
		for _, m := range marcas {
			if !strings.Contains(rec.Body.String(), m) {
				t.Errorf("GET %s: sem %q", rota, m)
			}
		}
	}
	css, err := fs.ReadFile(webassets.FS, "static/css/app.css")
	if err != nil {
		t.Fatal(err)
	}
	c := string(css)
	i := strings.Index(c, ".rola-topo{")
	if i < 0 {
		t.Fatal("o CSS gerado não tem .rola-topo (rode make css)")
	}
	// As regras ficam dentro do bloco de até 760 px: no computador nada muda.
	if j := strings.LastIndex(c[:i], "@media"); j < 0 || !strings.Contains(c[j:i], "760px") {
		t.Errorf("as regras de .rola-topo não estão no bloco do celular: %q", c[max(0, i-60):i])
	}
	for _, r := range []string{".rola-topo>.rola-livre", ".rola-topo>.rola-dados", ".dsh .head{position:static"} {
		if !strings.Contains(c[i:], r) {
			t.Errorf("o CSS do celular não tem %q", r)
		}
	}
	// O cabeçalho da Administração: as seções numa faixa que rola de lado.
	if b := a.req(&adm, "GET", "/admin/usuarios", "", nil).Body.String(); !strings.Contains(b, `class="adm-top glass `) || !strings.Contains(b, `class="adm-nav `) ||
		!strings.Contains(b, `aria-label="Importar planilha"`) || !strings.Contains(b, `<span class="adm-so-largo">`) {
		t.Error("cabeçalho da Administração sem a marcação do celular")
	}
	for _, r := range []string{".adm-top .adm-nav{", "flex-wrap:nowrap", ".adm-top .adm-so-largo{display:none"} {
		if !strings.Contains(c[i:], r) {
			t.Errorf("o CSS do celular não tem %q", r)
		}
	}
	js, err := fs.ReadFile(webassets.FS, "static/js/app.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(js), "el.closest('.rola-dados')") {
		t.Error("o app.js não tem a subida do topo ao rolar a grade")
	}
	// O painel do sino (e todo menu) desliza para caber inteiro na tela.
	if !strings.Contains(string(js), "if (!p.hidden) encaixarMenu(p);") || !strings.Contains(string(js), "dx = (largura - r.width) / 2 - r.left;") || !strings.Contains(c, ".notif-menu{width:340px;max-width:calc(100vw - 16px)") {
		t.Error("o menu do sino não se encaixa na tela do celular")
	}
}

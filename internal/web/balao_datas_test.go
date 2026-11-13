package web

import (
	"io/fs"
	"strings"
	"testing"

	webassets "aslam/web"
)

// O balão das datas (botão do olho) e o das observações só aparecem com
// interação: o ponteiro sobre o botão ou o foco que chegou pelo Tab. O foco
// devolvido ao botão quando a janela dele fecha não reabre o balão, e ele
// some quando o ponteiro ou o foco saem (conferido no navegador; aqui, que
// o app.js mantém as regras).
func TestBalaoDasDatasSoComInteracao(t *testing.T) {
	b, err := fs.ReadFile(webassets.FS, "static/js/app.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(b)
	for _, r := range []string{
		"if (b && tabRecente) showTip(b, true);",                               // foco: só o que veio do Tab
		"if (tipPorFoco && e.target === tipAnchor) hideTip();",                 // o foco saiu do botão
		"if (b) { hideTip(); tipBloqueado = b; }",                              // clique: fecha e não reabre
		"!(tipAnchor.isConnected && tipAnchor.contains(e.target))) hideTip();", // o ponteiro já não está no botão
		"window.addEventListener('blur', hideTip);",
		"document.addEventListener('visibilitychange', hideTip);",
	} {
		if !strings.Contains(js, r) {
			t.Errorf("o app.js não tem %q", r)
		}
	}
	if strings.Contains(js, "if (b) showTip(b); else hideTip();") {
		t.Error("o foco devolvido ao botão voltou a abrir o balão")
	}
}

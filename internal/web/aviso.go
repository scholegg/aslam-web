package web

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
)

// Aviso de uma página para a seguinte (POST → redirecionamento → GET). Vai
// num cookie de vida curta, não na URL: com ?ok= na URL, qualquer um montava
// um link que exibia um texto falso ("sessão expirada, entre em ...") como
// aviso do próprio sistema.

type aviso struct {
	Ok   string `json:"ok,omitempty"`
	Erro string `json:"erro,omitempty"`
}

const maxAviso = 1000 // bytes por mensagem: o cookie inteiro fica abaixo de 4 KB

func (s *Server) cookieAviso() string {
	if s.cfg.CookieSecure {
		return "__Host-aslam_aviso"
	}
	return "aslam_aviso"
}

// avisar guarda a mensagem para a próxima página.
func (s *Server) avisar(w http.ResponseWriter, ok, erro string) {
	if ok == "" && erro == "" {
		return
	}
	b, _ := json.Marshal(aviso{Ok: truncar(ok, maxAviso), Erro: truncar(erro, maxAviso)})
	http.SetCookie(w, &http.Cookie{Name: s.cookieAviso(), Value: base64.RawURLEncoding.EncodeToString(b), Path: "/",
		MaxAge: 120, HttpOnly: true, Secure: s.cfg.CookieSecure, SameSite: http.SameSiteStrictMode})
}

// lerAviso devolve a mensagem guardada (uma vez só: o cookie é apagado).
func (s *Server) lerAviso(w http.ResponseWriter, r *http.Request) aviso {
	c, err := r.Cookie(s.cookieAviso())
	if err != nil {
		return aviso{}
	}
	http.SetCookie(w, &http.Cookie{Name: s.cookieAviso(), Value: "", Path: "/", MaxAge: -1, HttpOnly: true,
		Secure: s.cfg.CookieSecure, SameSite: http.SameSiteStrictMode})
	var a aviso
	b, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil || json.Unmarshal(b, &a) != nil {
		return aviso{}
	}
	return a
}

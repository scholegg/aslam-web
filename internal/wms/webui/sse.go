package webui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"aslam/internal/web"
	"aslam/internal/wms/banco"
)

// hub: tempo real só do WMS (/wms/eventos). Fica separado do /eventos do
// Aslam, para uma carga apontada não recarregar o painel de viagens.
//
// Cada conexão guarda o ID da sua aba: o evento só diz "foi você" (propria),
// sem espalhar o ID da aba de quem alterou.
type hub struct {
	mu   sync.Mutex
	subs map[chan []byte]string // canal → ID da aba
}

func novoHub() *hub { return &hub{subs: map[chan []byte]string{}} }

type eventoJSON struct {
	Tipo    string  `json:"tipo"`
	Cargas  []int64 `json:"cargas"`
	Por     string  `json:"por"`
	Em      string  `json:"em"`
	Propria bool    `json:"propria,omitempty"`
}

func (h *hub) publicar(ev banco.Evento) {
	e := eventoJSON{Tipo: ev.Tipo, Cargas: ev.Cargas, Por: ev.Por, Em: ev.Em.Format("15:04")}
	b, _ := json.Marshal(e)
	e.Propria = true
	propria, _ := json.Marshal(e)
	h.mu.Lock()
	for ch, aba := range h.subs {
		msg := b
		if aba != "" && aba == ev.Origem {
			msg = propria
		}
		select {
		case ch <- msg:
		default: // cliente lento: ele se sincroniza no próximo
		}
	}
	h.mu.Unlock()
}

func (h *hub) assinar(aba string) chan []byte {
	ch := make(chan []byte, 16)
	h.mu.Lock()
	h.subs[ch] = aba
	h.mu.Unlock()
	return ch
}

func (h *hub) cancelar(ch chan []byte) {
	h.mu.Lock()
	if _, ok := h.subs[ch]; ok {
		delete(h.subs, ch)
		close(ch)
	}
	h.mu.Unlock()
}

func (h *hub) fecharTodos() {
	h.mu.Lock()
	for ch := range h.subs {
		delete(h.subs, ch)
		close(ch)
	}
	h.mu.Unlock()
}

func (m *Modulo) eventos(q *req) {
	fl, ok := q.w.(http.Flusher)
	if !ok {
		http.Error(q.w, "streaming indisponível", http.StatusInternalServerError)
		return
	}
	liberar, ok := m.host.ReservarTempoReal(q.r, "wms")
	if !ok {
		http.Error(q.w, "Conexões de tempo real demais abertas.", http.StatusTooManyRequests)
		return
	}
	defer liberar()
	hd := q.w.Header()
	hd.Set("Content-Type", "text/event-stream")
	hd.Set("Cache-Control", "no-store")
	hd.Set("X-Accel-Buffering", "no")
	q.w.WriteHeader(http.StatusOK)
	fmt.Fprint(q.w, "retry: 3000\n\n")
	fl.Flush()

	ch := m.hub.assinar(web.AbaValida(q.r.URL.Query().Get("aba")))
	defer m.hub.cancelar(ch)
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-q.r.Context().Done():
			return
		case b, ok := <-ch:
			if !ok {
				return
			}
			fmt.Fprintf(q.w, "event: wms\ndata: %s\n\n", b)
			fl.Flush()
		case <-ping.C:
			// Sessão encerrada ou acesso ao WMS retirado: a conexão aberta
			// para de receber os apontamentos.
			if p, err := m.perfil(q.r.Context(), m.host.UsuarioAtual(q.r)); err != nil || p == nil {
				return
			}
			fmt.Fprint(q.w, ": ping\n\n")
			fl.Flush()
		}
	}
}

package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"aslam/internal/store"
)

// Hub distribui os eventos de alteração para as abas abertas (SSE). Cada
// conexão guarda o ID da sua aba: o evento diz só "foi você" (propria), sem
// mandar a todos o ID da aba de quem alterou. Com esse ID, qualquer usuário
// faria a tela de outro ignorar uma alteração.
type Hub struct {
	mu   sync.Mutex
	subs map[chan []byte]string // canal → ID da aba
}

func NewHub() *Hub { return &Hub{subs: map[chan []byte]string{}} }

type sseEvent struct {
	Kind    string   `json:"kind"`
	Comps   []string `json:"comps"`
	IDs     []int64  `json:"ids"`
	By      string   `json:"by"`
	At      string   `json:"at"`
	Propria bool     `json:"propria,omitempty"`
}

// Publish recebe o evento do store (após o commit).
func (h *Hub) Publish(ev store.ChangeEvent) {
	comps := make([]string, 0, len(ev.Comps))
	for _, c := range ev.Comps {
		comps = append(comps, c.String())
	}
	ids := ev.TripIDs
	if len(ids) > 500 {
		ids = nil // importação grande: o cliente recarrega tudo
	}
	e := sseEvent{Kind: ev.Kind, Comps: comps, IDs: ids, By: ev.By, At: ev.At.Format("15:04")}
	b, _ := json.Marshal(e)
	e.Propria = true
	propria, _ := json.Marshal(e)
	h.mu.Lock()
	for ch, aba := range h.subs {
		msg := b
		if aba != "" && aba == ev.Origin {
			msg = propria
		}
		select {
		case ch <- msg:
		default: // cliente lento: descarta, ele se sincroniza no próximo
		}
	}
	h.mu.Unlock()
}

func (h *Hub) subscribe(aba string) chan []byte {
	ch := make(chan []byte, 16)
	h.mu.Lock()
	h.subs[ch] = aba
	h.mu.Unlock()
	return ch
}

func (h *Hub) unsubscribe(ch chan []byte) {
	h.mu.Lock()
	if _, ok := h.subs[ch]; ok {
		delete(h.subs, ch)
		close(ch)
	}
	h.mu.Unlock()
}

// CloseAll encerra as conexões (desligamento do servidor).
func (h *Hub) CloseAll() {
	h.mu.Lock()
	for ch := range h.subs {
		delete(h.subs, ch)
		close(ch)
	}
	h.mu.Unlock()
}

// Teto de conexões de tempo real: cada aba aberta segura uma requisição, e
// o Fly recusa novas acima de 1.100 (fly.toml). O total cobre o WMS com
// muitos usuários e várias abas; o teto por usuário impede que uma sessão
// sozinha ocupe todas e trave o site para os demais.
const (
	maxSSEPorUsuario = 20
	maxSSETotal      = 1000
)

// contSSE conta as conexões abertas e, por usuário, as telas de onde elas
// vêm: é a presença ("online agora") da tela de acessos da administração.
type contSSE struct {
	mu    sync.Mutex
	total int
	por   map[int64]int
	telas map[int64]map[string]int // usuário → tela → abas abertas
}

// reservarSSE ocupa uma vaga para o usuário, aberta na tela informada;
// liberar devolve a vaga.
func (s *Server) reservarSSE(uid int64, tela string) (liberar func(), ok bool) {
	c := &s.sse
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.por == nil {
		c.por, c.telas = map[int64]int{}, map[int64]map[string]int{}
	}
	if c.total >= maxSSETotal || c.por[uid] >= maxSSEPorUsuario {
		return nil, false
	}
	c.total++
	c.por[uid]++
	if c.telas[uid] == nil {
		c.telas[uid] = map[string]int{}
	}
	c.telas[uid][tela]++
	return func() {
		c.mu.Lock()
		c.total--
		if c.por[uid]--; c.por[uid] <= 0 {
			delete(c.por, uid)
		}
		if c.telas[uid][tela]--; c.telas[uid][tela] <= 0 {
			delete(c.telas[uid], tela)
		}
		if len(c.telas[uid]) == 0 {
			delete(c.telas, uid)
		}
		c.mu.Unlock()
	}, true
}

// online: cópia das telas abertas agora, por usuário.
func (s *Server) online() map[int64]map[string]int {
	c := &s.sse
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[int64]map[string]int, len(c.telas))
	for uid, ts := range c.telas {
		cp := make(map[string]int, len(ts))
		for t, n := range ts {
			cp[t] = n
		}
		out[uid] = cp
	}
	return out
}

// intervaloPing: comentário de keep-alive do SSE; a cada um, a sessão é
// conferida de novo.
var intervaloPing = 25 * time.Second

// usuarioAtual relê a sessão da requisição no banco (conexões longas, como
// a do tempo real): nil quando ela já não vale.
func (s *Server) usuarioAtual(r *http.Request) *store.User {
	tok, _ := r.Context().Value(keyToken).(string)
	sess, err := s.st.SessionByToken(r.Context(), tok)
	if err != nil {
		return nil
	}
	return sess.User
}

func (s *Server) handleEventos(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming indisponível", http.StatusInternalServerError)
		return
	}
	liberar, ok := s.reservarSSE(userOf(r).ID, telaValida(r.URL.Query().Get("tela")))
	if !ok {
		http.Error(w, "Conexões de tempo real demais abertas.", http.StatusTooManyRequests)
		return
	}
	defer liberar()
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, "retry: 3000\n\n")
	fl.Flush()

	ch := s.hub.subscribe(AbaValida(r.URL.Query().Get("aba")))
	defer s.hub.unsubscribe(ch)
	ping := time.NewTicker(intervaloPing)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case b, ok := <-ch:
			if !ok {
				return
			}
			fmt.Fprintf(w, "event: mudanca\ndata: %s\n\n", b)
			fl.Flush()
		case <-ping.C:
			// Sessão encerrada (sair, senha trocada, usuário desativado ou
			// vencida): a conexão aberta também para de receber eventos.
			if s.usuarioAtual(r) == nil {
				return
			}
			fmt.Fprint(w, ": ping\n\n")
			fl.Flush()
		}
	}
}

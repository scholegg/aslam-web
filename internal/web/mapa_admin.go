package web

import (
	"net/http"
	"sort"
	"strconv"
	"strings"

	"aslam/internal/store"
)

// ─────────────────────────────────────────────────────────────
//  ADMINISTRAÇÃO DO MAPA DE ENTREGAS (/mapa/admin): só os administradores
//  do sistema (acesso total a Usuários) marcam o que cada usuário vê no
//  mapa (store.ItensMapa: busca, MI e ME, km percorrido e Relatório de Km). Só aparecem os usuários ativos
//  com acesso ao mapa na grade de Administração → Usuários; item não
//  marcado, o usuário não vê.
// ─────────────────────────────────────────────────────────────

type mapaAdminItem struct {
	Key, Nome string
	On        bool
}

type mapaAdminLinha struct {
	ID          int64
	Nome, Login string
	Nivel       string // nível no mapa ("Visualização", "Acesso total")
	Itens       []mapaAdminItem
}

type mapaAdminView struct {
	Itens  []store.Tela
	Linhas []mapaAdminLinha
	Ok     string
	Erro   string
}

// usuariosDoMapa: os usuários ativos com acesso ao mapa, por nome.
func (s *Server) usuariosDoMapa(r *http.Request) ([]*store.User, error) {
	us, err := s.st.Users(r.Context())
	if err != nil {
		return nil, err
	}
	var out []*store.User
	for _, u := range us {
		if u.Ativo && u.Pode("mapa", store.Visualizacao) {
			out = append(out, u)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i].Nome) < strings.ToLower(out[j].Nome) })
	return out, nil
}

func (s *Server) handleMapaAdmin(w http.ResponseWriter, r *http.Request) {
	us, err := s.usuariosDoMapa(r)
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	av := s.lerAviso(w, r)
	v := mapaAdminView{Itens: store.ItensMapa(), Ok: av.Ok, Erro: av.Erro}
	for _, u := range us {
		l := mapaAdminLinha{ID: u.ID, Nome: u.Nome, Login: u.Login, Nivel: store.NomeNivel(u.Nivel("mapa"))}
		for _, it := range v.Itens {
			l.Itens = append(l.Itens, mapaAdminItem{Key: it.Key, Nome: it.Nome, On: u.Pode(it.Key, store.Visualizacao)})
		}
		v.Linhas = append(v.Linhas, l)
	}
	s.page(w, r, "mapa_admin", "Administração do Mapa de Entregas", v)
}

// handleMapaAdminSalvar grava a matriz: cada linha (u) com os itens
// marcados (i_<id>). Só usuários ativos com acesso ao mapa.
func (s *Server) handleMapaAdminSalvar(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, err, http.StatusBadRequest)
		return
	}
	us, err := s.usuariosDoMapa(r)
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	doMapa := map[int64]bool{}
	for _, u := range us {
		doMapa[u.ID] = true
	}
	itens := map[string]bool{}
	for _, it := range store.ItensMapa() {
		itens[it.Key] = true
	}
	for _, raw := range r.PostForm["u"] {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || !doMapa[id] {
			continue
		}
		marcados := map[string]bool{}
		for _, k := range r.PostForm["i_"+raw] {
			if itens[k] {
				marcados[k] = true
			}
		}
		if err := s.st.DefinirItensMapa(r.Context(), actorOf(r), id, marcados); err != nil {
			s.avisar(w, "", s.textoErro(r, err))
			http.Redirect(w, r, "/mapa/admin", http.StatusSeeOther)
			return
		}
	}
	s.avisar(w, "O que cada usuário vê no mapa foi gravado.", "")
	http.Redirect(w, r, "/mapa/admin", http.StatusSeeOther)
}

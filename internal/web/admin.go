package web

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"aslam/internal/domain"
	"aslam/internal/planilha"
	"aslam/internal/store"
)

// ── Usuários ──────────────────────────────────────────────

type usuariosView struct {
	Users   []*store.User
	Telas   []store.Tela
	Modelos []modeloView
	Grupos  []string
	Gerir   bool  // acesso total a Usuários (sem ele, a tela é só consulta)
	Eu      int64 // o próprio usuário (não se exclui)
	Abrir   int64 // o usuário que volta aberto (o que acabou de ser alterado)
	Erro    string
	Ok      string
}

// modeloView: um modelo (perfil antigo) e a grade que ele preenche.
type modeloView struct {
	Key, Nome, Grade string
}

func (s *Server) renderUsuarios(w http.ResponseWriter, r *http.Request, erro, ok string) {
	users, err := s.st.Users(r.Context())
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	u := userOf(r)
	v := usuariosView{Users: users, Telas: store.Telas, Grupos: store.GruposTelas, Gerir: u.Pode("admin_usuarios", store.AcessoTotal),
		Eu: u.ID, Erro: erro, Ok: ok}
	// Depois de gravar (?u=) ou de um erro no formulário dele, o usuário
	// volta aberto.
	if id, err := pathID(r); err == nil {
		v.Abrir = id
	} else if id, err := strconv.ParseInt(r.URL.Query().Get("u"), 10, 64); err == nil {
		v.Abrir = id
	}
	for _, k := range store.ModelosOrdem {
		v.Modelos = append(v.Modelos, modeloView{Key: k, Nome: store.NomeModelo(k), Grade: store.FormatAcessos(store.Modelos[k])})
	}
	s.pageStatus(w, r, statusDoErro(erro), "admin_usuarios", "Usuários", v)
}

func (s *Server) handleUsuarios(w http.ResponseWriter, r *http.Request) {
	s.renderUsuarios(w, r, "", s.lerAviso(w, r).Ok)
}

func (s *Server) handleUsuarioCriar(w http.ResponseWriter, r *http.Request) {
	_, err := s.st.CreateUser(r.Context(), actorOf(r), r.FormValue("login"), r.FormValue("nome"),
		r.FormValue("senha"), r.FormValue("perfil"), r.FormValue("trocar") != "")
	if err != nil {
		s.renderUsuarios(w, r, s.textoErro(r, err), "")
		return
	}
	ok := "Usuário criado."
	if r.FormValue("senha") == "" {
		ok = "Usuário criado sem senha: ele cadastra a senha no primeiro acesso."
	}
	s.avisar(w, ok, "")
	http.Redirect(w, r, "/admin/usuarios", http.StatusSeeOther)
}

func (s *Server) handleUsuarioAlterar(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		s.fail(w, r, err, http.StatusNotFound)
		return
	}
	// A grade vem como n_<tela> = nível (a caixa seletora de cada tela).
	acessos := map[string]int{}
	for _, t := range store.Telas {
		if v := r.FormValue("n_" + t.Key); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil {
				s.renderUsuarios(w, r, "Nível inválido em "+t.Nome+".", "")
				return
			}
			acessos[t.Key] = n
		}
	}
	if err := s.st.UpdateUser(r.Context(), actorOf(r), id, r.FormValue("nome"), r.FormValue("perfil"), r.FormValue("ativo") != "", acessos); err != nil {
		s.renderUsuarios(w, r, s.textoErro(r, err), "")
		return
	}
	s.avisar(w, "Acessos de "+strings.TrimSpace(r.FormValue("nome"))+" gravados.", "")
	http.Redirect(w, r, "/admin/usuarios?u="+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

// handleUsuarioExcluir apaga o usuário (as sessões dele caem junto; o
// histórico continua com o nome). Ninguém se exclui.
func (s *Server) handleUsuarioExcluir(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		s.fail(w, r, err, http.StatusNotFound)
		return
	}
	if id == userOf(r).ID {
		s.renderUsuarios(w, r, "Você não pode excluir o seu próprio usuário.", "")
		return
	}
	u, err := s.st.DeleteUser(r.Context(), actorOf(r), id)
	if err != nil {
		s.renderUsuarios(w, r, s.textoErro(r, err), "")
		return
	}
	for _, m := range s.modulos {
		if mu, ok := m.(ModuloComUsuarios); ok {
			if err := mu.UsuarioExcluido(r.Context(), u.Login, userOf(r).Nome); err != nil {
				s.logf("usuário %s excluído, mas o cadastro no módulo ficou: %v", u.Login, err)
			}
		}
	}
	s.avisar(w, "Usuário "+u.Nome+" excluído.", "")
	http.Redirect(w, r, "/admin/usuarios", http.StatusSeeOther)
}

// handleApresentacoes marca as apresentações de tela (tour guiado) como
// vistas pelo usuário logado: na próxima visita elas não abrem sozinhas.
func (s *Server) handleApresentacoes(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "formulário inválido", http.StatusBadRequest)
		return
	}
	if err := s.st.MarcarApresentacoes(r.Context(), userOf(r).ID, r.Form["t"]); err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleAdminRaiz: /admin abre a primeira seção liberada da Administração.
func (s *Server) handleAdminRaiz(w http.ResponseWriter, r *http.Request) {
	if p := userOf(r).PrimeiraAdministracao(); p != "" {
		http.Redirect(w, r, p, http.StatusSeeOther)
		return
	}
	s.fail(w, r, &userMsg{"Nenhuma seção da Administração está liberada para o seu usuário."}, http.StatusForbidden)
}

func (s *Server) handleUsuarioSenha(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		s.fail(w, r, err, http.StatusNotFound)
		return
	}
	if err := s.st.SetPassword(r.Context(), actorOf(r), id, r.FormValue("senha"), true, ""); err != nil {
		s.renderUsuarios(w, r, s.textoErro(r, err), "")
		return
	}
	s.avisar(w, "Senha redefinida. O usuário vai trocá-la no próximo acesso.", "")
	http.Redirect(w, r, "/admin/usuarios?u="+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

// ── Parâmetros com vigência ───────────────────────────────

type paramGroup struct {
	Key, Label, Unit, Help string
	Atual                  float64
	Rows                   []store.ParamRow
}

type parametrosView struct {
	Groups []paramGroup
	Erro   string
	Ok     string
	Hoje   string
}

func (s *Server) renderParametros(w http.ResponseWriter, r *http.Request, erro, ok string) {
	rows, err := s.st.ParamRows(r.Context())
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	v := parametrosView{Erro: erro, Ok: ok, Hoje: domain.Now().Format("2006-01-02")}
	for _, info := range domain.ParamInfo {
		g := paramGroup{Key: info.Key, Label: info.Label, Unit: info.Unit, Help: info.Help, Atual: s.st.Params.Current(info.Key)}
		for _, p := range rows {
			if p.Chave == info.Key {
				g.Rows = append(g.Rows, p)
			}
		}
		v.Groups = append(v.Groups, g)
	}
	s.pageStatus(w, r, statusDoErro(erro), "admin_parametros", "Parâmetros", v)
}

func (s *Server) handleParametros(w http.ResponseWriter, r *http.Request) {
	s.renderParametros(w, r, "", s.lerAviso(w, r).Ok)
}

func (s *Server) handleParametroCriar(w http.ResponseWriter, r *http.Request) {
	valor, ok := domain.ParseDecimalInput(r.FormValue("valor"))
	if !ok || valor < 0 {
		s.renderParametros(w, r, "Informe um valor numérico válido.", "")
		return
	}
	desde, err := time.ParseInLocation("2006-01-02", r.FormValue("desde"), domain.Loc)
	if err != nil {
		s.renderParametros(w, r, "Informe a data de início da vigência.", "")
		return
	}
	if err := s.st.AddParam(r.Context(), actorOf(r), r.FormValue("chave"), valor, desde, strings.TrimSpace(r.FormValue("obs"))); err != nil {
		s.renderParametros(w, r, s.textoErro(r, err), "")
		return
	}
	s.avisar(w, "Vigência gravada. As viagens foram recalculadas.", "")
	http.Redirect(w, r, "/admin/parametros", http.StatusSeeOther)
}

func (s *Server) handleParametroRemover(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		s.fail(w, r, err, http.StatusNotFound)
		return
	}
	if err := s.st.DeleteParam(r.Context(), actorOf(r), id); err != nil {
		s.renderParametros(w, r, s.textoErro(r, err), "")
		return
	}
	s.avisar(w, "Vigência removida.", "")
	http.Redirect(w, r, "/admin/parametros", http.StatusSeeOther)
}

// ── Auditoria ─────────────────────────────────────────────

type auditoriaView struct {
	Entries  []store.AuditEntry
	Total    int
	Texto    string
	ViagemID int64
	Page     int
	Pages    int
	Labels   map[string]string
}

func (s *Server) handleAuditoria(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("p"))
	if page < 1 {
		page = 1
	}
	vid, _ := strconv.ParseInt(q.Get("viagem"), 10, 64)
	const per = 100
	entries, total, err := s.st.AuditLog(r.Context(), store.AuditFilter{Texto: q.Get("q"), ViagemID: vid, Limit: per, Offset: (page - 1) * per})
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	labels := map[string]string{}
	for _, e := range entries {
		labels[e.Campo] = domain.RotuloCampo(e.Campo)
	}
	pages := (total + per - 1) / per
	s.page(w, r, "admin_auditoria", "Auditoria", auditoriaView{Entries: entries, Total: total, Texto: q.Get("q"), ViagemID: vid,
		Page: page, Pages: pages, Labels: labels})
}

// ── Importar planilha (antiga ou parecida) ───────────────

type migracaoView struct {
	Ano     int // 0: automático
	Modo    string
	Simular bool
	Erro    string
	Report  *planilha.Report
}

const tituloImportar = "Importar planilha"

func (s *Server) handleMigracao(w http.ResponseWriter, r *http.Request) {
	s.page(w, r, "admin_migracao", tituloImportar, migracaoView{Modo: string(planilha.ModoRecusar), Simular: true})
}

func (s *Server) handleMigracaoEnviar(w http.ResponseWriter, r *http.Request) {
	v := migracaoView{Modo: string(planilha.ModoRecusar), Simular: true}
	if err := s.readUpload(w, r, 200); err != nil {
		v.Erro = err.Error()
		s.page(w, r, "admin_migracao", tituloImportar, v)
		return
	}
	// Ano vazio: automático, pelas datas da planilha.
	ano, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("ano")))
	v.Ano, v.Modo, v.Simular = ano, r.FormValue("modo"), r.FormValue("simular") != ""
	file, hdr, err := r.FormFile("arquivo")
	if err != nil {
		v.Erro = "Selecione a planilha (.xlsx)."
		s.page(w, r, "admin_migracao", tituloImportar, v)
		return
	}
	defer file.Close()
	rep, err := planilha.Importar(r.Context(), s.st, actorOf(r), file, filepath.Base(hdr.Filename), ano,
		planilha.Modo(v.Modo), v.Simular)
	if err != nil {
		v.Erro = s.textoErro(r, err)
	}
	v.Report = rep
	s.page(w, r, "admin_migracao", tituloImportar, v)
}

// ── Backup ────────────────────────────────────────────────

func (s *Server) handleBackup(w http.ResponseWriter, r *http.Request) {
	// Um de cada vez: a cópia ocupa a conexão de escrita.
	if !s.backupMu.TryLock() {
		s.fail(w, r, &userMsg{"Já há uma cópia do banco em andamento. Aguarde e tente de novo."}, http.StatusConflict)
		return
	}
	defer s.backupMu.Unlock()
	tmp, err := os.MkdirTemp("", "aslam-backup-")
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	defer os.RemoveAll(tmp)
	// banco=fiscal: o banco fiscal (notas, CTe, descarga), em arquivo próprio.
	fiscal := r.FormValue("banco") == "fiscal"
	nome, copiar, detalhe := "aslam", s.st.Backup, "cópia do banco baixada pelo navegador"
	if fiscal {
		nome, copiar, detalhe = "fiscal", s.st.BackupFiscal, "cópia do banco fiscal baixada pelo navegador"
	}
	p := filepath.Join(tmp, nome+".db")
	if err := copiar(r.Context(), p); err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	f, err := os.Open(p)
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	defer f.Close()
	// A cópia leva todos os dados (e os hashes de senha): fica registrado quem baixou.
	if err := s.st.Write(r.Context(), actorOf(r), func(tx *store.Tx) error {
		tx.SetKind("usuarios")
		return tx.Audit(store.AuditEntry{Acao: "backup", Detalhe: detalhe})
	}); err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-%s.db"`, nome, domain.Now().Format("20060102-1504")))
	w.Header().Set("Cache-Control", "no-store") // a cópia tem todos os dados: nada de cache no navegador
	io.Copy(w, f)
}

// statusDoErro: 422 quando a página volta com erro de formulário.
func statusDoErro(erro string) int {
	if erro != "" {
		return http.StatusUnprocessableEntity
	}
	return http.StatusOK
}

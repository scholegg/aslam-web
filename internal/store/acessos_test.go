package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aslam/internal/domain"
)

// A migração 007 dá a cada usuário a grade do perfil que ele tinha, igual
// aos modelos do código (os dois precisam andar juntos); a 009 acrescenta
// Clientes e a 010 o km percorrido do mapa ao administrador.
func TestMigracaoAcessos(t *testing.T) {
	path := filepath.Join(t.TempDir(), "aslam.db")
	bancoV5(t, path, nil)
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	hash, _ := hashPassword("senha-de-teste-1")
	now := fmtTime(domain.Now())
	for _, p := range ModelosOrdem {
		if _, err := raw.Exec(`INSERT INTO usuarios (login, nome, senha_hash, perfil, ativo, trocar_senha, criado_em, atualizado_em)
			VALUES (?, ?, ?, ?, 1, 0, ?, ?)`, p, p, hash, p, now, now); err != nil {
			t.Fatal(err)
		}
	}
	raw.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, p := range ModelosOrdem {
		u, err := s.UserByLogin(context.Background(), p)
		if err != nil {
			t.Fatal(err)
		}
		if FormatAcessos(u.Acessos) != FormatAcessos(Modelos[p]) || u.PerfilNome() != strings.ToLower(NomeModelo(p)) {
			t.Errorf("%s: grade %q, quer %q (%s)", p, FormatAcessos(u.Acessos), FormatAcessos(Modelos[p]), u.PerfilNome())
		}
	}
}

// Grade por tela: níveis válidos por tela, Administração só com senha,
// sempre um gestor ativo, e a exclusão com auditoria.
func TestGradeDeAcessos(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "aslam.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ator := Actor{Nome: "t"}
	ana, err := s.CreateUser(ctx, ator, "ana", "Ana", "senha-de-teste-1", PerfilAdmin, false)
	if err != nil {
		t.Fatal(err)
	}
	beto, err := s.CreateUser(ctx, ator, "beto", "Beto", "senha-de-teste-1", PerfilOperador, false)
	if err != nil {
		t.Fatal(err)
	}
	if !ana.IsAdmin() || beto.IsAdmin() || beto.Inicio() != "/" || ana.PrimeiraAdministracao() != "/admin/usuarios" || beto.PrimeiraAdministracao() != "" {
		t.Errorf("modelos: ana %v beto %v %q", ana.IsAdmin(), beto.IsAdmin(), beto.Inicio())
	}

	// Ajuste tela a tela: o modelo fica, marcado como ajustado.
	if err := s.UpdateUser(ctx, ator, beto.ID, "Beto", PerfilOperador, true, map[string]int{"painel": Edicao, "mapa": Visualizacao, "admin_dados": Visualizacao}); err != nil {
		t.Fatal(err)
	}
	b, _ := s.UserByID(ctx, beto.ID)
	if !b.Pode("painel", Edicao) || b.Pode("painel", AcessoTotal) || !b.Pode("mapa", Visualizacao) || b.Pode("relatorios", Visualizacao) ||
		!b.Pode("admin_dados", Visualizacao) || b.Pode("admin_dados", Edicao) || b.PerfilNome() != "operador (ajustado)" || b.PrimeiraAdministracao() != "/admin/dados" {
		t.Errorf("grade ajustada: %+v %s", b.Acessos, b.PerfilNome())
	}
	if b.Pode("painel", SemAcesso) {
		t.Error("Pode com nível 0 é sempre falso")
	}

	// Níveis que a tela não tem são recusados.
	for _, g := range []map[string]int{{"mapa": Edicao}, {"admin_usuarios": Edicao}, {"admin_backup": Visualizacao}, {"inexistente": 1}, {"painel": 4}} {
		if err := s.UpdateUser(ctx, ator, beto.ID, "Beto", PerfilOperador, true, g); err == nil {
			t.Errorf("nível inválido aceito: %v", g)
		}
	}

	// Sem senha, nada da Administração.
	caio, _ := s.CreateUser(ctx, ator, "caio", "Caio", "", PerfilOperador, false)
	if err := s.UpdateUser(ctx, ator, caio.ID, "Caio", PerfilOperador, true, map[string]int{"painel": 3, "admin_auditoria": 1}); err == nil {
		t.Error("Administração liberada para quem não tem senha")
	}

	// Ana é a única gestora: não perde Usuários, não é desativada nem excluída.
	semUsuarios := gradeDoModelo(PerfilAdmin)
	semUsuarios["admin_usuarios"] = Visualizacao
	if err := s.UpdateUser(ctx, ator, ana.ID, "Ana", PerfilAdmin, true, semUsuarios); err == nil {
		t.Error("o último gestor perdeu o acesso total a Usuários")
	}
	if err := s.UpdateUser(ctx, ator, ana.ID, "Ana", PerfilAdmin, false, Modelos[PerfilAdmin]); err == nil {
		t.Error("o último gestor foi desativado")
	}
	if _, err := s.DeleteUser(ctx, ator, ana.ID); err == nil {
		t.Error("o último gestor foi excluído")
	}
	// Com outro gestor, pode.
	if err := s.DefinirNivel(ctx, ator, beto.ID, "admin_usuarios", AcessoTotal); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateUser(ctx, ator, ana.ID, "Ana", PerfilAdmin, true, semUsuarios); err != nil {
		t.Errorf("com outro gestor: %v", err)
	}

	// Exclusão: some o usuário e as sessões; a auditoria guarda quem era.
	tok, _ := s.CreateSession(ctx, ana, time.Hour, "", "")
	u, err := s.DeleteUser(ctx, ator, ana.ID)
	if err != nil || u.Login != "ana" {
		t.Fatalf("excluir: %v %+v", err, u)
	}
	if _, err := s.UserByID(ctx, ana.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("usuário excluído ainda existe: %v", err)
	}
	if _, err := s.SessionByToken(ctx, tok); err == nil {
		t.Error("sessão do usuário excluído continua aberta")
	}
	if _, err := s.DeleteUser(ctx, ator, ana.ID); err == nil {
		t.Error("excluir duas vezes")
	}
	log, _, _ := s.AuditLog(ctx, AuditFilter{Texto: "excluir", Limit: 10})
	if len(log) != 1 || log[0].Detalhe != "Ana" || log[0].Depois != "excluído" {
		t.Errorf("auditoria da exclusão: %+v", log)
	}
	if _, err := s.CreateUser(ctx, ator, "ana", "Ana de novo", "senha-de-teste-1", PerfilOperador, false); err != nil {
		t.Errorf("o login excluído fica livre: %v", err)
	}
}

// Apresentações: cada tela vista fica gravada no usuário (sem repetir e sem
// chave desconhecida) e volta na sessão.
func TestApresentacoes(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "aslam.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	u, err := s.CreateUser(ctx, Actor{Nome: "t"}, "ana", "Ana", "senha-de-teste-1", PerfilOperador, false)
	if err != nil {
		t.Fatal(err)
	}
	if u.Apresentacoes != "" || u.ViuApresentacao("painel") {
		t.Fatalf("usuário novo já com apresentação vista: %q", u.Apresentacoes)
	}
	if err := s.MarcarApresentacoes(ctx, u.ID, []string{"mapa", "inventada", "painel"}); err != nil {
		t.Fatal(err)
	}
	if err := s.MarcarApresentacoes(ctx, u.ID, []string{"painel", "admin_dados"}); err != nil {
		t.Fatal(err)
	}
	tok, _ := s.CreateSession(ctx, u, time.Hour, "", "")
	sess, err := s.SessionByToken(ctx, tok)
	if err != nil {
		t.Fatal(err)
	}
	if got := sess.User.Apresentacoes; got != "painel mapa admin_dados" || !sess.User.ViuApresentacao("mapa") || sess.User.ViuApresentacao("inventada") || sess.User.ViuApresentacao("admin") {
		t.Errorf("apresentações gravadas: %q", got)
	}
	if err := s.MarcarApresentacoes(ctx, 999, []string{"painel"}); err == nil {
		t.Error("usuário inexistente")
	}
}

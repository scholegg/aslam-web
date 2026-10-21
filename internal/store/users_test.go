package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"aslam/internal/domain"
)

// Banco criado antes da senha opcional (só a migração 001): a 002 precisa
// manter as senhas e as sessões abertas.
func TestMigracaoSenhaOpcional(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "v1.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	ddl, err := migrationsFS.ReadFile("migrations/001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	hash, _ := hashPassword("senha-antiga-1")
	now := fmtTime(domain.Now())
	for _, q := range []string{string(ddl), "PRAGMA user_version = 1"} {
		if _, err := raw.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := raw.Exec(`INSERT INTO usuarios (login, nome, senha_hash, perfil, ativo, trocar_senha, criado_em, atualizado_em)
		VALUES ('ana', 'Ana', ?, 'admin', 1, 0, ?, ?)`, hash, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO sessoes (token_hash, usuario_id, csrf, criada_em, expira_em, ultimo_uso, ip, agente)
		VALUES (?, 1, 'c', ?, ?, ?, '', '')`, tokenHash("tok-ana"), now, fmtTime(domain.Now().Add(time.Hour)), now); err != nil {
		t.Fatal(err)
	}
	raw.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if ana, err := s.Authenticate(ctx, "ana", "senha-antiga-1"); err != nil || !ana.IsAdmin() {
		t.Errorf("senha ou perfil perdidos na migração: %v %+v", err, ana)
	}
	if _, err := s.SessionByToken(ctx, "tok-ana"); err != nil {
		t.Errorf("sessão perdida na migração: %v", err)
	}

	// 003 e 004: perfis de visualização aceitos; perfil desconhecido continua barrado pelo banco.
	if v, err := s.CreateUser(ctx, Actor{Nome: "t"}, "vera", "Vera", "senha-da-vera-1", PerfilVisualizacao, false); err != nil || v.PerfilNome() != "visualização" ||
		!v.Pode("mapa", Visualizacao) || v.Pode("relatorios", Visualizacao) || v.Pode("painel", Visualizacao) {
		t.Errorf("modelo visualização: %v %+v", err, v)
	}
	if v, err := s.CreateUser(ctx, Actor{Nome: "t"}, "rita", "Rita", "senha-da-rita-1", PerfilVisualizacaoRelatorios, false); err != nil ||
		v.PerfilNome() != "visualização + relatórios" || !v.Pode("mapa", Visualizacao) || !v.Pode("relatorios", Visualizacao) || v.Pode("painel", Visualizacao) {
		t.Errorf("modelo visualização + relatórios: %v %+v", err, v)
	}
	if op := (&User{Perfil: PerfilOperador, Acessos: Modelos[PerfilOperador]}); op.Pode("mapa", Visualizacao) || !op.Pode("relatorios", Visualizacao) ||
		!op.Pode("painel", AcessoTotal) || op.TemAdministracao() {
		t.Error("operador: painel total e relatórios, sem mapa nem Administração")
	}
	if _, err := s.w.ExecContext(ctx, `UPDATE usuarios SET perfil = 'chefe' WHERE login = 'vera'`); err == nil {
		t.Error("perfil fora da lista deveria ser recusado pelo banco")
	}
	if _, err := s.CreateUser(ctx, Actor{Nome: "t"}, "zeca", "Zeca", "", "chefe", false); err == nil {
		t.Error("CreateUser aceitou perfil inválido")
	}

	// Usuário sem senha: o login o identifica, e a senha é dele no primeiro acesso.
	u, err := s.CreateUser(ctx, Actor{Nome: "t"}, "beto", "Beto", "", PerfilOperador, true)
	if err != nil {
		t.Fatal(err)
	}
	if !u.SemSenha || u.TrocarSenha {
		t.Errorf("criado sem senha: SemSenha=%v TrocarSenha=%v", u.SemSenha, u.TrocarSenha)
	}
	if got, err := s.Authenticate(ctx, "beto", "qualquer"); !errors.Is(err, ErrSemSenha) || got == nil || got.ID != u.ID {
		t.Errorf("Authenticate sem senha: %v %v", got, err)
	}
	if err := s.SetFirstPassword(ctx, u.ID, "curta"); err == nil {
		t.Error("senha curta deveria ser recusada")
	}
	if err := s.SetFirstPassword(ctx, u.ID, "senha-nova-do-beto"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetFirstPassword(ctx, u.ID, "outra-senha-qualquer"); !errors.Is(err, ErrSenhaJaCadastrada) {
		t.Errorf("segundo cadastro: %v", err)
	}
	if _, err := s.Authenticate(ctx, "beto", "senha-nova-do-beto"); err != nil {
		t.Errorf("login com a senha cadastrada: %v", err)
	}

	// Inativo sem senha não chega ao cadastro.
	c, _ := s.CreateUser(ctx, Actor{Nome: "t"}, "caio", "Caio", "", PerfilOperador, false)
	if err := s.UpdateUser(ctx, Actor{Nome: "t"}, c.ID, "Caio", PerfilOperador, false, Modelos[PerfilOperador]); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(ctx, "caio", ""); !errors.Is(err, ErrCredenciais) {
		t.Errorf("inativo sem senha: %v", err)
	}
	if err := s.SetFirstPassword(ctx, c.ID, "senha-do-caio-1"); !errors.Is(err, ErrSenhaJaCadastrada) {
		t.Errorf("inativo não pode cadastrar: %v", err)
	}
}

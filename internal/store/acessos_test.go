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
// Clientes, a 010 o km percorrido do mapa ao administrador e a 011 o
// Relatório de Km a quem tinha o km. Os itens do mapa ficam fora da grade
// (e do modelo).
func TestMigracaoAcessos(t *testing.T) {
	path := filepath.Join(t.TempDir(), "aslam.db")
	bancoV5(t, path, nil)
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	hash, _ := hashPassword("senha-de-teste-1")
	now := fmtTime(domain.Now())
	antigos := []string{PerfilOperador, PerfilAdmin, PerfilVisualizacao, PerfilVisualizacaoRelatorios} // os da 007 (a Consulta veio na 018)
	for _, p := range antigos {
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
	for _, p := range antigos {
		u, err := s.UserByLogin(context.Background(), p)
		if err != nil {
			t.Fatal(err)
		}
		if FormatAcessos(daGrade(u.Acessos)) != FormatAcessos(Modelos[p]) || u.PerfilNome() != strings.ToLower(NomeModelo(p)) {
			t.Errorf("%s: grade %q, quer %q (%s)", p, FormatAcessos(u.Acessos), FormatAcessos(Modelos[p]), u.PerfilNome())
		}
		if adm := p == PerfilAdmin; u.Pode("mapa_km_percorrido", Visualizacao) != adm || u.Pode("mapa_paradas", Visualizacao) != adm || u.Pode("mapa_relatorio", Visualizacao) != adm || u.Pode("mapa_mi", Visualizacao) {
			t.Errorf("%s: itens do mapa %q", p, FormatAcessos(u.Acessos))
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

	// Sem senha, a Administração pode ser liberada (desde 01/12/2026): a
	// senha só é cadastrada com o código de convite.
	caio, _ := s.CreateUser(ctx, ator, "caio", "Caio", "", PerfilOperador, false)
	if err := s.UpdateUser(ctx, ator, caio.ID, "Caio", PerfilOperador, true, map[string]int{"painel": 3, "admin_auditoria": 1}); err != nil {
		t.Errorf("Administração para quem ainda não tem senha: %v", err)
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

// Itens do Mapa de Entregas: marcados no painel do mapa (com auditoria),
// fora da grade de Usuários, que os preserva ao gravar.
func TestItensMapa(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "aslam.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ator := Actor{Nome: "t"}
	u, err := s.CreateUser(ctx, ator, "vis", "Vis", "senha-de-teste-1", PerfilVisualizacao, false)
	if err != nil {
		t.Fatal(err)
	}
	var chaves []string
	for _, it := range ItensMapa() {
		chaves = append(chaves, it.Key)
	}
	if strings.Join(chaves, ",") != "mapa_mi,mapa_me,mapa_km_percorrido,mapa_km_calculado,mapa_km_restante,mapa_velocidade,mapa_inicio,mapa_patio,mapa_paradas,mapa_chegadas,mapa_relatorio" || u.Pode("mapa_mi", Visualizacao) {
		t.Errorf("itens do mapa: %v (novo usuário: %v)", chaves, u.Acessos)
	}
	if err := s.DefinirItensMapa(ctx, ator, u.ID, map[string]bool{"mapa_mi": true, "mapa_km_restante": true}); err != nil {
		t.Fatal(err)
	}
	if err := s.DefinirItensMapa(ctx, ator, u.ID, map[string]bool{"mapa": true}); err == nil {
		t.Error("tela da grade aceita como item do mapa")
	}
	// A grade de Usuários não tem os itens: gravar não os apaga.
	if err := s.UpdateUser(ctx, ator, u.ID, "Vis", PerfilVisualizacao, true, map[string]int{"mapa": Visualizacao, "relatorios": Visualizacao}); err != nil {
		t.Fatal(err)
	}
	v, _ := s.UserByID(ctx, u.ID)
	if !v.Pode("mapa_mi", Visualizacao) || !v.Pode("mapa_km_restante", Visualizacao) || v.Pode("mapa_me", Visualizacao) || !v.Pode("relatorios", Visualizacao) ||
		v.PerfilNome() != "visualização (ajustado)" {
		t.Errorf("depois da grade: %v %s", v.Acessos, v.PerfilNome())
	}
	// Desmarcar tudo; gravar de novo sem mudança não audita.
	if err := s.DefinirItensMapa(ctx, ator, u.ID, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.DefinirItensMapa(ctx, ator, u.ID, nil); err != nil {
		t.Fatal(err)
	}
	v, _ = s.UserByID(ctx, u.ID)
	if v.Pode("mapa_mi", Visualizacao) || v.Pode("mapa_km_restante", Visualizacao) || !v.Pode("mapa", Visualizacao) {
		t.Errorf("itens desmarcados: %v", v.Acessos)
	}
	log, _, _ := s.AuditLog(ctx, AuditFilter{Texto: "acesso", Limit: 10})
	if len(log) != 2 || log[0].Depois != "Mapa de Entregas: nada" || log[1].Depois != "Mapa de Entregas: MI, Km restante" {
		t.Errorf("auditoria dos itens do mapa: %+v", log)
	}
}

// Migração 012: quem tinha o item "MI e ME" (mapa_mercado) fica com as duas
// caixinhas, MI e ME.
func TestMigracaoMIME(t *testing.T) {
	path := filepath.Join(t.TempDir(), "aslam.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := s.CreateUser(ctx, Actor{Nome: "t"}, "vis", "Vis", "senha-de-teste-1", PerfilVisualizacao, false); err != nil {
		t.Fatal(err)
	}
	s.Close()
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range append(semColunasNovas(), "UPDATE usuarios SET acessos = 'mapa=1;mapa_mercado=1;mapa_km=1'", "PRAGMA user_version = 11") {
		if _, err := raw.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	raw.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	u, err := s.UserByLogin(ctx, "vis")
	if err != nil {
		t.Fatal(err)
	}
	if !u.Pode("mapa_mi", Visualizacao) || !u.Pode("mapa_me", Visualizacao) || !u.Pode("mapa_km_percorrido", Visualizacao) || !u.Pode("mapa_km_calculado", Visualizacao) ||
		!u.Pode("mapa_km_restante", Visualizacao) || !u.Pode("mapa_paradas", Visualizacao) || !u.Pode("mapa", Visualizacao) || !u.Pode("mapa_chegadas", Visualizacao) ||
		u.Pode("mapa_velocidade", Visualizacao) { // item novo: ninguém tem até ser marcado
		t.Errorf("depois das migrações 012, 013 e 015: %v", u.Acessos)
	}
}

// Migração 016: quem tinha o item "Desvio de rota" (mapa_desvio) fica com
// o "Pátio Prodelog" (mapa_patio); os outros itens ficam como estavam.
func TestMigracaoPatio(t *testing.T) {
	path := filepath.Join(t.TempDir(), "aslam.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, l := range []string{"com", "sem"} {
		if _, err := s.CreateUser(ctx, Actor{Nome: "t"}, l, l, "senha-de-teste-1", PerfilVisualizacao, false); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range append(semColunasNovas(), "UPDATE usuarios SET acessos = 'mapa=1;mapa_inicio=1;mapa_desvio=1;mapa_paradas=1' WHERE login = 'com'",
		"UPDATE usuarios SET acessos = 'mapa=1;mapa_inicio=1' WHERE login = 'sem'", "PRAGMA user_version = 15") {
		if _, err := raw.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	raw.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	com, err := s.UserByLogin(ctx, "com")
	if err != nil {
		t.Fatal(err)
	}
	sem, err := s.UserByLogin(ctx, "sem")
	if err != nil {
		t.Fatal(err)
	}
	if !com.Pode("mapa_patio", Visualizacao) || !com.Pode("mapa_inicio", Visualizacao) || !com.Pode("mapa_paradas", Visualizacao) || !com.Pode("mapa", Visualizacao) ||
		sem.Pode("mapa_patio", Visualizacao) || !sem.Pode("mapa_inicio", Visualizacao) {
		t.Errorf("depois da migração 016: com %v, sem %v", com.Acessos, sem.Acessos)
	}
}

// semColunasNovas: o banco de volta a uma versão antiga, nos testes das
// migrações: as colunas que as migrações seguintes criam (ALTER TABLE ADD
// COLUMN, que não roda duas vezes) saem antes de a versão voltar.
func semColunasNovas() []string {
	return []string{
		"ALTER TABLE viagens DROP COLUMN diaria_inicio_dias", // 017
		"ALTER TABLE viagens DROP COLUMN diaria_valor_hora",
		"ALTER TABLE viagens DROP COLUMN diaria_horas",
		"ALTER TABLE usuarios DROP COLUMN convite_hash", // 019
		"ALTER TABLE usuarios DROP COLUMN convite_expira",
		"ALTER TABLE usuarios DROP COLUMN convite_erros",
		"ALTER TABLE usuarios DROP COLUMN login_erros", // 020
		"ALTER TABLE usuarios DROP COLUMN login_erro_em",
		"ALTER TABLE usuarios DROP COLUMN bloqueado_ate",
	}
}

// Consulta (01/12/2026): o modelo vê o painel, o mapa com todos os itens,
// os relatórios e o WMS, sem gravar; quem passa a ele ganha os itens do
// mapa; o nome não fica "ajustado" por causa dos itens do mapa.
func TestModeloConsulta(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "aslam.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a := Actor{Nome: "t"}
	u, err := s.CreateUser(ctx, a, "leitor", "Leitor", "senha-de-teste-1", PerfilConsulta, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, tela := range []string{"painel", "mapa", "relatorios", "wms", "mapa_mi", "mapa_me", "mapa_km_percorrido", "mapa_paradas", "mapa_chegadas", "mapa_relatorio"} {
		if u.Nivel(tela) != Visualizacao {
			t.Errorf("%s: nível %d", tela, u.Nivel(tela))
		}
	}
	if u.Pode("painel", Edicao) || u.Pode("wms", Edicao) || u.TemAdministracao() || u.Pode("escoltas", Visualizacao) || u.PerfilNome() != "consulta" {
		t.Errorf("consulta: %q (%s)", FormatAcessos(u.Acessos), u.PerfilNome())
	}
	// Um operador passado a Consulta pela grade ganha os itens do mapa.
	op, err := s.CreateUser(ctx, a, "operador1", "Operador", "senha-de-teste-1", PerfilOperador, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateUser(ctx, a, op.ID, "Operador", PerfilConsulta, true, daGrade(Modelos[PerfilConsulta])); err != nil {
		t.Fatal(err)
	}
	op, _ = s.UserByLogin(ctx, "operador1")
	if !op.Pode("mapa_km_restante", Visualizacao) || !op.Pode("mapa_chegadas", Visualizacao) || op.Pode("painel", Edicao) || op.PerfilNome() != "consulta" {
		t.Errorf("operador passado a consulta: %q (%s)", FormatAcessos(op.Acessos), op.PerfilNome())
	}
}

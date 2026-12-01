package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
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

	// Usuário sem senha: só o login não basta para entrar nem para
	// cadastrar a senha (01/12/2026); a senha é cadastrada com o código de
	// convite.
	u, err := s.CreateUser(ctx, Actor{Nome: "t"}, "beto", "Beto", "", PerfilOperador, true)
	if err != nil {
		t.Fatal(err)
	}
	if !u.SemSenha || u.TrocarSenha || u.ConvitePendente() {
		t.Errorf("criado sem senha: SemSenha=%v TrocarSenha=%v convite=%v", u.SemSenha, u.TrocarSenha, u.ConviteExpira)
	}
	if got, err := s.Authenticate(ctx, "beto", ""); !errors.Is(err, ErrCredenciais) || got != nil {
		t.Errorf("Authenticate sem senha: %v %v", got, err)
	}
	if _, err := s.UsarConvite(ctx, "beto", "", "senha-nova-do-beto"); !errors.Is(err, ErrConvite) {
		t.Errorf("sem código gerado: %v", err)
	}
	if _, err := s.UsarConvite(ctx, "beto", "ABCDE-FGHJK", "senha-nova-do-beto"); !errors.Is(err, ErrConvite) {
		t.Errorf("código inventado: %v", err)
	}
	c, err := s.GerarConvite(ctx, Actor{Nome: "t"}, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Codigo) != 11 || c.Codigo[5] != '-' || strings.ContainsAny(c.Codigo, "01OILUV") || c.Codigo != strings.ToUpper(c.Codigo) {
		t.Errorf("formato do código: %q", c.Codigo)
	}
	if d := c.Expira.Sub(domain.Now()); d < 29*time.Minute || d > 31*time.Minute {
		t.Errorf("validade do código: %v", d)
	}
	if u2, _ := s.UserByID(ctx, u.ID); !u2.ConvitePendente() {
		t.Error("o convite deveria aparecer pendente na lista")
	}
	var guardado string
	if err := s.r.QueryRowContext(ctx, "SELECT convite_hash FROM usuarios WHERE id = ?", u.ID).Scan(&guardado); err != nil ||
		guardado != tokenHash(NormalizarConvite(c.Codigo)) || strings.Contains(guardado, NormalizarConvite(c.Codigo)) {
		t.Errorf("no banco fica só o hash do código: %q %v", guardado, err)
	}
	if _, err := s.UsarConvite(ctx, "beto", c.Codigo, "curta"); err == nil || errors.Is(err, ErrConvite) {
		t.Errorf("senha curta deveria ser recusada pela política: %v", err)
	}
	if _, err := s.UsarConvite(ctx, "vera", c.Codigo, "senha-nova-do-beto"); !errors.Is(err, ErrConvite) {
		t.Errorf("o código do Beto não vale para outro login: %v", err)
	}
	// Digitado em minúsculas, com espaço no lugar do hífen: vale.
	got, err := s.UsarConvite(ctx, " beto ", strings.ToLower(strings.Replace(c.Codigo, "-", " ", 1)), "senha-nova-do-beto")
	if err != nil || got.ID != u.ID || got.SemSenha || got.TrocarSenha {
		t.Fatalf("cadastro com o código: %v %+v", err, got)
	}
	if _, err := s.UsarConvite(ctx, "beto", c.Codigo, "outra-senha-qualquer"); !errors.Is(err, ErrConvite) {
		t.Errorf("o código vale uma vez só: %v", err)
	}
	if _, err := s.Authenticate(ctx, "beto", "senha-nova-do-beto"); err != nil {
		t.Errorf("login com a senha cadastrada: %v", err)
	}

	// Senha esquecida: com um código novo, a senha atual continua valendo
	// até o código ser usado; usado, ela cai junto com as sessões abertas.
	tok, err := s.CreateSession(ctx, got, time.Hour, "", "")
	if err != nil {
		t.Fatal(err)
	}
	c2, err := s.GerarConvite(ctx, Actor{Nome: "t"}, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(ctx, "beto", "senha-nova-do-beto"); err != nil {
		t.Errorf("senha atual antes de usar o código: %v", err)
	}
	c3, err := s.GerarConvite(ctx, Actor{Nome: "t"}, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UsarConvite(ctx, "beto", c2.Codigo, "senha-trocada-do-beto"); !errors.Is(err, ErrConvite) {
		t.Errorf("o código anterior deixa de valer quando outro é gerado: %v", err)
	}
	if _, err := s.UsarConvite(ctx, "beto", c3.Codigo, "senha-trocada-do-beto"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(ctx, "beto", "senha-nova-do-beto"); !errors.Is(err, ErrCredenciais) {
		t.Errorf("a senha antiga deveria cair: %v", err)
	}
	if _, err := s.SessionByToken(ctx, tok); err == nil {
		t.Error("as sessões abertas deveriam cair com a senha nova")
	}

	// Vencido (30 minutos): não vale.
	c4, _ := s.GerarConvite(ctx, Actor{Nome: "t"}, u.ID)
	if _, err := s.w.ExecContext(ctx, "UPDATE usuarios SET convite_expira = ? WHERE id = ?", fmtTime(domain.Now().Add(-time.Second)), u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UsarConvite(ctx, "beto", c4.Codigo, "senha-vencida-do-beto"); !errors.Is(err, ErrConvite) {
		t.Errorf("código vencido: %v", err)
	}
	if u2, _ := s.UserByID(ctx, u.ID); u2.ConvitePendente() {
		t.Error("código vencido não fica pendente na lista")
	}

	// Códigos errados: no limite, o código é cancelado (o certo deixa de valer).
	c5, _ := s.GerarConvite(ctx, Actor{Nome: "t"}, u.ID)
	for i := 1; i < ConviteMaxErros; i++ {
		_, _ = s.UsarConvite(ctx, "beto", "ERRAD-OOOOO", "senha-do-invasor-1")
	}
	if u2, _ := s.UserByID(ctx, u.ID); !u2.ConvitePendente() {
		t.Fatalf("antes do limite o código continua valendo")
	}
	_, _ = s.UsarConvite(ctx, "beto", "ERRAD-OOOOO", "senha-do-invasor-1")
	if _, err := s.UsarConvite(ctx, "beto", c5.Codigo, "senha-do-beto-de-novo"); !errors.Is(err, ErrConvite) {
		t.Errorf("depois de %d códigos errados o código é cancelado: %v", ConviteMaxErros, err)
	}
	var n int
	_ = s.r.QueryRowContext(ctx, "SELECT COUNT(*) FROM auditoria WHERE campo = 'convite' AND depois LIKE '%cancelado%'").Scan(&n)
	if n != 1 {
		t.Errorf("cancelamento na auditoria: %d", n)
	}

	// Inativo: não recebe código nem usa o que já tinha.
	cu, _ := s.CreateUser(ctx, Actor{Nome: "t"}, "caio", "Caio", "", PerfilOperador, false)
	cc, err := s.GerarConvite(ctx, Actor{Nome: "t"}, cu.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateUser(ctx, Actor{Nome: "t"}, cu.ID, "Caio", PerfilOperador, false, Modelos[PerfilOperador]); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UsarConvite(ctx, "caio", cc.Codigo, "senha-do-caio-1"); !errors.Is(err, ErrConvite) {
		t.Errorf("inativo não pode cadastrar: %v", err)
	}
	if _, err := s.GerarConvite(ctx, Actor{Nome: "t"}, cu.ID); err == nil || !strings.Contains(err.Error(), "ative o usuário") {
		t.Errorf("código para inativo: %v", err)
	}

	// Administrador também pode nascer sem senha: o código protege o
	// cadastro dela (antes, era sempre cadastrado com senha).
	adm, err := s.CreateUser(ctx, Actor{Nome: "t"}, "chefe", "Chefe", "", PerfilAdmin, false)
	if err != nil {
		t.Fatalf("administrador sem senha: %v", err)
	}
	if _, err := s.Authenticate(ctx, "chefe", ""); !errors.Is(err, ErrCredenciais) {
		t.Errorf("administrador sem senha não entra só com o login: %v", err)
	}
	if err := s.UpdateUser(ctx, Actor{Nome: "t"}, cu.ID, "Caio", PerfilOperador, true, map[string]int{"painel": 3, "admin_auditoria": 1}); err != nil {
		t.Errorf("usuário sem senha com Administração: %v", err)
	}
	ca, _ := s.GerarConvite(ctx, Actor{Nome: "t"}, adm.ID)
	if a, err := s.UsarConvite(ctx, "chefe", ca.Codigo, "senha-do-chefe-1"); err != nil || !a.IsAdmin() {
		t.Errorf("administrador com o código: %v", err)
	}
}

// Bloqueio do login (01/12/2026): 5 senhas erradas seguidas bloqueiam o
// usuário por 15 minutos, de qualquer IP, gravado no banco (reiniciar não
// zera); cada senha errada e o bloqueio vão para a auditoria.
func TestBloqueioDoLogin(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "b.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ator := Actor{Nome: "t"}
	u, err := s.CreateUser(ctx, ator, "beto", "Beto", "senha-do-beto-1", PerfilOperador, false)
	if err != nil {
		t.Fatal(err)
	}
	auditoria := func(trecho string) int {
		var n int
		_ = s.r.QueryRowContext(ctx, "SELECT COUNT(*) FROM auditoria WHERE campo = 'login' AND depois LIKE ?", "%"+trecho+"%").Scan(&n)
		return n
	}
	erra := func(n int) error {
		var err error
		for i := 0; i < n; i++ {
			_, err = s.Entrar(ctx, "beto", "errada-123", "10.0.0."+strconv.Itoa(i))
		}
		return err
	}
	// Login inexistente: recusa comum, nada gravado.
	if _, err := s.Entrar(ctx, "ninguem", "x", "10.0.0.9"); !errors.Is(err, ErrCredenciais) || auditoria("") != 0 {
		t.Errorf("login inexistente: %v", err)
	}
	if err := erra(LoginMaxErros - 1); !errors.Is(err, ErrCredenciais) {
		t.Fatalf("antes do limite: %v", err)
	}
	// A senha certa zera a contagem.
	if _, err := s.Entrar(ctx, "beto", "senha-do-beto-1", "10.0.0.1"); err != nil {
		t.Fatal(err)
	}
	if err := erra(LoginMaxErros - 1); !errors.Is(err, ErrCredenciais) {
		t.Fatalf("a senha certa deveria zerar a contagem: %v", err)
	}
	var bloq *LoginBloqueado
	if err := erra(1); !errors.As(err, &bloq) {
		t.Fatalf("a %dª senha errada bloqueia: %v", LoginMaxErros, err)
	}
	if d := bloq.Ate.Sub(domain.Now()); d < 14*time.Minute || d > 16*time.Minute {
		t.Errorf("bloqueio de 15 minutos: %v", d)
	}
	if _, err := s.Entrar(ctx, "beto", "senha-do-beto-1", "10.0.0.1"); !errors.As(err, &bloq) {
		t.Errorf("bloqueado, nem a senha certa entra: %v", err)
	}
	if n := auditoria("senha errada"); n != 2*LoginMaxErros-1 {
		t.Errorf("senhas erradas na auditoria: %d", n)
	}
	if auditoria("IP 10.0.0.0") == 0 || auditoria("login bloqueado até") != 1 {
		t.Error("auditoria sem o IP ou sem o bloqueio")
	}
	if b, _ := s.UserByID(ctx, u.ID); !b.Bloqueado() {
		t.Error("a lista deveria mostrar o bloqueio")
	}
	// Reiniciar o servidor não libera.
	s.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Entrar(ctx, "beto", "senha-do-beto-1", "10.0.0.1"); !errors.As(err, &bloq) {
		t.Errorf("depois de reabrir o banco: %v", err)
	}
	// O gestor libera; a contagem recomeça.
	if err := s.LiberarLogin(ctx, ator, u.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.LiberarLogin(ctx, ator, u.ID); err == nil {
		t.Error("liberar quem não está bloqueado")
	}
	if auditoria("login liberado") != 1 {
		t.Error("liberação na auditoria")
	}
	if err := erra(LoginMaxErros - 1); !errors.Is(err, ErrCredenciais) {
		t.Errorf("depois de liberar, a contagem recomeça: %v", err)
	}
	// Erros com mais de 15 minutos entre um e outro não se somam.
	if _, err := s.w.ExecContext(ctx, "UPDATE usuarios SET login_erro_em = ? WHERE id = ?", fmtTime(domain.Now().Add(-16*time.Minute)), u.ID); err != nil {
		t.Fatal(err)
	}
	if err := erra(1); !errors.Is(err, ErrCredenciais) {
		t.Errorf("erro antigo não conta: %v", err)
	}
	// O bloqueio vence sozinho em 15 minutos.
	erra(LoginMaxErros)
	if _, err := s.w.ExecContext(ctx, "UPDATE usuarios SET bloqueado_ate = ?, login_erro_em = ? WHERE id = ?",
		fmtTime(domain.Now().Add(-time.Second)), fmtTime(domain.Now().Add(-15*time.Minute-time.Second)), u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Entrar(ctx, "beto", "senha-do-beto-1", "10.0.0.1"); err != nil {
		t.Errorf("bloqueio vencido: %v", err)
	}
	// Senha nova (do gestor) também libera.
	erra(LoginMaxErros)
	if err := s.SetPassword(ctx, ator, u.ID, "senha-nova-do-beto", false, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Entrar(ctx, "beto", "senha-nova-do-beto", "10.0.0.1"); err != nil {
		t.Errorf("senha redefinida libera o login: %v", err)
	}
	// E o código de convite.
	erra(LoginMaxErros)
	c, err := s.GerarConvite(ctx, ator, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UsarConvite(ctx, "beto", c.Codigo, "senha-do-convite-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Entrar(ctx, "beto", "senha-do-convite-1", "10.0.0.1"); err != nil {
		t.Errorf("senha do código de convite libera o login: %v", err)
	}

	// Muitas tentativas ao mesmo tempo: só as 5 primeiras são conferidas.
	antes := auditoria("senha errada")
	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = s.Entrar(ctx, "beto", "errada-123", "10.0.0.50")
		}()
	}
	wg.Wait()
	if n := auditoria("senha errada") - antes; n != LoginMaxErros {
		t.Errorf("senhas conferidas em paralelo: %d (esperado %d)", n, LoginMaxErros)
	}
	if _, err := s.Entrar(ctx, "beto", "senha-do-convite-1", "10.0.0.1"); !errors.As(err, &bloq) {
		t.Errorf("depois das tentativas em paralelo: %v", err)
	}
}

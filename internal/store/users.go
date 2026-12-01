package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"aslam/internal/domain"

	"golang.org/x/crypto/bcrypt"
)

// Perfis.
const (
	PerfilAdmin                  = "admin"
	PerfilOperador               = "operador"
	PerfilVisualizacao           = "visualizacao"            // só o Mapa de Entregas
	PerfilVisualizacaoRelatorios = "visualizacao_relatorios" // mapa e relatórios
	// Consulta (01/12/2026): vê o painel, o mapa (com todos os itens), os
	// relatórios e o WMS e usa os atalhos, sem gravar nada.
	PerfilConsulta = "consulta"
)

// PerfilValido: um dos perfis (modelos de acesso).
func PerfilValido(p string) bool {
	switch p {
	case PerfilAdmin, PerfilOperador, PerfilVisualizacao, PerfilVisualizacaoRelatorios, PerfilConsulta:
		return true
	}
	return false
}

// User é um usuário do sistema.
type User struct {
	ID          int64
	Login       string
	Nome        string
	Perfil      string
	Ativo       bool
	TrocarSenha bool
	SemSenha    bool // cadastrado sem senha: cria a própria com o código de convite
	// ConviteExpira: até quando vale o código de convite pendente (nil: nenhum).
	ConviteExpira *time.Time
	// BloqueadoAte: até quando o login fica bloqueado por senhas erradas
	// (nil: nunca foi; vencido: já liberou).
	BloqueadoAte *time.Time
	UltimoLogin  *time.Time
	CriadoEm     time.Time
	// Acessos: nível em cada tela (store.Telas). Perfil é só o modelo que
	// preencheu a grade.
	Acessos map[string]int
	// Apresentacoes: as apresentações de tela já vistas, separadas por espaço.
	Apresentacoes string
}

// Actor converte o usuário em autor de alteração.
func (u *User) Actor() Actor {
	if u == nil {
		return Actor{Nome: "sistema"}
	}
	return Actor{UserID: u.ID, Nome: u.Nome}
}

// Session é uma sessão autenticada.
type Session struct {
	User     *User
	CSRF     string
	ExpiraEm time.Time
}

// ErrCredenciais: login ou senha incorretos (mensagem única, sem dizer qual).
var ErrCredenciais = errors.New("usuário ou senha incorretos")

// ErrConvite: login ou código de convite que não confere, vencido ou já
// usado (mensagem única, sem dizer qual nem se o login existe).
var ErrConvite = errors.New("usuário ou código de convite inválido, vencido ou já usado")

// MinSenha é o tamanho mínimo da senha.
const MinSenha = 8

// ValidatePassword aplica a política de senha.
func ValidatePassword(p string) error {
	if utf8.RuneCountInString(p) < MinSenha {
		return msgErro("a senha precisa ter pelo menos 8 caracteres")
	}
	if len(p) > 72 {
		return msgErro("a senha pode ter no máximo 72 bytes")
	}
	return nil
}

func hashPassword(p string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(p), 12)
	return string(h), err
}

// dummyHash equaliza o tempo de resposta quando o login não existe.
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("aslam-dummy-password"), 12)

func randomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

const userCols = "id, login, nome, perfil, ativo, trocar_senha, senha_hash IS NULL, ultimo_login, criado_em, acessos, apresentacoes, convite_expira, bloqueado_ate"

func scanUser(sc rowScanner, extra ...any) (*User, error) {
	u := &User{}
	var ultimo, convite, bloqueado sql.NullString
	var criado, acessos string
	dest := append([]any{&u.ID, &u.Login, &u.Nome, &u.Perfil, &u.Ativo, &u.TrocarSenha, &u.SemSenha, &ultimo, &criado, &acessos, &u.Apresentacoes, &convite, &bloqueado}, extra...)
	if err := sc.Scan(dest...); err != nil {
		return nil, err
	}
	u.Acessos = ParseAcessos(acessos)
	if convite.Valid {
		if t, ok := domain.ParseDBTime(convite.String); ok {
			u.ConviteExpira = &t
		}
	}
	if bloqueado.Valid {
		if t, ok := domain.ParseDBTime(bloqueado.String); ok {
			u.BloqueadoAte = &t
		}
	}
	if ultimo.Valid {
		if t, ok := domain.ParseDBTime(ultimo.String); ok {
			u.UltimoLogin = &t
		}
	}
	u.CriadoEm, _ = domain.ParseDBTime(criado)
	return u, nil
}

// CountUsers: quantos usuários existem (primeiro acesso).
func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.r.QueryRowContext(ctx, "SELECT COUNT(*) FROM usuarios").Scan(&n)
	return n, err
}

// Users lista todos os usuários.
func (s *Store) Users(ctx context.Context) ([]*User, error) {
	rows, err := s.r.QueryContext(ctx, "SELECT "+userCols+" FROM usuarios ORDER BY ativo DESC, nome")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// UserByID busca um usuário.
func (s *Store) UserByID(ctx context.Context, id int64) (*User, error) {
	u, err := scanUser(s.r.QueryRowContext(ctx, "SELECT "+userCols+" FROM usuarios WHERE id = ?", id))
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	return u, err
}

// CreateUser cadastra um usuário. Com a senha vazia, ele fica sem senha e
// cria a própria com o código de convite (GerarConvite).
func (s *Store) CreateUser(ctx context.Context, actor Actor, login, nome, senha, perfil string, trocarSenha bool) (*User, error) {
	login = strings.TrimSpace(login)
	nome = strings.TrimSpace(nome)
	if login == "" || nome == "" {
		return nil, msgErro("informe login e nome")
	}
	if !PerfilValido(perfil) {
		return nil, msgErro("perfil inválido")
	}
	// Sem senha, ninguém entra só com o login: a senha é cadastrada com o
	// código de convite (desde 01/12/2026; antes, quem tinha Administração
	// era sempre cadastrado com senha).
	grade := gradeDoModelo(perfil)
	var hash sql.NullString
	if senha != "" {
		if err := ValidatePassword(senha); err != nil {
			return nil, err
		}
		h, err := hashPassword(senha)
		if err != nil {
			return nil, err
		}
		hash = sql.NullString{String: h, Valid: true}
	} else {
		trocarSenha = false // a senha que ele criar já é dele
	}
	var id int64
	err := s.Write(ctx, actor, func(tx *Tx) error {
		tx.SetKind("usuarios")
		now := fmtTime(tx.now)
		res, err := tx.ExecContext(ctx, `INSERT INTO usuarios (login, nome, senha_hash, perfil, ativo, trocar_senha, criado_em, atualizado_em, acessos)
			VALUES (?, ?, ?, ?, 1, ?, ?, ?, ?)`, login, nome, hash, perfil, trocarSenha, now, now, FormatAcessos(grade))
		if err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return msgErro("já existe um usuário com esse login")
			}
			return err
		}
		id, _ = res.LastInsertId()
		depois := login + " (modelo " + NomeModelo(perfil) + ": " + DescreverAcessos(grade) + ")"
		if !hash.Valid {
			depois += " sem senha: cadastra com o código de convite"
		}
		return tx.Audit(AuditEntry{Acao: "usuario", Campo: "criar", Depois: depois})
	})
	if err != nil {
		return nil, err
	}
	return s.UserByID(ctx, id)
}

// UpdateUser altera nome, modelo, situação e a grade de acessos. Impede
// que o último usuário com acesso total a Usuários perca esse acesso.
func (s *Store) UpdateUser(ctx context.Context, actor Actor, id int64, nome, perfil string, ativo bool, acessos map[string]int) error {
	if !PerfilValido(perfil) {
		return msgErro("modelo inválido")
	}
	nome = strings.TrimSpace(nome)
	if nome == "" {
		return msgErro("informe o nome")
	}
	for k, n := range acessos {
		t, ok := telaPorKey[k]
		if !ok || !t.NivelValido(n) {
			return msgErro("nível inválido em %s", k)
		}
	}
	grade := ParseAcessos(FormatAcessos(acessos))
	return s.Write(ctx, actor, func(tx *Tx) error {
		tx.SetKind("usuarios")
		var antesPerfil, antesAcessos string
		var antesAtivo, antesSemSenha bool
		if err := tx.QueryRowContext(ctx, "SELECT perfil, ativo, senha_hash IS NULL, acessos FROM usuarios WHERE id = ?", id).
			Scan(&antesPerfil, &antesAtivo, &antesSemSenha, &antesAcessos); err != nil {
			return ErrNotFound
		}
		antes := ParseAcessos(antesAcessos)
		// Os itens do mapa não estão na grade: ficam como estavam (o painel
		// de administração do mapa é que os muda). Quem passa a um modelo que
		// traz itens do mapa (a Consulta: todos) ganha os itens dele.
		for k, n := range antes {
			if telaPorKey[k].Grupo == GrupoMapa {
				grade[k] = n
			}
		}
		if perfil != antesPerfil {
			for k, n := range Modelos[perfil] {
				if telaPorKey[k].Grupo == GrupoMapa {
					grade[k] = n
				}
			}
		}
		// Quem ainda não cadastrou a senha não conta: deixá-lo como o único
		// gestor faria o sistema depender de um primeiro acesso.
		if gestor(antes) && antesAtivo && !antesSemSenha && (!gestor(grade) || !ativo) {
			if err := tx.outroGestor(id); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE usuarios SET nome = ?, perfil = ?, ativo = ?, acessos = ?, atualizado_em = ? WHERE id = ?",
			nome, perfil, ativo, FormatAcessos(grade), fmtTime(tx.now), id); err != nil {
			return err
		}
		if !ativo {
			if _, err := tx.ExecContext(ctx, "DELETE FROM sessoes WHERE usuario_id = ?", id); err != nil {
				return err
			}
		}
		return tx.Audit(AuditEntry{Acao: "usuario", Campo: "alterar", Detalhe: nome,
			Antes:  NomeModelo(antesPerfil) + boolTxt(antesAtivo) + " · " + DescreverAcessos(antes),
			Depois: NomeModelo(perfil) + boolTxt(ativo) + " · " + DescreverAcessos(grade)})
	})
}

// DefinirItensMapa grava o que o usuário vê no Mapa de Entregas (os itens
// de ItensMapa marcados; os demais ficam sem acesso), com auditoria. Sem
// mudança, não grava nada.
func (s *Store) DefinirItensMapa(ctx context.Context, actor Actor, id int64, marcados map[string]bool) error {
	for k := range marcados {
		if telaPorKey[k].Grupo != GrupoMapa {
			return msgErro("item do mapa inválido: %s", k)
		}
	}
	return s.Write(ctx, actor, func(tx *Tx) error {
		tx.SetKind("usuarios")
		var nome, acessos string
		if err := tx.QueryRowContext(ctx, "SELECT nome, acessos FROM usuarios WHERE id = ?", id).Scan(&nome, &acessos); err != nil {
			return ErrNotFound
		}
		grade := ParseAcessos(acessos)
		var antes, depois []string
		for _, t := range ItensMapa() {
			if grade[t.Key] > 0 {
				antes = append(antes, t.Nome)
			}
			if marcados[t.Key] {
				grade[t.Key] = Visualizacao
				depois = append(depois, t.Nome)
			} else {
				delete(grade, t.Key)
			}
		}
		if strings.Join(antes, ", ") == strings.Join(depois, ", ") {
			return nil
		}
		if _, err := tx.ExecContext(ctx, "UPDATE usuarios SET acessos = ?, atualizado_em = ? WHERE id = ?", FormatAcessos(grade), fmtTime(tx.now), id); err != nil {
			return err
		}
		lista := func(xs []string) string {
			if len(xs) == 0 {
				return "Mapa de Entregas: nada"
			}
			return "Mapa de Entregas: " + strings.Join(xs, ", ")
		}
		return tx.Audit(AuditEntry{Acao: "usuario", Campo: "acesso", Detalhe: nome, Antes: lista(antes), Depois: lista(depois)})
	})
}

// DefinirNivel muda o nível de uma tela de um usuário (com auditoria).
func (s *Store) DefinirNivel(ctx context.Context, actor Actor, id int64, tela string, nivel int) error {
	t, ok := telaPorKey[tela]
	if !ok || !t.NivelValido(nivel) {
		return msgErro("nível inválido em %s", tela)
	}
	return s.Write(ctx, actor, func(tx *Tx) error {
		tx.SetKind("usuarios")
		var nome, acessos string
		if err := tx.QueryRowContext(ctx, "SELECT nome, acessos FROM usuarios WHERE id = ?", id).Scan(&nome, &acessos); err != nil {
			return ErrNotFound
		}
		grade := ParseAcessos(acessos)
		if grade[tela] == nivel {
			return nil
		}
		antes := grade[tela]
		grade[tela] = nivel
		if _, err := tx.ExecContext(ctx, "UPDATE usuarios SET acessos = ?, atualizado_em = ? WHERE id = ?", FormatAcessos(grade), fmtTime(tx.now), id); err != nil {
			return err
		}
		return tx.Audit(AuditEntry{Acao: "usuario", Campo: "acesso", Detalhe: nome,
			Antes: t.Nome + ": " + NomeNivel(antes), Depois: t.Nome + ": " + NomeNivel(nivel)})
	})
}

// outroGestor: há outro usuário ativo, com senha, com acesso total a
// Usuários (além de id).
func (tx *Tx) outroGestor(id int64) error {
	var n int
	if err := tx.QueryRowContext(tx.ctx, `SELECT COUNT(*) FROM usuarios WHERE id <> ? AND ativo = 1 AND senha_hash IS NOT NULL
		AND (';' || acessos || ';') LIKE '%;admin_usuarios=3;%'`, id).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return msgErro("este é o único usuário ativo com acesso total a Usuários; libere esse acesso para outro antes")
	}
	return nil
}

// DeleteUser apaga o usuário e as sessões dele. O histórico (auditoria)
// continua com o nome. Não apaga o último gestor de usuários.
func (s *Store) DeleteUser(ctx context.Context, actor Actor, id int64) (*User, error) {
	u, err := s.UserByID(ctx, id)
	if err != nil {
		return nil, err
	}
	err = s.Write(ctx, actor, func(tx *Tx) error {
		tx.SetKind("usuarios")
		if gestor(u.Acessos) && u.Ativo && !u.SemSenha {
			if err := tx.outroGestor(id); err != nil {
				return err
			}
		}
		res, err := tx.ExecContext(ctx, "DELETE FROM usuarios WHERE id = ?", id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return tx.Audit(AuditEntry{Acao: "usuario", Campo: "excluir", Detalhe: u.Nome,
			Antes: u.Login + " (" + NomeModelo(u.Perfil) + " · " + DescreverAcessos(u.Acessos) + ")", Depois: "excluído"})
	})
	return u, err
}

func boolTxt(ativo bool) string {
	if ativo {
		return " (ativo)"
	}
	return " (inativo)"
}

// SetPassword troca a senha e encerra as outras sessões do usuário.
func (s *Store) SetPassword(ctx context.Context, actor Actor, id int64, senha string, trocarNoProximo bool, manterToken string) error {
	if err := ValidatePassword(senha); err != nil {
		return err
	}
	h, err := hashPassword(senha)
	if err != nil {
		return err
	}
	return s.Write(ctx, actor, func(tx *Tx) error {
		tx.SetKind("usuarios")
		// Senha nova libera o login bloqueado por senhas erradas.
		res, err := tx.ExecContext(ctx, "UPDATE usuarios SET senha_hash = ?, trocar_senha = ?, login_erros = 0, login_erro_em = NULL, bloqueado_ate = NULL, atualizado_em = ? WHERE id = ?",
			h, trocarNoProximo, fmtTime(tx.now), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessoes WHERE usuario_id = ? AND token_hash <> ?", id, tokenHash(manterToken)); err != nil {
			return err
		}
		return tx.Audit(AuditEntry{Acao: "usuario", Campo: "senha", Detalhe: "senha redefinida"})
	})
}

// Authenticate confere login e senha. Quem ainda não tem senha não entra
// (a mesma recusa da senha errada): cadastra a senha com o código de convite.
func (s *Store) Authenticate(ctx context.Context, login, senha string) (*User, error) {
	var hash sql.NullString
	u, err := scanUser(s.r.QueryRowContext(ctx, "SELECT "+userCols+", senha_hash FROM usuarios WHERE login = ?", strings.TrimSpace(login)), &hash)
	if err != nil || !hash.Valid {
		bcrypt.CompareHashAndPassword(dummyHash, []byte(senha))
		return nil, ErrCredenciais
	}
	if bcrypt.CompareHashAndPassword([]byte(hash.String), []byte(senha)) != nil || !u.Ativo {
		return nil, ErrCredenciais
	}
	return u, nil
}

// ── Bloqueio do login por senhas erradas (01/12/2026) ──
//
// LoginMaxErros senhas erradas seguidas para o mesmo usuário (em até
// LoginBloqueio entre uma e outra), de qualquer IP, bloqueiam o login dele
// por LoginBloqueio. A contagem fica no banco (antes, só na memória do
// servidor e por IP: reiniciar zerava, e vários IPs testavam senhas à
// vontade). Cada senha errada e cada bloqueio vão para a auditoria, com o
// IP. Senha nova (do gestor, da troca ou do código de convite) e o botão
// Liberar login do gestor desfazem o bloqueio.

const (
	LoginMaxErros = 5
	LoginBloqueio = 15 * time.Minute
)

// LoginBloqueado: o login do usuário está bloqueado até Ate.
type LoginBloqueado struct{ Ate time.Time }

func (e *LoginBloqueado) Error() string {
	return "login bloqueado até " + e.Ate.In(domain.Loc).Format("15:04")
}

// Bloqueado: o login está bloqueado agora por senhas erradas.
func (u *User) Bloqueado() bool {
	return u != nil && u.BloqueadoAte != nil && u.BloqueadoAte.After(domain.Now())
}

// Entrar confere login e senha na tela de entrada, com o bloqueio por
// senhas erradas: ErrCredenciais (login inexistente, inativo, sem senha ou
// senha errada) ou *LoginBloqueado (login bloqueado, também na senha errada
// que bloqueia). ip vai para a auditoria.
func (s *Store) Entrar(ctx context.Context, login, senha, ip string) (*User, error) {
	var hash sql.NullString
	u, err := scanUser(s.r.QueryRowContext(ctx, "SELECT "+userCols+", senha_hash FROM usuarios WHERE login = ?", strings.TrimSpace(login)), &hash)
	if err != nil || !hash.Valid || !u.Ativo {
		bcrypt.CompareHashAndPassword(dummyHash, []byte(senha))
		return nil, ErrCredenciais
	}
	agora := domain.Now()
	// A tentativa é contada antes de conferir a senha: muitas ao mesmo
	// tempo não passam do limite (só as LoginMaxErros primeiras chegam ao
	// bcrypt). Bloqueado, não conta nem confere.
	var erros int
	err = s.w.QueryRowContext(ctx, `UPDATE usuarios SET
		login_erros = CASE WHEN login_erro_em IS NULL OR login_erro_em < ? THEN 1 ELSE login_erros + 1 END,
		login_erro_em = ?
		WHERE id = ? AND (bloqueado_ate IS NULL OR bloqueado_ate <= ?) RETURNING login_erros`,
		fmtTime(agora.Add(-LoginBloqueio)), fmtTime(agora), u.ID, fmtTime(agora)).Scan(&erros)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, s.bloqueioAtual(ctx, u.ID, agora)
	}
	if err != nil {
		return nil, err
	}
	if erros > LoginMaxErros {
		// Chegou junto com as que esgotaram o limite: bloqueia sem conferir.
		if _, err := s.w.ExecContext(ctx, "UPDATE usuarios SET bloqueado_ate = ? WHERE id = ? AND (bloqueado_ate IS NULL OR bloqueado_ate <= ?)",
			fmtTime(agora.Add(LoginBloqueio)), u.ID, fmtTime(agora)); err != nil {
			return nil, err
		}
		return nil, s.bloqueioAtual(ctx, u.ID, agora)
	}
	if bcrypt.CompareHashAndPassword([]byte(hash.String), []byte(senha)) == nil {
		if _, err := s.w.ExecContext(ctx, "UPDATE usuarios SET login_erros = 0, login_erro_em = NULL, bloqueado_ate = NULL WHERE id = ?", u.ID); err != nil {
			return nil, err
		}
		u.BloqueadoAte = nil
		return u, nil
	}
	var bloqueio *LoginBloqueado
	err = s.Write(ctx, Actor{Nome: "sistema"}, func(tx *Tx) error {
		tx.SetKind("usuarios")
		if err := tx.Audit(AuditEntry{Acao: "usuario", Campo: "login", Detalhe: u.Nome,
			Depois: "senha errada (" + strconv.Itoa(erros) + " de " + strconv.Itoa(LoginMaxErros) + "), IP " + ip}); err != nil {
			return err
		}
		if erros < LoginMaxErros {
			return nil
		}
		ate := agora.Add(LoginBloqueio)
		if _, err := tx.ExecContext(ctx, "UPDATE usuarios SET bloqueado_ate = ? WHERE id = ?", fmtTime(ate), u.ID); err != nil {
			return err
		}
		bloqueio = &LoginBloqueado{Ate: ate}
		return tx.Audit(AuditEntry{Acao: "usuario", Campo: "login", Detalhe: u.Nome,
			Depois: "login bloqueado até " + ate.In(domain.Loc).Format("02/01 15:04") + " depois de " + strconv.Itoa(LoginMaxErros) + " senhas erradas seguidas"})
	})
	if err != nil {
		return nil, err
	}
	if bloqueio != nil {
		return nil, bloqueio
	}
	return nil, ErrCredenciais
}

// bloqueioAtual: o bloqueio gravado do usuário (para a mensagem).
func (s *Store) bloqueioAtual(ctx context.Context, id int64, agora time.Time) error {
	var ate sql.NullString
	if err := s.w.QueryRowContext(ctx, "SELECT bloqueado_ate FROM usuarios WHERE id = ?", id).Scan(&ate); err != nil {
		return err
	}
	t, ok := domain.ParseDBTime(ate.String)
	if !ok {
		t = agora.Add(LoginBloqueio)
	}
	return &LoginBloqueado{Ate: t}
}

// LiberarLogin desfaz o bloqueio por senhas erradas (botão Liberar login do
// gestor de usuários), com auditoria. Sem bloqueio, não grava nada.
func (s *Store) LiberarLogin(ctx context.Context, actor Actor, id int64) error {
	return s.Write(ctx, actor, func(tx *Tx) error {
		tx.SetKind("usuarios")
		var nome string
		var ate sql.NullString
		if err := tx.QueryRowContext(ctx, "SELECT nome, bloqueado_ate FROM usuarios WHERE id = ?", id).Scan(&nome, &ate); err != nil {
			return ErrNotFound
		}
		if t, ok := domain.ParseDBTime(ate.String); !ok || !t.After(tx.now) {
			return msgErro("o login de %s não está bloqueado", nome)
		}
		if _, err := tx.ExecContext(ctx, "UPDATE usuarios SET login_erros = 0, login_erro_em = NULL, bloqueado_ate = NULL WHERE id = ?", id); err != nil {
			return err
		}
		return tx.Audit(AuditEntry{Acao: "usuario", Campo: "login", Detalhe: nome, Antes: "bloqueado por senhas erradas", Depois: "login liberado"})
	})
}

// ── Código de convite (01/12/2026) ──
//
// O usuário só cadastra a própria senha (primeiro acesso ou senha
// esquecida) com o código que o gestor de usuários gera para ele: antes,
// quem soubesse o login de um usuário sem senha cadastrava a senha e
// tomava a conta. O código vale ConviteValidade e uma única vez; no banco
// fica só o hash. Com ConviteMaxErros códigos errados para o usuário, o
// código é cancelado.

const (
	ConviteValidade = 30 * time.Minute
	ConviteMaxErros = 10
	// conviteLetras: sem 0/O, 1/I/L e U/V, que se confundem ao ditar ou ler.
	conviteLetras  = "23456789ABCDEFGHJKMNPQRSTWXYZ"
	conviteTamanho = 10 // ~48 bits
)

// Convite: o código gerado (só aparece uma vez, para o gestor passar ao
// usuário) e até quando ele vale.
type Convite struct {
	Codigo string // formatado: XXXXX-XXXXX
	Expira time.Time
}

// ConvitePendente: há um código de convite valendo para o usuário.
func (u *User) ConvitePendente() bool {
	return u != nil && u.ConviteExpira != nil && u.ConviteExpira.After(domain.Now())
}

// NormalizarConvite tira espaços e hífens e põe em maiúsculas o código
// digitado.
func NormalizarConvite(c string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(c) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func novoCodigoConvite() string {
	n := len(conviteLetras)
	limite := 256 - 256%n // sem viés: descarta os bytes acima do último múltiplo
	out := make([]byte, 0, conviteTamanho)
	buf := make([]byte, 32)
	for len(out) < conviteTamanho {
		if _, err := rand.Read(buf); err != nil {
			panic(err)
		}
		for _, b := range buf {
			if int(b) < limite && len(out) < conviteTamanho {
				out = append(out, conviteLetras[int(b)%n])
			}
		}
	}
	return string(out)
}

// GerarConvite cria o código de convite do usuário (o anterior deixa de
// valer). A senha atual, se houver, continua valendo até o código ser usado.
func (s *Store) GerarConvite(ctx context.Context, actor Actor, id int64) (*Convite, error) {
	codigo := novoCodigoConvite()
	var c *Convite
	err := s.Write(ctx, actor, func(tx *Tx) error {
		tx.SetKind("usuarios")
		var nome string
		var ativo bool
		if err := tx.QueryRowContext(ctx, "SELECT nome, ativo FROM usuarios WHERE id = ?", id).Scan(&nome, &ativo); err != nil {
			return ErrNotFound
		}
		if !ativo {
			return msgErro("ative o usuário antes de gerar o código de convite")
		}
		expira := tx.now.Add(ConviteValidade)
		if _, err := tx.ExecContext(ctx, "UPDATE usuarios SET convite_hash = ?, convite_expira = ?, convite_erros = 0, atualizado_em = ? WHERE id = ?",
			tokenHash(codigo), fmtTime(expira), fmtTime(tx.now), id); err != nil {
			return err
		}
		c = &Convite{Codigo: codigo[:5] + "-" + codigo[5:], Expira: expira.In(domain.Loc)}
		return tx.Audit(AuditEntry{Acao: "usuario", Campo: "convite", Detalhe: nome,
			Depois: "código de convite gerado (vale até " + c.Expira.Format("02/01 15:04") + ")"})
	})
	if err != nil {
		return nil, err
	}
	return c, nil
}

// UsarConvite confere login e código de convite e grava a senha que o
// próprio usuário escolheu: o código deixa de valer e as sessões abertas do
// usuário são encerradas. Login ou código que não confere, vencido ou já
// usado: ErrConvite, sem dizer qual. O bcrypt só roda com o código certo.
func (s *Store) UsarConvite(ctx context.Context, login, codigo, senha string) (*User, error) {
	if err := ValidatePassword(senha); err != nil {
		return nil, err
	}
	var id int64
	var ativo bool
	var hash, expira sql.NullString
	var erros int
	if err := s.r.QueryRowContext(ctx, "SELECT id, ativo, convite_hash, convite_expira, convite_erros FROM usuarios WHERE login = ?",
		strings.TrimSpace(login)).Scan(&id, &ativo, &hash, &expira, &erros); err != nil {
		return nil, ErrConvite
	}
	vence, ok := domain.ParseDBTime(expira.String)
	if !ativo || !hash.Valid || !ok || !vence.After(domain.Now()) {
		return nil, ErrConvite
	}
	if subtle.ConstantTimeCompare([]byte(tokenHash(NormalizarConvite(codigo))), []byte(hash.String)) != 1 {
		s.erroConvite(ctx, id, hash.String)
		return nil, ErrConvite
	}
	h, err := hashPassword(senha)
	if err != nil {
		return nil, err
	}
	u, err := s.UserByID(ctx, id)
	if err != nil {
		return nil, err
	}
	err = s.Write(ctx, u.Actor(), func(tx *Tx) error {
		tx.SetKind("usuarios")
		// O código é conferido de novo na gravação: dois envios ao mesmo
		// tempo não usam o mesmo código duas vezes.
		res, err := tx.ExecContext(ctx, `UPDATE usuarios SET senha_hash = ?, trocar_senha = 0, convite_hash = NULL, convite_expira = NULL,
			convite_erros = 0, login_erros = 0, login_erro_em = NULL, bloqueado_ate = NULL, atualizado_em = ?
			WHERE id = ? AND ativo = 1 AND convite_hash = ?`, h, fmtTime(tx.now), id, hash.String)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrConvite
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessoes WHERE usuario_id = ?", id); err != nil {
			return err
		}
		return tx.Audit(AuditEntry{Acao: "usuario", Campo: "senha", Detalhe: "senha cadastrada pelo próprio usuário com o código de convite"})
	})
	if err != nil {
		return nil, err
	}
	u.SemSenha, u.TrocarSenha, u.ConviteExpira, u.BloqueadoAte = false, false, nil, nil
	return u, nil
}

// erroConvite conta um código errado para o usuário; no limite, cancela o
// código (com auditoria).
func (s *Store) erroConvite(ctx context.Context, id int64, hash string) {
	_ = s.Write(ctx, Actor{Nome: "sistema"}, func(tx *Tx) error {
		tx.SetKind("usuarios")
		var erros int
		var nome string
		if err := tx.QueryRowContext(ctx, "UPDATE usuarios SET convite_erros = convite_erros + 1 WHERE id = ? AND convite_hash = ? RETURNING convite_erros, nome",
			id, hash).Scan(&erros, &nome); err != nil {
			return nil // outro código no meio-tempo: nada a contar
		}
		if erros < ConviteMaxErros {
			return nil
		}
		if _, err := tx.ExecContext(ctx, "UPDATE usuarios SET convite_hash = NULL, convite_expira = NULL WHERE id = ?", id); err != nil {
			return err
		}
		return tx.Audit(AuditEntry{Acao: "usuario", Campo: "convite", Detalhe: nome,
			Depois: "código de convite cancelado depois de " + strconv.Itoa(ConviteMaxErros) + " códigos errados"})
	})
}

// CreateSession abre uma sessão e devolve o token (só o hash fica no banco).
func (s *Store) CreateSession(ctx context.Context, u *User, ttl time.Duration, ip, agente string) (string, error) {
	token := randomToken(32)
	csrf := randomToken(24)
	now := domain.Now()
	if len(agente) > 300 {
		agente = agente[:300]
	}
	_, err := s.w.ExecContext(ctx, `INSERT INTO sessoes (token_hash, usuario_id, csrf, criada_em, expira_em, ultimo_uso, ip, agente)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, tokenHash(token), u.ID, csrf, fmtTime(now), fmtTime(now.Add(ttl)), fmtTime(now), ip, agente)
	if err != nil {
		return "", err
	}
	_, _ = s.w.ExecContext(ctx, "UPDATE usuarios SET ultimo_login = ? WHERE id = ?", fmtTime(now), u.ID)
	_, _ = s.w.ExecContext(ctx, "DELETE FROM sessoes WHERE expira_em < ?", fmtTime(now))
	return token, nil
}

// SessionByToken valida o token e devolve a sessão.
func (s *Store) SessionByToken(ctx context.Context, token string) (*Session, error) {
	if token == "" {
		return nil, ErrNotFound
	}
	row := s.r.QueryRowContext(ctx, `SELECT u.id, u.login, u.nome, u.perfil, u.ativo, u.trocar_senha, u.ultimo_login, u.criado_em,
		u.acessos, u.apresentacoes, s.csrf, s.expira_em FROM sessoes s JOIN usuarios u ON u.id = s.usuario_id WHERE s.token_hash = ?`, tokenHash(token))
	u := &User{}
	var ultimo sql.NullString
	var criado, acessos, csrf, expira string
	if err := row.Scan(&u.ID, &u.Login, &u.Nome, &u.Perfil, &u.Ativo, &u.TrocarSenha, &ultimo, &criado, &acessos, &u.Apresentacoes, &csrf, &expira); err != nil {
		return nil, ErrNotFound
	}
	u.Acessos = ParseAcessos(acessos)
	exp, _ := domain.ParseDBTime(expira)
	if !u.Ativo || domain.Now().After(exp) {
		return nil, ErrNotFound
	}
	return &Session{User: u, CSRF: csrf, ExpiraEm: exp}, nil
}

// DeleteSession encerra a sessão (logout).
func (s *Store) DeleteSession(ctx context.Context, token string) error {
	_, err := s.w.ExecContext(ctx, "DELETE FROM sessoes WHERE token_hash = ?", tokenHash(token))
	return err
}

// UserByLogin busca um usuário pelo login.
func (s *Store) UserByLogin(ctx context.Context, login string) (*User, error) {
	u, err := scanUser(s.r.QueryRowContext(ctx, "SELECT "+userCols+" FROM usuarios WHERE login = ?", strings.TrimSpace(login)))
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	return u, err
}

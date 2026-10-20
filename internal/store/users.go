package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"time"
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
)

// PerfilValido: um dos quatro perfis.
func PerfilValido(p string) bool {
	switch p {
	case PerfilAdmin, PerfilOperador, PerfilVisualizacao, PerfilVisualizacaoRelatorios:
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
	SemSenha    bool // cadastrado sem senha: cria a própria no primeiro acesso
	UltimoLogin *time.Time
	CriadoEm    time.Time
}

// IsAdmin: perfil administrador.
func (u *User) IsAdmin() bool { return u != nil && u.Perfil == PerfilAdmin }

// IsVisualizacao: perfis só de consulta (Visualização e Visualização +
// Relatórios): sem painel, edição, importação, exportação e administração.
func (u *User) IsVisualizacao() bool {
	return u != nil && (u.Perfil == PerfilVisualizacao || u.Perfil == PerfilVisualizacaoRelatorios)
}

// VeMapa: administrador e os perfis de visualização.
func (u *User) VeMapa() bool { return u.IsAdmin() || u.IsVisualizacao() }

// VeRelatorios: a equipe (administrador e operador) e Visualização + Relatórios.
func (u *User) VeRelatorios() bool {
	return u != nil && (!u.IsVisualizacao() || u.Perfil == PerfilVisualizacaoRelatorios)
}

// PerfilNome é o nome do perfil nas telas.
func (u *User) PerfilNome() string {
	switch {
	case u.IsAdmin():
		return "administrador"
	case u.Perfil == PerfilVisualizacaoRelatorios:
		return "visualização + relatórios"
	case u.IsVisualizacao():
		return "visualização"
	}
	return "operador"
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

// ErrSemSenha: o usuário existe e está ativo, mas ainda não cadastrou senha.
var ErrSemSenha = errors.New("usuário sem senha cadastrada")

// ErrSenhaJaCadastrada: o cadastro de primeiro acesso chegou depois de a
// senha já ter sido criada (outra aba ou outra pessoa).
var ErrSenhaJaCadastrada = errors.New("a senha deste usuário já foi cadastrada")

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

const userCols = "id, login, nome, perfil, ativo, trocar_senha, senha_hash IS NULL, ultimo_login, criado_em"

func scanUser(sc rowScanner, extra ...any) (*User, error) {
	u := &User{}
	var ultimo sql.NullString
	var criado string
	dest := append([]any{&u.ID, &u.Login, &u.Nome, &u.Perfil, &u.Ativo, &u.TrocarSenha, &u.SemSenha, &ultimo, &criado}, extra...)
	if err := sc.Scan(dest...); err != nil {
		return nil, err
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
// cria a própria no primeiro acesso.
func (s *Store) CreateUser(ctx context.Context, actor Actor, login, nome, senha, perfil string, trocarSenha bool) (*User, error) {
	login = strings.TrimSpace(login)
	nome = strings.TrimSpace(nome)
	if login == "" || nome == "" {
		return nil, msgErro("informe login e nome")
	}
	if !PerfilValido(perfil) {
		return nil, msgErro("perfil inválido")
	}
	// Administrador sempre nasce com senha (pode ser provisória): sem ela,
	// quem soubesse o login criaria a senha no primeiro acesso e entraria
	// como administrador.
	if senha == "" && perfil == PerfilAdmin {
		return nil, msgErro("administrador precisa ser cadastrado com senha (pode ser provisória, com troca no primeiro acesso)")
	}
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
		res, err := tx.ExecContext(ctx, `INSERT INTO usuarios (login, nome, senha_hash, perfil, ativo, trocar_senha, criado_em, atualizado_em)
			VALUES (?, ?, ?, ?, 1, ?, ?, ?)`, login, nome, hash, perfil, trocarSenha, now, now)
		if err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return msgErro("já existe um usuário com esse login")
			}
			return err
		}
		id, _ = res.LastInsertId()
		depois := login + " (" + perfil + ")"
		if !hash.Valid {
			depois += " sem senha: cadastra no primeiro acesso"
		}
		return tx.Audit(AuditEntry{Acao: "usuario", Campo: "criar", Depois: depois})
	})
	if err != nil {
		return nil, err
	}
	return s.UserByID(ctx, id)
}

// UpdateUser altera nome, perfil e situação. Impede que o último admin
// ativo perca o acesso.
func (s *Store) UpdateUser(ctx context.Context, actor Actor, id int64, nome, perfil string, ativo bool) error {
	if !PerfilValido(perfil) {
		return msgErro("perfil inválido")
	}
	nome = strings.TrimSpace(nome)
	if nome == "" {
		return msgErro("informe o nome")
	}
	return s.Write(ctx, actor, func(tx *Tx) error {
		tx.SetKind("usuarios")
		var antesPerfil string
		var antesAtivo, antesSemSenha bool
		if err := tx.QueryRowContext(ctx, "SELECT perfil, ativo, senha_hash IS NULL FROM usuarios WHERE id = ?", id).Scan(&antesPerfil, &antesAtivo, &antesSemSenha); err != nil {
			return ErrNotFound
		}
		if perfil == PerfilAdmin && antesSemSenha {
			return msgErro("cadastre uma senha para este usuário antes de torná-lo administrador")
		}
		// Administrador sem senha cadastrada não conta: ainda não entrou, e
		// deixá-lo como o único faria o sistema depender de um primeiro acesso.
		if antesPerfil == PerfilAdmin && antesAtivo && !antesSemSenha && (perfil != PerfilAdmin || !ativo) {
			var admins int
			if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM usuarios WHERE perfil = 'admin' AND ativo = 1 AND senha_hash IS NOT NULL").Scan(&admins); err != nil {
				return err
			}
			if admins <= 1 {
				return msgErro("este é o único administrador ativo; cadastre outro antes")
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE usuarios SET nome = ?, perfil = ?, ativo = ?, atualizado_em = ? WHERE id = ?",
			nome, perfil, ativo, fmtTime(tx.now), id); err != nil {
			return err
		}
		if !ativo {
			if _, err := tx.ExecContext(ctx, "DELETE FROM sessoes WHERE usuario_id = ?", id); err != nil {
				return err
			}
		}
		return tx.Audit(AuditEntry{Acao: "usuario", Campo: "alterar", Detalhe: nome,
			Antes: antesPerfil + boolTxt(antesAtivo), Depois: perfil + boolTxt(ativo)})
	})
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
		res, err := tx.ExecContext(ctx, "UPDATE usuarios SET senha_hash = ?, trocar_senha = ?, atualizado_em = ? WHERE id = ?",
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

// Authenticate confere login e senha. Um usuário ativo que ainda não tem
// senha volta com ErrSemSenha (e o próprio usuário), para a tela de cadastro.
func (s *Store) Authenticate(ctx context.Context, login, senha string) (*User, error) {
	var hash sql.NullString
	u, err := scanUser(s.r.QueryRowContext(ctx, "SELECT "+userCols+", senha_hash FROM usuarios WHERE login = ?", strings.TrimSpace(login)), &hash)
	if err != nil {
		bcrypt.CompareHashAndPassword(dummyHash, []byte(senha))
		return nil, ErrCredenciais
	}
	if !hash.Valid {
		bcrypt.CompareHashAndPassword(dummyHash, []byte(senha))
		// Administrador nunca cadastra a senha pelo primeiro acesso (cadastro
		// antigo sem senha): outro administrador redefine a senha dele.
		if !u.Ativo || u.Perfil == PerfilAdmin {
			return nil, ErrCredenciais
		}
		return u, ErrSemSenha
	}
	if bcrypt.CompareHashAndPassword([]byte(hash.String), []byte(senha)) != nil || !u.Ativo {
		return nil, ErrCredenciais
	}
	return u, nil
}

// SetFirstPassword grava a senha que o próprio usuário escolheu no primeiro
// acesso. Só vale enquanto ele está ativo e sem senha: se a senha já foi
// criada nesse meio-tempo, devolve ErrSenhaJaCadastrada e não altera nada.
func (s *Store) SetFirstPassword(ctx context.Context, id int64, senha string) error {
	if err := ValidatePassword(senha); err != nil {
		return err
	}
	h, err := hashPassword(senha)
	if err != nil {
		return err
	}
	u, err := s.UserByID(ctx, id)
	if err != nil {
		return err
	}
	return s.Write(ctx, u.Actor(), func(tx *Tx) error {
		tx.SetKind("usuarios")
		res, err := tx.ExecContext(ctx, "UPDATE usuarios SET senha_hash = ?, trocar_senha = 0, atualizado_em = ? WHERE id = ? AND ativo = 1 AND senha_hash IS NULL AND perfil <> 'admin'",
			h, fmtTime(tx.now), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrSenhaJaCadastrada
		}
		return tx.Audit(AuditEntry{Acao: "usuario", Campo: "senha", Detalhe: "senha cadastrada pelo próprio usuário no primeiro acesso"})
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
		s.csrf, s.expira_em FROM sessoes s JOIN usuarios u ON u.id = s.usuario_id WHERE s.token_hash = ?`, tokenHash(token))
	u := &User{}
	var ultimo sql.NullString
	var criado, csrf, expira string
	if err := row.Scan(&u.ID, &u.Login, &u.Nome, &u.Perfil, &u.Ativo, &u.TrocarSenha, &ultimo, &criado, &csrf, &expira); err != nil {
		return nil, ErrNotFound
	}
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

package banco

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"aslam/internal/domain"
	"aslam/internal/wms"
)

// ─────────────────────────────────────────────────────────────
//  _CONFIG
// ─────────────────────────────────────────────────────────────

// ExpiraManutencao: sem sinal do administrador por este tempo, o bloqueio
// cai sozinho (o "heartbeat" da planilha).
const ExpiraManutencao = 15 * time.Minute

// Manutencao: modo em que só o administrador altera.
type Manutencao struct {
	Ativa  bool
	Por    string
	Motivo string
	Em     time.Time
	Sinal  time.Time // último sinal da tela do administrador
}

// Vigente: ativa e com sinal recente.
func (m Manutencao) Vigente(agora time.Time) bool {
	return m.Ativa && !m.Sinal.IsZero() && agora.Sub(m.Sinal) <= ExpiraManutencao
}

// Config: os parâmetros gerais.
type Config struct {
	UnidadePadrao        string
	Metas                wms.Metas
	BloquearForaGrupo    bool
	RetroativaDias       int
	EmailAdmin           string
	IntervaloVerificacao int // segundos
	Manutencao           Manutencao
	Bruto                map[string]string
}

// Parametros editáveis na tela, na ordem da aba _CONFIG.
var Parametros = []struct {
	Chave, Rotulo, Obs string
	Tipo               string // texto, numero, simnao, unidade, email
}{
	{"unidade_padrao", "Unidade padrão", "Sugerida no cadastro de nova carga", "unidade"},
	{"meta_permanencia_h", "Meta permanência (horas)", "Acima disso a permanência fica vermelha", "numero"},
	{"meta_embarque_h", "Meta embarque (horas)", "Do início ao fim do embarque", "numero"},
	{"meta_documentacao_h", "Meta documentação (horas)", "Do faturamento à liberação", "numero"},
	{"bloquear_fora_grupo", "Bloquear edição fora do grupo", "SIM = recusa a alteração não autorizada; NÃO = aceita e marca no log", "simnao"},
	{"edicao_retroativa_dias", "Permitir edição retroativa (dias)", "Cargas mais antigas ficam somente leitura (exceto administrador); a Saída continua liberada a quem registra esse campo", "numero"},
	{"email_admin", "E-mail administrador", "Para o aviso de tentativa de edição indevida (o envio de e-mail ainda não existe; as tentativas ficam no Log)", "email"},
	{"intervalo_verificacao_s", "Intervalo de verificação (seg)", "De quanto em quanto tempo a tela confere a manutenção", "numero"},
}

func num(s string, def float64) float64 {
	f, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(s), ",", "."), 64)
	if err != nil {
		return def
	}
	return f
}

// Config lê os parâmetros.
func (b *Banco) Config(ctx context.Context) (*Config, error) {
	rows, err := b.r.QueryContext(ctx, "SELECT chave, valor FROM config")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		m[k] = v
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return ParseConfig(m), nil
}

// ParseConfig interpreta os valores gravados (com os padrões da planilha).
func ParseConfig(m map[string]string) *Config {
	c := &Config{
		Bruto:         m,
		UnidadePadrao: m["unidade_padrao"],
		Metas: wms.Metas{
			Permanencia:  num(m["meta_permanencia_h"], 6),
			Embarque:     num(m["meta_embarque_h"], 3),
			Documentacao: num(m["meta_documentacao_h"], 2),
		},
		BloquearForaGrupo:    m["bloquear_fora_grupo"] != "NÃO",
		RetroativaDias:       int(num(m["edicao_retroativa_dias"], 2)),
		EmailAdmin:           m["email_admin"],
		IntervaloVerificacao: int(num(m["intervalo_verificacao_s"], 45)),
		Manutencao: Manutencao{
			Ativa:  m["manutencao_ativa"] == "SIM",
			Por:    m["manutencao_por"],
			Motivo: m["manutencao_motivo"],
			Em:     lerHora(m["manutencao_em"]),
			Sinal:  lerHora(m["manutencao_sinal"]),
		},
	}
	if c.IntervaloVerificacao < 10 {
		c.IntervaloVerificacao = 10
	}
	return c
}

func (tx *Tx) setConfig(k, v string) error {
	_, err := tx.ExecContext(tx.ctx, "INSERT INTO config (chave, valor) VALUES (?, ?) ON CONFLICT(chave) DO UPDATE SET valor = excluded.valor", k, v)
	return err
}

// Config lê os parâmetros dentro da transação.
func (tx *Tx) Config() (map[string]string, error) {
	rows, err := tx.QueryContext(tx.ctx, "SELECT chave, valor FROM config")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		m[k] = v
	}
	return m, rows.Err()
}

// SalvarConfig grava os parâmetros que mudaram, com log de cada um.
func (tx *Tx) SalvarConfig(novos map[string]string) error {
	atual, err := tx.Config()
	if err != nil {
		return err
	}
	for _, p := range Parametros {
		v, ok := novos[p.Chave]
		if !ok || v == atual[p.Chave] {
			continue
		}
		if err := tx.setConfig(p.Chave, v); err != nil {
			return err
		}
		if err := tx.Registrar(LinhaLog{Campo: p.Rotulo, Anterior: atual[p.Chave], Novo: v, Resultado: ResConfig}); err != nil {
			return err
		}
		tx.marcar("config")
	}
	return nil
}

// IniciarManutencao: só o administrador altera até encerrar (ou o sinal expirar).
func (tx *Tx) IniciarManutencao(motivo string) error {
	agora := fmtHora(tx.agora)
	for k, v := range map[string]string{"manutencao_ativa": "SIM", "manutencao_por": tx.autor.Login,
		"manutencao_em": agora, "manutencao_sinal": agora, "manutencao_motivo": motivo} {
		if err := tx.setConfig(k, v); err != nil {
			return err
		}
	}
	tx.marcar("config")
	return tx.Registrar(LinhaLog{Campo: "Modo manutenção", Anterior: "NÃO", Novo: "SIM", Resultado: ResConfig, Detalhe: motivo})
}

// EncerrarManutencao libera a edição para todos.
func (tx *Tx) EncerrarManutencao(detalhe string) error {
	for _, k := range []string{"manutencao_por", "manutencao_em", "manutencao_sinal", "manutencao_motivo"} {
		if err := tx.setConfig(k, ""); err != nil {
			return err
		}
	}
	if err := tx.setConfig("manutencao_ativa", "NÃO"); err != nil {
		return err
	}
	tx.marcar("config")
	return tx.Registrar(LinhaLog{Campo: "Modo manutenção", Anterior: "SIM", Novo: "NÃO", Resultado: ResConfig, Detalhe: detalhe})
}

// SinalManutencao renova o bloqueio enquanto a tela do administrador
// que o abriu continua aberta. Sem evento e sem log: é só o "estou aqui".
func (b *Banco) SinalManutencao(ctx context.Context, login string) (bool, error) {
	res, err := b.w.ExecContext(ctx, `UPDATE config SET valor = ? WHERE chave = 'manutencao_sinal'
		AND (SELECT valor FROM config WHERE chave = 'manutencao_ativa') = 'SIM'
		AND (SELECT valor FROM config WHERE chave = 'manutencao_por') = ? COLLATE NOCASE`, fmtHora(domain.Now()), login)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// ─────────────────────────────────────────────────────────────
//  _LISTAS
// ─────────────────────────────────────────────────────────────

// ItemLista é um valor de lista do cadastro.
type ItemLista struct {
	ID    int64
	Lista string
	Valor string
	Ativo bool
}

// Listas: todos os itens, por lista, em ordem alfabética.
func (b *Banco) Listas(ctx context.Context) (map[string][]ItemLista, error) {
	rows, err := b.r.QueryContext(ctx, "SELECT id, lista, valor, ativo FROM listas ORDER BY lista, valor COLLATE NOCASE")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]ItemLista{}
	for rows.Next() {
		var it ItemLista
		if err := rows.Scan(&it.ID, &it.Lista, &it.Valor, &it.Ativo); err != nil {
			return nil, err
		}
		out[it.Lista] = append(out[it.Lista], it)
	}
	return out, rows.Err()
}

// Ativos: só os valores ativos de cada lista (validação e sugestões).
func (b *Banco) Ativos(ctx context.Context) (map[string][]string, error) {
	todas, err := b.Listas(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for l, its := range todas {
		for _, it := range its {
			if it.Ativo {
				out[l] = append(out[l], it.Valor)
			}
		}
	}
	return out, nil
}

// AdicionarItem inclui um valor (ou reativa, se já existir inativo).
func (tx *Tx) AdicionarItem(lista, valor string) error {
	if _, ok := wms.ListasNomes[lista]; !ok {
		return wms.Errof("Lista inexistente.")
	}
	valor = strings.Join(strings.Fields(valor), " ")
	if valor == "" || len([]rune(valor)) > 120 {
		return wms.Errof("Informe o nome (até 120 caracteres).")
	}
	var id int64
	var ativo bool
	err := tx.QueryRowContext(tx.ctx, "SELECT id, ativo FROM listas WHERE lista = ? AND valor = ? COLLATE NOCASE", lista, valor).Scan(&id, &ativo)
	switch {
	case err == nil && ativo:
		return wms.Errof("\"%s\" já está na lista de %s.", valor, strings.ToLower(wms.ListasNomes[lista]))
	case err == nil:
		_, err = tx.ExecContext(tx.ctx, "UPDATE listas SET ativo = 1 WHERE id = ?", id)
	case errors.Is(err, sql.ErrNoRows):
		_, err = tx.ExecContext(tx.ctx, "INSERT INTO listas (lista, valor) VALUES (?, ?)", lista, valor)
	}
	if err != nil {
		return err
	}
	tx.marcar("cadastros")
	return tx.Registrar(LinhaLog{Campo: "Lista " + wms.ListasNomes[lista], Novo: valor, Resultado: ResCadastro})
}

// AtivarItem liga ou desliga um item (as cargas antigas mantêm o texto).
func (tx *Tx) AtivarItem(id int64, ativo bool) error {
	var it ItemLista
	err := tx.QueryRowContext(tx.ctx, "SELECT lista, valor, ativo FROM listas WHERE id = ?", id).Scan(&it.Lista, &it.Valor, &it.Ativo)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNaoEncontrado
	}
	if err != nil || it.Ativo == ativo {
		return err
	}
	if _, err := tx.ExecContext(tx.ctx, "UPDATE listas SET ativo = ? WHERE id = ?", ativo, id); err != nil {
		return err
	}
	tx.marcar("cadastros")
	ant, novo := "ativo", "inativo"
	if ativo {
		ant, novo = novo, ant
	}
	return tx.Registrar(LinhaLog{Campo: "Lista " + wms.ListasNomes[it.Lista], Anterior: it.Valor + " (" + ant + ")", Novo: it.Valor + " (" + novo + ")", Resultado: ResCadastro})
}

// ─────────────────────────────────────────────────────────────
//  _PERMISSOES: matriz e usuários
// ─────────────────────────────────────────────────────────────

// Matriz lê a matriz grupo × campos.
func (b *Banco) Matriz(ctx context.Context) (wms.Matriz, error) {
	return lerMatriz(b.r.QueryContext(ctx, "SELECT grupo, campo FROM permissoes"))
}

// Matriz dentro da transação (a regra vale no instante da gravação).
func (tx *Tx) Matriz() (wms.Matriz, error) {
	return lerMatriz(tx.QueryContext(tx.ctx, "SELECT grupo, campo FROM permissoes"))
}

func lerMatriz(rows *sql.Rows, err error) (wms.Matriz, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := wms.Matriz{}
	for _, g := range wms.Grupos {
		m[g] = map[string]bool{}
	}
	for rows.Next() {
		var g, c string
		if err := rows.Scan(&g, &c); err != nil {
			return nil, err
		}
		if m[g] != nil {
			m[g][c] = true
		}
	}
	return m, rows.Err()
}

// SalvarGrupo troca os campos liberados de um grupo (ADMIN não muda).
func (tx *Tx) SalvarGrupo(grupo string, campos []string) error {
	if !wms.GrupoValido(grupo) || grupo == wms.GrupoAdmin {
		return wms.Errof("O grupo %s não pode ser alterado.", grupo)
	}
	m, err := tx.Matriz()
	if err != nil {
		return err
	}
	antes := m.Letras(grupo)
	novo := map[string]bool{}
	antesConf := m.PodeConfirmarCarga(grupo)
	for _, k := range campos {
		if k == wms.PermConfirmarCarga {
			novo[k] = true
			continue
		}
		c, ok := wms.CampoPorChave(k)
		if !ok || !c.Editavel() {
			return wms.Errof("Campo inválido: %s.", k)
		}
		novo[k] = true
	}
	if _, err := tx.ExecContext(tx.ctx, "DELETE FROM permissoes WHERE grupo = ?", grupo); err != nil {
		return err
	}
	ks := make([]string, 0, len(novo))
	for k := range novo {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	for _, k := range ks {
		if _, err := tx.ExecContext(tx.ctx, "INSERT INTO permissoes (grupo, campo) VALUES (?, ?)", grupo, k); err != nil {
			return err
		}
	}
	m[grupo] = novo
	depois := m.Letras(grupo)
	if conf := m.PodeConfirmarCarga(grupo); conf != antesConf {
		marca := map[bool]string{true: " + Confirmação de carga", false: ""}
		antes, depois = antes+marca[antesConf], depois+marca[conf]
	}
	if antes == depois {
		return nil
	}
	tx.marcar("cadastros")
	return tx.Registrar(LinhaLog{Campo: "Permissões " + grupo, Anterior: antes, Novo: depois, Resultado: ResCadastro})
}

// Usuario do WMS (o nome vem do Aslam).
type Usuario struct {
	Login       string
	Grupo       string
	Unidade     string
	Ativo       bool
	PodeCTe     bool // pode inserir o CTe do frete das notas
	AlteradoPor string
	AlteradoEm  time.Time
}

// Usuarios: o cadastro do WMS.
func (b *Banco) Usuarios(ctx context.Context) ([]Usuario, error) {
	rows, err := b.r.QueryContext(ctx, "SELECT login, grupo, unidade, ativo, pode_cte, alterado_por, alterado_em FROM usuarios ORDER BY login COLLATE NOCASE")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Usuario
	for rows.Next() {
		var u Usuario
		var em string
		if err := rows.Scan(&u.Login, &u.Grupo, &u.Unidade, &u.Ativo, &u.PodeCTe, &u.AlteradoPor, &em); err != nil {
			return nil, err
		}
		u.AlteradoEm = lerHora(em)
		out = append(out, u)
	}
	return out, rows.Err()
}

// Usuario lê o cadastro de um login (ErrNaoEncontrado se não houver).
func (b *Banco) Usuario(ctx context.Context, login string) (*Usuario, error) {
	var u Usuario
	var em string
	err := b.r.QueryRowContext(ctx, "SELECT login, grupo, unidade, ativo, pode_cte, alterado_por, alterado_em FROM usuarios WHERE login = ?", login).
		Scan(&u.Login, &u.Grupo, &u.Unidade, &u.Ativo, &u.PodeCTe, &u.AlteradoPor, &em)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNaoEncontrado
	}
	u.AlteradoEm = lerHora(em)
	return &u, err
}

// MarcaFeita: a tarefa única (chave em config) já rodou.
func (b *Banco) MarcaFeita(ctx context.Context, chave string) bool {
	var v string
	_ = b.r.QueryRowContext(ctx, "SELECT valor FROM config WHERE chave = ?", chave).Scan(&v)
	return v != ""
}

// Marcar registra que a tarefa única rodou.
func (tx *Tx) Marcar(chave string) error {
	_, err := tx.ExecContext(tx.ctx, "INSERT INTO config (chave, valor) VALUES (?, ?) ON CONFLICT (chave) DO UPDATE SET valor = excluded.valor",
		chave, fmtHora(tx.agora))
	return err
}

// SalvarUsuario cria ou altera o cadastro de um login.
func (tx *Tx) SalvarUsuario(u Usuario) error {
	if !wms.GrupoValido(u.Grupo) {
		return wms.Errof("Grupo inválido.")
	}
	var antes Usuario
	err := tx.QueryRowContext(tx.ctx, "SELECT login, grupo, unidade, ativo, pode_cte FROM usuarios WHERE login = ?", u.Login).
		Scan(&antes.Login, &antes.Grupo, &antes.Unidade, &antes.Ativo, &antes.PodeCTe)
	novo := errors.Is(err, sql.ErrNoRows)
	if err != nil && !novo {
		return err
	}
	if !novo && antes.Grupo == u.Grupo && antes.Unidade == u.Unidade && antes.Ativo == u.Ativo && antes.PodeCTe == u.PodeCTe {
		return nil
	}
	_, err = tx.ExecContext(tx.ctx, `INSERT INTO usuarios (login, grupo, unidade, ativo, pode_cte, alterado_por, alterado_em) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(login) DO UPDATE SET grupo = excluded.grupo, unidade = excluded.unidade, ativo = excluded.ativo,
		pode_cte = excluded.pode_cte, alterado_por = excluded.alterado_por, alterado_em = excluded.alterado_em`,
		u.Login, u.Grupo, u.Unidade, u.Ativo, u.PodeCTe, tx.autor.Login, fmtHora(tx.agora))
	if err != nil {
		return err
	}
	tx.marcar("cadastros")
	desc := func(x Usuario) string {
		s := x.Grupo + " · " + x.Unidade
		if x.PodeCTe {
			s += " · insere CTe"
		}
		if !x.Ativo {
			s += " · inativo"
		}
		return s
	}
	l := LinhaLog{Campo: "Usuário " + u.Login, Novo: desc(u), Resultado: ResCadastro}
	if !novo {
		l.Anterior = desc(antes)
	}
	return tx.Registrar(l)
}

// RemoverUsuario tira o login do WMS.
func (tx *Tx) RemoverUsuario(login string) error {
	res, err := tx.ExecContext(tx.ctx, "DELETE FROM usuarios WHERE login = ?", login)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNaoEncontrado
	}
	tx.marcar("cadastros")
	return tx.Registrar(LinhaLog{Campo: "Usuário " + login, Anterior: "cadastrado", Novo: "removido", Resultado: ResCadastro})
}

// ─────────────────────────────────────────────────────────────
//  _LOG
// ─────────────────────────────────────────────────────────────

// Resultados do log.
const (
	ResAutorizado = "AUTORIZADO"
	ResForaGrupo  = "AUTORIZADO FORA DO GRUPO" // bloqueio desligado: aceito e marcado
	ResNegado     = "NEGADO"
	ResCriada     = "CARGA CRIADA"
	ResExcluida   = "CARGA EXCLUÍDA"
	ResImportada  = "IMPORTAÇÃO"
	ResConfig     = "PARÂMETRO"
	ResCadastro   = "CADASTRO"
)

// LinhaLog é uma linha da auditoria.
type LinhaLog struct {
	ID        int64
	Em        time.Time
	Usuario   string
	Grupo     string
	CargaID   int64 // 0 = não se refere a uma carga
	Coluna    string
	Campo     string
	Anterior  string
	Novo      string
	Resultado string
	Detalhe   string
}

// maxValorLog: o log guarda o começo do valor. Sem o corte, uma tentativa
// negada com um valor de megabytes ia inteira para o banco, para as réplicas
// e para a tela de quem abrisse o log.
const maxValorLog = 200

func cortarLog(s string) string {
	if r := []rune(s); len(r) > maxValorLog {
		return string(r[:maxValorLog]) + "…"
	}
	return s
}

// Registrar grava uma linha de log com o autor e o horário da transação.
func (tx *Tx) Registrar(l LinhaLog) error {
	l.Coluna, l.Campo, l.Anterior, l.Novo, l.Detalhe = cortarLog(l.Coluna), cortarLog(l.Campo), cortarLog(l.Anterior), cortarLog(l.Novo), cortarLog(l.Detalhe)
	var carga any
	if l.CargaID > 0 {
		carga = l.CargaID
	}
	usuario, grupo := tx.autor.Login, tx.autor.Grupo
	if l.Usuario != "" {
		usuario = l.Usuario
	}
	if l.Grupo != "" {
		grupo = l.Grupo
	}
	_, err := tx.ExecContext(tx.ctx, `INSERT INTO log (em, usuario, grupo, carga_id, coluna, campo, anterior, novo, resultado, detalhe)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		fmtHora(tx.agora), usuario, grupo, carga, l.Coluna, l.Campo, l.Anterior, l.Novo, l.Resultado, l.Detalhe)
	return err
}

// RegistrarNegado grava uma tentativa recusada numa transação própria
// (a da alteração foi desfeita).
func (b *Banco) RegistrarNegado(ctx context.Context, autor Autor, l LinhaLog) error {
	if !b.cabeNegado(autor.Login) {
		return nil // rajada de tentativas: as primeiras da janela já estão no log
	}
	l.Resultado = ResNegado
	return b.Escrever(ctx, autor, func(tx *Tx) error { return tx.Registrar(l) })
}

// maxNegadosPorMinuto: tentativas negadas gravadas por usuário a cada minuto.
const maxNegadosPorMinuto = 30

func (b *Banco) cabeNegado(login string) bool {
	b.negMu.Lock()
	defer b.negMu.Unlock()
	agora := time.Now()
	if b.negados == nil || agora.Sub(b.negJanel) >= time.Minute {
		b.negados, b.negJanel = map[string]int{}, agora
	}
	b.negados[login]++
	return b.negados[login] <= maxNegadosPorMinuto
}

// UltimasAcoes: a linha mais recente do log de cada usuário, sem as
// tentativas negadas (login em minúsculas → linha). Alimenta a tela de
// acessos da administração do Aslam.
func (b *Banco) UltimasAcoes(ctx context.Context) (map[string]LinhaLog, error) {
	rows, err := b.r.QueryContext(ctx, `SELECT l.id, l.em, l.usuario, l.grupo, COALESCE(l.carga_id, 0), l.coluna, l.campo, l.anterior, l.novo, l.resultado, l.detalhe
		FROM log l JOIN (SELECT MAX(id) AS id FROM log WHERE resultado <> ? GROUP BY usuario COLLATE NOCASE) u ON u.id = l.id`, ResNegado)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]LinhaLog{}
	for rows.Next() {
		var l LinhaLog
		var em string
		if err := rows.Scan(&l.ID, &em, &l.Usuario, &l.Grupo, &l.CargaID, &l.Coluna, &l.Campo, &l.Anterior, &l.Novo, &l.Resultado, &l.Detalhe); err != nil {
			return nil, err
		}
		l.Em = lerHora(em)
		out[strings.ToLower(l.Usuario)] = l
	}
	return out, rows.Err()
}

// FiltroLog da consulta de auditoria.
type FiltroLog struct {
	CargaID   int64
	Resultado string // vazio = todos
	Usuario   string
	Antes     int64 // paginação: só linhas com id < Antes
	Limite    int
}

// Log consulta a auditoria, mais recente primeiro.
func (b *Banco) Log(ctx context.Context, f FiltroLog) ([]LinhaLog, error) {
	q := "SELECT id, em, usuario, grupo, COALESCE(carga_id, 0), coluna, campo, anterior, novo, resultado, detalhe FROM log WHERE 1=1"
	var args []any
	if f.CargaID > 0 {
		q += " AND carga_id = ?"
		args = append(args, f.CargaID)
	}
	if f.Resultado != "" {
		q += " AND resultado = ?"
		args = append(args, f.Resultado)
	}
	if f.Usuario != "" {
		q += " AND usuario = ? COLLATE NOCASE"
		args = append(args, f.Usuario)
	}
	if f.Antes > 0 {
		q += " AND id < ?"
		args = append(args, f.Antes)
	}
	if f.Limite <= 0 || f.Limite > 500 {
		f.Limite = 200
	}
	q += " ORDER BY id DESC LIMIT " + strconv.Itoa(f.Limite)
	rows, err := b.r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LinhaLog
	for rows.Next() {
		var l LinhaLog
		var em string
		if err := rows.Scan(&l.ID, &em, &l.Usuario, &l.Grupo, &l.CargaID, &l.Coluna, &l.Campo, &l.Anterior, &l.Novo, &l.Resultado, &l.Detalhe); err != nil {
			return nil, err
		}
		l.Em = lerHora(em)
		out = append(out, l)
	}
	return out, rows.Err()
}

// ContarNegados: tentativas recusadas desde t (alerta na administração).
func (b *Banco) ContarNegados(ctx context.Context, desde time.Time) (int, error) {
	var n int
	err := b.r.QueryRowContext(ctx, "SELECT COUNT(*) FROM log WHERE resultado = ? AND em >= ?", ResNegado, fmtHora(desde)).Scan(&n)
	return n, err
}

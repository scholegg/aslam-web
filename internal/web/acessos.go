package web

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"aslam/internal/domain"
	"aslam/internal/store"
)

// ─────────────────────────────────────────────────────────────
//  ADMINISTRAÇÃO → ACESSOS: quem está online e em qual tela, o último
//  login e a última alteração feita (Aslam e módulos, como o WMS).
// ─────────────────────────────────────────────────────────────

// nomesTela: as telas que abrem a conexão de tempo real (o data-page do
// layout). Só estes nomes entram na presença; o resto vira "outra".
var nomesTela = map[string]string{
	"painel":           "Painel",
	"mapa":             "Mapa de Entregas",
	"relatorios":       "Relatórios",
	"senha":            "Trocar senha",
	"admin_usuarios":   "Administração · Usuários",
	"admin_parametros": "Administração · Parâmetros",
	"admin_auditoria":  "Administração · Auditoria",
	"admin_dados":      "Administração · Dados completos",
	"admin_migracao":   "Administração · Importar planilha",
	"admin_acessos":    "Administração · Acessos",
	"admin_fiscais":    "Administração · Dados Fiscais",
	"wms":              "WMS",
}

func nomeTela(t string) string {
	if n, ok := nomesTela[t]; ok {
		return n
	}
	if strings.HasPrefix(t, "wms_admin_") {
		return "WMS · Administração"
	}
	return "Outra tela"
}

// telaValida: o nome vem do navegador; só passa o que é uma tela conhecida.
func telaValida(t string) string {
	if _, ok := nomesTela[t]; ok {
		return t
	}
	if strings.HasPrefix(t, "wms_admin_") && len(t) <= 40 && strings.Trim(t[10:], "abcdefghijklmnopqrstuvwxyz") == "" {
		return t
	}
	return "outra"
}

// Atividade: a última ação de um usuário num módulo.
type Atividade struct {
	Em        time.Time
	Tela      string // onde, como aparece na tela de acessos ("WMS")
	Descricao string // o quê ("H Chegada · carga 21")
}

// ModuloComAtividade: módulo que informa a última ação de cada usuário,
// pelo login em minúsculas, para a tela de acessos.
type ModuloComAtividade interface {
	UltimasAtividades(ctx context.Context) (map[string]Atividade, error)
}

// telaDaAuditoria: em qual tela a ação da auditoria do Aslam foi feita.
func telaDaAuditoria(acao string) string {
	switch acao {
	case "editar":
		return "Painel"
	case "calculo_descarga":
		return "Painel · Calculadora"
	case "importar_csv":
		return "Painel · Importar CSV" // registros de antes da sincronização com a OpenTech
	case "sincronizar_opentech", "cancelada_opentech":
		return "Painel · OpenTech"
	case "importar_opentech":
		return "Painel · OpenTech (importação de mês passado)"
	case "importar_danfe":
		return "Painel · Importar DANFE"
	case "editar_tabela", "incluir_tabela", "excluir_tabela":
		return "Administração · Dados completos"
	case "importar_planilha":
		return "Administração · Importar planilha"
	case "usuario":
		return "Administração · Usuários"
	case "parametro":
		return "Administração · Parâmetros"
	case "backup":
		return "Administração · Backup"
	case "editar_fiscal":
		return "Administração · Dados Fiscais"
	case "editar_wms":
		return "Administração · Dados completos (WMS)"
	case "wms_cte":
		return "WMS · CTe do frete"
	case "cte_wms":
		return "WMS · CTe do frete (DACTE)"
	case "migrar_fiscal":
		return "Banco fiscal"
	case "duplicar_tabela":
		return "Administração · Dados completos"
	case AcaoPausa:
		return "Administração · Consultas OpenTech"
	}
	return acao
}

func descricaoAuditoria(e store.AuditEntry) string {
	var partes []string
	switch e.Acao {
	case "incluir_tabela":
		partes = append(partes, "linha incluída")
	case "excluir_tabela":
		partes = append(partes, "linha excluída")
	case "cancelada_opentech":
		partes = append(partes, "linha excluída: AE cancelada na OpenTech")
	}
	if e.Campo != "" && e.Acao != "usuario" && e.Acao != "parametro" {
		partes = append(partes, domain.RotuloCampo(e.Campo))
	}
	if strings.HasPrefix(e.Detalhe, "nota ") && !strings.Contains(e.Detalhe, ";") {
		partes = append(partes, e.Detalhe) // alteração numa nota do banco fiscal
	}
	if e.Documento != "" {
		partes = append(partes, "documento "+e.Documento)
	} else if e.Detalhe != "" {
		partes = append(partes, e.Detalhe)
	}
	return truncar(strings.Join(partes, " · "), 160)
}

type acessoTela struct {
	Nome string
	Abas int
}

type acessoLinha struct {
	U        *store.User
	Online   bool
	Telas    []acessoTela
	Hoje     bool // entrou hoje
	UltLogin *time.Time
	UltEm    *time.Time // última alteração
	UltTela  string
	UltDesc  string
}

type acessosView struct {
	Linhas              []acessoLinha
	Online, Hoje, Total int
	Agora               string
}

func (s *Server) montarAcessos(ctx context.Context) (*acessosView, error) {
	users, err := s.st.Users(ctx)
	if err != nil {
		return nil, err
	}
	audit, err := s.st.UltimasAlteracoes(ctx)
	if err != nil {
		return nil, err
	}
	modulos := map[string]Atividade{}
	for _, m := range s.modulos {
		ma, ok := m.(ModuloComAtividade)
		if !ok {
			continue
		}
		at, err := ma.UltimasAtividades(ctx)
		if err != nil {
			return nil, fmt.Errorf("atividades do módulo: %w", err)
		}
		for login, a := range at {
			if atual, ok := modulos[login]; !ok || a.Em.After(atual.Em) {
				modulos[login] = a
			}
		}
	}
	online := s.online()
	agora := domain.Now()
	hoje := agora.Format("2006-01-02")

	v := &acessosView{Agora: agora.Format("15:04")}
	for _, u := range users {
		if !u.Ativo {
			continue
		}
		l := acessoLinha{U: u, UltLogin: u.UltimoLogin}
		if u.UltimoLogin != nil && u.UltimoLogin.In(domain.Loc).Format("2006-01-02") == hoje {
			l.Hoje = true
		}
		if ts := online[u.ID]; len(ts) > 0 {
			l.Online = true
			for t, n := range ts {
				l.Telas = append(l.Telas, acessoTela{Nome: nomeTela(t), Abas: n})
			}
			sort.Slice(l.Telas, func(i, j int) bool { return l.Telas[i].Nome < l.Telas[j].Nome })
		}
		if e, ok := audit[u.ID]; ok && !e.Em.IsZero() {
			em := e.Em
			l.UltEm, l.UltTela, l.UltDesc = &em, telaDaAuditoria(e.Acao), descricaoAuditoria(e)
		}
		if a, ok := modulos[strings.ToLower(u.Login)]; ok && !a.Em.IsZero() && (l.UltEm == nil || a.Em.After(*l.UltEm)) {
			em := a.Em
			l.UltEm, l.UltTela, l.UltDesc = &em, a.Tela, a.Descricao
		}
		v.Total++
		if l.Online {
			v.Online++
		}
		if l.Hoje {
			v.Hoje++
		}
		v.Linhas = append(v.Linhas, l)
	}
	// Online primeiro, depois quem entrou hoje, depois pelo último login.
	sort.SliceStable(v.Linhas, func(i, j int) bool {
		a, b := v.Linhas[i], v.Linhas[j]
		if a.Online != b.Online {
			return a.Online
		}
		if a.Hoje != b.Hoje {
			return a.Hoje
		}
		if (a.UltLogin == nil) != (b.UltLogin == nil) {
			return a.UltLogin != nil
		}
		if a.UltLogin != nil && !a.UltLogin.Equal(*b.UltLogin) {
			return a.UltLogin.After(*b.UltLogin)
		}
		return strings.ToLower(a.U.Nome) < strings.ToLower(b.U.Nome)
	})
	return v, nil
}

func (s *Server) handleAcessos(w http.ResponseWriter, r *http.Request) {
	v, err := s.montarAcessos(r.Context())
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	if isHX(r) {
		s.fragment(w, r, "acessos_corpo", v)
		return
	}
	s.page(w, r, "admin_acessos", "Acessos", v)
}

package store

import (
	"strconv"
	"strings"
)

// ─────────────────────────────────────────────────────────────
//  ACESSOS POR TELA: cada usuário tem um nível em cada tela (Administração
//  → Usuários). Os quatro perfis antigos viraram modelos que preenchem a
//  grade; quem decide o acesso é a grade.
// ─────────────────────────────────────────────────────────────

// Níveis de acesso.
const (
	SemAcesso    = 0
	Visualizacao = 1 // vê (e exporta, onde há exportação), sem gravar
	Edicao       = 2 // grava o que a tela edita
	AcessoTotal  = 3 // tudo o que a tela faz (importar, incluir/excluir...)
)

// NomeNivel: o nível como as telas mostram.
func NomeNivel(n int) string {
	switch n {
	case Visualizacao:
		return "Visualização"
	case Edicao:
		return "Edição"
	case AcessoTotal:
		return "Acesso total"
	}
	return "Sem acesso"
}

// Tela: uma tela (ou seção da Administração) com os níveis que ela tem e
// o que cada nível libera nela (dica da grade).
type Tela struct {
	Key    string
	Nome   string
	Grupo  string
	Href   string
	Niveis []int
	Ajuda  string
}

// Telas, na ordem da grade.
var Telas = []Tela{
	{"painel", "Painel", "Controle de Viagens", "/", []int{0, 1, 2, 3},
		"Visualização: consulta. Edição: grava observações, devolução, descarga, datas e cálculo. Acesso total: também importa DANFE."},
	{"mapa", "Mapa de Entregas", "Controle de Viagens", "/mapa", []int{0, 1},
		"Visualização: abre o mapa. O que cada usuário vê nele (os mercados MI e ME, os km, a velocidade, o início da viagem, o pátio da Prodelog, as AEs paradas e o Relatório de Km) os administradores do sistema marcam na Administração do Mapa."},
	{"mapa_mi", "MI", GrupoMapa, "", []int{0, 1},
		"Vê as entregas do mercado interno no Mapa de Entregas. Com MI e ME, a pessoa vê tudo e tem as caixinhas MI e ME para filtrar; só com MI, o mapa dela mostra só o mercado interno; sem nenhum dos dois, vê tudo, sem as caixinhas."},
	{"mapa_me", "ME", GrupoMapa, "", []int{0, 1},
		"Vê as entregas do mercado externo (Companhia Docas do Estado de São Paulo e Terminal CTNRS de Paranaguá) no Mapa de Entregas. Com MI e ME, a pessoa vê tudo e tem as caixinhas MI e ME para filtrar; só com ME, o mapa dela mostra só o mercado externo; sem nenhum dos dois, vê tudo, sem as caixinhas."},
	{"mapa_km_percorrido", "Km percorrido", GrupoMapa, "", []int{0, 1},
		"Vê, no balão de cada caminhão, o km percorrido da viagem, como a OpenTech informa."},
	{"mapa_km_calculado", "Km calculado", GrupoMapa, "", []int{0, 1},
		"Vê, no balão de cada caminhão, o km rodado hoje: o km percorrido desde a primeira consulta do dia (zera a cada dia)."},
	{"mapa_km_restante", "Km restante", GrupoMapa, "", []int{0, 1},
		"Vê, no balão de cada caminhão, o km que falta até a próxima entrega, como a OpenTech informa."},
	{"mapa_velocidade", "Velocidade", GrupoMapa, "", []int{0, 1},
		"Vê, no balão de cada caminhão, a velocidade da posição mais recente (km/h), como a OpenTech informa."},
	{"mapa_inicio", "Início da viagem", GrupoMapa, "", []int{0, 1},
		"Vê, no balão de cada caminhão, a data e a hora do início da viagem (a coluna Início da viagem do painel)."},
	{"mapa_patio", "Pátio Prodelog", GrupoMapa, "", []int{0, 1},
		"Vê, ao lado das AEs em vermelho, as AEs da PRODELOG TRANSPORTES LTDA cuja posição na OpenTech é o pátio da Prodelog em JUNDIAI/SP (o texto da posição do monitoramento, a cada consulta)."},
	{"mapa_paradas", "AEs paradas e notificações", GrupoMapa, "", []int{0, 1},
		"Vê, em vermelho, as AEs em trânsito com a Última posição sem atualização e pode ativar a notificação do Windows de cada consulta à OpenTech."},
	{"mapa_chegadas", "Notificações de chegada", GrupoMapa, "", []int{0, 1},
		"Tem o sino do mapa com as notas que chegaram ao cliente nos últimos 5 dias (dos mercados que vê); clicar numa delas destaca a viagem no mapa."},
	{"mapa_relatorio", "Relatório de Km", GrupoMapa, "", []int{0, 1}, "Gera o Relatório de Km (PDF) pelo botão do mapa."},
	{"relatorios", "Relatórios", "Controle de Viagens", "/relatorios", []int{0, 1}, "Visualização: abre os relatórios."},
	{"wms", "WMS Expedição", "Módulos", "/wms", []int{0, 1, 2, 3},
		"Visualização: consulta. Edição: trabalha conforme o grupo do cadastro no WMS. Acesso total: administra o WMS."},
	{"escoltas", "Controle de Escoltas", "Módulos", "/escoltas", []int{0, 1, 2, 3},
		"Visualização: consulta. Edição: muda a situação, marca os documentos entregues e corrige os campos. Acesso total: também reserva nº SLC."},
	{"averbacao", "Conferência da Averbação", "Módulos", "/averbacao", []int{0, 1},
		"Visualização: envia o relatório de notas do ERP, confere com o averbado e baixa o PDF (nada é gravado)."},
	{"orcamento", "Orçamento Logística", "Módulos", "/orcamento", []int{0, 1, 2, 3},
		"Visualização: consulta e exporta. Edição: altera as premissas de uma revisão em rascunho. Acesso total: também cria, fecha, reabre e exclui revisões e importa a planilha."},
	{"admin_usuarios", "Usuários", "Administração", "/admin/usuarios", []int{0, 1, 3},
		"Visualização: vê os usuários e os acessos. Acesso total: cria, altera, exclui e redefine senhas."},
	{"admin_acessos", "Acessos", "Administração", "/admin/acessos", []int{0, 1}, "Visualização: vê quem acessou o sistema."},
	{"admin_parametros", "Parâmetros", "Administração", "/admin/parametros", []int{0, 1, 3},
		"Visualização: consulta. Acesso total: inclui e remove vigências."},
	{"admin_auditoria", "Auditoria", "Administração", "/admin/auditoria", []int{0, 1}, "Visualização: consulta o histórico de alterações."},
	{"admin_dados", "Dados completos", "Administração", "/admin/dados", []int{0, 1, 2, 3},
		"Visualização: consulta e exporta. Edição: corrige células. Acesso total: também inclui, duplica e exclui linhas."},
	{"admin_fiscais", "Dados Fiscais", "Administração", "/admin/fiscais", []int{0, 1, 2},
		"Visualização: consulta. Edição: corrige notas, pesos, emissão e CTe."},
	{"admin_clientes", "Clientes", "Administração", "/admin/clientes", []int{0, 1, 3},
		"Visualização: consulta os clientes. Acesso total: importa as DANFEs e cadastra vendedor, representante e descarga por tonelada."},
	{"admin_migracao", "Importar planilha", "Administração", "/admin/migracao", []int{0, 1, 3},
		"Visualização: vê a tela. Acesso total: importa a planilha .xlsx."},
	{"admin_backup", "Backup", "Administração", "", []int{0, 3}, "Acesso total: baixa as cópias dos bancos."},
}

// GruposTelas: os grupos da grade, na ordem.
var GruposTelas = []string{"Controle de Viagens", "Módulos", "Administração"}

// GrupoMapa: o que cada usuário vê no Mapa de Entregas. Fica fora da grade
// de Administração → Usuários: os administradores do sistema (acesso total
// a Usuários) marcam no painel de administração do próprio mapa.
const GrupoMapa = "Mapa de Entregas"

// ItensMapa: os itens do painel de administração do mapa, na ordem.
func ItensMapa() []Tela {
	var out []Tela
	for _, t := range Telas {
		if t.Grupo == GrupoMapa {
			out = append(out, t)
		}
	}
	return out
}

// daGrade: só as telas da grade de Usuários (sem os itens do mapa).
func daGrade(m map[string]int) map[string]int {
	out := map[string]int{}
	for k, n := range m {
		if telaPorKey[k].Grupo != GrupoMapa {
			out[k] = n
		}
	}
	return out
}

var telaPorKey = func() map[string]Tela {
	m := map[string]Tela{}
	for _, t := range Telas {
		m[t.Key] = t
	}
	return m
}()

// TelaPorKey devolve a tela (ok=false se não existe).
func TelaPorKey(k string) (Tela, bool) { t, ok := telaPorKey[k]; return t, ok }

// NivelValido: o nível existe nesta tela.
func (t Tela) NivelValido(n int) bool {
	for _, x := range t.Niveis {
		if x == n {
			return true
		}
	}
	return false
}

// Modelos: a grade de cada perfil antigo, como cada um funcionava.
var Modelos = map[string]map[string]int{
	PerfilAdmin: {"painel": 3, "mapa": 1, "relatorios": 1, "wms": 3, "admin_usuarios": 3, "admin_acessos": 1, "admin_parametros": 3,
		"admin_auditoria": 1, "admin_dados": 3, "admin_fiscais": 2, "admin_clientes": 3, "admin_migracao": 3, "admin_backup": 3},
	PerfilOperador:               {"painel": 3, "relatorios": 1},
	PerfilVisualizacao:           {"mapa": 1},
	PerfilVisualizacaoRelatorios: {"mapa": 1, "relatorios": 1},
	// Consulta: só visualização no painel (os atalhos abrem as janelas só
	// para leitura), no mapa com todos os itens, nos relatórios e no WMS.
	PerfilConsulta: {"painel": 1, "mapa": 1, "relatorios": 1, "wms": 1,
		"mapa_mi": 1, "mapa_me": 1, "mapa_km_percorrido": 1, "mapa_km_calculado": 1, "mapa_km_restante": 1, "mapa_velocidade": 1,
		"mapa_inicio": 1, "mapa_patio": 1, "mapa_paradas": 1, "mapa_chegadas": 1, "mapa_relatorio": 1},
}

// ModelosOrdem: os modelos na ordem do seletor.
var ModelosOrdem = []string{PerfilOperador, PerfilAdmin, PerfilConsulta, PerfilVisualizacao, PerfilVisualizacaoRelatorios}

// NomeModelo: o nome do modelo nas telas.
func NomeModelo(p string) string {
	switch p {
	case PerfilAdmin:
		return "Administrador"
	case PerfilVisualizacao:
		return "Visualização"
	case PerfilVisualizacaoRelatorios:
		return "Visualização + Relatórios"
	case PerfilConsulta:
		return "Consulta"
	}
	return "Operador"
}

// ParseAcessos lê "painel=3;mapa=1" (telas e níveis desconhecidos ficam de fora).
func ParseAcessos(s string) map[string]int {
	out := map[string]int{}
	for _, par := range strings.Split(s, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(par), "=")
		if !ok {
			continue
		}
		n, err := strconv.Atoi(v)
		if t, existe := telaPorKey[k]; err == nil && existe && n > 0 && t.NivelValido(n) {
			out[k] = n
		}
	}
	return out
}

// FormatAcessos grava a grade na ordem das telas, sem as telas sem acesso.
func FormatAcessos(m map[string]int) string {
	var partes []string
	for _, t := range Telas {
		if n := m[t.Key]; n > 0 {
			partes = append(partes, t.Key+"="+strconv.Itoa(n))
		}
	}
	return strings.Join(partes, ";")
}

// DescreverAcessos: "Painel: Acesso total; Mapa de Entregas: Visualização"
// (auditoria).
func DescreverAcessos(m map[string]int) string {
	var partes []string
	for _, t := range Telas {
		if n := m[t.Key]; n > 0 {
			partes = append(partes, t.Nome+": "+NomeNivel(n))
		}
	}
	if len(partes) == 0 {
		return "sem acesso a nenhuma tela"
	}
	return strings.Join(partes, "; ")
}

// temAdministracao: alguma seção da Administração liberada.
func temAdministracao(m map[string]int) bool {
	for k, n := range m {
		if n > 0 && strings.HasPrefix(k, "admin_") {
			return true
		}
	}
	return false
}

// gestor: acesso total a Usuários (concede qualquer acesso a qualquer um).
func gestor(m map[string]int) bool { return m["admin_usuarios"] == AcessoTotal }

// ── No usuário ──

// Nivel: o nível do usuário na tela.
func (u *User) Nivel(tela string) int {
	if u == nil {
		return SemAcesso
	}
	return u.Acessos[tela]
}

// GradeTexto: a grade como "painel=3;mapa=1" (as apresentações de tela
// leem o nível do usuário daqui).
func (u *User) GradeTexto() string {
	if u == nil {
		return ""
	}
	return FormatAcessos(u.Acessos)
}

// Pode: o usuário tem pelo menos este nível na tela.
func (u *User) Pode(tela string, nivel int) bool { return u.Nivel(tela) >= nivel && nivel > 0 }

// TemAdministracao: alguma seção da Administração liberada.
func (u *User) TemAdministracao() bool { return u != nil && temAdministracao(u.Acessos) }

// IsAdmin: gerencia usuários (acesso total a Usuários).
func (u *User) IsAdmin() bool { return u != nil && gestor(u.Acessos) }

// Inicio: a primeira tela liberada (para onde vai depois do login); vazio
// quando não há nenhuma.
func (u *User) Inicio() string {
	for _, t := range Telas {
		if t.Href != "" && u.Pode(t.Key, Visualizacao) {
			return t.Href
		}
	}
	return ""
}

// PrimeiraAdministracao: a primeira seção da Administração liberada.
func (u *User) PrimeiraAdministracao() string {
	for _, t := range Telas {
		if t.Grupo == "Administração" && t.Href != "" && u.Pode(t.Key, Visualizacao) {
			return t.Href
		}
	}
	return ""
}

// PerfilNome: o modelo do usuário, com "ajustado" quando a grade foi mudada
// (os itens do mapa não contam: não estão na grade).
func (u *User) PerfilNome() string {
	nome := strings.ToLower(NomeModelo(u.Perfil))
	if FormatAcessos(daGrade(u.Acessos)) != FormatAcessos(daGrade(Modelos[u.Perfil])) {
		nome += " (ajustado)"
	}
	return nome
}

// AcessosOrdenados: a grade para as telas (tela, nível), na ordem das telas.
func (u *User) AcessosOrdenados() []TelaNivel {
	out := make([]TelaNivel, 0, len(Telas))
	for _, t := range Telas {
		out = append(out, TelaNivel{Tela: t, Nivel: u.Nivel(t.Key)})
	}
	return out
}

// TelaNivel: uma tela com o nível do usuário nela.
type TelaNivel struct {
	Tela
	Nivel int
}

// gradeDoModelo: cópia da grade do modelo.
func gradeDoModelo(p string) map[string]int {
	out := map[string]int{}
	for k, v := range Modelos[p] {
		out[k] = v
	}
	return out
}

package wms

import (
	"sort"
	"strings"
)

// Grupos de acesso (_LISTAS, coluna GRUPOS).
const (
	GrupoAdmin       = "ADMIN"
	GrupoPCP         = "PCP"
	GrupoMesa        = "MESA"
	GrupoLogistica   = "LOGISTICA"
	GrupoPortaria    = "PORTARIA"
	GrupoBalanca     = "BALANCA"
	GrupoExpedicao   = "EXPEDICAO"
	GrupoFaturamento = "FATURAMENTO"
	GrupoQualidade   = "QUALIDADE"
	GrupoConsulta    = "CONSULTA"
)

// Grupos na ordem da planilha.
var Grupos = []string{GrupoAdmin, GrupoPCP, GrupoMesa, GrupoLogistica, GrupoPortaria, GrupoBalanca, GrupoExpedicao, GrupoFaturamento, GrupoQualidade, GrupoConsulta}

// GrupoNome: rótulo do grupo nas telas.
var GrupoNome = map[string]string{
	GrupoAdmin:       "Administrador",
	GrupoPCP:         "PCP (abre e confirma cargas)",
	GrupoMesa:        "Mesa de Contratação (transporte)",
	GrupoLogistica:   "Logística",
	GrupoPortaria:    "Portaria",
	GrupoBalanca:     "Balança",
	GrupoExpedicao:   "Expedição",
	GrupoFaturamento: "Faturamento",
	GrupoQualidade:   "Qualidade / SIF",
	GrupoConsulta:    "Consulta",
}

// GrupoValido: um dos grupos.
func GrupoValido(g string) bool {
	_, ok := GrupoNome[g]
	return ok
}

// MatrizPadrao: _PERMISSOES da planilha (letras das colunas liberadas).
// ADMIN = * (tudo, inclusive corrigir horário já carimbado); CONSULTA = nada.
var MatrizPadrao = map[string]string{
	GrupoPCP:         "B,C,D,E,AD,AE,AG,AH,AI,AK,AM",
	GrupoMesa:        "F,G,H,I,J,AJ,AL",
	GrupoLogistica:   "U",
	GrupoPortaria:    "K,V",
	GrupoBalanca:     "L,O",
	GrupoExpedicao:   "M,N",
	GrupoFaturamento: "P",
	GrupoQualidade:   "Q,R,S,T,Z",
	GrupoConsulta:    "",
}

// PermConfirmarCarga: a opção "Confirmação de carga" da matriz (não é uma
// coluna da planilha): o botão Confirmar da parte de um local de
// carregamento e o card de pendentes de confirmação (29/11/2026: o PCP).
const PermConfirmarCarga = "confirmar_carga"

// Matriz: grupo → campos (chaves) que ele pode preencher.
type Matriz map[string]map[string]bool

// MatrizDeLetras monta a matriz a partir de "B,C,D" por grupo.
func MatrizDeLetras(m map[string]string) Matriz {
	out := Matriz{}
	for g, letras := range m {
		out[g] = map[string]bool{}
		for _, l := range strings.Split(letras, ",") {
			if c, ok := CampoPorColuna(strings.ToUpper(strings.TrimSpace(l))); ok && c.Editavel() {
				out[g][c.Chave] = true
			}
		}
	}
	return out
}

// Pode: o grupo pode preencher o campo. ADMIN pode tudo.
func (m Matriz) Pode(grupo, chave string) bool {
	if grupo == GrupoAdmin {
		c, ok := CampoPorChave(chave)
		return ok && c.Editavel()
	}
	return m[grupo][chave]
}

// Letras: "B, C, D" do grupo, na ordem das colunas (para a tela e o log).
func (m Matriz) Letras(grupo string) string {
	if grupo == GrupoAdmin {
		return "*"
	}
	var ls []string
	for _, c := range Campos {
		if m[grupo][c.Chave] {
			ls = append(ls, c.Coluna)
		}
	}
	return strings.Join(ls, ", ")
}

// CamposDo: chaves liberadas ao grupo, ordenadas.
func (m Matriz) CamposDo(grupo string) []string {
	var out []string
	for k, ok := range m[grupo] {
		if ok {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// PodeCriar: só quem preenche a identificação da carga (Unidade) abre uma
// carga nova — Logística e Administrador, na matriz padrão.
func (m Matriz) PodeCriar(grupo string) bool { return grupo == GrupoAdmin || grupo == GrupoPCP }

// PodeConfirmarCarga: a opção Confirmação de carga (o ADMIN sempre).
func (m Matriz) PodeConfirmarCarga(grupo string) bool {
	return grupo == GrupoAdmin || m[grupo][PermConfirmarCarga]
}

// Perfil é o usuário do Aslam visto pelo WMS (_PERMISSOES, cadastro de
// usuários): grupo, unidade e se está ativo no WMS.
type Perfil struct {
	Login   string
	Nome    string
	Grupo   string
	Unidade string
	Ativo   bool
	PodeCTe bool // o administrador habilitou a inserção do CTe do frete
	// SemGrupo: edição liberada no Aslam, mas sem grupo no cadastro do WMS
	// (fica como Consulta até o administrador definir o grupo).
	SemGrupo bool
}

// PodeInserirCTe: grava o CTe do frete das notas da carga. O ADMIN sempre
// pode; os demais, quando o administrador habilitou no cadastro (o grupo
// Consulta continua só leitura).
func (p *Perfil) PodeInserirCTe() bool {
	return p != nil && p.Ativo && (p.EhAdmin() || (p.PodeCTe && !p.SoLeitura()))
}

// EhAdmin: grupo ADMIN.
func (p *Perfil) EhAdmin() bool { return p != nil && p.Grupo == GrupoAdmin }

// SoLeitura: CONSULTA não altera nada.
func (p *Perfil) SoLeitura() bool { return p == nil || p.Grupo == GrupoConsulta }

// GrupoRotulo: nome do grupo para a tela.
func (p *Perfil) GrupoRotulo() string { return GrupoNome[p.Grupo] }

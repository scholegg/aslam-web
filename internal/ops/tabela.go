package ops

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"aslam/internal/domain"
	"aslam/internal/store"
)

// ─────────────────────────────────────────────────────────────
//  TABELA COMPLETA (Administração → Dados completos)
//
//  A tela mostra as 44 colunas de um mês e deixa o administrador editar
//  células, incluir, duplicar e excluir linhas. Tudo fica pendente na
//  tela e vai ao banco numa única transação: ou entra tudo, ou nada.
//  Só os valores que realmente mudaram são gravados (e auditados).
// ─────────────────────────────────────────────────────────────

// TextoCelula é o valor da coluna como a tabela mostra (e como volta na
// edição). Também é a base da checagem de conflito: o texto que a tela
// mostrou precisa ser igual ao do banco na hora de gravar.
func TextoCelula(f domain.Field, t *domain.Trip) string {
	if f.Key == "valorAutorizado" && t.SemDiarias {
		return domain.SemDiariasText
	}
	v := t.Get(f.Key)
	switch f.Kind {
	case domain.KDate:
		if v.T == nil {
			return ""
		}
		return v.T.In(domain.Loc).Format("02/01/2006")
	case domain.KDateTime:
		if v.T == nil {
			return ""
		}
		return v.T.In(domain.Loc).Format("02/01/2006 15:04:05")
	case domain.KNumber:
		if v.N == nil {
			return v.S
		}
		return strings.Replace(strconv.FormatFloat(*v.N, 'f', -1, 64), ".", ",", 1)
	case domain.KInt:
		if v.I == nil {
			return ""
		}
		return strconv.Itoa(*v.I)
	}
	// O navegador troca \r\n por \n ao ler o HTML; o texto comparado também.
	return strings.ReplaceAll(strings.ReplaceAll(v.S, "\r\n", "\n"), "\r", "\n")
}

// TabelaEdicao: uma célula alterada numa linha que já existe.
type TabelaEdicao struct {
	ID    int64
	Campo string
	Valor string // como foi digitado
	Orig  string // o que a tela mostrava quando foi aberta
}

// TabelaNova: linha incluída ou duplicada. Apos é a linha gravada logo
// acima dela na tela (0 = início do mês); Origem, a linha duplicada.
type TabelaNova struct {
	Tmp     string
	Apos    int64
	Origem  int64
	Valores map[string]string
}

// TabelaExclusao: linha a excluir, com a versão que a tela conhecia.
type TabelaExclusao struct {
	ID     int64
	Versao int64
}

// TabelaGravacao é tudo o que ficou pendente na tela de um mês.
type TabelaGravacao struct {
	Comp      store.Comp
	Edicoes   []TabelaEdicao
	Novas     []TabelaNova
	Exclusoes []TabelaExclusao
}

// TabelaErro aponta a célula (ou a linha, sem Campo) que impediu a gravação.
type TabelaErro struct {
	ID    int64  `json:"id,omitempty"`
	Tmp   string `json:"tmp,omitempty"`
	Campo string `json:"campo,omitempty"`
	Msg   string `json:"msg"`
}

// ErrosTabela: a gravação foi recusada inteira por estes motivos.
type ErrosTabela []TabelaErro

func (e ErrosTabela) Error() string {
	return fmt.Sprintf("%d problema(s) impediram a gravação; nada foi gravado", len(e))
}

// TabelaResultado resume o que foi gravado.
type TabelaResultado struct {
	Celulas, Linhas, Incluidas, Excluidas int
	Externas                              int // células de colunas de módulos (horários do WMS)
}

// Mensagem para a tela.
func (r *TabelaResultado) Mensagem() string {
	if r.Celulas == 0 && r.Incluidas == 0 && r.Excluidas == 0 && r.Externas == 0 {
		return "Nada mudou: os valores digitados são iguais aos do banco."
	}
	var partes []string
	if r.Celulas > 0 {
		partes = append(partes, fmt.Sprintf("%d célula(s) alterada(s) em %d linha(s)", r.Celulas, r.Linhas))
	}
	if r.Incluidas > 0 {
		partes = append(partes, fmt.Sprintf("%d linha(s) incluída(s)", r.Incluidas))
	}
	if r.Excluidas > 0 {
		partes = append(partes, fmt.Sprintf("%d linha(s) excluída(s)", r.Excluidas))
	}
	if r.Externas > 0 {
		partes = append(partes, fmt.Sprintf("%d horário(s) do WMS corrigido(s)", r.Externas))
	}
	return "Gravado: " + strings.Join(partes, ", ") + "."
}

// Colunas que mudam o cálculo das semanas da AE.
var afetamSemanas = map[string]bool{"previsaoInicio": true, "previsaoEntrega": true, "autEmbarque": true}

func campoEditavel(key string) (*domain.Field, string) {
	f := domain.FieldByKey(key)
	if f == nil {
		return nil, "Coluna desconhecida: " + key + "."
	}
	if f.Formula {
		return nil, "A coluna " + f.Header + " é calculada e não pode ser editada."
	}
	if domain.SoLeituraNaTabela[key] {
		return nil, "A coluna " + f.Header + " vem da importação e não é editada em Dados completos."
	}
	return f, ""
}

// valorCelula converte o texto digitado (mesmas regras do painel).
func valorCelula(f *domain.Field, raw string) (domain.Value, error) {
	raw = strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
	v, err := parseFieldValue(f, raw)
	if err != nil {
		return v, err
	}
	v.Kind = f.Kind
	return v, nil
}

// mesmoValor: o digitado equivale ao gravado ("1.000,00" = 1000; texto com
// \r\n = o mesmo texto com \n, que é como o navegador o devolve).
func mesmoValor(f *domain.Field, novo, atual domain.Value) bool {
	if f.Kind == domain.KText {
		nl := func(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }
		return nl(novo.S) == nl(atual.S)
	}
	return novo.Raw() == atual.Raw()
}

// GravarTabela aplica, numa transação, as alterações pendentes de um mês.
// Primeiro valida tudo (valores e conflitos); havendo qualquer problema,
// devolve ErrosTabela e não grava nada. A linha fica no mês da tabela
// mesmo que uma data editada seja de outro mês.
func GravarTabela(ctx context.Context, s *store.Store, actor store.Actor, g TabelaGravacao) (*TabelaResultado, error) {
	if !g.Comp.Valid() {
		return nil, Userf("Competência inválida.")
	}
	res := &TabelaResultado{}
	err := s.Write(ctx, actor, func(tx *store.Tx) error {
		tx.SetKind("viagens")
		existentes, err := tx.TripsForUpdate(g.Comp)
		if err != nil {
			return err
		}
		porID := make(map[int64]*domain.Trip, len(existentes))
		for _, t := range existentes {
			porID[t.ID] = t
		}
		var erros ErrosTabela
		semLinha := func(id int64) {
			erros = append(erros, TabelaErro{ID: id, Msg: "Esta linha não existe mais neste mês (foi excluída ou movida por outra pessoa). Recarregue a tabela."})
		}

		// ── 1. Validação: nada é gravado antes de tudo passar ──
		excluir := map[int64]bool{}
		for _, ex := range g.Exclusoes {
			t, ok := porID[ex.ID]
			if !ok {
				semLinha(ex.ID)
				continue
			}
			if t.Versao != ex.Versao {
				erros = append(erros, TabelaErro{ID: ex.ID, Msg: fmt.Sprintf("Linha alterada por %s às %s, depois que você abriu a tabela. Confira antes de excluir.",
					t.AtualizadoPor, t.AtualizadoEm.In(domain.Loc).Format("15:04"))})
				continue
			}
			excluir[ex.ID] = true
		}

		type alteracao struct {
			antes, depois *domain.Trip
		}
		alteradas := map[int64]*alteracao{}
		var ordemAlteradas []int64
		explicitas := map[int64]map[string]domain.Value{} // semanas digitadas
		recalcular := len(g.Novas) > 0 || len(excluir) > 0
		for _, ed := range g.Edicoes {
			if excluir[ed.ID] {
				continue // a linha sai inteira
			}
			t, ok := porID[ed.ID]
			if !ok {
				semLinha(ed.ID)
				continue
			}
			f, msg := campoEditavel(ed.Campo)
			if f == nil {
				erros = append(erros, TabelaErro{ID: ed.ID, Campo: ed.Campo, Msg: msg})
				continue
			}
			if atual := TextoCelula(*f, t); atual != strings.ReplaceAll(ed.Orig, "\r\n", "\n") {
				erros = append(erros, TabelaErro{ID: ed.ID, Campo: ed.Campo, Msg: fmt.Sprintf("%s foi alterada por %s às %s para \"%s\", depois que você abriu a tabela.",
					f.Header, t.AtualizadoPor, t.AtualizadoEm.In(domain.Loc).Format("15:04"), atual)})
				continue
			}
			v, err := valorCelula(f, ed.Valor)
			if err != nil {
				erros = append(erros, TabelaErro{ID: ed.ID, Campo: ed.Campo, Msg: err.Error()})
				continue
			}
			if f.Key == "semanaEmbarque" || f.Key == "semanaEntrega" {
				if explicitas[ed.ID] == nil {
					explicitas[ed.ID] = map[string]domain.Value{}
				}
				explicitas[ed.ID][f.Key] = v
			}
			if mesmoValor(f, v, t.Get(f.Key)) {
				continue // digitado de outro jeito, mas é o mesmo valor
			}
			if domain.CamposDaNota[f.Key] && t.NotasTotal != 1 {
				msg := fmt.Sprintf("Esta linha tem %d notas: %s é informado nota a nota, em Administração → Dados Fiscais.", t.NotasTotal, f.Header)
				if t.NotasTotal == 0 {
					msg = "A linha não tem Documento (número da nota): informe o Documento antes de " + f.Header + "."
				}
				erros = append(erros, TabelaErro{ID: ed.ID, Campo: ed.Campo, Msg: msg})
				continue
			}
			a := alteradas[ed.ID]
			if a == nil {
				a = &alteracao{antes: t, depois: t.Clone()}
				alteradas[ed.ID] = a
				ordemAlteradas = append(ordemAlteradas, ed.ID)
			}
			_ = a.depois.Set(f.Key, v)
			if afetamSemanas[f.Key] {
				recalcular = true
			}
		}

		type linhaNova struct {
			nova TabelaNova
			trip *domain.Trip
		}
		var novas []linhaNova
		for _, n := range g.Novas {
			if n.Apos != 0 {
				if _, ok := porID[n.Apos]; !ok {
					erros = append(erros, TabelaErro{Tmp: n.Tmp, Msg: "A linha acima desta não existe mais neste mês. Recarregue a tabela."})
					continue
				}
			}
			t := &domain.Trip{}
			ok := true
			for key, raw := range n.Valores {
				f, msg := campoEditavel(key)
				if f == nil {
					erros = append(erros, TabelaErro{Tmp: n.Tmp, Campo: key, Msg: msg})
					ok = false
					continue
				}
				v, err := valorCelula(f, raw)
				if err != nil {
					erros = append(erros, TabelaErro{Tmp: n.Tmp, Campo: key, Msg: err.Error()})
					ok = false
					continue
				}
				_ = t.Set(f.Key, v)
			}
			if !ok {
				continue
			}
			normalizeDevolucao(t)
			if t.IsBlankRow() || (domain.IsBlank(t.Documento) && domain.IsBlank(t.AutEmbarque)) {
				erros = append(erros, TabelaErro{Tmp: n.Tmp, Msg: "Linha nova precisa de pelo menos Documento ou Aut. de embarque."})
				continue
			}
			if n.Origem != 0 {
				// Duplicada: peso e autorização vêm nota a nota da original;
				// Previsão de Início e Início da Viagem (que a tela não edita)
				// são copiados dela.
				if o, ok := porID[n.Origem]; ok {
					t.Peso, t.DataHoraNfe = nil, nil
					if o.PrevisaoInicio != nil {
						t.PrevisaoInicio = domain.TimePtr(*o.PrevisaoInicio)
					}
					if o.InicioViagem != nil {
						t.InicioViagem = domain.TimePtr(*o.InicioViagem)
					}
				}
			} else if (t.Peso != nil || t.DataHoraNfe != nil) && len(domain.NotasDaLinha(t.Documento)) != 1 {
				campo := "peso"
				if t.Peso == nil {
					campo = "dataHoraNfe"
				}
				erros = append(erros, TabelaErro{Tmp: n.Tmp, Campo: campo, Msg: "Peso e Data/Horário NFe vão para a nota: com mais de uma nota (ou sem Documento), informe-os nota a nota em Administração → Dados Fiscais."})
				continue
			}
			novas = append(novas, linhaNova{nova: n, trip: t})
		}
		if len(erros) > 0 {
			return erros
		}

		// ── 2. Células alteradas (só os campos que mudaram) ──
		for _, id := range ordemAlteradas {
			a := alteradas[id]
			normalizeDevolucao(a.depois)
			changes, err := tx.UpdateTrip(a.antes, a.depois, "editar_tabela")
			if err != nil {
				return err
			}
			if len(changes) > 0 {
				res.Celulas += len(changes)
				res.Linhas++
			}
		}

		// ── 3. Linhas novas e duplicadas, na posição da tela ──
		for i := 0; i < len(novas); {
			apos := novas[i].nova.Apos
			j := i
			for j < len(novas) && novas[j].nova.Apos == apos {
				j++
			}
			base := int64(0)
			if apos != 0 {
				if base, err = tx.OrdemDe(apos); err != nil {
					return err
				}
			}
			if err := tx.AbrirOrdem(g.Comp, base, j-i); err != nil {
				return err
			}
			for k := i; k < j; k++ {
				t := novas[k].trip
				t.Ano, t.Mes, t.Ordem = g.Comp.Ano, g.Comp.Mes, base+int64(k-i)+1
				acao := "incluir_tabela"
				if novas[k].nova.Origem != 0 {
					acao = "duplicar_tabela"
				}
				if err := tx.InsertTrip(t, acao); err != nil {
					return err
				}
				if o := novas[k].nova.Origem; o != 0 {
					if _, ok := porID[o]; ok {
						ns, err := tx.NotasDaViagem(o)
						if err != nil {
							return err
						}
						if err := tx.CopiarNotas(ns, t); err != nil {
							return err
						}
					}
				}
				if t.SemanaEmbarque != nil || t.SemanaEntrega != nil {
					explicitas[t.ID] = map[string]domain.Value{}
					if t.SemanaEmbarque != nil {
						explicitas[t.ID]["semanaEmbarque"] = t.Get("semanaEmbarque")
					}
					if t.SemanaEntrega != nil {
						explicitas[t.ID]["semanaEntrega"] = t.Get("semanaEntrega")
					}
				}
				res.Incluidas++
			}
			i = j
		}

		// ── 4. Exclusões ──
		for _, ex := range g.Exclusoes {
			if !excluir[ex.ID] {
				continue
			}
			if err := tx.DeleteTrip(porID[ex.ID], "excluir_tabela"); err != nil {
				return err
			}
			res.Excluidas++
		}

		// ── 5. Semanas da AE, como no painel; a semana digitada prevalece ──
		if recalcular {
			trips, err := tx.TripsForUpdate(g.Comp)
			if err != nil {
				return err
			}
			mudaram := domain.RefreshWeeks(trips)
			for _, t := range mudaram {
				for key, v := range explicitas[t.ID] {
					_ = t.Set(key, v)
				}
			}
			if err := tx.SaveWeeks(mudaram); err != nil {
				return err
			}
		}
		tx.Touch(g.Comp)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

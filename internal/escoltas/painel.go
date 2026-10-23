package escoltas

import (
	"context"
	"database/sql"
	"sort"
	"strings"
	"time"

	"aslam/internal/domain"
)

// Viagens do painel que entram sozinhas no controle: as que têm entrega
// com Estado destinatário UFPainel e Previsão de Início a partir de
// InicioPainel.
const UFPainel = "RJ"

// InicioPainel: por enquanto, só as viagens com início previsto a partir
// de 22/10/2026.
var InicioPainel = time.Date(2026, 10, 22, 0, 0, 0, 0, domain.Loc)

// AutorPainel assina, no histórico, o que veio sozinho do painel.
var AutorPainel = Autor{Nome: "Painel (automático)"}

// ViagemPainel: uma viagem (AE) do painel com entrega no RJ e o que a
// escolta copia dela.
type ViagemPainel struct {
	AE             string
	PrevisaoInicio time.Time
	Motorista      string
	Placas         string // "URV2C33/TLT7G80"
	Unidade        string // cidade de origem
}

// acaoPainel: o que fazer com uma viagem do painel.
type acaoPainel struct {
	v        ViagemPainel
	e        *Escolta // a escolta que já tem a viagem (nil = incluir uma nova)
	vincular bool     // registrar a viagem como já incluída
	campos   map[string]string
}

// preencher: os campos vazios da escolta que a viagem do painel tem.
func preencher(e *Escolta, v ViagemPainel) map[string]string {
	out := map[string]string{}
	for _, c := range []struct{ chave, atual, novo string }{
		{"motorista", e.Motorista, v.Motorista}, {"placas", e.Placas, v.Placas}, {"unidade", e.Unidade, v.Unidade},
	} {
		if c.atual != "" || strings.TrimSpace(c.novo) == "" {
			continue
		}
		campo, _ := CampoPorChave(c.chave)
		if s, err := ValorDoCampo(campo, c.novo); err == nil && s != nil && s != "" {
			out[c.chave] = s.(string)
		}
	}
	return out
}

func (b *Banco) planejarPainel(ctx context.Context, db leitor, vs []ViagemPainel) ([]acaoPainel, error) {
	if len(vs) == 0 {
		return nil, nil
	}
	args := make([]any, len(vs))
	for i, v := range vs {
		args[i] = v.AE
	}
	marcas := strings.TrimSuffix(strings.Repeat("?,", len(vs)), ",")
	rows, err := db.QueryContext(ctx, "SELECT viagem, escolta_id FROM viagens_painel WHERE viagem IN ("+marcas+")", args...)
	if err != nil {
		return nil, err
	}
	incluidas := map[string]sql.NullInt64{}
	for rows.Next() {
		var ae string
		var id sql.NullInt64
		if err := rows.Scan(&ae, &id); err != nil {
			rows.Close()
			return nil, err
		}
		incluidas[ae] = id
	}
	rows.Close()
	es, err := ler(ctx, db, "WHERE viagem IN ("+marcas+") ORDER BY id", args...)
	if err != nil {
		return nil, err
	}
	porViagem := map[string]*Escolta{}
	porID := map[int64]*Escolta{}
	for _, e := range es {
		porID[e.ID] = e
		if porViagem[e.Viagem] == nil {
			porViagem[e.Viagem] = e
		}
	}
	var out []acaoPainel
	for _, v := range vs {
		if id, ok := incluidas[v.AE]; ok {
			// Já entrou: só completa os campos vazios, se a escolta ainda é
			// desta viagem.
			if e := porID[id.Int64]; id.Valid && e != nil {
				if c := preencher(e, v); len(c) > 0 {
					out = append(out, acaoPainel{v: v, e: e, campos: c})
				}
			}
			continue
		}
		if e := porViagem[v.AE]; e != nil {
			// Alguém já lançou a escolta desta viagem.
			out = append(out, acaoPainel{v: v, e: e, vincular: true, campos: preencher(e, v)})
			continue
		}
		out = append(out, acaoPainel{v: v, vincular: true})
	}
	return out, nil
}

// IncluirViagens põe no controle as viagens do painel que ainda não estão
// nele: Em trânsito, com o próximo nº SLC, na competência da previsão de
// início, com AE, motorista, placas e unidade. A viagem que já tem escolta
// só completa o que estiver vazio (o que o usuário digitou fica). Cada
// viagem entra uma vez: se a escolta mudar de viagem, ela não volta.
func (b *Banco) IncluirViagens(ctx context.Context, vs []ViagemPainel) (int, error) {
	sort.SliceStable(vs, func(i, j int) bool {
		if !vs[i].PrevisaoInicio.Equal(vs[j].PrevisaoInicio) {
			return vs[i].PrevisaoInicio.Before(vs[j].PrevisaoInicio)
		}
		return vs[i].AE < vs[j].AE
	})
	// Na leitura primeiro: sem nada a fazer, não abre gravação.
	plano, err := b.planejarPainel(ctx, b.r, vs)
	if err != nil || len(plano) == 0 {
		return 0, err
	}
	novas := 0
	err = b.Escrever(ctx, AutorPainel, func(tx *Tx) error {
		novas = 0
		plano, err := b.planejarPainel(ctx, tx, vs)
		if err != nil {
			return err
		}
		for _, a := range plano {
			e := a.e
			if e == nil {
				var max sql.NullInt64
				if err := tx.QueryRowContext(ctx, "SELECT MAX(slc) FROM escoltas").Scan(&max); err != nil {
					return err
				}
				slc := max.Int64 + 1
				e = &Escolta{Ano: a.v.PrevisaoInicio.Year(), Mes: int(a.v.PrevisaoInicio.Month()), SLC: &slc, Situacao: EmTransito, Viagem: a.v.AE}
				c := preencher(e, a.v)
				e.Motorista, e.Placas, e.Unidade = c["motorista"], c["placas"], c["unidade"]
				if err := tx.inserir(e); err != nil {
					return err
				}
				if err := tx.Historico(e, "incluir", "", "Viagem "+a.v.AE+" do painel (entrega no "+UFPainel+")"); err != nil {
					return err
				}
				novas++
			} else {
				for _, chave := range []string{"motorista", "placas", "unidade"} {
					s, ok := a.campos[chave]
					if !ok {
						continue
					}
					if err := tx.atualizar(e, chave+" = ?", s); err != nil {
						return err
					}
					if err := tx.Historico(e, chave, "", s); err != nil {
						return err
					}
				}
				if e.Situacao == Reservada && (a.campos["motorista"] != "" || a.campos["placas"] != "") {
					if err := tx.mudarSituacao(e, EmTransito); err != nil {
						return err
					}
				}
			}
			if a.vincular {
				if _, err := tx.ExecContext(ctx, "INSERT INTO viagens_painel (viagem, escolta_id, incluida_em) VALUES (?, ?, ?)",
					a.v.AE, e.ID, fmtHora(tx.agora)); err != nil {
					return err
				}
			}
		}
		return nil
	})
	return novas, err
}

// ViagensDoPainel junta as linhas do painel (documentos) por viagem: a
// previsão de início mais cedo e o primeiro motorista, placas e cidade de
// origem preenchidos.
func ViagensDoPainel(linhas []*domain.Trip) []ViagemPainel {
	var out []ViagemPainel
	idx := map[string]int{}
	for _, t := range linhas {
		ae := domain.AeKey(t.AutEmbarque)
		if ae == "" || t.PrevisaoInicio == nil {
			continue
		}
		i, ok := idx[ae]
		if !ok {
			i = len(out)
			idx[ae] = i
			out = append(out, ViagemPainel{AE: ae, PrevisaoInicio: t.PrevisaoInicio.In(domain.Loc)})
		}
		v := &out[i]
		if t.PrevisaoInicio.Before(v.PrevisaoInicio) {
			v.PrevisaoInicio = t.PrevisaoInicio.In(domain.Loc)
		}
		if v.Motorista == "" {
			v.Motorista = strings.ToUpper(limpar(t.Motorista))
		}
		if v.Placas == "" {
			var ps []string
			for _, p := range []string{t.PlacaVeiculo, t.PlacaCarreta} {
				if p = strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(p), " ", "")); p != "" {
					ps = append(ps, p)
				}
			}
			v.Placas = strings.Join(ps, "/")
		}
		if v.Unidade == "" {
			v.Unidade = limpar(t.CidadeOrigem)
		}
	}
	return out
}

package ops

import (
	"context"
	"fmt"
	"strings"

	"aslam/internal/domain"
	"aslam/internal/store"
)

// ─────────────────────────────────────────────────────────────
//  IMPORTAÇÃO DO PAINEL: as regras de gravação que o CSV do rastreamento
//  seguia, agora alimentadas pela OpenTech (internal/sincronia). Cada nota
//  vem com os valores em texto nas chaves dos campos do painel (datas
//  "dd/mm/aaaa hh:mm:ss"); o mês é o da Previsão de início.
// ─────────────────────────────────────────────────────────────

// Nota: um documento para o painel, campo → valor em texto.
type Nota map[string]string

// Resultado: o resumo da gravação de um mês.
type Resultado struct {
	Comp       store.Comp
	Recebidas  int // notas do mês
	Novas      int
	Conferidas int // notas abertas já existentes (com ou sem mudança)
	Alteradas  int // notas existentes com alguma coluna mudada
	Encerradas int // já com Saída do cliente: preservadas
	Repetidas  int // o mesmo documento da mesma AE mais de uma vez (vale a última)
	EmOutroMes int // nota nova que a mesma AE já tem em outro mês: não duplica
}

// valorDoTexto converte o texto para o tipo da coluna. Data ou número
// inválido aborta a gravação.
func valorDoTexto(f domain.Field, raw string) (domain.Value, error) {
	v := domain.Value{Kind: f.Kind}
	if domain.IsBlank(raw) {
		return v, nil
	}
	switch f.Kind {
	case domain.KText:
		v.S = strings.TrimSpace(raw)
	case domain.KDate, domain.KDateTime:
		t, ok := domain.ParseDateToken(raw)
		if !ok {
			return v, Userf("Data inválida para o campo %s: %s", f.Header, raw)
		}
		v.T = &t
	case domain.KNumber:
		n, ok := domain.ParseNumberCS(raw)
		if !ok {
			return v, Userf("Número inválido para o campo %s: %s", f.Header, raw)
		}
		v.N = &n
	case domain.KInt:
		n, ok := domain.ParseNumberCS(raw)
		if !ok {
			return v, Userf("Número inválido para o campo %s: %s", f.Header, raw)
		}
		i := int(n)
		v.I = &i
	}
	return v, nil
}

// ImportarNotas grava as notas de um mês, numa transação, com as regras do
// painel:
//   - nota nova (o documento ainda não está no mês na mesma AE): entra com
//     todos os campos e Revisada = 0. O mesmo número em outra AE é outra
//     nota: cada unidade numera as notas à parte;
//   - nota existente: o Início da viagem só preenche vazio; com Saída do
//     cliente preenchida, a linha fica preservada; senão, Situação e
//     Situação tempo são atualizadas e Chegada/Saída preenchem vazio;
//   - depois, os padrões de negócio (Motivo, Local, Área) e as semanas.
//
// origem vai na auditoria de cada alteração; detalhe, no resumo (que só é
// gravado quando algo mudou).
func ImportarNotas(ctx context.Context, s *store.Store, actor store.Actor, comp store.Comp, notas []Nota, origem, detalhe string) (*Resultado, error) {
	if !comp.Valid() {
		return nil, Userf("Mês inválido para importação.")
	}
	r := &Resultado{Comp: comp}
	type item struct {
		chave string // documento
		ae    string
		nota  Nota
	}
	// daAE: a chave de uma nota no mês (a AE e o documento).
	daAE := func(ae, chave string) string { return ae + "|" + chave }
	var itens []item
	vistos := map[string]bool{}
	for _, n := range notas {
		k := domain.NormalizeDocumentKey(n["documento"])
		if k == "" {
			continue
		}
		ae := domain.AeKey(n["autEmbarque"])
		if vistos[daAE(ae, k)] {
			r.Repetidas++
		}
		vistos[daAE(ae, k)] = true
		itens = append(itens, item{k, ae, n})
	}
	r.Recebidas = len(itens)

	err := s.Write(ctx, actor, func(tx *store.Tx) error {
		if err := tx.EnsureComp(comp); err != nil {
			return err
		}
		existentes, err := tx.TripsForUpdate(comp)
		if err != nil {
			return err
		}
		porDoc := map[string]*domain.Trip{} // AE|documento → a linha
		for _, t := range existentes {
			if k := domain.NormalizeDocumentKey(t.Documento); k != "" && porDoc[daAE(domain.AeKey(t.AutEmbarque), k)] == nil {
				porDoc[daAE(domain.AeKey(t.AutEmbarque), k)] = t
			}
		}

		// ── Notas existentes ──
		// As regras comparam com o valor ORIGINAL da linha; o mesmo
		// documento duas vezes: vence a última.
		depois := map[int64]*domain.Trip{}
		var novas []item
		for _, it := range itens {
			orig := porDoc[daAE(it.ae, it.chave)]
			if orig == nil {
				novas = append(novas, it)
				continue
			}
			a := depois[orig.ID]
			if a == nil {
				a = orig.Clone()
				depois[orig.ID] = a
			}
			// Início da viagem: só preenche vazio, ANTES da preservação.
			if err := preencherDataVazia(orig, a, it.nota, "inicioViagem"); err != nil {
				return err
			}
			// Saída preenchida = viagem encerrada: linha preservada.
			if orig.SaidaCliente != nil {
				r.Encerradas++
				continue
			}
			r.Conferidas++
			for _, k := range []string{"situacao", "situacaoTempoEntregaTratativa"} {
				v := strings.TrimSpace(it.nota[k])
				if v != "" && v != strings.TrimSpace(orig.Get(k).S) {
					_ = a.Set(k, domain.Value{Kind: domain.KText, S: v})
				}
			}
			for _, k := range []string{"chegadaCliente", "saidaCliente"} {
				if err := preencherDataVazia(orig, a, it.nota, k); err != nil {
					return err
				}
			}
		}
		for _, orig := range existentes {
			if a := depois[orig.ID]; a != nil {
				mud, err := tx.UpdateTrip(orig, a, origem)
				if err != nil {
					return err
				}
				if len(mud) > 0 {
					r.Alteradas++
				}
			}
		}

		// ── Notas novas: nascem com Revisada = 0 ──
		// A nota da mesma AE que já está em outro mês não é criada de novo:
		// a linha mudou de mês (Previsão de Início editada) depois que a
		// sincronização leu o painel; a consulta seguinte a atualiza lá.
		var criar []item
		for _, it := range novas {
			if it.ae != "" {
				outra, err := tx.NotaEmOutroMes(it.chave, it.ae, comp)
				if err != nil {
					return err
				}
				if outra != nil {
					r.EmOutroMes++
					continue
				}
			}
			criar = append(criar, it)
		}
		novas = criar
		ordem, err := tx.NextOrdem(comp)
		if err != nil {
			return err
		}
		for _, it := range novas {
			t := &domain.Trip{Ano: comp.Ano, Mes: comp.Mes, Ordem: ordem}
			ordem++
			for _, fld := range domain.StoredFields {
				raw, ok := it.nota[fld.Key]
				if !ok {
					continue
				}
				v, err := valorDoTexto(fld, raw)
				if err != nil {
					return err
				}
				_ = t.Set(fld.Key, v)
			}
			t.Revisada = domain.IntPtr(0)
			if err := tx.InsertTrip(t, origem); err != nil {
				return err
			}
		}
		r.Novas = len(novas)
		if r.Novas == 0 && r.Alteradas == 0 {
			return nil
		}

		// ── Padrões de negócio e semanas, no mês inteiro ──
		if err := aplicarPadroes(tx, s, comp, origem); err != nil {
			return err
		}
		if err := tx.RefreshWeeks(comp); err != nil {
			return err
		}
		return tx.Audit(store.AuditEntry{Acao: origem, Comp: comp, Detalhe: fmt.Sprintf(
			"%s: %d nota(s) do mês, %d nova(s), %d alterada(s), %d encerrada(s) preservada(s)",
			detalhe, r.Recebidas, r.Novas, r.Alteradas, r.Encerradas)})
	})
	if err != nil {
		return nil, err
	}
	return r, nil
}

func preencherDataVazia(orig, a *domain.Trip, n Nota, key string) error {
	if orig.Get(key).T != nil {
		return nil
	}
	raw := strings.TrimSpace(n[key])
	if raw == "" {
		return nil
	}
	t, ok := domain.ParseDateToken(raw)
	if !ok {
		return Userf("Data inválida para o campo %s: %s", key, raw)
	}
	return a.Set(key, domain.Value{Kind: domain.KDateTime, T: &t})
}

// aplicarPadroes: os padrões de negócio da importação, no mês inteiro:
//   - Motivo Diárias vazio: "Não gerou diárias" quando Valor Autorizado é
//     "Sem diárias", senão "Ag. Descarga";
//   - com Saída preenchida: Local vazio -> "CLIENTE"; Área Responsável vazia
//     -> "LOGÍSTICA" ("Sem diárias") ou "COMERCIAL".
func aplicarPadroes(tx *store.Tx, s *store.Store, comp store.Comp, origem string) error {
	trips, err := tx.TripsForUpdate(comp)
	if err != nil {
		return err
	}
	for _, t := range trips {
		domain.ComputeFormulas(t, s.Params)
		a := t.Clone()
		semDiarias := t.SemDiarias
		if domain.IsBlank(t.Motivo) {
			if semDiarias {
				a.Motivo = "Não gerou diárias"
			} else {
				a.Motivo = "Ag. Descarga"
			}
		}
		if t.SaidaCliente != nil {
			if domain.IsBlank(t.Local) {
				a.Local = "CLIENTE"
			}
			if domain.IsBlank(t.AreaResponsavel) {
				if semDiarias {
					a.AreaResponsavel = "LOGÍSTICA"
				} else {
					a.AreaResponsavel = "COMERCIAL"
				}
			}
		}
		if _, err := tx.UpdateTrip(t, a, origem); err != nil {
			return err
		}
	}
	return nil
}

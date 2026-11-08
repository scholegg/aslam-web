package ops

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aslam/internal/domain"
	"aslam/internal/store"
)

// A janela de edição da linha (Ctrl+Alt+E): os campos de Dados completos e
// as notas numa gravação; cada parte com a sua permissão; a Previsão de
// Início editável, levando a linha para o mês dela; conflito com quem
// alterou depois; a edição conta como manual para a sincronização.
func TestGravarLinha(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	out := store.Comp{Ano: 2026, Mes: 10}
	ini := time.Date(2026, 10, 28, 7, 15, 0, 0, domain.Loc)
	tr := &domain.Trip{Ano: 2026, Mes: 10, Ordem: 1, Documento: "101 102", AutEmbarque: "37000001", Motorista: "JOAO", Transportadora: "TRANSP A",
		CidadeOrigem: "SINOP", PrevisaoInicio: &ini}
	if err := s.Write(ctx, store.Actor{Nome: "carga"}, func(tx *store.Tx) error {
		if err := tx.EnsureComp(out); err != nil {
			return err
		}
		if err := tx.InsertTrip(tr, "teste"); err != nil {
			return err
		}
		return tx.RefreshWeeks(out)
	}); err != nil {
		t.Fatal(err)
	}
	trip, err := s.Trip(ctx, tr.ID)
	if err != nil {
		t.Fatal(err)
	}
	ns, err := s.NotasDe(ctx, []int64{trip.ID})
	if err != nil || len(ns[trip.ID]) != 2 {
		t.Fatalf("notas da linha: %v %v", ns, err)
	}
	n101 := ns[trip.ID][0]
	texto := func(key string) string { return TextoCelula(*domain.FieldByKey(key), trip) }
	ed := func(key, valor string) TabelaEdicao {
		return TabelaEdicao{ID: trip.ID, Campo: key, Valor: valor, Orig: texto(key)}
	}
	actor := store.Actor{Nome: "Ana"}

	// Sem Edição em Dados completos: o motorista não; a diferença da descarga
	// (campo da entrega) sim, com Edição em Dados Fiscais. Início da Viagem
	// não se edita, nem o que tem botão na linha do painel (Observações,
	// Devolução, Descarga).
	_, err = GravarLinha(ctx, s, actor, LinhaGravacao{ID: trip.ID, PodeNotas: true,
		Campos: []TabelaEdicao{ed("motorista", "MARIA"), ed("valorDifDescarga", "-20,00"), ed("inicioViagem", "01/11/2026 10:00:00"), ed("observacoes", "x")}})
	var erros ErrosTabela
	if !errors.As(err, &erros) || len(erros) != 3 || erros[0].Campo != "motorista" || erros[1].Campo != "inicioViagem" ||
		!strings.Contains(erros[1].Msg, "vem da OpenTech") || erros[2].Campo != "observacoes" || !strings.Contains(erros[2].Msg, "botão da linha") {
		t.Fatalf("permissões e campos travados: %v", err)
	}

	// A Unidade emitente não se edita na janela (vem da DANFE); a Situação
	// tempo só com um valor da lista.
	_, err = GravarLinha(ctx, s, actor, LinhaGravacao{ID: trip.ID, PodeCampos: true, PodeNotas: true,
		Campos: []TabelaEdicao{ed("situacaoTempoEntregaTratativa", "ADIANTADA")},
		Notas:  []TabelaEdicao{{ID: n101.ID, Campo: NotaUnidade, Valor: "sinop", Orig: ""}}})
	if !errors.As(err, &erros) || len(erros) != 2 || !strings.Contains(erros[0].Msg, "Escolha NO PRAZO, ATRASADA, POSSÍVEL ATRASO") || erros[1].Msg != MsgUnidadeNaLinha {
		t.Fatalf("unidade e situação tempo fora da lista: %v", err)
	}

	// Tudo: motorista, observações, a Situação tempo (sem acento também
	// vale), o peso da nota 101 e a Previsão de Início em novembro (a linha
	// vai para o mês dela).
	res, err := GravarLinha(ctx, s, actor, LinhaGravacao{ID: trip.ID, PodeCampos: true, PodeNotas: true,
		Campos: []TabelaEdicao{ed("motorista", "MARIA"), ed("comercial", "conferido"), ed("previsaoInicio", "02/11/2026 06:00:00"),
			ed("situacaoTempoEntregaTratativa", "possivel atraso")},
		Notas: []TabelaEdicao{{ID: n101.ID, Campo: NotaPeso, Valor: "1234,5", Orig: ""}}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Celulas != 5 || res.MovidaPara == nil || *res.MovidaPara != (store.Comp{Ano: 2026, Mes: 11}) || !strings.Contains(res.Mensagem(), "novembro/2026") {
		t.Errorf("resultado: %+v %q", res, res.Mensagem())
	}
	depois, _ := s.Trip(ctx, trip.ID)
	if depois.Motorista != "MARIA" || depois.Comercial != "conferido" || depois.Mes != 11 || depois.SituacaoTempoEntregaTratativa != "POSSÍVEL ATRASO" || depois.PrevisaoInicio == nil || depois.PrevisaoInicio.Day() != 2 {
		t.Errorf("linha gravada: %+v", depois)
	}
	ns, _ = s.NotasDe(ctx, []int64{trip.ID})
	if n := ns[trip.ID][0]; n.Unidade != "" || n.Peso == nil || *n.Peso != 1234.5 || n.AlteradoPor != "Ana" {
		t.Errorf("nota gravada: %+v", n)
	}
	if trips, _ := s.Trips(ctx, out); len(trips) != 0 {
		t.Errorf("a linha ficou em outubro: %d", len(trips))
	}
	// Manual: a sincronização com a OpenTech não sobrescreve.
	m, err := s.EdicoesManuais(ctx)
	if err != nil || !m.Campos[trip.ID]["previsaoInicio"] || !m.Campos[trip.ID]["motorista"] {
		t.Errorf("edições manuais: %+v %v", m, err)
	}

	// Conflito: a janela aberta antes da gravação acima.
	_, err = GravarLinha(ctx, s, actor, LinhaGravacao{ID: trip.ID, PodeCampos: true, Campos: []TabelaEdicao{ed("motorista", "PEDRO")}})
	if !errors.As(err, &erros) || len(erros) != 1 || !strings.Contains(erros[0].Msg, "alterado por Ana") {
		t.Errorf("conflito: %v", err)
	}
	// Nota de outra linha ou sem permissão.
	_, err = GravarLinha(ctx, s, actor, LinhaGravacao{ID: trip.ID, PodeCampos: true,
		Notas: []TabelaEdicao{{ID: n101.ID, Campo: NotaCteFrete, Valor: "123", Orig: ""}}})
	if !errors.As(err, &erros) || len(erros) != 1 || erros[0].ID != n101.ID || !strings.Contains(erros[0].Msg, "Dados Fiscais") {
		t.Errorf("nota sem Edição em Dados Fiscais: %v", err)
	}
	// Nada mudou.
	trip, _ = s.Trip(ctx, trip.ID)
	if res, err := GravarLinha(ctx, s, actor, LinhaGravacao{ID: trip.ID, PodeCampos: true, Campos: []TabelaEdicao{ed("motorista", "MARIA")}}); err != nil || res.Celulas != 0 ||
		!strings.Contains(res.Mensagem(), "Nada mudou") {
		t.Errorf("sem mudança: %+v %v", res, err)
	}
}

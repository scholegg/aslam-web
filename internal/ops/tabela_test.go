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

func tabelaTeste(t *testing.T) (*store.Store, store.Comp, []*domain.Trip) {
	t.Helper()
	ctx := context.Background()
	s, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	c := store.Comp{Ano: 2026, Mes: 10}
	ini := time.Date(2026, 10, 5, 8, 0, 0, 0, domain.Loc)
	linhas := []*domain.Trip{
		{Documento: "100", AutEmbarque: "AE1", Transportadora: "TRANSP A", PrevisaoInicio: &ini, Peso: domain.FloatPtr(1000)},
		{Documento: "101", AutEmbarque: "AE1", Transportadora: "TRANSP A"},
		{Documento: "102", AutEmbarque: "AE2", Transportadora: "TRANSP B", Observacoes: "linha 1\r\nlinha 2"},
	}
	err = s.Write(ctx, store.Actor{Nome: "carga"}, func(tx *store.Tx) error {
		if err := tx.EnsureComp(c); err != nil {
			return err
		}
		for i, tr := range linhas {
			tr.Ano, tr.Mes, tr.Ordem = c.Ano, c.Mes, int64(i+1)
			if err := tx.InsertTrip(tr, "teste"); err != nil {
				return err
			}
		}
		return tx.RefreshWeeks(c)
	})
	if err != nil {
		t.Fatal(err)
	}
	trips, _ := s.Trips(ctx, c)
	return s, c, trips
}

func docs(trips []*domain.Trip) string {
	var d []string
	for _, t := range trips {
		d = append(d, t.Documento)
	}
	return strings.Join(d, ",")
}

func TestGravarTabela(t *testing.T) {
	ctx := context.Background()
	s, c, trips := tabelaTeste(t)
	actor := store.Actor{Nome: "admin"}
	a, b, cc := trips[0], trips[1], trips[2]
	campo := func(key string) domain.Field { return *domain.FieldByKey(key) }

	// Texto da célula: \r\n vira \n, como o navegador entrega.
	if got := TextoCelula(campo("observacoes"), cc); got != "linha 1\nlinha 2" {
		t.Errorf("TextoCelula observações: %q", got)
	}

	// Conflito numa célula + edição válida noutra: nada é gravado.
	_, err := GravarTabela(ctx, s, actor, TabelaGravacao{Comp: c, Edicoes: []TabelaEdicao{
		{ID: a.ID, Campo: "transportadora", Valor: "TRANSP Z", Orig: "TRANSP A"},
		{ID: b.ID, Campo: "transportadora", Valor: "TRANSP Y", Orig: "OUTRA COISA"},
		{ID: cc.ID, Campo: "chegadaCliente", Valor: "31/02/2026", Orig: ""},
	}})
	var erros ErrosTabela
	if !errors.As(err, &erros) || len(erros) != 2 || erros[0].ID != b.ID || erros[1].Campo != "chegadaCliente" {
		t.Fatalf("esperava 2 erros (conflito e data inválida): %v", err)
	}
	if got, _ := s.Trip(ctx, a.ID); got.Transportadora != "TRANSP A" {
		t.Error("com erro em outra célula, nada pode ser gravado")
	}

	// Só o que mudou de verdade: peso digitado de outro jeito não conta.
	res, err := GravarTabela(ctx, s, actor, TabelaGravacao{Comp: c, Edicoes: []TabelaEdicao{
		{ID: a.ID, Campo: "transportadora", Valor: "TRANSP Z", Orig: "TRANSP A"},
		{ID: a.ID, Campo: "peso", Valor: "1.000,00", Orig: "1000"},
		{ID: cc.ID, Campo: "observacoes", Valor: "linha 1\nlinha 2", Orig: "linha 1\nlinha 2"},
		{ID: b.ID, Campo: "valorDifDescarga", Valor: "-12,5", Orig: ""},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Celulas != 2 || res.Linhas != 2 {
		t.Errorf("células/linhas alteradas: %+v", res)
	}
	if got, _ := s.Trip(ctx, b.ID); got.ValorDifDescarga == nil || *got.ValorDifDescarga != -12.5 {
		t.Errorf("Valor Dif Descarga negativa: %v", got.ValorDifDescarga)
	}
	if _, err := GravarTabela(ctx, s, actor, TabelaGravacao{Comp: c, Edicoes: []TabelaEdicao{{ID: a.ID, Campo: "valorAutorizado", Valor: "1", Orig: ""}}}); err == nil {
		t.Error("coluna calculada não pode ser editada")
	}
	// Previsão de Início e Início da Viagem vêm da importação: nem na
	// edição nem em linha nova.
	_, err = GravarTabela(ctx, s, actor, TabelaGravacao{Comp: c,
		Edicoes: []TabelaEdicao{
			{ID: a.ID, Campo: "previsaoInicio", Valor: "06/10/2026 08:00:00", Orig: "05/10/2026 08:00:00"},
			{ID: b.ID, Campo: "inicioViagem", Valor: "06/10/2026 09:00:00", Orig: ""},
		},
		Novas: []TabelaNova{{Tmp: "n9", Valores: map[string]string{"documento": "999", "inicioViagem": "06/10/2026"}}},
	})
	erros = nil
	if !errors.As(err, &erros) || len(erros) != 3 || !strings.Contains(erros[0].Msg, "importação") {
		t.Errorf("Previsão de Início/Início da Viagem editáveis na tabela: %v %+v", err, erros)
	}
	if got, _ := s.Trip(ctx, a.ID); !got.PrevisaoInicio.Equal(*a.PrevisaoInicio) {
		t.Error("Previsão de Início mudou pela tabela")
	}

	// Linhas: no início, duplicada abaixo da original, no fim; exclusão.
	b2, _ := s.Trip(ctx, b.ID)
	res, err = GravarTabela(ctx, s, actor, TabelaGravacao{Comp: c,
		Novas: []TabelaNova{
			{Tmp: "n1", Apos: 0, Valores: map[string]string{"documento": "090"}},
			{Tmp: "n2", Apos: a.ID, Origem: a.ID, Valores: map[string]string{"documento": "100", "autEmbarque": "AE1", "semanaEntrega": "7"}},
			{Tmp: "n3", Apos: cc.ID, Valores: map[string]string{"autEmbarque": "AE3", "previsaoEntrega": "20/10/2026 10:00"}},
		},
		Exclusoes: []TabelaExclusao{{ID: b.ID, Versao: b2.Versao}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Incluidas != 3 || res.Excluidas != 1 {
		t.Errorf("incluídas/excluídas: %+v", res)
	}
	agora, _ := s.Trips(ctx, c)
	if got := docs(agora); got != "090,100,100,102," {
		t.Errorf("ordem depois de incluir/excluir: %q", got)
	}
	dup := agora[2]
	if dup.SemanaEntrega == nil || *dup.SemanaEntrega != 7 {
		t.Errorf("semana digitada na duplicada deveria prevalecer: %v", dup.SemanaEntrega)
	}
	// Previsão de Início (que a tela não edita) vem da linha duplicada.
	if dup.PrevisaoInicio == nil || !dup.PrevisaoInicio.Equal(*a.PrevisaoInicio) || dup.InicioViagem != nil {
		t.Errorf("duplicada sem as datas de início da original: %v %v", dup.PrevisaoInicio, dup.InicioViagem)
	}
	// Sem semana digitada, a de embarque vem da menor Previsão de Início da AE1.
	if dup.SemanaEmbarque == nil || *dup.SemanaEmbarque != *domain.IsoWeek(a.PrevisaoInicio) {
		t.Errorf("semana de embarque calculada pela AE: %v", dup.SemanaEmbarque)
	}
	log, _, _ := s.AuditLog(ctx, store.AuditFilter{Limit: 50})
	achou := false
	for _, e := range log {
		if e.Acao == "excluir_tabela" && e.ViagemID == b.ID && strings.Contains(e.Detalhe, "TRANSP A") {
			achou = true
		}
	}
	if !achou {
		t.Error("exclusão sem os valores da linha na auditoria")
	}

	// Recusas de linha: sem Documento/AE; exclusão com versão velha.
	a2, _ := s.Trip(ctx, a.ID)
	_, err = GravarTabela(ctx, s, actor, TabelaGravacao{Comp: c,
		Novas:     []TabelaNova{{Tmp: "n9", Valores: map[string]string{"transportadora": "SÓ ISSO"}}},
		Exclusoes: []TabelaExclusao{{ID: a2.ID, Versao: a2.Versao - 1}},
	})
	if !errors.As(err, &erros) || len(erros) != 2 {
		t.Errorf("esperava 2 recusas: %v", err)
	}
}

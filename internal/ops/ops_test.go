package ops

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aslam/internal/domain"
	"aslam/internal/store"
)

func openTestStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "teste.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// nota: um documento como a sincronização com a OpenTech monta.
func nota(ae, sit, tempo, doc, dest, cidade, prevIni, ini, prevEnt, cheg, saida string) Nota {
	return Nota{"cidadeOrigem": "SINOP", "autEmbarque": ae, "situacao": sit, "situacaoTempoEntregaTratativa": tempo, "documento": doc,
		"destinatario": dest, "cidadeDestinatario": cidade, "estadoDestinatario": "MT", "motorista": "JOÃO", "placaVeiculo": "ABC1D23",
		"placaCarreta": "", "transportadora": "TRANSP", "previsaoInicio": prevIni, "inicioViagem": ini, "previsaoEntrega": prevEnt,
		"chegadaCliente": cheg, "saidaCliente": saida}
}

// Regras da importação do painel (as do CSV antigo): notas novas com
// Revisada 0 e os padrões; nas existentes, situação atualizada, datas só
// preenchem vazio e a nota com saída fica preservada.
func TestImportarNotas(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	actor := store.Actor{Nome: "teste"}
	jun := store.Comp{Ano: 2026, Mes: 6}

	r, err := ImportarNotas(ctx, s, actor, jun, []Nota{
		nota("AE1", "EM VIAGEM", "NO PRAZO", "88607", "CLIENTE A", "CUIABÁ", "15/06/2026 08:00:00", "15/06/2026 09:00:00", "18/06/2026 10:00:00", "", ""),
		nota("AE1", "EM VIAGEM", "", "88608", "CLIENTE B", "CUIABÁ", "16/06/2026 08:00:00", "", "17/06/2026 10:00:00", "", ""),
		nota("AE1", "EM VIAGEM", "", "", "SEM DOCUMENTO", "CUIABÁ", "16/06/2026 08:00:00", "", "", "", ""),
	}, "sincronizar_opentech", "OpenTech")
	if err != nil {
		t.Fatal(err)
	}
	if r.Novas != 2 || r.Conferidas != 0 || r.Recebidas != 2 {
		t.Fatalf("resultado 1: %+v", r)
	}
	trips, _ := s.Trips(ctx, jun)
	if len(trips) != 2 {
		t.Fatalf("linhas: %d", len(trips))
	}
	a := trips[0]
	if a.Revisada == nil || *a.Revisada != 0 || a.EstadoDestinatario != "MT" || a.InicioViagem == nil {
		t.Errorf("linha nova: revisada=%v uf=%q início=%v", a.Revisada, a.EstadoDestinatario, a.InicioViagem)
	}
	// Semana pela MENOR Previsão de Início da AE (15/06 -> S25) nas duas.
	if *trips[0].SemanaEmbarque != 25 || *trips[1].SemanaEmbarque != 25 || *trips[1].SemanaEntrega != 25 {
		t.Errorf("semanas: %v %v %v", *trips[0].SemanaEmbarque, *trips[1].SemanaEmbarque, *trips[1].SemanaEntrega)
	}
	if a.Motivo != "Não gerou diárias" {
		t.Errorf("sem chegada = sem diárias: %q", a.Motivo)
	}

	// De novo, sem mudança: nada gravado nem auditado.
	_, antes, _ := s.AuditLog(ctx, store.AuditFilter{Limit: 1})
	r, err = ImportarNotas(ctx, s, actor, jun, []Nota{
		nota("AE1", "EM VIAGEM", "NO PRAZO", "88607", "CLIENTE A", "CUIABÁ", "15/06/2026 08:00:00", "15/06/2026 09:00:00", "18/06/2026 10:00:00", "", ""),
	}, "sincronizar_opentech", "OpenTech")
	if _, depois, _ := s.AuditLog(ctx, store.AuditFilter{Limit: 1}); err != nil || r.Conferidas != 1 || r.Alteradas != 0 || depois != antes {
		t.Errorf("sem mudança: %+v %v (auditoria %d -> %d)", r, err, antes, depois)
	}

	// Situação atualizada e chegada/saída preenchidas; com a saída, a nota
	// fica preservada na próxima.
	r, err = ImportarNotas(ctx, s, actor, jun, []Nota{
		nota("AE1", "ENTREGUE/COLETADO", "ATRASADA", "88607", "OUTRO NOME", "X", "15/06/2026 08:00:00", "", "18/06/2026 10:00:00", "18/06/2026 11:00:00", "21/06/2026 11:00:00"),
	}, "sincronizar_opentech", "OpenTech")
	if err != nil || r.Alteradas != 1 || r.Novas != 0 {
		t.Fatalf("resultado 2: %+v %v", r, err)
	}
	trips, _ = s.Trips(ctx, jun)
	a = trips[0]
	if a.Situacao != "ENTREGUE/COLETADO" || a.SituacaoTempoEntregaTratativa != "ATRASADA" || a.SaidaCliente == nil || a.Local != "CLIENTE" ||
		a.AreaResponsavel != "LOGÍSTICA" || a.Destinatario != "CLIENTE A" {
		t.Errorf("atualização: sit=%q tempo=%q saida=%v local=%q area=%q dest=%q", a.Situacao, a.SituacaoTempoEntregaTratativa, a.SaidaCliente, a.Local, a.AreaResponsavel, a.Destinatario)
	}
	r, err = ImportarNotas(ctx, s, actor, jun, []Nota{
		nota("AE1", "EM VIAGEM", "NO PRAZO", "88607", "X", "X", "15/06/2026 08:00:00", "", "", "", ""),
	}, "sincronizar_opentech", "OpenTech")
	if err != nil || r.Encerradas != 1 || r.Alteradas != 0 {
		t.Fatalf("preservação: %+v %v", r, err)
	}
	if _, err := ImportarNotas(ctx, s, actor, jun, []Nota{nota("AE9", "EM VIAGEM", "", "1", "X", "X", "15/06/2026 08:00:00", "", "31/31/2026", "", "")}, "x", "x"); err == nil {
		t.Error("data inválida aceita")
	}

	// Edição pelo painel: só campos permitidos, sem negativo, revisada 0/1.
	b := trips[1]
	if _, err := UpdateTrip(ctx, s, actor, UpdateRequest{ID: b.ID, Fields: map[string]string{"documento": "1"}}); err == nil {
		t.Error("documento não é editável")
	}
	if _, err := UpdateTrip(ctx, s, actor, UpdateRequest{ID: b.ID, Fields: map[string]string{"gastosDescargas": "-1"}}); err == nil {
		t.Error("negativo recusado")
	}
	up, err := UpdateTrip(ctx, s, actor, UpdateRequest{ID: b.ID, KeepSheet: true,
		Fields:   map[string]string{"previsaoEntrega": "2026-06-30T10:00:00", "revisada": "1", "casoDevolucao": "7"},
		Expected: map[string]string{"revisada": "0"}})
	if err != nil {
		t.Fatal(err)
	}
	if *up.Revisada != 1 || *up.CasoDevolucao != 3 || up.Mes != 6 || *up.SemanaEntrega != 25 {
		t.Errorf("update: rev=%v caso=%v mes=%d sem=%v", *up.Revisada, *up.CasoDevolucao, up.Mes, *up.SemanaEntrega)
	}
	// Conflito: o valor esperado não bate mais.
	_, err = UpdateTrip(ctx, s, actor, UpdateRequest{ID: b.ID, Fields: map[string]string{"revisada": "0"}, Expected: map[string]string{"revisada": "0"}})
	if _, ok := err.(*ConflictError); !ok {
		t.Errorf("conflito esperado, veio %v", err)
	}

	// Calculadora: sem peso não grava.
	if _, err := SaveDischargeCalc(ctx, s, actor, b.ID, "250,00", "x"); err == nil {
		t.Error("sem peso deveria recusar")
	}
	// Com peso e Valor Descarga: grava a diferença e a Obs. Valor Descarga.
	peso, valor := 25000.0, 1000.0
	if err := s.Write(ctx, actor, func(tx *store.Tx) error {
		antes, err := tx.TripForUpdate(b.ID)
		if err != nil {
			return err
		}
		depois := antes.Clone()
		depois.Peso, depois.GastosDescargas = &peso, &valor
		_, err = tx.UpdateTrip(antes, depois, "teste")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	res, err := SaveDischargeCalc(ctx, s, actor, b.ID, "1.100,00", "  cliente aceitou a diferença  ")
	if err != nil {
		t.Fatal(err)
	}
	gravada, _ := s.Trip(ctx, b.ID)
	if res.ValorDifDescarga == nil || *res.ValorDifDescarga != 100 || gravada.ObsValorDescarga != "cliente aceitou a diferença" {
		t.Errorf("cálculo: dif=%v obs=%q", res.ValorDifDescarga, gravada.ObsValorDescarga)
	}
	if _, err := SaveDischargeCalc(ctx, s, actor, b.ID, "1.100,00", strings.Repeat("a", MaxObsValorDescarga+1)); err == nil {
		t.Error("observação longa demais deveria recusar")
	}
	// Obs. Valor Descarga obrigatória: vazia ou só com espaços, nada é gravado.
	calcs, _ := s.Calcs(ctx, store.Comp{Ano: gravada.Ano, Mes: gravada.Mes})
	for _, vazia := range []string{"", "   "} {
		if _, err := SaveDischargeCalc(ctx, s, actor, b.ID, "1.300,00", vazia); err == nil || !strings.Contains(err.Error(), "Informe a Obs. Valor Descarga") {
			t.Errorf("obs %q deveria recusar: %v", vazia, err)
		}
	}
	if depois, _ := s.Calcs(ctx, store.Comp{Ano: gravada.Ano, Mes: gravada.Mes}); len(depois) != len(calcs) {
		t.Errorf("cálculo com a obs vazia entrou no histórico: %d → %d", len(calcs), len(depois))
	}
	if gravada, _ = s.Trip(ctx, b.ID); gravada.ObsValorDescarga != "cliente aceitou a diferença" {
		t.Errorf("recusa não pode alterar a observação: %q", gravada.ObsValorDescarga)
	}

	entries, total, _ := s.AuditLog(ctx, store.AuditFilter{Limit: 500})
	if total == 0 || len(entries) == 0 {
		t.Error("auditoria vazia")
	}
	_ = time.Now
	_ = domain.Now
}

// A nota que a mesma AE já tem em outro mês não é criada de novo (a linha
// mudou de mês depois que a sincronização leu o painel): AE 37884069, que
// ficou duplicada sem cidade, UF e motorista. Outra AE com o mesmo número
// de documento continua entrando.
func TestImportarNotaEmOutroMes(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	actor := store.Actor{Nome: "OpenTech"}
	out, nov := store.Comp{Ano: 2026, Mes: 10}, store.Comp{Ano: 2026, Mes: 11}
	if _, err := ImportarNotas(ctx, s, actor, out, []Nota{
		nota("37884069", "EM VIAGEM", "NO PRAZO", "203229 91182", "SUPER MERCADO ZONA SUL", "RIO DE JANEIRO", "30/10/2026 12:00:00", "", "04/11/2026 08:00:00", "", ""),
	}, "sincronizar_opentech", "OpenTech"); err != nil {
		t.Fatal(err)
	}
	// A sincronização leu o painel com a linha em novembro e grava lá a nota
	// (sem cidade, UF e motorista: a AE já era conhecida, sem o detalhe).
	sem := nota(" 37884069 ", "EM VIAGEM", "NO PRAZO", "203229  91182", "SUPER MERCADO ZONA SUL", "", "02/11/2026 09:00:00", "", "05/11/2026 20:36:00", "", "")
	delete(sem, "motorista")
	delete(sem, "estadoDestinatario")
	outraAE := nota("37999999", "EM VIAGEM", "NO PRAZO", "203229 91182", "OUTRO CLIENTE", "SINOP", "02/11/2026 09:00:00", "", "05/11/2026 20:36:00", "", "")
	r, err := ImportarNotas(ctx, s, actor, nov, []Nota{sem, outraAE}, "sincronizar_opentech", "OpenTech")
	if err != nil {
		t.Fatal(err)
	}
	if r.Novas != 1 || r.EmOutroMes != 1 {
		t.Fatalf("resultado: %+v", r)
	}
	ns, _ := s.Trips(ctx, nov)
	if len(ns) != 1 || ns[0].AutEmbarque != "37999999" {
		t.Fatalf("novembro: %d linha(s) %+v", len(ns), ns)
	}
	os, _ := s.Trips(ctx, out)
	if len(os) != 1 || os[0].Motorista != "JOÃO" || os[0].CidadeDestinatario != "RIO DE JANEIRO" {
		t.Fatalf("outubro: %+v", os)
	}
}

// O mesmo número de nota em outra AE, no mesmo mês, é outra nota (cada
// unidade numera as notas à parte): entra como nova, e a linha da outra AE
// fica como estava. Repetida é só a da mesma AE.
func TestImportarMesmoNumeroOutraAE(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	actor := store.Actor{Nome: "OpenTech"}
	dez := store.Comp{Ano: 2026, Mes: 12}
	canaa := nota("38140300", "EM VIAGEM", "NO PRAZO", "93190", "CLIENTE DE NOVA CANAA", "VÁRZEA GRANDE", "01/12/2026 06:00:00", "", "04/12/2026 08:00:00", "", "")
	if _, err := ImportarNotas(ctx, s, actor, dez, []Nota{canaa}, "sincronizar_opentech", "OpenTech"); err != nil {
		t.Fatal(err)
	}
	sinop := nota("38269007", "CHEGADA AO CLIENTE", "NO PRAZO", "93190", "CLIENTE DE SINOP", "CAMPOS", "02/12/2026 06:00:00", "", "06/12/2026 08:00:00", "05/12/2026 09:00:00", "")
	r, err := ImportarNotas(ctx, s, actor, dez, []Nota{canaa, sinop}, "sincronizar_opentech", "OpenTech")
	if err != nil {
		t.Fatal(err)
	}
	if r.Novas != 1 || r.Conferidas != 1 || r.Alteradas != 0 || r.Repetidas != 0 || r.EmOutroMes != 0 {
		t.Fatalf("resultado: %+v", r)
	}
	ts, _ := s.Trips(ctx, dez)
	por := map[string]*domain.Trip{}
	for _, tr := range ts {
		por[tr.AutEmbarque] = tr
	}
	if len(ts) != 2 || por["38269007"] == nil || por["38269007"].ChegadaCliente == nil || por["38269007"].CidadeDestinatario != "CAMPOS" {
		t.Fatalf("dezembro: %d linha(s), Sinop %+v", len(ts), por["38269007"])
	}
	if o := por["38140300"]; o.Situacao != "EM VIAGEM" || o.ChegadaCliente != nil || o.Destinatario != "CLIENTE DE NOVA CANAA" {
		t.Errorf("a linha da outra AE foi mexida: %+v", o)
	}
}

// Excluir uma linha pelo id (aslam viagem excluir): só com a AE da linha;
// a auditoria guarda os valores e a nota conta como excluída à mão (a
// sincronização não a recria).
func TestExcluirLinha(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	nov := store.Comp{Ano: 2026, Mes: 11}
	if _, err := ImportarNotas(ctx, s, store.Actor{Nome: "OpenTech"}, nov, []Nota{
		nota("37884069", "EM VIAGEM", "NO PRAZO", "203229 91182", "SUPER MERCADO ZONA SUL", "", "02/11/2026 09:00:00", "", "05/11/2026 20:36:00", "", ""),
		nota("37884069", "EM VIAGEM", "NO PRAZO", "91200", "OUTRO", "", "03/11/2026 09:00:00", "", "06/11/2026 20:36:00", "", ""),
	}, "sincronizar_opentech", "OpenTech"); err != nil {
		t.Fatal(err)
	}
	ts, _ := s.Trips(ctx, nov)
	alvo := ts[0]
	cli := store.Actor{Nome: "Linha de comando"}
	if _, err := ExcluirLinha(ctx, s, cli, alvo.ID, "37000000"); err == nil || !strings.Contains(err.Error(), "não da AE 37000000") {
		t.Fatalf("AE errada: %v", err)
	}
	if _, err := ExcluirLinha(ctx, s, cli, 999999, "37884069"); err == nil || !strings.Contains(err.Error(), "não encontrada") {
		t.Fatalf("linha inexistente: %v", err)
	}
	if ts, _ := s.Trips(ctx, nov); len(ts) != 2 {
		t.Fatalf("recusada apagou: %d", len(ts))
	}
	got, err := ExcluirLinha(ctx, s, cli, alvo.ID, " 37884069 ")
	if err != nil || got.ID != alvo.ID {
		t.Fatalf("excluir: %v %+v", err, got)
	}
	if ts, _ := s.Trips(ctx, nov); len(ts) != 1 || ts[0].Documento != "91200" {
		t.Fatalf("depois de excluir: %+v", ts)
	}
	m, err := s.EdicoesManuais(ctx)
	if k := domain.NormalizeDocumentKey("203229 91182"); err != nil || !m.Excluido(k, "37884069") || m.Excluido(k, "37999999") {
		t.Fatalf("a nota excluída não ficou marcada como excluída à mão só na AE dela: %v", err)
	}
	es, _, _ := s.AuditLog(ctx, store.AuditFilter{Limit: 5})
	achou := false
	for _, e := range es {
		if e.Acao == "excluir_tabela" && e.ViagemID == alvo.ID && e.UsuarioNome == "Linha de comando" && strings.Contains(e.Detalhe, "SUPER MERCADO ZONA SUL") {
			achou = true
		}
	}
	if !achou {
		t.Errorf("auditoria da exclusão: %+v", es)
	}
}

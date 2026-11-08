package sincronia

import (
	"context"
	"errors"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"aslam/internal/domain"
	"aslam/internal/opentech"
	"aslam/internal/ops"
	"aslam/internal/store"
)

func h(dia, hora, min int) *time.Time {
	t := time.Date(2026, 6, dia, hora, min, 0, 0, domain.Loc)
	return &t
}

type fonteFalsa struct {
	aes        []opentech.AEResumo
	detalhes   map[string]*opentech.AEDetalhe
	entregas   []opentech.Entrega
	chegadas   []opentech.ChegadaSaida
	restantes  []opentech.Restante
	pedidos    []string // AEs detalhadas
	canceladas []string // AEs canceladas na OpenTech
	mu         sync.Mutex
	placas     []string // placas consultadas para chegada e saída (em paralelo)
}

// consultadas: as placas pedidas, em ordem (as chamadas correm em paralelo).
func (f *fonteFalsa) consultadas() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	sort.Strings(f.placas)
	return strings.Join(f.placas, ",")
}

func (f *fonteFalsa) RelacaoAEs(context.Context, time.Time, time.Time) ([]opentech.AEResumo, error) {
	return f.aes, nil
}
func (f *fonteFalsa) AEsCanceladas(context.Context, time.Time, time.Time) ([]string, error) {
	return f.canceladas, nil
}
func (f *fonteFalsa) DetalheAE(_ context.Context, ae string) (*opentech.AEDetalhe, error) {
	f.pedidos = append(f.pedidos, ae)
	if d, ok := f.detalhes[ae]; ok {
		return d, nil
	}
	return nil, errors.New("Regra de gerenciamento de risco da viagem não permite o retorno dos dados")
}
func (f *fonteFalsa) Entregas(context.Context, time.Time, time.Time) ([]opentech.Entrega, error) {
	return f.entregas, nil
}
func (f *fonteFalsa) ChegadasSaidas(_ context.Context, _, _ time.Time, placa string) ([]opentech.ChegadaSaida, error) {
	f.mu.Lock()
	f.placas = append(f.placas, placa)
	f.mu.Unlock()
	var out []opentech.ChegadaSaida
	for _, c := range f.chegadas {
		for _, a := range f.aes {
			if a.AE == c.AE && a.Placa == placa {
				out = append(out, c)
			}
		}
	}
	return out, nil
}
func (f *fonteFalsa) DistanciasRestantes(context.Context) ([]opentech.Restante, error) {
	return f.restantes, nil
}

// O painel pela OpenTech: a nota que o painel já tem atualiza (situação,
// chegada, saída, situação tempo); AE nova entra pelo detalhe (cidade, UF,
// motorista); nota cancelada não entra; a Docas vem com o nome corrigido;
// detalhe que falha vira aviso; sem mudança, nada é gravado. O que foi
// feito à mão fica: a tratativa do tempo, a nota excluída e a entregue.
func TestSincronizar(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	jun := store.Comp{Ano: 2026, Mes: 6}
	nota := func(ae, doc, sit, tempo, dest string, prevIni, prevEnt *time.Time) ops.Nota {
		return ops.Nota{"autEmbarque": ae, "documento": doc, "situacao": sit, "situacaoTempoEntregaTratativa": tempo,
			"destinatario": dest, "previsaoInicio": texto(prevIni), "previsaoEntrega": texto(prevEnt)}
	}
	if _, err := ops.ImportarNotas(ctx, st, store.Actor{Nome: "t"}, jun, []ops.Nota{
		nota("100", "D1", "EM VIAGEM", "", "CLIENTE A", h(15, 8, 0), h(18, 10, 0)),
		nota("500", "D6", "EM VIAGEM", "ATRASADA", "CLIENTE C", h(19, 6, 0), h(21, 8, 0)),
		nota("500", "D9", "ENTREGUE/COLETADO", "NO PRAZO", "CLIENTE C", h(19, 6, 0), h(22, 8, 0)),
		nota("600", "D7", "EM VIAGEM", "", "CLIENTE D", h(8, 6, 0), h(10, 8, 0)),
		nota("700", "D8", "EM VIAGEM", "", "CLIENTE E", h(19, 6, 0), h(22, 8, 0)),
		nota("800", "D10", "EM VIAGEM", "", "CLIENTE F", h(19, 6, 0), h(23, 8, 0)),
	}, "t", "t"); err != nil {
		t.Fatal(err)
	}
	// À mão: a tratativa da D6 (ATRASADA → NO PRAZO) e a D8 excluída.
	if err := st.Write(ctx, store.Actor{Nome: "u"}, func(tx *store.Tx) error {
		ts, err := tx.TripsForUpdate(jun)
		if err != nil {
			return err
		}
		for _, tr := range ts {
			switch tr.Documento {
			case "D6":
				a := tr.Clone()
				a.SituacaoTempoEntregaTratativa = "NO PRAZO"
				if _, err := tx.UpdateTrip(tr, a, "editar"); err != nil {
					return err
				}
			case "D8":
				if err := tx.DeleteTrip(tr, "excluir_tabela"); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	agora := *h(20, 10, 0)
	f := &fonteFalsa{
		aes: []opentech.AEResumo{
			{AE: "100", Situacao: "CONCLUÍDO", Origem: "SINOP", Transportadora: "TRANSP LTDA", Placa: "AAA1A11", PrevInicio: h(15, 8, 0), Inicio: h(15, 9, 0)},
			{AE: "200", Situacao: "AGUARDANDO", Origem: "MATUPA", Transportadora: "OUTRA TRANSP", Placa: "ABC1D23", PrevInicio: h(21, 6, 0)},
			{AE: "300", Situacao: "EM ANDAMENTO", PrevInicio: h(19, 6, 0)},
			{AE: "400", Situacao: "EM ANDAMENTO", Origem: "SINOP", PrevInicio: h(18, 6, 0), Inicio: h(18, 7, 0)},
			{AE: "500", Situacao: "EM ANDAMENTO", Placa: "BBB2B22", PrevInicio: h(19, 6, 0), Inicio: h(19, 7, 0)},
			{AE: "600", Situacao: "CONCLUÍDO", Placa: "CCC3C33", PrevInicio: h(8, 6, 0), Inicio: h(8, 7, 0)},
			{AE: "700", Situacao: "EM ANDAMENTO", Placa: "DDD4D44", PrevInicio: h(19, 6, 0)},
			{AE: "800", Situacao: "EM ANDAMENTO", Placa: "EEE5E55", PrevInicio: h(19, 6, 0), Inicio: h(19, 7, 0)},
		},
		detalhes: map[string]*opentech.AEDetalhe{
			"200": {AE: "200", Motorista: "JOÃO", Placa: "ABC1D23", Documentos: []opentech.DocumentoAE{
				{Numero: "D2", Situacao: "EM VIAGEM", CodSituacao: 4, Destinatario: "MERCADO B", Cidade: "CUIABA", UF: "MT", Prevista: h(23, 8, 0)}}},
			"400": {AE: "400", Motorista: "ANA", Documentos: []opentech.DocumentoAE{
				{Numero: "D4 / ZMOU1", Situacao: "EM VIAGEM", CodSituacao: 4, Destinatario: "COMPANHIA DOCAS DO ESTADO DE SÃO APULO", Cidade: "SANTOS", UF: "SP", Prevista: h(22, 8, 0)},
				{Numero: "D5", Situacao: "CANCELADO", CodSituacao: 8, Destinatario: "X", Prevista: h(22, 8, 0)}}},
		},
		entregas: []opentech.Entrega{
			{AE: "100", Documento: "D1", Situacao: "ENTREGUE/COLETADO", CodSituacao: 1, Destinatario: "CLIENTE A", Prevista: h(18, 10, 0), Realizada: h(18, 15, 0)},
			{AE: "200", Documento: "D2", Situacao: "EM VIAGEM", Destinatario: "MERCADO B", Prevista: h(23, 8, 0)},
			{AE: "500", Documento: "D6", Situacao: "CHEGADA AO CLIENTE", Destinatario: "CLIENTE C", Prevista: h(21, 8, 0)},
			{AE: "500", Documento: "D9", Situacao: "PENDENTE", CodSituacao: 7, Destinatario: "CLIENTE C", Prevista: h(22, 8, 0)},
			{AE: "600", Documento: "D7", Situacao: "ENTREGUE/COLETADO", CodSituacao: 1, Destinatario: "CLIENTE D", Prevista: h(10, 8, 0), Realizada: h(10, 9, 0)},
			{AE: "700", Documento: "D8", Situacao: "EM VIAGEM", Destinatario: "CLIENTE E", Prevista: h(22, 8, 0)},
			{AE: "800", Documento: "D10", Situacao: "EM VIAGEM", Destinatario: "CLIENTE F", Prevista: h(23, 8, 0)},
		},
		chegadas: []opentech.ChegadaSaida{
			{AE: "100", Destinatario: "CLIENTE A", Prevista: h(18, 10, 0), Chegada: h(18, 10, 20), Saida: h(18, 15, 0)},
			{AE: "500", Destinatario: "CLIENTE C", Prevista: h(21, 8, 0), Chegada: h(20, 9, 0)},
			{AE: "600", Destinatario: "CLIENTE D", Prevista: h(10, 8, 0), Chegada: h(10, 8, 10), Saida: h(10, 12, 0)},
		},
		restantes: []opentech.Restante{
			{AE: "200", Documento: "D2", Km: 1200},         // 70 h: 17 km/h, no prazo
			{AE: "400", Documento: "D4 / ZMOU1", Km: 2000}, // 46 h: 43 km/h, possível atraso
		},
	}
	r, err := Sincronizar(ctx, st, f, agora, false)
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(f.pedidos)
	if r.AEs != 8 || r.Novas != 2 || r.Alteradas != 5 || r.Detalhadas != 3 || strings.Join(f.pedidos, ",") != "200,300,400" ||
		len(r.Avisos) != 1 || !strings.Contains(r.Avisos[0], "AE 300") {
		t.Fatalf("resultado: %+v (detalhadas %v)", r, f.pedidos)
	}
	// Chegada e saída por placa, só de nota que já chegou ao cliente e não
	// tem a saída: a AE em andamento e a concluída com previsão recente; a
	// aguardando, a concluída há mais tempo (só na conferência completa), a
	// AE sem placa, a da nota excluída e a em viagem (D10) ficam de fora.
	if f.consultadas() != "AAA1A11,BBB2B22" || r.Placas != 2 {
		t.Errorf("placas consultadas: %v", f.placas)
	}
	trips, _ := st.Trips(ctx, jun)
	por := map[string]*domain.Trip{}
	for _, tr := range trips {
		por[tr.Documento] = tr
	}
	if len(trips) != 7 || por["D5"] != nil || por["D8"] != nil {
		t.Fatalf("notas no painel: %d (cancelada? %v; excluída? %v)", len(trips), por["D5"] != nil, por["D8"] != nil)
	}
	d1 := por["D1"]
	if d1.Situacao != "ENTREGUE/COLETADO" || d1.ChegadaCliente == nil || d1.SaidaCliente == nil || d1.InicioViagem == nil || d1.SituacaoTempoEntregaTratativa != "NO PRAZO" {
		t.Errorf("nota atualizada: %+v", d1)
	}
	d2 := por["D2"]
	if d2.AutEmbarque != "200" || d2.CidadeDestinatario != "CUIABA" || d2.EstadoDestinatario != "MT" || d2.Motorista != "JOÃO" || d2.CidadeOrigem != "MATUPA" ||
		d2.Transportadora != "OUTRA TRANSP" || d2.PlacaVeiculo != "ABC1D23" || d2.PrevisaoEntrega == nil || d2.SituacaoTempoEntregaTratativa != "NO PRAZO" || d2.Revisada == nil || *d2.Revisada != 0 {
		t.Errorf("nota nova: %+v", d2)
	}
	d4 := por["D4 / ZMOU1"]
	if d4 == nil || d4.Destinatario != "COMPANHIA DOCAS DO ESTADO DE SÃO PAULO" || !domain.IsMercadoExterno(d4) || d4.SituacaoTempoEntregaTratativa != "POSSÍVEL ATRASO" {
		t.Errorf("nota da Docas: %+v", d4)
	}
	// A tratativa fica (a OpenTech daria ADIANTADA); a situação e a
	// chegada, que ninguém mexeu, atualizam.
	if d6 := por["D6"]; d6.SituacaoTempoEntregaTratativa != "NO PRAZO" || d6.Situacao != "CHEGADA AO CLIENTE" || d6.ChegadaCliente == nil {
		t.Errorf("nota com tratativa: %+v", d6)
	}
	// Entregue no painel não volta a pendente (o início da viagem, vazio,
	// preenche).
	if d9 := por["D9"]; d9.Situacao != "ENTREGUE/COLETADO" || d9.SituacaoTempoEntregaTratativa != "NO PRAZO" || d9.InicioViagem == nil {
		t.Errorf("nota entregue: %+v", d9)
	}
	// A concluída há mais tempo atualiza a situação; o tempo, sem a
	// chegada, vai pela data realizada.
	if d7 := por["D7"]; d7.Situacao != "ENTREGUE/COLETADO" || d7.ChegadaCliente != nil || d7.SituacaoTempoEntregaTratativa != "ATRASADA" {
		t.Errorf("nota da AE concluída: %+v", d7)
	}
	if r.Texto() != "Painel: 2 nota(s) nova(s), 5 atualizada(s) (1 aviso(s))." {
		t.Errorf("texto: %q", r.Texto())
	}

	// Conferência completa: a AE concluída há mais tempo também pede
	// chegada e saída; a AE nova já não é detalhada (só a que falhou), e a
	// nota da AE 100, já com saída, não pede mais.
	f.pedidos, f.placas = nil, nil
	r, err = Sincronizar(ctx, st, f, agora, true)
	if err != nil || r.Novas != 0 || r.Alteradas != 1 || strings.Join(f.pedidos, ",") != "300" || f.consultadas() != "BBB2B22,CCC3C33" {
		t.Errorf("2ª sincronização: %+v %v (detalhadas %v, placas %v)", r, err, f.pedidos, f.placas)
	}
	trips, _ = st.Trips(ctx, jun)
	for _, tr := range trips {
		if tr.Documento == "D7" && (tr.ChegadaCliente == nil || tr.SaidaCliente == nil || tr.SituacaoTempoEntregaTratativa != "NO PRAZO") {
			t.Errorf("nota da AE concluída, conferida: %+v", tr)
		}
	}

	// De novo, nada mudou na OpenTech: nada gravado.
	f.pedidos, f.placas = nil, nil
	r, err = Sincronizar(ctx, st, f, agora, false)
	if err != nil || r.Novas != 0 || r.Alteradas != 0 || f.consultadas() != "BBB2B22" {
		t.Errorf("3ª sincronização: %+v %v (placas %v)", r, err, f.placas)
	}
	m, err := st.EdicoesManuais(ctx)
	if err != nil || !m.Excluidos["D8"] || !m.Campos[d6ID(trips)]["situacaoTempoEntregaTratativa"] {
		t.Errorf("edições manuais: %+v %v", m, err)
	}
}

func d6ID(ts []*domain.Trip) int64 {
	for _, t := range ts {
		if t.Documento == "D6" {
			return t.ID
		}
	}
	return 0
}

func TestSituacaoTempo(t *testing.T) {
	agora := *h(20, 10, 0)
	km := func(v float64) *float64 { return &v }
	for _, c := range []struct {
		nome, sit, quer  string
		prev, cheg, real *time.Time
		restante         *float64
	}{
		{"chegou 20 min depois", "ENTREGUE/COLETADO", "NO PRAZO", h(18, 10, 0), h(18, 10, 20), nil, nil},
		{"chegou 40 min depois", "CHEGADA AO CLIENTE", "ATRASADA", h(18, 10, 0), h(18, 10, 40), nil, nil},
		{"chegou 1 dia antes", "EM ENTREGA/COLETA", "ADIANTADA", h(18, 10, 0), h(17, 10, 0), nil, nil},
		{"entregue sem chegada: a realizada", "ENTREGUE/COLETADO", "ADIANTADA", h(18, 10, 0), nil, h(17, 9, 0), nil},
		{"entregue sem data", "ENTREGUE/COLETADO", "", h(18, 10, 0), nil, nil, nil},
		{"em viagem, previsão vencida", "EM VIAGEM", "ATRASADA", h(19, 10, 0), nil, nil, km(10)},
		{"em viagem, 30 km/h", "EM VIAGEM", "POSSÍVEL ATRASO", h(21, 10, 0), nil, nil, km(720)},
		{"em viagem, 20 km/h", "EM VIAGEM", "NO PRAZO", h(21, 10, 0), nil, nil, km(480)},
		{"em viagem, sem distância", "EM VIAGEM", "NO PRAZO", h(21, 10, 0), nil, nil, nil},
		{"sem previsão", "EM VIAGEM", "", nil, nil, nil, nil},
	} {
		if got := SituacaoTempo(c.sit, c.prev, c.cheg, c.real, c.restante, agora); got != c.quer {
			t.Errorf("%s: %q, quer %q", c.nome, got, c.quer)
		}
	}
	if CorrigirNome(" COMPANHIA DOCAS DO ESTADO DE SÃO APULO ") != "COMPANHIA DOCAS DO ESTADO DE SÃO PAULO" {
		t.Error("nome da Docas sem correção")
	}
	if d, a := Periodo(*h(20, 10, 0)); !d.Equal(time.Date(2026, 5, 1, 0, 0, 0, 0, domain.Loc)) || !a.Equal(h(20, 10, 0).AddDate(0, 0, 60)) {
		t.Errorf("período: %v %v", d, a)
	}
}

// O relatório de chegadas corta o nome do destinatário (45 caracteres): o
// nome cortado é o mesmo destinatário da lista de entregas (AE 37848564,
// "... GMA DE ITAPERUNA" × "... GMA DE ITAPERUNA LTDA"); nome curto
// diferente, não.
func TestAcharChegadaNomeCortado(t *testing.T) {
	prev := time.Date(2026, 11, 3, 12, 0, 0, 0, domain.Loc)
	cheg := time.Date(2026, 11, 1, 13, 31, 11, 0, domain.Loc)
	idx := indiceChegadas([]opentech.ChegadaSaida{
		{AE: "37848564", Destinatario: "IND.ECOM.DE CARNES E CHARQUE GMA DE ITAPERUNA", Prevista: &prev, Chegada: &cheg},
		{AE: "37848564", Destinatario: "FRIGO", Prevista: &prev},
	})
	doc := opentech.DocumentoAE{Numero: "91064", Destinatario: "IND.ECOM.DE CARNES E CHARQUE GMA DE ITAPERUNA LTDA", Prevista: &prev}
	if cs := acharChegada(idx, "37848564", doc, true); cs == nil || cs.Chegada == nil || !cs.Chegada.Equal(cheg) {
		t.Errorf("nome cortado: %+v", cs)
	}
	if cs := acharChegada(idx, "37848564", opentech.DocumentoAE{Destinatario: "FRIGORIFICO X", Prevista: &prev}, true); cs != nil {
		t.Errorf("nome curto diferente casou: %+v", cs)
	}
	if !mesmoDestinatario("Companhia Docas do Estado de São Paulo", "COMPANHIA DOCAS DO ESTADO DE SAO PAULO") || mesmoDestinatario("FRIGO", "FRIGORIFICO X") {
		t.Error("mesmoDestinatario")
	}
}

// fonteQueMove: a linha muda de mês (Previsão de Início editada na janela
// da linha) enquanto a sincronização busca as chegadas, depois de ter lido
// o painel.
type fonteQueMove struct {
	*fonteFalsa
	mover func()
}

func (f fonteQueMove) ChegadasSaidas(ctx context.Context, desde, ate time.Time, placa string) ([]opentech.ChegadaSaida, error) {
	f.mover()
	return f.fonteFalsa.ChegadasSaidas(ctx, desde, ate, placa)
}

// A linha que mudou de mês no meio da consulta não é criada de novo no mês
// antigo (AE 37884069: duplicada em novembro sem cidade, UF e motorista,
// depois que a linha foi para outubro); a consulta avisa, e a seguinte
// atualiza a nota no mês novo.
func TestSincronizarLinhaMovidaDuranteAConsulta(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	jun, mai := store.Comp{Ano: 2026, Mes: 6}, store.Comp{Ano: 2026, Mes: 5}
	if _, err := ops.ImportarNotas(ctx, st, store.Actor{Nome: "OpenTech"}, jun, []ops.Nota{{"autEmbarque": "900", "documento": "D20", "situacao": "EM VIAGEM",
		"destinatario": "CLIENTE M", "cidadeDestinatario": "RIO DE JANEIRO", "estadoDestinatario": "RJ", "motorista": "ROBERT",
		"previsaoInicio": texto(h(19, 6, 0)), "previsaoEntrega": texto(h(22, 8, 0))}}, "t", "t"); err != nil {
		t.Fatal(err)
	}
	ts, _ := st.Trips(ctx, jun)
	linha := ts[0]
	f := fonteQueMove{fonteFalsa: &fonteFalsa{
		aes:      []opentech.AEResumo{{AE: "900", Situacao: "EM ANDAMENTO", Origem: "SINOP", Placa: "MOV1A11", PrevInicio: h(19, 6, 0)}},
		entregas: []opentech.Entrega{{AE: "900", Documento: "D20", Situacao: "CHEGADA AO CLIENTE", Destinatario: "CLIENTE M", Prevista: h(22, 8, 0)}},
	}}
	movida := false
	f.mover = func() {
		if movida {
			return
		}
		movida = true
		orig := ops.TextoCelula(*domain.FieldByKey("previsaoInicio"), linha)
		if _, err := ops.GravarLinha(ctx, st, store.Actor{Nome: "Ana"}, ops.LinhaGravacao{ID: linha.ID, PodeCampos: true,
			Campos: []ops.TabelaEdicao{{ID: linha.ID, Campo: "previsaoInicio", Valor: "30/05/2026 12:00:00", Orig: orig}}}); err != nil {
			t.Fatal(err)
		}
	}
	r, err := Sincronizar(ctx, st, f, *h(20, 10, 0), false)
	if err != nil {
		t.Fatal(err)
	}
	if !movida {
		t.Fatal("a fonte não moveu a linha (a consulta não buscou as chegadas)")
	}
	if ts, _ := st.Trips(ctx, jun); len(ts) != 0 {
		t.Fatalf("a nota foi criada de novo em junho: %+v", ts[0])
	}
	ms, _ := st.Trips(ctx, mai)
	if len(ms) != 1 || ms[0].Motorista != "ROBERT" || ms[0].CidadeDestinatario != "RIO DE JANEIRO" {
		t.Fatalf("maio: %+v", ms)
	}
	if r.Novas != 0 || !strings.Contains(strings.Join(r.Avisos, " | "), "não foram criadas de novo") {
		t.Errorf("resultado: novas=%d avisos=%v", r.Novas, r.Avisos)
	}
	// A consulta seguinte encontra a nota em maio e a atualiza lá.
	f.mover = func() {}
	r, err = Sincronizar(ctx, st, f, *h(20, 10, 40), false)
	if err != nil {
		t.Fatal(err)
	}
	ms, _ = st.Trips(ctx, mai)
	if ts, _ := st.Trips(ctx, jun); len(ts) != 0 || len(ms) != 1 || ms[0].Situacao != "CHEGADA AO CLIENTE" || len(r.Avisos) != 0 {
		t.Errorf("consulta seguinte: junho=%d maio=%+v avisos=%v", len(ts), ms, r.Avisos)
	}
}

// AE cancelada na OpenTech sai do painel antes da leitura dele, e a AE que a
// substitui (o mesmo veículo e as mesmas notas) entra como nova, com cidade,
// UF e motorista: AE 37950408 cancelada, 37950444 no lugar. Antes, as notas
// da AE nova casavam com as linhas da cancelada e a AE nova nunca entrava.
func TestSincronizarAECancelada(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	jun := store.Comp{Ano: 2026, Mes: 6}
	nota := func(ae, doc, dest string) ops.Nota {
		return ops.Nota{"autEmbarque": ae, "documento": doc, "situacao": "EM VIAGEM", "destinatario": dest, "cidadeDestinatario": "JANDIRA",
			"estadoDestinatario": "SP", "motorista": "MARIO", "placaVeiculo": "QCR9J05", "previsaoInicio": texto(h(19, 21, 0)), "previsaoEntrega": texto(h(22, 8, 0))}
	}
	if _, err := ops.ImportarNotas(ctx, st, store.Actor{Nome: "OpenTech"}, jun, []ops.Nota{
		nota("37950408", "91609", "PATAGONIA MEAT"), nota("37950408", "91610", "T&C FOODS"), nota("500", "D9", "OUTRO CLIENTE"),
	}, Origem, "t"); err != nil {
		t.Fatal(err)
	}
	nova := opentech.AEResumo{AE: "37950444", Situacao: "EM ANDAMENTO", Origem: "SINOP", Placa: "QCR9J05", PrevInicio: h(19, 21, 0), Inicio: h(20, 7, 6)}
	f := &fonteFalsa{
		aes:        []opentech.AEResumo{nova},
		canceladas: []string{"37950408", "37999999"}, // a segunda não está no painel
		detalhes: map[string]*opentech.AEDetalhe{"37950444": {AE: "37950444", Motorista: "MARIO HENRIQUE", Placa: "QCR9J05", PrevInicio: h(19, 21, 0),
			Documentos: []opentech.DocumentoAE{
				{Numero: "91609", Situacao: "EM VIAGEM", CodSituacao: 4, Destinatario: "PATAGONIA MEAT", Cidade: "JANDIRA", UF: "SP", Prevista: h(22, 8, 0)},
				{Numero: "91610", Situacao: "EM VIAGEM", CodSituacao: 4, Destinatario: "T&C FOODS", Cidade: "SAO PAULO", UF: "SP", Prevista: h(22, 10, 0)}}}},
		entregas: []opentech.Entrega{
			{AE: "37950444", Documento: "91609", Situacao: "EM VIAGEM", Destinatario: "PATAGONIA MEAT", Prevista: h(22, 8, 0)},
			{AE: "37950444", Documento: "91610", Situacao: "EM VIAGEM", Destinatario: "T&C FOODS", Prevista: h(22, 10, 0)}},
	}
	r, err := Sincronizar(ctx, st, f, *h(20, 10, 0), false)
	if err != nil {
		t.Fatal(err)
	}
	if r.Excluidas != 2 || r.Canceladas["37950408"] != 2 || len(r.Canceladas) != 1 || r.Novas != 2 || !strings.Contains(r.Texto(), "2 excluída(s) de AE cancelada") {
		t.Fatalf("resultado: excluídas=%d canceladas=%v novas=%d texto=%q", r.Excluidas, r.Canceladas, r.Novas, r.Texto())
	}
	ts, _ := st.Trips(ctx, jun)
	porAE := map[string][]*domain.Trip{}
	for _, tr := range ts {
		porAE[tr.AutEmbarque] = append(porAE[tr.AutEmbarque], tr)
	}
	if len(porAE["37950408"]) != 0 || len(porAE["37950444"]) != 2 || len(porAE["500"]) != 1 {
		t.Fatalf("linhas por AE: %v", map[string]int{"37950408": len(porAE["37950408"]), "37950444": len(porAE["37950444"]), "500": len(porAE["500"])})
	}
	for _, tr := range porAE["37950444"] {
		if tr.Motorista != "MARIO HENRIQUE" || tr.EstadoDestinatario != "SP" || tr.CidadeDestinatario == "" {
			t.Errorf("nota %s da AE nova sem o detalhe: %+v", tr.Documento, tr)
		}
	}
	// Na auditoria, com os valores; não conta como exclusão à mão.
	es, _, _ := st.AuditLog(ctx, store.AuditFilter{Limit: 50})
	n := 0
	for _, e := range es {
		if e.Acao == ops.AcaoCanceladaOpenTech && e.UsuarioNome == "OpenTech" && strings.Contains(e.Detalhe, "37950408") {
			n++
		}
	}
	m, _ := st.EdicoesManuais(ctx)
	if n != 2 || m.Excluidos[domain.NormalizeDocumentKey("91609")] {
		t.Errorf("auditoria: %d exclusão(ões) cancelada_opentech; nota marcada como excluída à mão: %v", n, m.Excluidos)
	}
	// A consulta seguinte: nada mais a excluir nem a criar.
	r, err = Sincronizar(ctx, st, f, *h(20, 10, 40), false)
	if err != nil || r.Excluidas != 0 || r.Novas != 0 {
		t.Errorf("consulta seguinte: %v excluídas=%d novas=%d", err, r.Excluidas, r.Novas)
	}
}

// Sem a lista das canceladas (erro da OpenTech), nada é excluído: só o aviso.
func TestSincronizarCanceladasComErro(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	jun := store.Comp{Ano: 2026, Mes: 6}
	if _, err := ops.ImportarNotas(ctx, st, store.Actor{Nome: "OpenTech"}, jun, []ops.Nota{{"autEmbarque": "37950408", "documento": "91609",
		"situacao": "EM VIAGEM", "destinatario": "X", "previsaoInicio": texto(h(19, 21, 0))}}, Origem, "t"); err != nil {
		t.Fatal(err)
	}
	f := fonteSemCanceladas{&fonteFalsa{}}
	r, err := Sincronizar(ctx, st, f, *h(20, 10, 0), false)
	if err != nil {
		t.Fatal(err)
	}
	if ts, _ := st.Trips(ctx, jun); len(ts) != 1 || r.Excluidas != 0 || !strings.Contains(strings.Join(r.Avisos, "|"), "AEs canceladas: fora do ar") {
		t.Errorf("linhas=%d excluídas=%d avisos=%v", len(ts), r.Excluidas, r.Avisos)
	}
}

type fonteSemCanceladas struct{ *fonteFalsa }

func (fonteSemCanceladas) AEsCanceladas(context.Context, time.Time, time.Time) ([]string, error) {
	return nil, errors.New("fora do ar")
}

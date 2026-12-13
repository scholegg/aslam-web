package sincronia

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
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
		// Na nota já entregue entram só as datas: a Situação tempo fica.
		if tr.Documento == "D7" && (tr.ChegadaCliente == nil || tr.SaidaCliente == nil || tr.SituacaoTempoEntregaTratativa != "ATRASADA") {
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
	if err != nil || !m.Excluido("D8", "700") || m.Excluido("D8", "701") || !m.Campos[d6ID(trips)]["situacaoTempoEntregaTratativa"] {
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
func TestCasarChegadasNomeCortado(t *testing.T) {
	prev := time.Date(2026, 11, 3, 12, 0, 0, 0, domain.Loc)
	outra := prev.Add(24 * time.Hour)
	cheg := time.Date(2026, 11, 1, 13, 31, 11, 0, domain.Loc)
	linhas := []opentech.ChegadaSaida{
		{AE: "37848564", Destinatario: "IND.ECOM.DE CARNES E CHARQUE GMA DE ITAPERUNA", Prevista: &prev, Chegada: &cheg},
		{AE: "37848564", Destinatario: "FRIGO", Prevista: &prev},
	}
	nota := notaChegada{nomes: []string{"IND.ECOM.DE CARNES E CHARQUE GMA DE ITAPERUNA LTDA"}, prevista: &prev}
	if cs := casarChegadas(linhas, []notaChegada{nota})[0]; cs == nil || cs.Chegada == nil || !cs.Chegada.Equal(cheg) {
		t.Errorf("nome cortado: %+v", cs)
	}
	// Outro nome, outra previsão, e o relatório tem mais linhas que notas:
	// nada casa.
	if cs := casarChegadas(linhas, []notaChegada{{nomes: []string{"FRIGORIFICO X"}, prevista: &outra}})[0]; cs != nil {
		t.Errorf("nome curto diferente casou: %+v", cs)
	}
	if !mesmoDestinatario("Companhia Docas do Estado de São Paulo", "COMPANHIA DOCAS DO ESTADO DE SAO PAULO") || mesmoDestinatario("FRIGO", "FRIGORIFICO X") {
		t.Error("mesmoDestinatario")
	}
}

// A lista de entregas e o relatório de chegadas nem sempre trazem o mesmo
// nome de destinatário para a nota (casos de novembro de 2026): a nota casa
// pelo nome que o painel gravou, pela previsão ou pela data realizada, que
// os dois trazem iguais; e cada linha do relatório serve a uma nota só.
func TestCasarChegadasNomeDiferente(t *testing.T) {
	d := func(dia, hora, min int) *time.Time {
		v := time.Date(2026, 11, dia, hora, min, 0, 0, domain.Loc)
		return &v
	}
	saidas := func(m map[int]*opentech.ChegadaSaida, n int) string {
		var out []string
		for i := 0; i < n; i++ {
			if m[i] == nil || m[i].Saida == nil {
				out = append(out, "-")
				continue
			}
			out = append(out, m[i].Saida.Format("02 15:04"))
		}
		return strings.Join(out, ", ")
	}

	// AE 37950444: a nota 91610 é "COSTA MEAT" na lista e "T&C FOODS" no
	// relatório; a previsão é a mesma (o painel ainda não tem a nota: sem o
	// nome dele).
	linhas := []opentech.ChegadaSaida{
		{Destinatario: "PATAGONIA MEAT FOODSERVICE LTDA", Prevista: d(12, 7, 0), Realizada: d(13, 10, 1), Chegada: d(11, 18, 6), Saida: d(13, 10, 1)},
		{Destinatario: "T&C FOODS COMERCIO E DISTRIBUICAO LTDA", Prevista: d(14, 7, 0), Realizada: d(13, 12, 16), Chegada: d(13, 10, 21), Saida: d(13, 12, 16)},
		{Destinatario: "COPROSUL COM. IMP. E EXPORTACAO LTDA", Prevista: d(16, 7, 0), Realizada: d(13, 17, 36), Chegada: d(13, 15, 1), Saida: d(13, 17, 36)},
	}
	notas := []notaChegada{
		{i: 0, nomes: []string{"PATAGONIA MEAT FOODSERVICE LTDA"}, prevista: d(12, 7, 0), realizada: d(13, 10, 1)},
		{i: 1, nomes: []string{"COSTA MEAT DISTRIBUIDORA DE ALIMENTOS LTDA"}, prevista: d(14, 7, 0), realizada: d(13, 12, 16)},
		{i: 2, nomes: []string{"COPROSUL COM. IMP. E EXPORTACAO LTDA"}, prevista: d(16, 7, 0), realizada: d(13, 17, 36)},
	}
	if got := saidas(casarChegadas(linhas, notas), 3); got != "13 10:01, 13 12:16, 13 17:36" {
		t.Errorf("pela previsão: %s", got)
	}
	// O nome que o painel gravou (o do detalhe da AE) é o do relatório.
	notas[1] = notaChegada{i: 1, nomes: []string{"COSTA MEAT DISTRIBUIDORA DE ALIMENTOS LTDA", "T&C FOODS COMERCIO E DISTRIBUICAO LTDA"}}
	if got := saidas(casarChegadas(linhas, notas), 3); got != "13 10:01, 13 12:16, 13 17:36" {
		t.Errorf("pelo nome do painel: %s", got)
	}
	// Sem a previsão nem o nome: pela data realizada.
	notas[1] = notaChegada{i: 1, nomes: []string{"COSTA MEAT DISTRIBUIDORA DE ALIMENTOS LTDA"}, realizada: d(13, 12, 16)}
	if got := saidas(casarChegadas(linhas[:2], notas[1:2]), 3); got != "-, 13 12:16, -" {
		t.Errorf("pela data realizada: %s", got)
	}
	// Sem nada em comum, mas sobra uma nota e uma linha (uma linha por nota).
	notas[1] = notaChegada{i: 1, nomes: []string{"COSTA MEAT DISTRIBUIDORA DE ALIMENTOS LTDA"}}
	if got := saidas(casarChegadas(linhas, notas), 3); got != "13 10:01, 13 12:16, 13 17:36" {
		t.Errorf("a que sobra: %s", got)
	}
	// Com mais linhas que notas, a que sobra não é de ninguém.
	if got := saidas(casarChegadas(linhas, notas[1:2]), 3); got != "-, -, -" {
		t.Errorf("sobra sem certeza: %s", got)
	}

	// AE 37939131: duas notas do mesmo destinatário, "ARENA 1 COMERCIO DE
	// ALIMENTOS LTDA" na lista e "ARENA COMERCIO DE ALIMENTOS" no relatório,
	// com a mesma previsão e as mesmas datas: cada uma fica com uma linha.
	linhas = []opentech.ChegadaSaida{
		{Destinatario: "FORMOSO CARNES E DERIVADOS LTDA", Prevista: d(10, 17, 36), Chegada: d(10, 6, 27), Saida: d(10, 15, 37)},
		{Destinatario: "ARENA COMERCIO DE ALIMENTOS", Prevista: d(12, 17, 36), Chegada: d(10, 6, 27), Saida: d(10, 15, 38)},
		{Destinatario: "ARENA COMERCIO DE ALIMENTOS", Prevista: d(12, 17, 36), Chegada: d(10, 6, 27), Saida: d(10, 15, 38)},
	}
	notas = []notaChegada{
		{i: 0, nomes: []string{"FORMOSO CARNES E DERIVADOS LTDA"}, prevista: d(10, 17, 36)},
		{i: 1, nomes: []string{"ARENA 1 COMERCIO DE ALIMENTOS LTDA"}, prevista: d(12, 17, 36)},
		{i: 2, nomes: []string{"ARENA 1 COMERCIO DE ALIMENTOS LTDA"}, prevista: d(12, 17, 36)},
	}
	m := casarChegadas(linhas, notas)
	if got := saidas(m, 3); got != "10 15:37, 10 15:38, 10 15:38" || m[1] == m[2] {
		t.Errorf("duas notas do mesmo destinatário: %s", got)
	}

	// Duas notas de nomes desconhecidos com a mesma previsão e datas
	// diferentes: a data realizada desempata; sem ela, nenhuma casa.
	linhas = []opentech.ChegadaSaida{
		{Destinatario: "CLIENTE A", Prevista: d(12, 8, 0), Realizada: d(12, 10, 0), Chegada: d(12, 9, 0), Saida: d(12, 10, 0)},
		{Destinatario: "CLIENTE B", Prevista: d(12, 8, 0), Realizada: d(12, 15, 0), Chegada: d(12, 14, 0), Saida: d(12, 15, 0)},
		{Destinatario: "CLIENTE C", Prevista: d(13, 8, 0)},
	}
	notas = []notaChegada{
		{i: 0, nomes: []string{"LOCAL DE ENTREGA 1"}, prevista: d(12, 8, 0), realizada: d(12, 15, 0)},
		{i: 1, nomes: []string{"LOCAL DE ENTREGA 2"}, prevista: d(12, 8, 0), realizada: d(12, 10, 0)},
	}
	if got := saidas(casarChegadas(linhas, notas), 2); got != "12 15:00, 12 10:00" {
		t.Errorf("desempate pela data realizada: %s", got)
	}
	notas[0].realizada, notas[1].realizada = nil, nil
	if got := saidas(casarChegadas(linhas, notas), 2); got != "-, -" {
		t.Errorf("mesma previsão, datas diferentes, sem desempate: %s", got)
	}
	// Uma linha só para duas notas do mesmo destinatário: nenhuma casa.
	linhas = []opentech.ChegadaSaida{{Destinatario: "CLIENTE A", Prevista: d(20, 8, 0), Saida: d(12, 10, 0)}}
	notas = []notaChegada{{i: 0, nomes: []string{"CLIENTE A"}, prevista: d(12, 8, 0)}, {i: 1, nomes: []string{"CLIENTE A"}, prevista: d(13, 8, 0)}}
	if got := saidas(casarChegadas(linhas, notas), 2); got != "-, -" {
		t.Errorf("uma linha para duas notas: %s", got)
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
	if n != 2 || m.Excluido(domain.NormalizeDocumentKey("91609"), "37950408") || m.Excluido(domain.NormalizeDocumentKey("91609"), "37950444") {
		t.Errorf("auditoria: %d exclusão(ões) cancelada_opentech; nota marcada como excluída à mão", n)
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

// A nota casa com a chegada e a saída mesmo quando a lista de entregas e o
// relatório de chegadas trazem nomes de destinatário diferentes (pela
// previsão, ou pelo nome que o painel gravou). A nota antiga de uma AE
// concluída, fora da conferência do dia (15 dias), é recuperada pela
// conferência com mais dias (aslam rastreio consultar -conferir-dias).
func TestSincronizarNomeDiferenteEConferenciaLonga(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	jun := store.Comp{Ano: 2026, Mes: 6}
	if _, err := ops.ImportarNotas(ctx, st, store.Actor{Nome: "t"}, jun, []ops.Nota{
		{"autEmbarque": "900", "documento": "N1", "situacao": "ENTREGUE/COLETADO", "situacaoTempoEntregaTratativa": "ATRASADA",
			"destinatario": "CLIENTE REAL COMERCIO DE ALIMENTOS", "previsaoInicio": texto(h(1, 6, 0)), "previsaoEntrega": texto(h(2, 8, 0))},
		{"autEmbarque": "901", "documento": "N2", "situacao": "EM VIAGEM", "destinatario": "CLIENTE Z",
			"previsaoInicio": texto(h(18, 6, 0)), "previsaoEntrega": texto(h(21, 8, 0))},
	}, "t", "t"); err != nil {
		t.Fatal(err)
	}
	agora := *h(20, 10, 0)
	f := &fonteFalsa{
		aes: []opentech.AEResumo{
			{AE: "900", Situacao: "CONCLUÍDO", Placa: "AAA1A11", PrevInicio: h(1, 6, 0), Inicio: h(1, 7, 0)},
			{AE: "901", Situacao: "EM ANDAMENTO", Placa: "BBB2B22", PrevInicio: h(18, 6, 0), Inicio: h(18, 7, 0)},
		},
		entregas: []opentech.Entrega{
			{AE: "900", Documento: "N1", Situacao: "ENTREGUE/COLETADO", CodSituacao: 1, Destinatario: "LOCAL DE ENTREGA DO CLIENTE", Prevista: h(2, 8, 0), Realizada: h(2, 12, 0)},
			{AE: "901", Documento: "N2", Situacao: "CHEGADA AO CLIENTE", Destinatario: "OUTRO NOME NA LISTA", Prevista: h(21, 8, 0)},
		},
		chegadas: []opentech.ChegadaSaida{
			{AE: "900", Destinatario: "CLIENTE REAL COMERCIO DE ALIMENTOS", Prevista: h(3, 8, 0), Realizada: h(2, 12, 0), Chegada: h(2, 9, 0), Saida: h(2, 12, 30)},
			{AE: "900", Destinatario: "OUTRA ENTREGA DA MESMA VIAGEM", Prevista: h(4, 8, 0)},
			{AE: "901", Destinatario: "NOME DO RELATORIO DE CHEGADAS", Prevista: h(21, 8, 0), Chegada: h(20, 9, 30)},
			{AE: "901", Destinatario: "OUTRA ENTREGA DA MESMA VIAGEM", Prevista: h(22, 8, 0)},
		},
	}
	datas := func() map[string]string {
		t.Helper()
		ts, err := st.Trips(ctx, jun)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, tr := range ts {
			out[tr.Documento] = texto(tr.ChegadaCliente) + " | " + texto(tr.SaidaCliente)
		}
		return out
	}
	// A conferência do dia: a nota em andamento casa pela previsão; a antiga
	// da AE concluída (previsão de 18 dias atrás) não é consultada.
	if _, err := Sincronizar(ctx, st, f, agora, true); err != nil {
		t.Fatal(err)
	}
	if d := datas(); d["N2"] != "20/06/2026 09:30:00 | " || d["N1"] != " | " || f.consultadas() != "BBB2B22" {
		t.Errorf("conferência do dia: %v, placas %s", d, f.consultadas())
	}
	// A conferência de 30 dias: a antiga casa pelo nome que o painel gravou.
	f.placas = nil
	if _, err := SincronizarCom(ctx, st, f, agora, true, 30); err != nil {
		t.Fatal(err)
	}
	if d := datas(); d["N1"] != "02/06/2026 09:00:00 | 02/06/2026 12:30:00" || f.consultadas() != "AAA1A11,BBB2B22" {
		t.Errorf("conferência de 30 dias: %v, placas %s", d, f.consultadas())
	}
	// Na nota que já estava entregue entram só as datas: a Situação tempo
	// (ATRASADA, pela baixa das 12:00) não é recalculada pela chegada das
	// 09:00, que daria NO PRAZO... e a auditoria só tem as duas datas.
	ts, _ := st.Trips(ctx, jun)
	for _, tr := range ts {
		if tr.Documento == "N1" && (tr.SituacaoTempoEntregaTratativa != "ATRASADA" || tr.Situacao != "ENTREGUE/COLETADO") {
			t.Errorf("a nota entregue mudou além das datas: %q %q", tr.Situacao, tr.SituacaoTempoEntregaTratativa)
		}
	}
	// As datas já gravadas não são trocadas: a OpenTech muda a chegada e a
	// saída, e a nota (com saída) fica preservada.
	f.chegadas[0].Chegada, f.chegadas[0].Saida = h(3, 9, 0), h(3, 12, 30)
	f.chegadas[2].Chegada = h(20, 11, 0)
	if _, err := SincronizarCom(ctx, st, f, agora, true, 30); err != nil {
		t.Fatal(err)
	}
	if d := datas(); d["N1"] != "02/06/2026 09:00:00 | 02/06/2026 12:30:00" || d["N2"] != "20/06/2026 09:30:00 | " {
		t.Errorf("data gravada foi trocada: %v", d)
	}
}

// A linha do painel com mais de um número de nota vale pela primeira: a
// linha "84079 199256" (a 2ª nota acrescentada à mão) é o documento "84079"
// da OpenTech. Ela recebe as datas nos campos vazios e nenhuma linha nova é
// criada; a chegada digitada à mão fica. Com dúvida (duas linhas da AE com a
// mesma primeira nota), nada é ligado.
func TestSincronizarPrimeiraNota(t *testing.T) {
	for doc, quer := range map[string]string{"203567 A 203569": "203567", "91628 203476": "91628", "90572 - HLBU9971151": "90572",
		"0084079/199256": "84079", "TCLU1241000": "1241000", "S/N": ""} {
		if got := PrimeiraNota(doc); got != quer {
			t.Errorf("PrimeiraNota(%q) = %q, quero %q", doc, got, quer)
		}
	}
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	jun := store.Comp{Ano: 2026, Mes: 6}
	nota := func(ae, doc, dest string) ops.Nota {
		return ops.Nota{"autEmbarque": ae, "documento": doc, "situacao": "EM VIAGEM", "destinatario": dest,
			"previsaoInicio": texto(h(18, 6, 0)), "previsaoEntrega": texto(h(21, 8, 0))}
	}
	if _, err := ops.ImportarNotas(ctx, st, store.Actor{Nome: "t"}, jun, []ops.Nota{
		nota("910", "84079 199256", "CLIENTE A"),
		nota("911", "70001 70002", "CLIENTE B"), nota("911", "70001 A 70003", "CLIENTE C"),
	}, "t", "t"); err != nil {
		t.Fatal(err)
	}
	f := &fonteFalsa{
		aes: []opentech.AEResumo{
			{AE: "910", Situacao: "EM ANDAMENTO", Placa: "AAA1A11", PrevInicio: h(18, 6, 0), Inicio: h(18, 7, 0)},
			{AE: "911", Situacao: "EM ANDAMENTO", Placa: "BBB2B22", PrevInicio: h(18, 6, 0), Inicio: h(18, 7, 0)},
		},
		entregas: []opentech.Entrega{
			{AE: "910", Documento: "84079", Situacao: "ENTREGUE/COLETADO", CodSituacao: 1, Destinatario: "CLIENTE A", Prevista: h(21, 8, 0), Realizada: h(20, 9, 0)},
			{AE: "911", Documento: "70001", Situacao: "CHEGADA AO CLIENTE", Destinatario: "CLIENTE B", Prevista: h(21, 8, 0)},
		},
		chegadas: []opentech.ChegadaSaida{
			{AE: "910", Destinatario: "CLIENTE A", Prevista: h(21, 8, 0), Chegada: h(20, 7, 0), Saida: h(20, 9, 30)},
			{AE: "911", Destinatario: "CLIENTE B", Prevista: h(21, 8, 0), Chegada: h(20, 8, 0)},
		},
		// O detalhe da AE 911 (o documento 70001 fica sem linha: é pedido).
		detalhes: map[string]*opentech.AEDetalhe{"911": {Motorista: "JOSE", PrevInicio: h(18, 6, 0), Documentos: []opentech.DocumentoAE{
			{Numero: "70001", Situacao: "CHEGADA AO CLIENTE", Destinatario: "CLIENTE B", Cidade: "SAO PAULO", UF: "SP", Prevista: h(21, 8, 0)}}}},
	}
	r, err := Sincronizar(ctx, st, f, *h(20, 10, 0), false)
	if err != nil {
		t.Fatal(err)
	}
	ts, _ := st.Trips(ctx, jun)
	por := map[string]*domain.Trip{}
	for _, tr := range ts {
		por[tr.Documento] = tr
	}
	a := por["84079 199256"]
	if a == nil || por["84079"] != nil || texto(a.ChegadaCliente) != "20/06/2026 07:00:00" || texto(a.SaidaCliente) != "20/06/2026 09:30:00" || a.Situacao != "ENTREGUE/COLETADO" {
		t.Errorf("a linha com duas notas não recebeu as datas pela primeira (ou foi duplicada): %+v, nova %+v", a, por["84079"])
	}
	// Com duas linhas da AE na mesma primeira nota, não há como saber: o
	// documento entra como nota nova, como antes, e as duas ficam como estão.
	if r.Novas != 1 || por["70001"] == nil || por["70001 70002"].ChegadaCliente != nil || por["70001 A 70003"].ChegadaCliente != nil {
		t.Errorf("primeira nota em duas linhas: %+v", r)
	}
}

// Cada unidade numera as notas à parte: o mesmo número em outra AE é outra
// nota. A nota 93183 da AE 38269007 (Sinop) nunca entrou no painel porque a
// 93183 da AE 38140238 (Nova Canaã, do mês anterior, já com a saída) contava
// como a linha dela, e a atualização ia para lá (preservada, pela saída).
// No mesmo mês, a nota de outra AE ainda aberta não pode receber a situação
// e a chegada da nota nova; e a exclusão à mão vale só na AE da linha.
func TestSincronizarMesmoNumeroOutraAE(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mai, jun := store.Comp{Ano: 2026, Mes: 5}, store.Comp{Ano: 2026, Mes: 6}
	maio := func(dia, hora int) *time.Time {
		t := time.Date(2026, 5, dia, hora, 0, 0, 0, domain.Loc)
		return &t
	}
	nota := func(ae, doc, sit, dest string, prevIni, prevEnt, saida *time.Time) ops.Nota {
		return ops.Nota{"autEmbarque": ae, "documento": doc, "situacao": sit, "destinatario": dest, "cidadeOrigem": "NOVA CANAÃ DO NORTE",
			"cidadeDestinatario": "VÁRZEA GRANDE", "estadoDestinatario": "MT", "motorista": "PEDRO", "previsaoInicio": texto(prevIni),
			"previsaoEntrega": texto(prevEnt), "chegadaCliente": texto(saida), "saidaCliente": texto(saida)}
	}
	if _, err := ops.ImportarNotas(ctx, st, store.Actor{Nome: "OpenTech"}, mai, []ops.Nota{
		nota("38140238", "93183", "ENTREGUE/COLETADO", "CLIENTE DE NOVA CANAA", maio(20, 6), maio(26, 8), maio(26, 15)),
	}, Origem, "t"); err != nil {
		t.Fatal(err)
	}
	if _, err := ops.ImportarNotas(ctx, st, store.Actor{Nome: "OpenTech"}, jun, []ops.Nota{
		nota("38140300", "93190", "EM VIAGEM", "OUTRO CLIENTE DE NOVA CANAA", h(17, 6, 0), h(22, 8, 0), nil),
		nota("38140400", "93195", "EM VIAGEM", "LINHA EXCLUIDA A MAO", h(17, 6, 0), h(22, 8, 0), nil),
	}, Origem, "t"); err != nil {
		t.Fatal(err)
	}
	if err := st.Write(ctx, store.Actor{Nome: "u"}, func(tx *store.Tx) error {
		ts, err := tx.TripsForUpdate(jun)
		if err != nil {
			return err
		}
		for _, tr := range ts {
			if tr.Documento == "93195" {
				return tx.DeleteTrip(tr, "excluir_tabela")
			}
		}
		return errors.New("sem a linha 93195")
	}); err != nil {
		t.Fatal(err)
	}

	f := &fonteFalsa{
		aes: []opentech.AEResumo{{AE: "38269007", Situacao: "EM ANDAMENTO", Origem: "SINOP", Placa: "QCR9J05", PrevInicio: h(18, 6, 0), Inicio: h(18, 7, 0)}},
		detalhes: map[string]*opentech.AEDetalhe{"38269007": {AE: "38269007", Motorista: "JOSE", Placa: "QCR9J05", PrevInicio: h(18, 6, 0),
			Documentos: []opentech.DocumentoAE{
				{Numero: "93183", Situacao: "CHEGADA AO CLIENTE", CodSituacao: 3, Destinatario: "PEDRA PRETA", Cidade: "PORCIUNCULA", UF: "RJ", Prevista: h(21, 8, 0)},
				{Numero: "93190", Situacao: "EM VIAGEM", CodSituacao: 4, Destinatario: "CLIENTE DE SINOP", Cidade: "CAMPOS", UF: "RJ", Prevista: h(22, 8, 0)},
				{Numero: "93195", Situacao: "EM VIAGEM", CodSituacao: 4, Destinatario: "OUTRO CLIENTE DE SINOP", Cidade: "MACAE", UF: "RJ", Prevista: h(22, 10, 0)}}}},
		entregas: []opentech.Entrega{
			{AE: "38269007", Documento: "93183", Situacao: "CHEGADA AO CLIENTE", Destinatario: "PEDRA PRETA", Prevista: h(21, 8, 0)},
			{AE: "38269007", Documento: "93190", Situacao: "EM VIAGEM", Destinatario: "CLIENTE DE SINOP", Prevista: h(22, 8, 0)},
			{AE: "38269007", Documento: "93195", Situacao: "EM VIAGEM", Destinatario: "OUTRO CLIENTE DE SINOP", Prevista: h(22, 10, 0)}},
		chegadas: []opentech.ChegadaSaida{{AE: "38269007", Destinatario: "PEDRA PRETA", Prevista: h(21, 8, 0), Chegada: h(20, 9, 0)}},
	}
	r, err := Sincronizar(ctx, st, f, *h(20, 10, 0), false)
	if err != nil {
		t.Fatal(err)
	}
	if r.Novas != 3 || r.Alteradas != 0 || strings.Join(f.pedidos, ",") != "38269007" || f.consultadas() != "QCR9J05" {
		t.Fatalf("resultado: %+v (detalhadas %v, placas %v)", r, f.pedidos, f.placas)
	}
	ts, _ := st.Trips(ctx, jun)
	por := map[string]*domain.Trip{}
	for _, tr := range ts {
		por[tr.AutEmbarque+"|"+tr.Documento] = tr
	}
	if len(ts) != 4 {
		t.Fatalf("junho: %d linha(s): %v", len(ts), por)
	}
	for _, doc := range []string{"93183", "93190", "93195"} {
		if n := por["38269007|"+doc]; n == nil || n.Motorista != "JOSE" || n.EstadoDestinatario != "RJ" || n.CidadeOrigem != "SINOP" {
			t.Errorf("nota %s da AE 38269007: %+v", doc, n)
		}
	}
	if n := por["38269007|93183"]; n == nil || texto(n.ChegadaCliente) != "20/06/2026 09:00:00" || n.Situacao != "CHEGADA AO CLIENTE" {
		t.Errorf("a nota 93183 da AE 38269007 sem a chegada: %+v", n)
	}
	// A linha aberta da outra AE no mesmo mês fica como estava.
	if o := por["38140300|93190"]; o == nil || o.Situacao != "EM VIAGEM" || o.ChegadaCliente != nil || o.Destinatario != "OUTRO CLIENTE DE NOVA CANAA" {
		t.Errorf("a linha da AE 38140300 foi mexida: %+v", o)
	}
	// A linha encerrada da outra AE, no mês anterior, também.
	ms, _ := st.Trips(ctx, mai)
	if len(ms) != 1 || ms[0].AutEmbarque != "38140238" || ms[0].Destinatario != "CLIENTE DE NOVA CANAA" || texto(ms[0].SaidaCliente) != "26/05/2026 15:00:00" {
		t.Errorf("maio: %+v", ms)
	}

	// A consulta seguinte acha as linhas da própria AE: nada a criar nem a
	// detalhar de novo.
	f.pedidos, f.placas = nil, nil
	r, err = Sincronizar(ctx, st, f, *h(20, 10, 40), false)
	if err != nil || r.Novas != 0 || r.Alteradas != 0 || len(f.pedidos) != 0 {
		t.Errorf("consulta seguinte: %+v %v (detalhadas %v)", r, err, f.pedidos)
	}
	if ts, _ := st.Trips(ctx, jun); len(ts) != 4 {
		t.Errorf("junho depois da 2ª consulta: %d linha(s)", len(ts))
	}
}

func TestOrigemBloqueada(t *testing.T) {
	for _, c := range []string{"SANTOS", "Santos", " santos ", "SANTOS - SP", "SANTOS/SP", "PARANAGUA", "Paranaguá", "PARANAGUÁ - PR"} {
		if !OrigemBloqueada(c) {
			t.Errorf("%q devia ser bloqueada", c)
		}
	}
	for _, c := range []string{"", "SINOP", "SANTOS DUMONT", "SANTO ANTONIO", "SANTA MARIA", "JI-PARANA", "PARANAIBA"} {
		if OrigemBloqueada(c) {
			t.Errorf("%q não devia ser bloqueada", c)
		}
	}
}

// As AEs com a cidade de origem SANTOS ou PARANAGUA ficam fora da OpenTech:
// nenhuma nota nova, sem detalhe nem placa consultada; a linha que o painel
// já tem dessas AEs fica como está (não é atualizada nem excluída). A AE sem
// a origem na relação é conferida pela do detalhe. Vale também na
// importação de um mês passado.
func TestSincronizarOrigensBloqueadas(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	jun := store.Comp{Ano: 2026, Mes: 6}
	if _, err := ops.ImportarNotas(ctx, st, store.Actor{Nome: "OpenTech"}, jun, []ops.Nota{{"autEmbarque": "38332235", "documento": "500",
		"situacao": "EM VIAGEM", "destinatario": "UNIDADE SINOP", "cidadeOrigem": "SANTOS", "cidadeDestinatario": "SINOP", "estadoDestinatario": "MT",
		"motorista": "ANTONIO", "previsaoInicio": texto(h(17, 6, 0)), "previsaoEntrega": texto(h(22, 8, 0))}}, Origem, "t"); err != nil {
		t.Fatal(err)
	}
	doc := func(n, dest string) opentech.DocumentoAE {
		return opentech.DocumentoAE{Numero: n, Situacao: "CHEGADA AO CLIENTE", CodSituacao: 3, Destinatario: dest, Cidade: "SINOP", UF: "MT", Prevista: h(21, 8, 0)}
	}
	ent := func(ae, n, sit, dest string) opentech.Entrega {
		return opentech.Entrega{AE: ae, Documento: n, Situacao: sit, Destinatario: dest, Prevista: h(21, 8, 0)}
	}
	f := &fonteFalsa{
		aes: []opentech.AEResumo{
			{AE: "1001", Situacao: "EM ANDAMENTO", Origem: "SINOP", Placa: "AAA1A11", PrevInicio: h(18, 6, 0), Inicio: h(18, 7, 0)},
			{AE: "38332235", Situacao: "EM ANDAMENTO", Origem: "Santos", Placa: "BBB2B22", PrevInicio: h(17, 6, 0), Inicio: h(17, 7, 0)},
			{AE: "1003", Situacao: "EM ANDAMENTO", Origem: "PARANAGUÁ", Placa: "CCC3C33", PrevInicio: h(18, 6, 0), Inicio: h(18, 7, 0)},
			{AE: "1004", Situacao: "EM ANDAMENTO", Placa: "DDD4D44", PrevInicio: h(18, 6, 0), Inicio: h(18, 7, 0)}, // sem a origem na relação
		},
		detalhes: map[string]*opentech.AEDetalhe{
			"1001": {AE: "1001", Origem: "SINOP", Motorista: "JOSE", Placa: "AAA1A11", PrevInicio: h(18, 6, 0), Documentos: []opentech.DocumentoAE{doc("601", "CLIENTE A")}},
			"1003": {AE: "1003", Origem: "PARANAGUA", Motorista: "PAULO", Placa: "CCC3C33", PrevInicio: h(18, 6, 0), Documentos: []opentech.DocumentoAE{doc("701", "CLIENTE B")}},
			"1004": {AE: "1004", Origem: "SANTOS - SP", Motorista: "LUIZ", Placa: "DDD4D44", PrevInicio: h(18, 6, 0), Documentos: []opentech.DocumentoAE{doc("801", "CLIENTE C")}},
		},
		entregas: []opentech.Entrega{
			ent("1001", "601", "CHEGADA AO CLIENTE", "CLIENTE A"),
			ent("38332235", "500", "ENTREGUE/COLETADO", "UNIDADE SINOP"),
			ent("1003", "701", "CHEGADA AO CLIENTE", "CLIENTE B"),
			ent("1004", "801", "CHEGADA AO CLIENTE", "CLIENTE C"),
		},
		chegadas: []opentech.ChegadaSaida{
			{AE: "1001", Destinatario: "CLIENTE A", Prevista: h(21, 8, 0), Chegada: h(20, 9, 0)},
			{AE: "38332235", Destinatario: "UNIDADE SINOP", Prevista: h(21, 8, 0), Chegada: h(20, 8, 0), Saida: h(20, 9, 0)},
			{AE: "1004", Destinatario: "CLIENTE C", Prevista: h(21, 8, 0), Chegada: h(20, 9, 0)},
		},
	}
	r, err := Sincronizar(ctx, st, f, *h(20, 10, 0), false)
	if err != nil {
		t.Fatal(err)
	}
	// O detalhe só da AE de Sinop e da que veio sem a origem (é ele que diz
	// SANTOS); a placa, só a de Sinop.
	if r.Novas != 1 || r.Alteradas != 0 || r.Bloqueadas != 3 || strings.Join(f.pedidos, ",") != "1001,1004" || f.consultadas() != "AAA1A11" {
		t.Fatalf("resultado: %+v (detalhadas %v, placas %v)", r, f.pedidos, f.placas)
	}
	ts, _ := st.Trips(ctx, jun)
	por := map[string]*domain.Trip{}
	for _, tr := range ts {
		por[tr.AutEmbarque+"|"+tr.Documento] = tr
	}
	if len(ts) != 2 || por["1001|601"] == nil || por["1001|601"].CidadeOrigem != "SINOP" || texto(por["1001|601"].ChegadaCliente) != "20/06/2026 09:00:00" {
		t.Fatalf("junho: %d linha(s): %+v", len(ts), por)
	}
	// A linha de Santos que o painel já tinha fica como estava.
	if s := por["38332235|500"]; s == nil || s.Situacao != "EM VIAGEM" || s.ChegadaCliente != nil || s.SaidaCliente != nil || s.CidadeOrigem != "SANTOS" {
		t.Errorf("a linha de Santos foi mexida: %+v", s)
	}

	// A importação de um mês passado: a AE de Paranaguá de abril fica fora.
	abr := func(dia int) *time.Time {
		x := time.Date(2026, 4, dia, 6, 0, 0, 0, domain.Loc)
		return &x
	}
	fa := &fonteFalsa{
		aes: []opentech.AEResumo{
			{AE: "2001", Situacao: "CONCLUIDA", Origem: "MATUPA", Placa: "EEE5E55", PrevInicio: abr(10)},
			{AE: "2002", Situacao: "CONCLUIDA", Origem: "PARANAGUA", Placa: "FFF6F66", PrevInicio: abr(11)},
		},
		detalhes: map[string]*opentech.AEDetalhe{
			"2001": {AE: "2001", Origem: "MATUPA", Placa: "EEE5E55", PrevInicio: abr(10), Documentos: []opentech.DocumentoAE{{Numero: "901", Situacao: "ENTREGUE/COLETADO", Prevista: abr(12)}}},
			"2002": {AE: "2002", Origem: "PARANAGUA", Placa: "FFF6F66", PrevInicio: abr(11), Documentos: []opentech.DocumentoAE{{Numero: "902", Situacao: "ENTREGUE/COLETADO", Prevista: abr(13)}}},
		},
		entregas: []opentech.Entrega{{AE: "2001", Documento: "901", Situacao: "ENTREGUE/COLETADO", Prevista: abr(12)},
			{AE: "2002", Documento: "902", Situacao: "ENTREGUE/COLETADO", Prevista: abr(13)}},
	}
	rm, err := SincronizarMes(ctx, st, fa, store.Comp{Ano: 2026, Mes: 4}, *h(20, 10, 0), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	as, _ := st.Trips(ctx, store.Comp{Ano: 2026, Mes: 4})
	if rm.Novas != 1 || rm.Bloqueadas != 1 || strings.Join(fa.pedidos, ",") != "2001" || len(as) != 1 || as[0].AutEmbarque != "2001" {
		t.Errorf("abril: %+v (detalhadas %v), %d linha(s)", rm, fa.pedidos, len(as))
	}
}

// Importação de um mês passado (aslam rastreio importar-mes): só o mês
// pedido, antes do período das consultas; sem limite de AEs detalhadas; a
// nota que o painel já tem em outro mês fica como está; nada é excluído; a
// auditoria é a da importação (não vira notificação de chegada). A
// simulação não grava nem consulta as chegadas e saídas.
func TestSincronizarMes(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	abr, mai := store.Comp{Ano: 2026, Mes: 4}, store.Comp{Ano: 2026, Mes: 5}
	abril := func(dia, hora int) *time.Time {
		t := time.Date(2026, 4, dia, hora, 0, 0, 0, domain.Loc)
		return &t
	}
	maio := func(dia, hora int) *time.Time {
		t := time.Date(2026, 5, dia, hora, 0, 0, 0, domain.Loc)
		return &t
	}
	// A AE 9000 tem a nota em maio (a previsão de início foi editada).
	if _, err := ops.ImportarNotas(ctx, st, store.Actor{Nome: "OpenTech"}, mai, []ops.Nota{{"autEmbarque": "9000", "documento": "N9000",
		"situacao": "EM VIAGEM", "destinatario": "EDITADA À MÃO", "previsaoInicio": texto(maio(2, 6)), "previsaoEntrega": texto(maio(5, 8))}}, Origem, "t"); err != nil {
		t.Fatal(err)
	}
	agora := *h(20, 10, 0) // junho: as consultas vão de 1º de maio em diante
	f := &fonteFalsa{detalhes: map[string]*opentech.AEDetalhe{}, canceladas: []string{"9000"}}
	for i := 0; i < 160; i++ { // mais que as 150 de cada consulta
		ae := strconv.Itoa(8000 + i)
		a := opentech.AEResumo{AE: ae, Situacao: "CONCLUÍDO", Origem: "SINOP", Placa: fmt.Sprintf("AAA%04d", i), PrevInicio: abril(1+i%28, 6), Inicio: abril(1+i%28, 7)}
		f.aes = append(f.aes, a)
		doc := opentech.DocumentoAE{Numero: "N" + ae, Situacao: "ENTREGUE/COLETADO", CodSituacao: 1, Destinatario: "CLIENTE " + ae, Cidade: "CUIABA", UF: "MT",
			Prevista: abril(2+i%28, 8), Realizada: abril(2+i%28, 12)}
		f.detalhes[ae] = &opentech.AEDetalhe{AE: ae, Motorista: "MOTORISTA " + ae, Placa: a.Placa, PrevInicio: a.PrevInicio, Documentos: []opentech.DocumentoAE{doc}}
		f.entregas = append(f.entregas, opentech.Entrega{AE: ae, Documento: doc.Numero, Situacao: doc.Situacao, CodSituacao: 1,
			Destinatario: doc.Destinatario, Prevista: doc.Prevista, Realizada: doc.Realizada})
	}
	f.chegadas = []opentech.ChegadaSaida{{AE: "8000", Destinatario: "CLIENTE 8000", Prevista: abril(2, 8), Chegada: abril(2, 7), Saida: abril(2, 11)}}
	f.aes = append(f.aes, opentech.AEResumo{AE: "9000", Situacao: "CONCLUÍDO", Placa: "BBB9000", PrevInicio: abril(30, 6)})
	f.entregas = append(f.entregas, opentech.Entrega{AE: "9000", Documento: "N9000", Situacao: "ENTREGUE/COLETADO", CodSituacao: 1, Destinatario: "OUTRO NOME", Prevista: maio(5, 8)})

	// Maio e junho são das consultas.
	for _, m := range []store.Comp{mai, {Ano: 2026, Mes: 6}} {
		if _, err := SincronizarMes(ctx, st, f, m, agora, true, nil); err == nil || !strings.Contains(err.Error(), "consultas") {
			t.Errorf("%s deveria ser recusado: %v", m.Label(), err)
		}
	}

	// Simulação: consulta os detalhes, não grava, não pede chegadas e saídas.
	r, err := SincronizarMes(ctx, st, f, abr, agora, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Simulacao || r.AEs != 161 || r.Detalhadas != 160 || r.Novas != 160 || r.ForaDoMes != 1 || r.Placas != 160 || f.consultadas() != "" {
		t.Fatalf("simulação: %+v (placas consultadas %q)", r, f.consultadas())
	}
	if ts, _ := st.Trips(ctx, abr); len(ts) != 0 {
		t.Fatalf("a simulação gravou %d linha(s)", len(ts))
	}

	// Gravando.
	f.pedidos = nil
	r, err = SincronizarMes(ctx, st, f, abr, agora, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Novas != 160 || r.Alteradas != 0 || r.ForaDoMes != 1 || r.Excluidas != 0 || len(f.pedidos) != 160 || len(r.Avisos) != 0 {
		t.Fatalf("importação: %+v (detalhadas %d)", r, len(f.pedidos))
	}
	ts, _ := st.Trips(ctx, abr)
	por := map[string]*domain.Trip{}
	for _, tr := range ts {
		por[tr.AutEmbarque] = tr
	}
	if len(ts) != 160 {
		t.Fatalf("abril: %d linha(s)", len(ts))
	}
	if a := por["8000"]; a == nil || a.Motorista != "MOTORISTA 8000" || a.EstadoDestinatario != "MT" || texto(a.ChegadaCliente) != "02/04/2026 07:00:00" ||
		texto(a.SaidaCliente) != "02/04/2026 11:00:00" || a.SituacaoTempoEntregaTratativa != "ADIANTADA" || a.Revisada == nil || *a.Revisada != 0 {
		t.Errorf("nota com chegada e saída: %+v", a)
	}
	// A AE 9000 (cancelada na lista, nota em maio) ficou como estava.
	ms, _ := st.Trips(ctx, mai)
	if len(ms) != 1 || ms[0].Situacao != "EM VIAGEM" || ms[0].Destinatario != "EDITADA À MÃO" {
		t.Errorf("maio foi mexido: %+v", ms)
	}
	es, _, _ := st.AuditLog(ctx, store.AuditFilter{Limit: 2000})
	n := 0
	for _, e := range es {
		if e.Acao == OrigemMes && e.ViagemID == 0 && strings.Contains(e.Detalhe, "Importação de ABRIL/2026 pela OpenTech") {
			n++
		}
		if e.Acao == Origem && e.Comp == abr {
			t.Errorf("auditoria de abril com a ação da sincronização: %+v", e)
		}
	}
	if n != 1 {
		t.Errorf("resumo da importação na auditoria: %d", n)
	}

	// De novo: nada novo.
	r, err = SincronizarMes(ctx, st, f, abr, agora, false, nil)
	if err != nil || r.Novas != 0 || r.Alteradas != 0 {
		t.Errorf("2ª importação: %+v %v", r, err)
	}
	if ts, _ := st.Trips(ctx, abr); len(ts) != 160 {
		t.Errorf("abril depois da 2ª importação: %d linha(s)", len(ts))
	}
}

package wms

import (
	"strings"
	"testing"
	"time"

	"aslam/internal/domain"
)

func hora(d, hm string) string {
	t, err := time.ParseInLocation("02/01/2006 15:04", d+" "+hm, domain.Loc)
	if err != nil {
		panic(err)
	}
	return t.Format(LayoutHora)
}

func TestCatalogo(t *testing.T) {
	if len(Campos) != 39 || Campos[0].Coluna != "A" || Campos[28].Coluna != "AC" || Campos[len(Campos)-1].Coluna != "AM" {
		t.Fatalf("catálogo A:AM: %d campos", len(Campos))
	}
	if len(Horas()) != 12 || Horas()[0].Chave != "h_chegada" || Horas()[11].Chave != "h_saida" {
		t.Errorf("12 carimbos K..V: %v", Horas())
	}
	letras := "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	for i, c := range Campos[:26] {
		if c.Coluna != string(letras[i]) {
			t.Errorf("campo %s fora de ordem: coluna %s", c.Chave, c.Coluna)
		}
	}
}

// Cliente (AH) e MI/ME (AI): o cliente em maiúsculas, até 300 caracteres; o
// mercado só MI ou ME (também por extenso).
func TestClienteEMercado(t *testing.T) {
	cli, _ := CampoPorChave("cliente")
	mer, _ := CampoPorChave("mercado")
	if v, err := Normalizar(cli, "  Frigorífico A,  mercado b ", Contexto{}); err != nil || v != "FRIGORÍFICO A, MERCADO B" {
		t.Errorf("cliente: %q %v", v, err)
	}
	if _, err := Normalizar(cli, strings.Repeat("x", 301), Contexto{}); err == nil {
		t.Error("cliente com mais de 300 caracteres aceito")
	}
	for bruto, quer := range map[string]string{"mi": "MI", "ME": "ME", "Mercado Interno": "MI", "externo": "ME", "exportação": "ME"} {
		if v, err := Normalizar(mer, bruto, Contexto{}); err != nil || v != quer {
			t.Errorf("mercado %q: %q %v", bruto, v, err)
		}
	}
	if _, err := Normalizar(mer, "MX", Contexto{}); err == nil || !strings.Contains(err.Error(), "escolha MI") {
		t.Errorf("mercado inválido: %v", err)
	}
}

// A precedência é a da fórmula da coluna W: vale o último marco preenchido.
func TestStatusPrecedencia(t *testing.T) {
	c := NovaCarga()
	if s := c.Status(); s.Rotulo() != "02 - Aguardando chegada" {
		t.Errorf("vazia: %s", s.Rotulo())
	}
	passos := []struct {
		chave, quer string
	}{
		{"h_chegada", "03 - Aguardando peso de entrada"},
		{"h_peso_entrada", "04 - Aguardando embarque"},
		{"h_inicio_embarque", "05 - Em embarque"},
		{"h_fim_embarque", "06 - Aguardando peso de saída"},
		{"h_peso_saida", "07 - Aguardando faturamento"},
		{"h_faturamento", "08 - Aguardando documentação"},
		{"h_dcpoa", "09 - Documentação em andamento (1/4)"},
		{"h_laudo", "09 - Documentação em andamento (2/4)"},
		{"h_rastreabilidade", "09 - Documentação em andamento (3/4)"},
		{"h_csn", "10 - Aguardando liberação"},
		{"h_liberacao_viagem", "11 - Liberado para viagem"},
		{"h_saida", "12 - Saiu da unidade"},
	}
	for i, p := range passos {
		c.V[p.chave] = hora("20/10/2026", time.Date(0, 1, 1, 6, i*10, 0, 0, time.UTC).Format("15:04"))
		if got := c.Status().Rotulo(); got != p.quer {
			t.Errorf("depois de %s: %q, quer %q", p.chave, got, p.quer)
		}
	}
	// Saída sozinha já é 12, como na planilha (IF(V<>"";"12 - ...")).
	s := NovaCarga()
	s.V["h_saida"] = hora("20/10/2026", "10:00")
	if s.Status().Codigo != 12 {
		t.Errorf("saída sem os demais: %d", s.Status().Codigo)
	}
	// Documentação começada antes do faturamento continua 09.
	d := NovaCarga()
	d.V["h_laudo"] = hora("20/10/2026", "10:00")
	if d.Status().Codigo != 9 {
		t.Errorf("laudo sem faturamento: %d", d.Status().Codigo)
	}
}

func TestPermanencia(t *testing.T) {
	c := NovaCarga()
	if _, ok := c.Permanencia(); ok {
		t.Error("sem chegada e saída não há permanência")
	}
	c.V["h_chegada"] = hora("20/10/2026", "06:45")
	c.V["h_saida"] = hora("20/10/2026", "13:15")
	if h, ok := c.Permanencia(); !ok || h != 6.5 {
		t.Errorf("6h30: %v %v", h, ok)
	}
	// Virando a meia-noite (a planilha resolvia com MOD; aqui a data conta).
	c.V["h_saida"] = hora("21/10/2026", "01:00")
	if h, _ := c.Permanencia(); h != 18.25 {
		t.Errorf("meia-noite: %v", h)
	}
	// Mais de 24 h: a planilha perderia o dia; aqui não.
	c.V["h_saida"] = hora("22/10/2026", "07:45")
	if h, _ := c.Permanencia(); h != 49 {
		t.Errorf("mais de 24 h: %v", h)
	}
	m := Metas{Permanencia: 6, Embarque: 3, Documentacao: 2}
	if e := c.Avaliar(m, time.Now()); !e.Permanencia {
		t.Error("49 h > meta 6 h")
	}
	// No pátio: tempo até agora conta para o alerta.
	p := NovaCarga()
	p.V["h_chegada"] = hora("20/10/2026", "06:00")
	agora, _ := time.ParseInLocation("02/01/2006 15:04", "20/10/2026 13:00", domain.Loc)
	if h, ok := p.PermanenciaAteAgora(agora); !ok || h != 7 {
		t.Errorf("até agora: %v", h)
	}
	if e := p.Avaliar(m, agora); !e.PermanenciaParcial || e.Permanencia {
		t.Errorf("parcial: %+v", e)
	}
}

func TestIndicadores(t *testing.T) {
	agora, _ := time.ParseInLocation("02/01/2006 15:04", "20/10/2026 18:00", domain.Loc)
	nova := func(ch, sa string) *Carga {
		c := NovaCarga()
		if ch != "" {
			c.V["h_chegada"] = hora("20/10/2026", ch)
		}
		if sa != "" {
			c.V["h_saida"] = hora("20/10/2026", sa)
		}
		return c
	}
	// A concluída (Saída e CTe completos) não conta; a que saiu e espera o
	// CTe fica no card 12. Sem os carimbos escondidos (expensao-wms), os
	// cards 05, 06, 09 e 10 não aparecem.
	concluida := nova("05:00", "08:00")
	concluida.ConcluidaEm = agora
	cargas := []*Carga{nova("06:00", "10:00"), nova("09:00", ""), nova("15:00", ""), nova("", ""), concluida}
	ind := Calcular(cargas, Metas{Permanencia: 6}, agora)
	if ind.Total != 4 || ind.NoPatio != 2 || ind.PermMedia != 6 || ind.PermMaior != 9 || ind.AcimaMeta != 1 {
		t.Errorf("indicadores: %+v", ind)
	}
	soma := 0
	cards := map[int]int{}
	for _, s := range ind.PorStatus {
		soma += s.Qtde
		cards[s.Codigo] = s.Qtde
	}
	for _, escondido := range []int{5, 6, 9, 10, 11} {
		if _, ok := cards[escondido]; ok {
			t.Errorf("card %d não aparece mais", escondido)
		}
	}
	if soma != ind.Total || len(ind.PorStatus) != 6 || cards[12] != 1 {
		t.Errorf("quadro de status: %+v", ind.PorStatus)
	}
}

func TestNormalizar(t *testing.T) {
	ref, _ := time.ParseInLocation("02/01/2006", "20/10/2026", domain.Loc)
	agora, _ := time.ParseInLocation("02/01/2006 15:04", "20/10/2026 18:00", domain.Loc)
	ctx := Contexto{Agora: agora, DiaRef: &ref, Listas: map[string][]string{ListaUnidades: {"Sinop - MT", "Cuiabá - MT"}}}
	casos := []struct {
		chave, in, quer string
		erro            bool
	}{
		{"placa_cavalo", "qab-1c23", "QAB1C23", false},
		{"placa_cavalo", "ABC 1234", "ABC1234", false},
		{"placa_cavalo", "AB12345", "", true},
		{"placa_carreta", "ABCD123", "", true},
		{"unidade", "cuiaba - mt", "Cuiabá - MT", false},
		{"unidade", "Lucas - MT", "", true},
		{"motorista", "Qualquer Nome", "Qualquer Nome", false}, // lista vazia: texto livre
		{"data_carregamento", "20/10/2026", "2026-10-20", false},
		{"data_carregamento", "31/12/2023", "", true},
		{"data_entrega", "2026-10-23", "2026-10-23", false},
		{"nota_fiscal", "105.432", "", true}, // vem do banco fiscal pela AE: não se digita
		{"numero_cte", "-3", "", true},
		{"numero_cte", "12a", "", true},
		{"h_chegada", "06:45", "2026-10-20T06:45:00", false},
		{"h_chegada", "19/10/2026 23:50", "2026-10-19T23:50:00", false},
		{"h_saida", "21/10/2026 08:00", "", true}, // futuro
		{"romaneio", " rm-2026-0001 ", "RM-2026-0001", false},
		{"romaneio", "", "", false},
	}
	for _, c := range casos {
		cp, _ := CampoPorChave(c.chave)
		got, err := Normalizar(cp, c.in, ctx)
		if (err != nil) != c.erro || got != c.quer {
			t.Errorf("%s %q: %q %v; quer %q erro=%v", c.chave, c.in, got, err, c.quer, c.erro)
		}
		if err != nil && !EhErroUsuario(err) {
			t.Errorf("%s: erro sem mensagem para a tela: %v", c.chave, err)
		}
	}
}

func TestMatrizPadrao(t *testing.T) {
	m := MatrizDeLetras(MatrizPadrao)
	casos := []struct {
		grupo, chave string
		pode         bool
	}{
		{GrupoPortaria, "h_chegada", true}, {GrupoPortaria, "h_saida", true}, {GrupoPortaria, "placa_cavalo", false}, {GrupoMesa, "placa_cavalo", true},
		{GrupoMesa, "container", true}, {GrupoMesa, "contato_motorista", true}, {GrupoLogistica, "transportador", false},
		{GrupoPortaria, "h_peso_entrada", false}, {GrupoBalanca, "h_peso_entrada", true}, {GrupoBalanca, "h_peso_saida", true},
		{GrupoExpedicao, "h_fim_embarque", true}, {GrupoFaturamento, "nota_fiscal", false}, {GrupoFaturamento, "h_faturamento", true}, {GrupoFaturamento, "h_csn", false},
		{GrupoQualidade, "numero_ae", true}, {GrupoLogistica, "h_liberacao_viagem", true}, {GrupoLogistica, "h_saida", false},
		{GrupoConsulta, "romaneio", false}, {GrupoAdmin, "h_saida", true}, {GrupoAdmin, "status", false},
	}
	for _, c := range casos {
		if m.Pode(c.grupo, c.chave) != c.pode {
			t.Errorf("%s/%s: quer %v", c.grupo, c.chave, c.pode)
		}
	}
	// Desde 29/11/2026 o PCP abre as cargas e preenche a identificação delas;
	// a Logística fica com container, transportador e liberação.
	if m.Letras(GrupoLogistica) != "U" || m.Letras(GrupoMesa) != "F, G, H, I, J, AJ, AL" || m.PodeCriar(GrupoMesa) || m.PodeCriar(GrupoLogistica) || m.PodeCriar(GrupoPortaria) || !m.PodeCriar(GrupoPCP) || !m.PodeCriar(GrupoAdmin) {
		t.Errorf("logística: %s", m.Letras(GrupoLogistica))
	}
	if m.Letras(GrupoPCP) != "B, C, D, E, AD, AE, AG, AH, AI, AK, AM" || m.PodeConfirmarCarga(GrupoPCP) {
		t.Errorf("PCP: %s (a Confirmação de carga vem do banco, não das letras)", m.Letras(GrupoPCP))
	}
}

// Valores com caractere de controle ou invisível, ou longos demais, são
// recusados; a mensagem de erro não repete o valor inteiro.
func TestNormalizarRecusaInvisiveisELongos(t *testing.T) {
	c, ok := CampoPorChave("romaneio")
	if !ok {
		t.Fatal("campo romaneio")
	}
	for _, v := range []string{"\u200b", "AB\u202eCD", "A\x00B", "X\x07"} {
		if _, err := Normalizar(c, v, Contexto{}); err == nil {
			t.Errorf("Normalizar(%q) aceitou", v)
		}
	}
	if _, err := Normalizar(c, strings.Repeat("A", 5000), Contexto{}); err == nil || len(err.Error()) > 200 {
		t.Errorf("valor longo: %v", err)
	}
	if v, err := Normalizar(c, "  rom  123 ", Contexto{}); err != nil || v != "ROM 123" {
		t.Errorf("valor normal: %q %v", v, err)
	}
}

// Volume previsto (kg, decimal) e observações (texto livre): AD e AE.
func TestVolumeEObservacoes(t *testing.T) {
	vol, _ := CampoPorChave("volume_previsto")
	obs, _ := CampoPorChave("observacoes")
	if vol.Coluna != "AD" || obs.Coluna != "AE" || !vol.Editavel() || !obs.Editavel() {
		t.Fatalf("campos novos: %+v %+v", vol, obs)
	}
	for in, quer := range map[string]string{"24.500,5": "24500.5", "24500.5": "24500.5", "24.500 kg": "24500", "1.250": "1250", "0,125": "0.125", "": ""} {
		if got, err := Normalizar(vol, in, Contexto{}); err != nil || got != quer {
			t.Errorf("volume %q: %q %v (quer %q)", in, got, err, quer)
		}
	}
	for _, in := range []string{"abc", "12 caixas", "-5", "99999999"} {
		if _, err := Normalizar(vol, in, Contexto{}); err == nil {
			t.Errorf("volume %q aceito", in)
		}
	}
	if Exibir(vol, "24500.5") != "24.500,5" || Exibir(vol, "24500") != "24.500" || ParaEditar(vol, "0.125") != "0,125" {
		t.Errorf("exibir volume: %q %q %q", Exibir(vol, "24500.5"), Exibir(vol, "24500"), ParaEditar(vol, "0.125"))
	}
	if got, _ := Normalizar(obs, "  Cliente pediu  descarga às 8h ", Contexto{}); got != "Cliente pediu descarga às 8h" {
		t.Errorf("observação mantém o texto: %q", got)
	}
	if _, err := Normalizar(obs, strings.Repeat("a", 501), Contexto{}); err == nil {
		t.Error("observação com mais de 500 caracteres")
	}
}

// Pedidos (coluna AF e os locais de carregamento): números separados por
// vírgula, ponto e vírgula ou espaço, sem repetidos, na ordem digitada.
func TestPedidos(t *testing.T) {
	cp, _ := CampoPorChave("pedidos")
	for bruto, quer := range map[string]string{
		"51001, 51002":             "51001, 51002",
		"51001;51002 51003\n51001": "51001, 51002, 51003",
		" 51001 ,, ped-7/A ":       "51001, PED-7/A",
		"":                         "",
	} {
		if v, err := Normalizar(cp, bruto, Contexto{}); err != nil || v != quer {
			t.Errorf("%q: %q %v, queria %q", bruto, v, err, quer)
		}
	}
	for _, ruim := range []string{"51001 <b>", strings.Repeat("9", 31)} {
		if _, err := Normalizar(cp, ruim, Contexto{}); err == nil {
			t.Errorf("%q aceito", ruim)
		}
	}
}

package rastreio

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"io"
	"regexp"
	"strings"
	"testing"
	"time"

	"aslam/internal/domain"
	"aslam/internal/opentech"
)

type situacoesFalsas map[string]*opentech.SituacaoAE

func (f situacoesFalsas) SituacaoDaAE(_ context.Context, ae string) (*opentech.SituacaoAE, error) {
	if s, ok := f[ae]; ok {
		return s, nil
	}
	return nil, errors.New("OpenTech fora do ar")
}

// textoPDF: o texto das páginas do PDF (os conteúdos vão comprimidos).
func textoPDF(t *testing.T, pdf []byte) string {
	t.Helper()
	var out strings.Builder
	for _, m := range regexp.MustCompile(`(?s)stream\n(.*?)\nendstream`).FindAllSubmatch(pdf, -1) {
		zr, err := zlib.NewReader(bytes.NewReader(m[1]))
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(zr)
		out.Write(b)
	}
	return out.String()
}

// Relatório de Km: Kms desde a primeira consulta do dia (OpenTech), as
// cores, a situação de cada AE na OpenTech e as concluídas uma vez só por
// usuário.
func TestRelatorioKm(t *testing.T) {
	ctx := context.Background()
	b := abrir(t)
	h := func(dia, hora, min int) time.Time { return time.Date(2026, 10, dia, hora, min, 0, 0, domain.Loc) }
	f := func(v float64) *float64 { return &v }
	consulta := func(em time.Time, ls ...Leitura) {
		t.Helper()
		id, err := b.IniciarConsulta(ctx, em)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range ls {
			l.LidaEm = em
			if _, err := b.Gravar(ctx, id, l, Viagem{AE: l.AE}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := GerarRelatorio(ctx, b, nil, nil, "op", "Op", h(29, 4, 0)); !errors.Is(err, ErrSemConsulta) {
		t.Errorf("sem consulta: %v", err)
	}
	consulta(h(28, 18, 20), Leitura{AE: "100", KmPercorrido: f(50)}, Leitura{AE: "950", KmPercorrido: f(700)}) // ontem: não é base do Kms
	consulta(h(29, 5, 0),
		Leitura{AE: "100", KmPercorrido: f(100)}, Leitura{AE: "200", KmPercorrido: f(500)}, Leitura{AE: "400", KmPercorrido: f(10)})
	consulta(h(29, 10, 0), Leitura{AE: "100", KmPercorrido: f(250)}, Leitura{AE: "500", KmPercorrido: f(900)})
	consulta(h(29, 14, 40),
		Leitura{AE: "100", KmPercorrido: f(400), Velocidade: f(72)},
		Leitura{AE: "200", KmPercorrido: f(520), Velocidade: f(0)}, // parada, mas andou 20 km
		Leitura{AE: "300", KmPercorrido: f(80)},                    // 1ª leitura do dia: Kms mostra o total
		Leitura{AE: "400", KmPercorrido: f(12), Velocidade: f(0)},  // parada e menos de 5 km
		Leitura{AE: "600", KmPercorrido: f(30)},
		Leitura{AE: "700", KmPercorrido: f(40)},
		Leitura{AE: "800", KmPercorrido: f(60)},
		Leitura{AE: "900", KmPercorrido: f(70)},
	)
	fimHoje, fimHoje2, fimOntem := h(29, 12, 0), h(29, 14, 0), h(28, 16, 0)
	ot := situacoesFalsas{
		"100": {Codigo: opentech.AEEmAndamento, Ignicao: "Ligado"},
		"200": {Codigo: opentech.AEEmAndamento, Ignicao: "Desligado"},
		"300": {Codigo: opentech.AEEmAndamento},
		"400": {Codigo: opentech.AEEmAndamento},
		"500": {Codigo: opentech.AEEncerrada, Fim: &fimHoje},  // saiu da consulta: entregue no painel
		"600": {Codigo: opentech.AECancelada},                 // fora das duas listas
		"700": {Codigo: opentech.AEEncerrada, Fim: &fimOntem}, // encerrada ontem: fora
		"900": {Codigo: opentech.AEEncerrada, Fim: &fimHoje2}, // encerrada hoje, ainda aberta no painel
		// 800: a OpenTech não respondeu
	}
	// 950: concluída hoje antes da 1ª consulta; o coletor a conferiu e não a
	// lê mais (sem leitura no dia), mas entra nas concluídas.
	fimCedo := h(29, 4, 30)
	ot["950"] = &opentech.SituacaoAE{Codigo: opentech.AEEncerrada, Fim: &fimCedo}
	if err := b.GravarSituacao(ctx, "950", Situacao{Codigo: opentech.AEEncerrada, Fim: &fimCedo, Em: h(29, 5, 0)}); err != nil {
		t.Fatal(err)
	}
	painel := []ViagemPainel{{AE: "900", Placa: "PLA9999"}, {AE: "100", Placa: "ABC1D23", Motorista: "JOÃO", Destinatario: "CLIENTE A - CUIABÁ/MT", Previsao: "30/10 10:00"},
		{AE: "200"}, {AE: "400"}, {AE: "500", Placa: "PLA5555"}, {AE: "600"}, {AE: "700"}, {AE: "800"}}
	agora := h(29, 15, 0)
	rel, err := GerarRelatorio(ctx, b, ot, painel, "op", "Operador", agora)
	if err != nil {
		t.Fatal(err)
	}
	var aes []string
	for _, l := range rel.Linhas {
		aes = append(aes, l.AE)
	}
	if strings.Join(aes, ",") != "100,200,400,800,300" {
		t.Fatalf("linhas (ordem do painel; fora dele, no fim): %v", aes)
	}
	por := map[string]LinhaRelatorio{}
	for _, l := range rel.Linhas {
		por[l.AE] = l
	}
	if l := por["100"]; l.TextoKms() != "300,0" || !l.KmAlto() || l.Vermelha || l.Ignicao != "Ligado" || l.Motorista != "JOÃO" {
		t.Errorf("AE 100 (300 km desde as 05:00): %+v %s", l, l.TextoKms())
	}
	if l := por["200"]; l.TextoKms() != "20,0" || !l.KmBaixo() || !l.Vermelha {
		t.Errorf("AE 200 (parada, 20 km): %+v %s", l, l.TextoKms())
	}
	if l := por["300"]; !l.MostraTotal || l.TextoKms() != "80,0" || l.KmAlto() || l.KmBaixo() {
		t.Errorf("AE 300 (sem leitura anterior no dia): %+v", l)
	}
	if l := por["400"]; !l.MostraTotal || l.TextoKms() != "12,0" || !l.Vermelha {
		t.Errorf("AE 400 (parada, 2 km): %+v", l)
	}
	if rel.NaoConferidas != 1 || rel.PrimeiraDoDia == nil || !rel.PrimeiraDoDia.Equal(h(29, 5, 0)) || !rel.Consulta.Equal(h(29, 14, 40)) {
		t.Errorf("relatório: %+v", rel)
	}
	var conc []string
	for _, l := range rel.Concluidas {
		conc = append(conc, l.AE)
	}
	if strings.Join(conc, ",") != "900,500,950" || rel.Concluidas[1].Fim == nil || rel.Concluidas[1].Placa != "PLA5555" || rel.Concluidas[2].TextoKms() != "700,0" {
		t.Errorf("concluídas (encerradas hoje): %v", conc)
	}

	pdf := rel.PDF()
	txt := textoPDF(t, pdf)
	if !bytes.HasPrefix(pdf, []byte("%PDF-1.4")) || !strings.Contains(txt, "(Relat\xf3rio de Km rodado)") || !strings.Contains(txt, "(300,0)") ||
		!strings.Contains(txt, "(Viagens conclu\xeddas \\(3\\))") || !strings.Contains(txt, "primeira consulta do dia \\(05:00\\)") ||
		!strings.Contains(txt, "(CLIENTE A - CUIAB\xc1/MT)") || !bytes.Contains(pdf, []byte("/MediaBox [0 0 841.89 595.28]")) {
		t.Errorf("PDF sem o conteúdo esperado:\n%s", txt)
	}

	// O mesmo usuário de novo: as encerradas já listadas não repetem; outro
	// usuário ainda as vê.
	if rel2, err := GerarRelatorio(ctx, b, ot, painel, "op", "Operador", agora.Add(10*time.Minute)); err != nil || len(rel2.Concluidas) != 0 || len(rel2.Linhas) != 5 {
		t.Errorf("2º relatório do mesmo usuário: %+v %v", rel2, err)
	}
	if rel3, err := GerarRelatorio(ctx, b, ot, painel, "outro", "Outro", agora.Add(20*time.Minute)); err != nil || len(rel3.Concluidas) != 3 {
		t.Errorf("relatório de outro usuário: %+v %v", rel3, err)
	}

	// Sem a OpenTech: nada conferido, sem concluídas.
	sem, err := GerarRelatorio(ctx, b, nil, painel, "op", "Operador", agora)
	if err != nil || !sem.SemOpenTech || len(sem.Concluidas) != 0 || len(sem.Linhas) != 8 || sem.NaoConferidas != 0 {
		t.Errorf("sem OpenTech: %+v %v", sem, err)
	}
	if !strings.Contains(textoPDF(t, sem.PDF()), "Sem acesso \xe0 OpenTech") {
		t.Error("PDF sem o aviso de OpenTech indisponível")
	}
}

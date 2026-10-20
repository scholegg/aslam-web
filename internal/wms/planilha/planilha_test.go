package planilha

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"
	"time"

	"aslam/internal/domain"
	"aslam/internal/wms"
	"aslam/internal/wms/banco"

	"github.com/xuri/excelize/v2"
)

func abrir(t *testing.T) *banco.Banco {
	t.Helper()
	b, err := banco.Abrir(filepath.Join(t.TempDir(), "wms.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Fechar() })
	return b
}

// Planilha no formato do arquivo original: só hh:mm nos horários, datas
// dd/mm/aaaa, aba _LISTAS com transportadores e motoristas.
func planilhaOriginal(t *testing.T, linhas [][]any) []byte {
	t.Helper()
	f := excelize.NewFile()
	f.SetSheetName("Sheet1", "LEIA-ME")
	f.NewSheet("CARGAS")
	for i, c := range wms.Campos {
		cel, _ := excelize.CoordinatesToCellName(i+1, 1)
		f.SetCellStr("CARGAS", cel, c.Rotulo)
	}
	for r, l := range linhas {
		for i, v := range l {
			if v == nil {
				continue
			}
			cel, _ := excelize.CoordinatesToCellName(i+1, r+2)
			f.SetCellValue("CARGAS", cel, v)
		}
	}
	f.NewSheet("_LISTAS")
	f.SetSheetRow("_LISTAS", "A1", &[]any{"UNIDADES", "TRANSPORTADORES", "MOTORISTAS"})
	f.SetSheetRow("_LISTAS", "A2", &[]any{"Sinop - MT", "Translog Ltda", "João P. da Silva"})
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func linha(id any, un, data, placa, motorista, transp string, horas map[string]string) []any {
	l := make([]any, len(wms.Campos))
	l[0], l[1], l[2], l[6], l[8], l[9], l[4] = id, un, data, placa, motorista, transp, "RM-1"
	for i, c := range wms.Campos {
		if v, ok := horas[c.Chave]; ok {
			l[i] = v
		}
	}
	return l
}

func TestImportarDaPlanilhaOriginal(t *testing.T) {
	b := abrir(t)
	ctx := context.Background()
	velho := domain.Now
	domain.Now = func() time.Time { return time.Date(2026, 10, 20, 18, 0, 0, 0, domain.Loc) }
	defer func() { domain.Now = velho }()

	arq := planilhaOriginal(t, [][]any{
		linha(1, "Sinop - MT", "19/10/2026", "QAB1C23", "João P. da Silva", "Translog Ltda",
			map[string]string{"h_chegada": "22:30", "h_peso_entrada": "23:10", "h_inicio_embarque": "00:20", "h_saida": "05:00"}),
		linha(2, "Sinop - MT", "20/10/2026", "qcd-4e56", "", "Translog Ltda", map[string]string{"h_chegada": "06:45"}),
	})
	autor := banco.Autor{Login: "teste"}
	rel, err := Importar(ctx, b, autor, bytes.NewReader(arq), "wms.xlsx", true)
	if err != nil {
		t.Fatal(err)
	}
	if !rel.Simulacao || rel.Lidas != 2 || rel.Importadas != 2 || len(rel.Erros) != 0 || !rel.IDsIgnorados {
		t.Fatalf("simulação: %+v", rel)
	}
	if todas, _ := b.Todas(ctx); len(todas) != 0 {
		t.Fatal("a simulação gravou")
	}
	if _, err := Importar(ctx, b, autor, bytes.NewReader(arq), "wms.xlsx", false); err != nil {
		t.Fatal(err)
	}
	todas, _ := b.Todas(ctx)
	if len(todas) != 2 {
		t.Fatalf("importadas: %d", len(todas))
	}
	c := todas[0]
	// Horário menor que a chegada (22:30) é do dia seguinte.
	if c.V["h_chegada"] != "2026-10-19T22:30:00" || c.V["h_inicio_embarque"] != "2026-10-20T00:20:00" || c.V["h_saida"] != "2026-10-20T05:00:00" {
		t.Errorf("virada do dia: %+v", c.V)
	}
	if h, _ := c.Permanencia(); h != 6.5 {
		t.Errorf("permanência atravessando a meia-noite: %v", h)
	}
	if todas[1].V["placa_cavalo"] != "QCD4E56" {
		t.Errorf("placa normalizada: %q", todas[1].V["placa_cavalo"])
	}
	ativos, _ := b.Ativos(ctx)
	if len(ativos[wms.ListaTransportadores]) != 1 || len(ativos[wms.ListaMotoristas]) != 1 {
		t.Errorf("listas da aba _LISTAS: %+v", ativos)
	}

	// Uma linha com erro: nada é gravado.
	ruim := planilhaOriginal(t, [][]any{
		linha(nil, "Sinop - MT", "20/10/2026", "XYZ", "", "", nil),
		linha(nil, "Sinop - MT", "20/10/2026", "ABC1234", "", "", nil),
	})
	rel, err = Importar(ctx, b, autor, bytes.NewReader(ruim), "ruim.xlsx", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(rel.Erros) != 1 || rel.Importadas != 0 {
		t.Errorf("erro de linha: %+v", rel)
	}
	if todas, _ := b.Todas(ctx); len(todas) != 2 {
		t.Errorf("gravou com erro: %d", len(todas))
	}
}

func TestExportarIdaEVolta(t *testing.T) {
	b := abrir(t)
	ctx := context.Background()
	velho := domain.Now
	domain.Now = func() time.Time { return time.Date(2026, 10, 20, 18, 0, 0, 0, domain.Loc) }
	defer func() { domain.Now = velho }()
	c := wms.NovaCarga()
	c.V["unidade"], c.V["data_carregamento"], c.V["romaneio"] = "Sinop - MT", "2026-10-20", "RM-9"
	c.V["h_chegada"], c.V["h_saida"] = "2026-10-20T06:00:00", "2026-10-20T14:30:00"
	if err := b.Escrever(ctx, banco.Autor{Login: "t"}, func(tx *banco.Tx) error { _, err := tx.InserirCarga(c); return err }); err != nil {
		t.Fatal(err)
	}
	todas, _ := b.Todas(ctx)
	xlsx, err := Exportar(todas, wms.Metas{Permanencia: 6})
	if err != nil {
		t.Fatal(err)
	}
	f, err := excelize.OpenReader(bytes.NewReader(xlsx))
	if err != nil {
		t.Fatal(err)
	}
	cab, _ := f.GetCellValue(Aba, "AC1")
	st, _ := f.GetCellValue(Aba, "W2")
	perm, _ := f.GetCellValue(Aba, "AA2")
	k, _ := f.GetCellValue(Aba, "K2")
	nf, _ := f.GetCellValue(Aba, "X2")
	// Nota fiscal (X) vem do banco fiscal pela AE: não fica na carga.
	if cab != "Alterado Em" || st != "12 - Saiu da unidade" || perm != "8.50" || k != "06:00" || nf != "" {
		t.Errorf("exportação: AC1=%q W2=%q AA2=%q K2=%q X2=%q", cab, st, perm, k, nf)
	}
	// O arquivo exportado volta pela importação.
	rel, err := Importar(ctx, b, banco.Autor{Login: "t"}, bytes.NewReader(xlsx), "exp.xlsx", true)
	if err != nil || rel.Importadas != 1 || len(rel.Erros) != 0 {
		t.Errorf("reimportar exportado: %+v %v", rel, err)
	}
}

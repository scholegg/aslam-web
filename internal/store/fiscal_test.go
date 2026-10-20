package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"aslam/internal/domain"
)

// bancoV5: aslam.db como estava antes do banco fiscal (migrações 001–005),
// com os campos fiscais nas colunas de viagens.
func bancoV5(t *testing.T, path string, linhas [][]any) {
	t.Helper()
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	for _, n := range []string{"001_init.sql", "002_senha_opcional.sql", "003_perfil_visualizacao.sql", "004_perfil_visualizacao_relatorios.sql", "005_auditoria_usuario.sql"} {
		ddl, err := migrationsFS.ReadFile("migrations/" + n)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := raw.Exec(string(ddl)); err != nil {
			t.Fatalf("%s: %v", n, err)
		}
	}
	now := fmtTime(domain.Now())
	if _, err := raw.Exec("PRAGMA user_version = 5"); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec("INSERT INTO competencias (ano, mes, criada_em) VALUES (2026, 6, ?)", now); err != nil {
		t.Fatal(err)
	}
	for i, l := range linhas {
		args := append([]any{i + 1}, l...)
		args = append(args, now, now)
		if _, err := raw.Exec(`INSERT INTO viagens (ano, mes, ordem, documento, peso, data_hora_nfe, gastos_descargas, valor_dif_descarga, cte_diarias, cte_frete_devolucao,
			criado_em, atualizado_em) VALUES (2026, 6, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, args...); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBancoFiscalCopiaInicial(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "aslam.db")
	bancoV5(t, path, [][]any{
		{"88607", 1200.5, "2026-06-10T08:00:00", 350.0, -20.0, "CT-1", ""},       // uma nota: tudo vai para ela
		{"88610-88611", 3000.0, "2026-06-11T09:00:00", nil, nil, "", "CT-DEV-9"}, // várias notas: peso espera a DANFE
		{"S/N", nil, nil, nil, nil, "", ""},                                      // sem número: o Documento vira a nota
		{"", 10.0, nil, nil, nil, "", ""},                                        // sem Documento: peso fica de fora
	})
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.ArquivoFiscal() != filepath.Join(dir, "fiscal.db") {
		t.Errorf("arquivo fiscal: %s", st.ArquivoFiscal())
	}
	trips, err := st.Trips(ctx, Comp{2026, 6})
	if err != nil || len(trips) != 4 {
		t.Fatalf("trips: %v %d", err, len(trips))
	}
	a, b, c, d := trips[0], trips[1], trips[2], trips[3]
	if a.Peso == nil || *a.Peso != 1200.5 || a.DataHoraNfe == nil || a.GastosDescargas == nil || *a.GastosDescargas != 350 ||
		a.ValorDifDescarga == nil || *a.ValorDifDescarga != -20 || a.CteDiarias != "CT-1" || a.NotasTotal != 1 || a.NotasComPeso != 1 {
		t.Errorf("linha de uma nota: %+v", a)
	}
	if b.Peso != nil || b.DataHoraNfe != nil || b.NotasTotal != 2 || b.CteFreteDevolucao != "CT-DEV-9" {
		t.Errorf("linha de duas notas: peso %v aut %v notas %d cte %q", b.Peso, b.DataHoraNfe, b.NotasTotal, b.CteFreteDevolucao)
	}
	if c.NotasTotal != 1 || d.NotasTotal != 0 || d.Peso != nil {
		t.Errorf("S/N e sem Documento: %d %d %v", c.NotasTotal, d.NotasTotal, d.Peso)
	}
	ns, _ := st.NotasDe(ctx, []int64{b.ID, c.ID})
	if len(ns[b.ID]) != 2 || ns[b.ID][0].Numero != "88610" || ns[b.ID][1].Numero != "88611" || ns[c.ID][0].Numero != "S/N" {
		t.Errorf("notas: %+v", ns)
	}
	log, _, _ := st.AuditLog(ctx, AuditFilter{Texto: "migrar_fiscal"})
	if len(log) != 1 || !strings.Contains(log[0].Detalhe, "1 linha(s) com várias notas") || !strings.Contains(log[0].Detalhe, "1 linha(s) sem Documento") {
		t.Errorf("auditoria da cópia: %+v", log)
	}
	// As colunas antigas ficam como estavam (congeladas).
	var velho float64
	st.r.QueryRow("SELECT peso FROM viagens WHERE id = ?", b.ID).Scan(&velho)
	if velho != 3000 {
		t.Errorf("coluna antiga mexida: %v", velho)
	}
	st.Close()

	// fiscal.db sumiu: não sobe recopiando valores antigos...
	for _, f := range []string{"fiscal.db", "fiscal.db-wal", "fiscal.db-shm"} {
		os.Remove(filepath.Join(dir, f))
	}
	if _, err := Open(path); err == nil || !errors.Is(err, errFiscalAusente) {
		t.Fatalf("fiscal.db ausente devia barrar: %v", err)
	}
	// ...a não ser que peçam.
	st, err = OpenCom(path, Opcoes{RecopiarFiscal: true})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if ts, _ := st.Trips(ctx, Comp{2026, 6}); ts[0].Peso == nil || *ts[0].Peso != 1200.5 {
		t.Error("recópia não trouxe o peso")
	}
	if _, err := OpenCom(path, Opcoes{Fiscal: path}); err == nil {
		t.Error("banco fiscal igual ao principal devia ser recusado")
	}
}

// Gravação: as notas seguem o Documento; peso e autorização só pela linha
// quando ela tem uma nota; descarga e CTe por entrega; apagar a linha leva
// o fiscal junto; id reaproveitado não herda notas.
func TestBancoFiscalGravacao(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "aslam.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	c := Comp{2026, 6}
	ator := Actor{Nome: "ana"}
	peso := 1000.0
	var id int64
	if err := st.Write(ctx, ator, func(tx *Tx) error {
		if err := tx.EnsureComp(c); err != nil {
			return err
		}
		tr := &domain.Trip{Ano: 2026, Mes: 6, Ordem: 1, Documento: "88607", Peso: &peso, CteDiarias: "CT-1"}
		if err := tx.InsertTrip(tr, "teste"); err != nil {
			return err
		}
		id = tr.ID
		dois := &domain.Trip{Ano: 2026, Mes: 6, Ordem: 2, Documento: "1 E 2", Peso: &peso}
		if err := tx.InsertTrip(dois, "teste"); err != nil {
			return err
		}
		if tx.FiscalSemNota() != 1 {
			t.Errorf("peso sem nota: %d", tx.FiscalSemNota())
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	trip := func() *domain.Trip {
		tr, err := st.Trip(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return tr
	}
	if tr := trip(); tr.Peso == nil || *tr.Peso != 1000 || tr.CteDiarias != "CT-1" {
		t.Fatalf("inserção: %+v", tr)
	}

	// Documento passa a ter duas notas: o peso continua na 88607.
	editar := func(fn func(*domain.Trip)) error {
		return st.Write(ctx, ator, func(tx *Tx) error {
			antes, err := tx.TripForUpdate(id)
			if err != nil {
				return err
			}
			depois := antes.Clone()
			fn(depois)
			_, err = tx.UpdateTrip(antes, depois, "teste")
			return err
		})
	}
	if err := editar(func(tr *domain.Trip) { tr.Documento = "88607-88608" }); err != nil {
		t.Fatal(err)
	}
	if tr := trip(); tr.NotasTotal != 2 || tr.NotasComPeso != 1 || !tr.PesoParcial() || *tr.Peso != 1000 {
		t.Errorf("duas notas: %d/%d %v", tr.NotasComPeso, tr.NotasTotal, tr.Peso)
	}
	// Peso da linha com duas notas: só em Dados Fiscais.
	novo := 5.0
	err = editar(func(tr *domain.Trip) { tr.Peso = &novo })
	var me *MsgErro
	if !errors.As(err, &me) || !strings.Contains(me.Msg, "2 notas") {
		t.Errorf("peso em linha de duas notas: %v", err)
	}
	// Descarga e CTe: por entrega.
	g := 123.45
	if err := editar(func(tr *domain.Trip) { tr.GastosDescargas = &g; tr.CteFreteDevolucao = "D-1" }); err != nil {
		t.Fatal(err)
	}
	if tr := trip(); tr.GastosDescargas == nil || *tr.GastosDescargas != g || tr.CteFreteDevolucao != "D-1" || tr.CteDiarias != "CT-1" {
		t.Errorf("entrega: %+v", tr)
	}
	log, _, _ := st.AuditLog(ctx, AuditFilter{ViagemID: id})
	campos := map[string]bool{}
	for _, e := range log {
		campos[e.Campo] = true
	}
	if !campos["gastosDescargas"] || !campos["cteFreteDevolucao"] || !campos["documento"] {
		t.Errorf("auditoria: %v", campos)
	}

	// Nota a nota (Dados Fiscais / WMS).
	ns, _ := st.NotasDe(ctx, []int64{id})
	n2 := ns[id][1]
	err = st.Write(ctx, ator, func(tx *Tx) error {
		antes, err := tx.NotaForUpdate(n2.ID)
		if err != nil {
			return err
		}
		depois := antes
		p := 250.0
		depois.Peso, depois.CteFrete, depois.Unidade = &p, "CTE-77", "Sinop"
		return tx.AlterarNota(antes, depois, "teste")
	})
	if err != nil {
		t.Fatal(err)
	}
	if tr := trip(); *tr.Peso != 1250 || tr.PesoParcial() {
		t.Errorf("soma das notas: %v %d/%d", tr.Peso, tr.NotasComPeso, tr.NotasTotal)
	}
	if err := st.Write(ctx, ator, func(tx *Tx) error {
		antes, _ := tx.NotaForUpdate(n2.ID)
		depois := antes
		depois.Unidade = "Cuiabá"
		return tx.AlterarNota(antes, depois, "teste")
	}); !errors.As(err, &me) {
		t.Errorf("unidade inválida: %v", err)
	}
	porAE, err := st.NotasDaCompetencia(ctx, c)
	if err != nil || len(porAE) != 4 || porAE[1].CteFrete != "CTE-77" || porAE[1].NotasDaLinhaN != 2 {
		t.Errorf("notas da competência: %v %+v", err, porAE)
	}

	// Nota saiu do Documento: apagada, com os valores na auditoria.
	if err := editar(func(tr *domain.Trip) { tr.Documento = "88607" }); err != nil {
		t.Fatal(err)
	}
	log, _, _ = st.AuditLog(ctx, AuditFilter{Texto: "nota"})
	achou := false
	for _, e := range log {
		achou = achou || strings.Contains(e.Detalhe, "88608 saiu do Documento") && strings.Contains(e.Detalhe, "CTE-77")
	}
	if !achou {
		t.Error("auditoria da nota removida")
	}

	// Apagar a linha leva notas e entrega; o id reaproveitado vem limpo.
	if err := st.Write(ctx, ator, func(tx *Tx) error {
		tr, _ := tx.TripForUpdate(id)
		return tx.DeleteTrip(tr, "teste")
	}); err != nil {
		t.Fatal(err)
	}
	var sobras int
	st.r.QueryRow("SELECT (SELECT COUNT(*) FROM fiscal.notas WHERE viagem_id = ?) + (SELECT COUNT(*) FROM fiscal.entregas WHERE viagem_id = ?)", id, id).Scan(&sobras)
	if sobras != 0 {
		t.Errorf("sobras no banco fiscal: %d", sobras)
	}
	// Resto antigo com um id que ainda vai ser usado.
	if err := st.Write(ctx, ator, func(tx *Tx) error {
		_, err := tx.ExecContext(ctx, "INSERT INTO fiscal.notas (viagem_id, numero, peso, criado_em, alterado_em) VALUES (999, '5', 7, '', '')")
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO viagens (id, ano, mes, ordem, criado_em, atualizado_em) VALUES (998, 2026, 6, 9, '', '')")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var novoID int64
	if err := st.Write(ctx, ator, func(tx *Tx) error {
		tr := &domain.Trip{Ano: 2026, Mes: 6, Ordem: 10, Documento: "5"}
		err := tx.InsertTrip(tr, "teste")
		novoID = tr.ID
		return err
	}); err != nil || novoID != 999 {
		t.Fatalf("inserção: %v id %d", err, novoID)
	}
	if tr, _ := st.Trip(ctx, novoID); tr.Peso != nil {
		t.Errorf("linha nova herdou o peso de uma apagada: %v", *tr.Peso)
	}

	// Backup do banco fiscal.
	bk := filepath.Join(t.TempDir(), "fiscal-copia.db")
	if err := st.BackupFiscal(ctx, bk); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(bk); err != nil || fi.Size() == 0 {
		t.Errorf("backup fiscal: %v", err)
	}
}

// Planilha no modo substituir: apaga o mês com o fiscal e religa unidade,
// chave, CTe (e peso de nota, se a linha nova não trouxe) por documento e
// número.
func TestBancoFiscalSubstituirCompetencia(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "aslam.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	c := Comp{2026, 6}
	ator := Actor{Nome: "ana"}
	var velho int64
	if err := st.Write(ctx, ator, func(tx *Tx) error {
		if err := tx.EnsureComp(c); err != nil {
			return err
		}
		tr := &domain.Trip{Ano: 2026, Mes: 6, Ordem: 1, Documento: "10-11", CteDiarias: "X"}
		if err := tx.InsertTrip(tr, "teste"); err != nil {
			return err
		}
		velho = tr.ID
		ns, _ := tx.NotasDaViagem(tr.ID)
		for i, n := range ns {
			d := n
			p := float64(100 * (i + 1))
			d.Peso, d.Unidade, d.CteFrete = &p, "Sinop", "C"+n.Numero
			if err := tx.AlterarNota(n, d, "teste"); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.Write(ctx, ator, func(tx *Tx) error {
		p, err := tx.ApagarCompetencia(c)
		if err != nil {
			return err
		}
		if len(p) != 2 {
			t.Errorf("preservadas: %d", len(p))
		}
		if err := tx.InsertTrip(&domain.Trip{Ano: 2026, Mes: 6, Ordem: 1, Documento: "10-11"}, "teste"); err != nil {
			return err
		}
		return tx.RestaurarNotas(c, p)
	}); err != nil {
		t.Fatal(err)
	}
	ts, _ := st.Trips(ctx, c)
	if len(ts) != 1 || ts[0].Peso == nil || *ts[0].Peso != 300 || ts[0].CteDiarias != "" {
		t.Fatalf("linha recriada: %+v", ts)
	}
	ns, _ := st.NotasDe(ctx, []int64{ts[0].ID})
	if n := ns[ts[0].ID]; len(n) != 2 || n[1].CteFrete != "C11" || n[0].Unidade != "Sinop" {
		t.Errorf("notas religadas: %+v", n)
	}
	var sobras int
	st.r.QueryRow("SELECT COUNT(*) FROM fiscal.notas WHERE viagem_id = ? AND viagem_id <> ?", velho, ts[0].ID).Scan(&sobras)
	if sobras != 0 {
		t.Errorf("notas da linha apagada ficaram: %d", sobras)
	}
}

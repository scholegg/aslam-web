package escoltas

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"aslam/internal/domain"
)

// Migração 002: Cliente e Entregas saem do banco; o resto da escolta fica.
func TestMigracaoSemClienteEEntregas(t *testing.T) {
	path := filepath.Join(t.TempDir(), "escoltas.db")
	db, err := sql.Open("sqlite", dsn(path, true))
	if err != nil {
		t.Fatal(err)
	}
	v1, _ := migracoesFS.ReadFile("migracoes/001_inicial.sql")
	for _, q := range []string{string(v1), "PRAGMA user_version = 1",
		`INSERT INTO escoltas (ano, mes, slc, situacao, motorista, cliente, qtd_entregas, entregas_feitas, criado_em, atualizado_em)
			VALUES (2026, 10, 900, 'no_cliente', 'ANA', 'MUNDIAL', 3, 1, '2026-10-01T08:00:00', '2026-10-01T08:00:00')`,
		`INSERT INTO historico (em, usuario, escolta_id, campo, antes, depois) VALUES ('2026-10-01T08:00:00', 'Ana', 1, 'cliente', '', 'MUNDIAL'),
			('2026-10-01T08:00:00', 'Ana', 1, 'motorista', '', 'ANA')`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	b, err := Abrir(path)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Fechar()
	ctx := context.Background()
	es, err := b.DoMes(ctx, 2026, 10)
	if err != nil || len(es) != 1 || es[0].Motorista != "ANA" || *es[0].SLC != 900 || es[0].Situacao != NoCliente {
		t.Fatalf("escolta depois da migração: %v %+v", err, es)
	}
	var n int
	b.r.QueryRow("SELECT COUNT(*) FROM pragma_table_info('escoltas') WHERE name IN ('cliente', 'qtd_entregas', 'entregas_feitas')").Scan(&n)
	if n != 0 {
		t.Errorf("colunas que deviam sair: %d", n)
	}
	b.r.QueryRow("SELECT COUNT(*) FROM historico").Scan(&n)
	if n != 1 {
		t.Errorf("histórico do cliente devia sair: %d registro(s)", n)
	}
}

func TestViagensDoPainel(t *testing.T) {
	ctx := context.Background()
	b := novoBanco(t)
	ana := Autor{Login: "ana", Nome: "Ana"}
	ini := func(d, h int) *time.Time { x := time.Date(2026, 10, d, h, 0, 0, 0, domain.Loc); return &x }

	// Linhas do painel: AE1 com dois documentos; AE2 em novembro; linha sem AE fica de fora.
	vs := ViagensDoPainel([]*domain.Trip{
		{AutEmbarque: " ae1 ", PrevisaoInicio: ini(23, 9), CidadeOrigem: "SINOP"},
		{AutEmbarque: "AE1", PrevisaoInicio: ini(22, 8), Motorista: "joão silva", PlacaVeiculo: "abc 1d23", PlacaCarreta: "XYZ9A99"},
		{AutEmbarque: "AE2", PrevisaoInicio: func() *time.Time { x := time.Date(2026, 11, 2, 7, 0, 0, 0, domain.Loc); return &x }(), CidadeOrigem: "MATUPA"},
		{AutEmbarque: "", PrevisaoInicio: ini(25, 8), Motorista: "SEM AE"},
	})
	if len(vs) != 2 || vs[0].AE != "AE1" || !vs[0].PrevisaoInicio.Equal(*ini(22, 8)) || vs[0].Motorista != "JOÃO SILVA" ||
		vs[0].Placas != "ABC1D23/XYZ9A99" || vs[0].Unidade != "SINOP" || vs[1].Motorista != "" {
		t.Fatalf("viagens do painel: %+v", vs)
	}

	// Já há SLC 1240 (reservado): as novas seguem dele, na ordem do início.
	if _, err := b.Reservar(ctx, ana, 2026, 10, 1); err != nil {
		t.Fatal(err)
	}
	b.Escrever(ctx, ana, func(tx *Tx) error { _, err := tx.ExecContext(ctx, "UPDATE escoltas SET slc = 1240"); return err })
	n, err := b.IncluirViagens(ctx, vs)
	if err != nil || n != 2 {
		t.Fatalf("incluir: %v %d", err, n)
	}
	out, _ := b.DoMes(ctx, 2026, 10)
	nov, _ := b.DoMes(ctx, 2026, 11)
	var ae1 *Escolta
	for _, e := range out {
		if e.Viagem == "AE1" {
			ae1 = e
		}
	}
	if ae1 == nil || *ae1.SLC != 1241 || ae1.Situacao != EmTransito || ae1.Motorista != "JOÃO SILVA" || ae1.Placas != "ABC1D23/XYZ9A99" ||
		ae1.Unidade != "Sinop - MT" || ae1.AtualizadoPor != AutorPainel.Nome {
		t.Errorf("AE1 incluída: %+v", ae1)
	}
	if len(nov) != 1 || nov[0].Viagem != "AE2" || *nov[0].SLC != 1242 || nov[0].Unidade != "Matupá - MT" || nov[0].Motorista != "" {
		t.Errorf("AE2 na competência de novembro: %+v", nov)
	}

	// De novo: nada entra; o que o usuário mudou fica.
	if _, err := b.GravarCampo(ctx, ana, ae1.ID, "motorista", "PEDRO", "JOÃO SILVA"); err != nil {
		t.Fatal(err)
	}
	if n, err := b.IncluirViagens(ctx, vs); err != nil || n != 0 {
		t.Errorf("segunda vez: %v %d", err, n)
	}
	if e, _ := b.Escolta(ctx, ae1.ID); e.Motorista != "PEDRO" {
		t.Errorf("motorista digitado foi trocado: %q", e.Motorista)
	}

	// O painel ganhou motorista na AE2: completa o vazio.
	vs[1].Motorista = "MARIA"
	b.IncluirViagens(ctx, vs)
	if e, _ := b.Escolta(ctx, nov[0].ID); e.Motorista != "MARIA" {
		t.Errorf("motorista vazio não foi completado: %q", e.Motorista)
	}

	// A escolta mudou de viagem: a AE1 não volta.
	if _, err := b.GravarCampo(ctx, ana, ae1.ID, "viagem", "AE9", "AE1"); err != nil {
		t.Fatal(err)
	}
	if n, _ := b.IncluirViagens(ctx, vs); n != 0 {
		t.Errorf("viagem que já entrou voltou: %d", n)
	}

	// Escolta lançada à mão (reservada) com a AE3: não duplica; completa e põe Em trânsito.
	res, _ := b.Reservar(ctx, ana, 2026, 10, 1)
	out, _ = b.DoMes(ctx, 2026, 10)
	var id int64
	for _, e := range out {
		if *e.SLC == res[0] {
			id = e.ID
		}
	}
	if _, err := b.GravarCampo(ctx, ana, id, "viagem", "AE3", ""); err != nil {
		t.Fatal(err)
	}
	n, err = b.IncluirViagens(ctx, []ViagemPainel{{AE: "AE3", PrevisaoInicio: *ini(24, 8), Placas: "QQQ1A11"}})
	e, _ := b.Escolta(ctx, id)
	if err != nil || n != 0 || e.Placas != "QQQ1A11" || e.Situacao != EmTransito {
		t.Errorf("escolta lançada à mão: %v %d %+v", err, n, e)
	}
	if total, _ := b.Total(ctx); total != 4 {
		t.Errorf("total de escoltas: %d", total)
	}
	var h int
	b.r.QueryRow("SELECT COUNT(*) FROM historico WHERE usuario = ? AND campo = 'incluir'", AutorPainel.Nome).Scan(&h)
	if h != 2 {
		t.Errorf("histórico das inclusões: %d", h)
	}
}

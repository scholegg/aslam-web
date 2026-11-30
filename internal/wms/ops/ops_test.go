package ops

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aslam/internal/domain"
	"aslam/internal/wms"
	"aslam/internal/wms/banco"
)

func preparar(t *testing.T) (*Servico, func(string)) {
	t.Helper()
	b, err := banco.Abrir(filepath.Join(t.TempDir(), "wms.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Fechar() })
	agora := time.Date(2026, 10, 20, 8, 0, 0, 0, domain.Loc)
	velho := domain.Now
	domain.Now = func() time.Time { return agora }
	t.Cleanup(func() { domain.Now = velho })
	relogio := func(hm string) {
		h, _ := time.ParseInLocation("15:04", hm, domain.Loc)
		agora = time.Date(2026, 10, 20, h.Hour(), h.Minute(), 0, 0, domain.Loc)
	}
	return Novo(b), relogio
}

func quem(login, grupo string) Quem {
	return Quem{Perfil: &wms.Perfil{Login: login, Nome: login, Grupo: grupo, Unidade: "Sinop - MT", Ativo: true}}
}

func ultimoLog(t *testing.T, s *Servico) banco.LinhaLog {
	t.Helper()
	ls, err := s.B.Log(context.Background(), banco.FiltroLog{Limite: 1})
	if err != nil || len(ls) == 0 {
		t.Fatalf("log vazio: %v", err)
	}
	return ls[0]
}

func TestFluxoDePermissoes(t *testing.T) {
	s, relogio := preparar(t)
	ctx := context.Background()
	logi, port, bal, adm := quem("ana", wms.GrupoLogistica), quem("joao", wms.GrupoPortaria), quem("maria", wms.GrupoBalanca), quem("admin", wms.GrupoAdmin)
	pcp, mesa := quem("paula", wms.GrupoPCP), quem("marta", wms.GrupoMesa)

	// Só o PCP (e o administrador) abre carga (29/11/2026); Portaria e
	// Logística não.
	if _, err := s.Criar(ctx, port, map[string]string{"romaneio": "RM-1"}); err == nil {
		t.Fatal("portaria abriu carga")
	}
	if l := ultimoLog(t, s); l.Resultado != banco.ResNegado || l.Usuario != "joao" {
		t.Errorf("tentativa negada não foi para o log: %+v", l)
	}
	if _, err := s.Criar(ctx, logi, map[string]string{"romaneio": "RM-1"}); err == nil || !strings.Contains(err.Error(), "PCP") {
		t.Fatalf("logística abriu carga: %v", err)
	}
	c, err := s.Criar(ctx, pcp, map[string]string{"romaneio": "rm-2026-0001", "placa_cavalo": "ABC1234"})
	if err == nil {
		t.Fatal("PCP preencheu placa (coluna G é da Mesa de Contratação)")
	}
	c, err = s.Criar(ctx, pcp, map[string]string{"romaneio": "rm-2026-0001"})
	if err != nil {
		t.Fatal(err)
	}
	if c.V["unidade"] != "Sinop - MT" || c.V["data_carregamento"] != "2026-10-20" || c.V["romaneio"] != "RM-2026-0001" {
		t.Errorf("padrões da carga nova: %+v", c.V)
	}

	// Portaria aponta a chegada; Balança não pode apontar a chegada.
	relogio("06:45")
	if _, err := s.Apontar(ctx, bal, c.ID, "h_chegada"); err == nil {
		t.Fatal("balança apontou a chegada")
	}
	c, err = s.Apontar(ctx, port, c.ID, "h_chegada")
	if err != nil {
		t.Fatal(err)
	}
	if c.V["h_chegada"] != "2026-10-20T06:45:00" || c.Status().Codigo != 3 || c.AlteradoPor != "joao" {
		t.Errorf("apontamento: %+v status %d", c.V, c.Status().Codigo)
	}
	if l := ultimoLog(t, s); l.Resultado != banco.ResAutorizado || l.Coluna != "K" || l.Anterior != "(vazio)" || l.Novo != "20/10/2026 06:45" {
		t.Errorf("log do apontamento: %+v", l)
	}
	// Carimbado não se aponta de novo nem se digita: só o administrador corrige.
	if _, err := s.Apontar(ctx, port, c.ID, "h_chegada"); err == nil {
		t.Error("apontou duas vezes")
	}
	if _, err := s.Alterar(ctx, port, c.ID, "h_chegada", "06:30", c.V["h_chegada"]); err == nil || !strings.Contains(err.Error(), "só o administrador") {
		t.Errorf("portaria corrigiu horário: %v", err)
	}
	// Horário vazio também não se digita (é pelo botão Apontar).
	if _, err := s.Alterar(ctx, bal, c.ID, "h_peso_entrada", "07:00", ""); err == nil || !strings.Contains(err.Error(), "Apontar") {
		t.Errorf("balança digitou horário: %v", err)
	}
	c, err = s.Alterar(ctx, adm, c.ID, "h_chegada", "06:30", c.V["h_chegada"])
	if err != nil {
		t.Fatal(err)
	}
	if l := ultimoLog(t, s); l.Detalhe != "correção de horário já carimbado" || l.Anterior != "20/10/2026 06:45" {
		t.Errorf("log da correção: %+v", l)
	}

	// Placa normalizada; conflito quando a tela estava desatualizada.
	if _, err := s.Alterar(ctx, port, c.ID, "placa_cavalo", "qab-1c23", ""); err == nil {
		t.Error("portaria preencheu a placa (é da Mesa de Contratação)")
	}
	c, err = s.Alterar(ctx, mesa, c.ID, "placa_cavalo", "qab-1c23", "")
	if err != nil || c.V["placa_cavalo"] != "QAB1C23" {
		t.Fatalf("placa: %v %+v", err, c.V)
	}
	if _, err := s.Alterar(ctx, mesa, c.ID, "placa_cavalo", "QAB1C24", ""); err == nil || !strings.Contains(err.Error(), "alterado por") {
		t.Errorf("conflito não detectado: %v", err)
	}

	// Coerência: nada antes da chegada.
	relogio("09:00")
	if _, err := s.Alterar(ctx, adm, c.ID, "h_saida", "06:00", ""); err == nil || !strings.Contains(err.Error(), "antes da chegada") {
		t.Errorf("saída antes da chegada: %v", err)
	}
	// Futuro recusado.
	if _, err := s.Alterar(ctx, adm, c.ID, "h_saida", "11:00", ""); err == nil || !strings.Contains(err.Error(), "futuro") {
		t.Errorf("saída no futuro: %v", err)
	}
	c, err = s.Apontar(ctx, port, c.ID, "h_saida")
	if err != nil {
		t.Fatal(err)
	}
	if h, ok := c.Permanencia(); !ok || h != 2.5 || c.Status().Codigo != 12 {
		t.Errorf("permanência 06:30 → 09:00: %v status %d", h, c.Status().Codigo)
	}

	// Consulta não altera nada.
	if _, err := s.Alterar(ctx, quem("ze", wms.GrupoConsulta), c.ID, "romaneio", "X", c.V["romaneio"]); err == nil {
		t.Error("consulta alterou")
	}
	// Exclusão só do administrador.
	if err := s.Excluir(ctx, logi, c.ID, "teste"); err == nil {
		t.Error("logística excluiu")
	}
	if err := s.Excluir(ctx, adm, c.ID, "teste"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.B.Carga(ctx, c.ID); err != banco.ErrNaoEncontrado {
		t.Errorf("carga continua: %v", err)
	}
	if ls, _ := s.B.Log(ctx, banco.FiltroLog{CargaID: c.ID}); len(ls) < 6 {
		t.Errorf("o log da carga excluída continua: %d linhas", len(ls))
	}
}

func TestBloqueioForaDoGrupoEManutencao(t *testing.T) {
	s, _ := preparar(t)
	ctx := context.Background()
	pcp, bal, adm := quem("ana", wms.GrupoPCP), quem("maria", wms.GrupoBalanca), quem("admin", wms.GrupoAdmin)
	c, err := s.Criar(ctx, pcp, map[string]string{"romaneio": "RM-2"})
	if err != nil {
		t.Fatal(err)
	}
	// Bloqueio desligado: aceita e marca no log.
	escrever := func(fn func(tx *banco.Tx) error) {
		if err := s.B.Escrever(ctx, adm.Autor(), fn); err != nil {
			t.Fatal(err)
		}
	}
	escrever(func(tx *banco.Tx) error { return tx.SalvarConfig(map[string]string{"bloquear_fora_grupo": "NÃO"}) })
	if _, err := s.Alterar(ctx, bal, c.ID, "romaneio", "RM-2B", c.V["romaneio"]); err != nil {
		t.Fatal(err)
	}
	if l := ultimoLog(t, s); l.Resultado != banco.ResForaGrupo {
		t.Errorf("fora do grupo: %+v", l)
	}
	escrever(func(tx *banco.Tx) error { return tx.SalvarConfig(map[string]string{"bloquear_fora_grupo": "SIM"}) })

	// Manutenção: todos menos o administrador ficam em somente leitura.
	escrever(func(tx *banco.Tx) error { return tx.IniciarManutencao("fechamento") })
	if _, err := s.Apontar(ctx, quem("joao", wms.GrupoPortaria), c.ID, "h_chegada"); err == nil || !strings.Contains(err.Error(), "manutenção") {
		t.Errorf("apontou em manutenção: %v", err)
	}
	if _, err := s.Apontar(ctx, adm, c.ID, "h_chegada"); err != nil {
		t.Errorf("administrador em manutenção: %v", err)
	}
	// Sem sinal por 15 minutos, o bloqueio cai sozinho.
	cfg, _ := s.B.Config(ctx)
	if !cfg.Manutencao.Vigente(domain.Now()) || cfg.Manutencao.Vigente(domain.Now().Add(16*time.Minute)) {
		t.Errorf("expiração da manutenção: %+v", cfg.Manutencao)
	}
	if ok, _ := s.B.SinalManutencao(ctx, "outro"); ok {
		t.Error("sinal de quem não abriu a manutenção")
	}
	if ok, _ := s.B.SinalManutencao(ctx, "ADMIN"); !ok {
		t.Error("sinal de quem abriu (login sem diferenciar maiúsculas)")
	}
	escrever(func(tx *banco.Tx) error { return tx.EncerrarManutencao("fim") })

	// Matriz alterada pelo administrador vale na hora.
	escrever(func(tx *banco.Tx) error {
		return tx.SalvarGrupo(wms.GrupoBalanca, []string{"h_peso_entrada", "h_peso_saida", "h_chegada"})
	})
	if _, err := s.Alterar(ctx, bal, c.ID, "romaneio", "RM-2C", "RM-2B"); err == nil {
		t.Error("balança perdeu a permissão e ainda alterou")
	}
}

func TestEdicaoRetroativa(t *testing.T) {
	s, _ := preparar(t)
	ctx := context.Background()
	pcp, port, adm := quem("ana", wms.GrupoPCP), quem("joao", wms.GrupoPortaria), quem("admin", wms.GrupoAdmin)
	mesa := quem("marta", wms.GrupoMesa)
	c, err := s.Criar(ctx, pcp, map[string]string{"data_carregamento": "17/10/2026"})
	if err != nil {
		t.Fatal(err)
	}
	// Limite padrão: 2 dias. 17/10 é mais antiga que 18/10.
	if _, err := s.Alterar(ctx, mesa, c.ID, "placa_cavalo", "ABC1234", ""); err == nil || !strings.Contains(err.Error(), "retroativa") {
		t.Errorf("retroativa: %v", err)
	}
	if _, err := s.Alterar(ctx, adm, c.ID, "placa_cavalo", "ABC1234", ""); err != nil {
		t.Errorf("administrador edita retroativo: %v", err)
	}
	// A Saída de quem ficou mais dias no pátio é registrada pela Portaria;
	// a Balança (sem o campo na matriz) continua sem poder.
	if _, err := s.Apontar(ctx, quem("maria", wms.GrupoBalanca), c.ID, "h_saida"); err == nil {
		t.Error("balança registrou a saída")
	}
	if _, err := s.Apontar(ctx, port, c.ID, "h_peso_saida"); err == nil {
		t.Error("retroativa liberou outro campo")
	}
	if _, err := s.Apontar(ctx, port, c.ID, "h_saida"); err != nil {
		t.Errorf("saída de carga antiga pela portaria: %v", err)
	}
	d, err := s.Criar(ctx, pcp, map[string]string{"data_carregamento": "18/10/2026"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Alterar(ctx, mesa, d.ID, "placa_cavalo", "ABC1234", ""); err != nil {
		t.Errorf("dentro do limite: %v", err)
	}
}

// A transferência sai só da unidade inicial (29/11/2026): nem na abertura
// nem depois ela ganha locais de carregamento complementares; a Mesa de
// Contratação preenche o transporte, mas não abre carga.
func TestTransferenciaSemLocais(t *testing.T) {
	s, _ := preparar(t)
	ctx := context.Background()
	pcp, mesa := quem("paula", wms.GrupoPCP), quem("marta", wms.GrupoMesa)
	v := map[string]string{"romaneio": "RM-T", "unidade": "Sinop - MT"}
	local := []wms.Local{{Unidade: "Matupá - MT"}}
	if _, err := s.CriarComLocais(ctx, pcp, v, local, "Nova Canaã do Norte - MT"); err == nil || !strings.Contains(err.Error(), "locais de carregamento complementares") {
		t.Fatalf("transferência com local: %v", err)
	}
	if _, err := s.CriarComLocais(ctx, mesa, v, nil, ""); err == nil {
		t.Fatal("a Mesa abriu carga")
	}
	c, err := s.CriarComLocais(ctx, pcp, v, nil, "Nova Canaã do Norte - MT")
	if err != nil || !c.EhTransferencia() {
		t.Fatalf("transferência: %v %+v", err, c)
	}
	if _, _, err := s.GravarLocal(ctx, pcp, c.ID, 0, local[0], wms.Local{}); err == nil || !strings.Contains(err.Error(), "transferência") {
		t.Errorf("local incluído na transferência: %v", err)
	}
	for _, k := range []string{"placa_cavalo", "placa_carreta", "motorista", "contato_motorista", "container", "transportador"} {
		if _, err := s.Alterar(ctx, quem("joao", wms.GrupoPortaria), c.ID, k, "X", ""); err == nil || !strings.Contains(err.Error(), "não é do grupo") {
			t.Errorf("portaria alterou %s", k)
		}
		if _, err := s.Alterar(ctx, quem("ana", wms.GrupoLogistica), c.ID, k, "X", ""); err == nil || !strings.Contains(err.Error(), "não é do grupo") {
			t.Errorf("logística alterou %s", k)
		}
	}
	if _, err := s.Alterar(ctx, mesa, c.ID, "contato_motorista", "Gestor (66) 99999-0000", ""); err != nil {
		t.Errorf("mesa no contato: %v", err)
	}
}

// Carga MI não leva container (30/11/2026): o campo não se aplica (para
// todos os grupos, inclusive o administrador); a carga que passa a MI perde
// o container na mesma gravação, com o número anterior no log; de volta a
// ME, o container volta a ser preenchido.
func TestContainerCargaMI(t *testing.T) {
	s, _ := preparar(t)
	ctx := context.Background()
	pcp, mesa, adm := quem("paula", wms.GrupoPCP), quem("marta", wms.GrupoMesa), quem("admin", wms.GrupoAdmin)
	c, err := s.CriarComLocais(ctx, pcp, map[string]string{"romaneio": "RM-1", "mercado": "ME", "tipo_carregamento": "Caixaria"}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if c, err = s.Alterar(ctx, mesa, c.ID, "container", "tstu1234567", ""); err != nil || c.V["container"] != "TSTU1234567" {
		t.Fatalf("container na ME: %v %v", err, c)
	}
	if c, err = s.Alterar(ctx, pcp, c.ID, "mercado", "MI", "ME"); err != nil {
		t.Fatal(err)
	}
	if c.V["container"] != "" {
		t.Errorf("a carga passou a MI e manteve o container %q", c.V["container"])
	}
	ls, _ := s.B.Log(ctx, banco.FiltroLog{CargaID: c.ID, Limite: 2})
	if len(ls) < 2 || ls[0].Campo != "Container" || ls[0].Anterior != "TSTU1234567" || !strings.Contains(ls[0].Detalhe, "não se aplica") || ls[1].Campo != "MI/ME" {
		t.Errorf("log da limpeza: %+v", ls)
	}
	for _, q := range []Quem{mesa, adm} {
		r, _ := s.Regras(ctx, q.Perfil)
		if d := r.Campo(c, "container"); d.Pode || !d.NaoAplica {
			t.Errorf("%s: container da carga MI %+v", q.Perfil.Grupo, d)
		}
		if _, err := s.Alterar(ctx, q, c.ID, "container", "TSTU7654321", ""); err == nil || !strings.Contains(err.Error(), "Não se aplica") {
			t.Errorf("%s gravou container na carga MI: %v", q.Perfil.Grupo, err)
		}
	}
	if c, err = s.Alterar(ctx, pcp, c.ID, "mercado", "ME", "MI"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Alterar(ctx, mesa, c.ID, "container", "TSTU7654321", ""); err != nil {
		t.Errorf("container de volta na ME: %v", err)
	}
}

package web

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aslam/internal/domain"
	"aslam/internal/rastreio"
	"aslam/internal/store"
)

// Km percorrido no Mapa de Entregas: só para quem tem o acesso "mapa_km";
// as AEs do painel (competência atual e anterior) vão para a consulta.
func TestMapaKm(t *testing.T) {
	ctx := context.Background()
	a := novoAmbiente(t, Config{})
	rb, err := rastreio.Abrir(filepath.Join(t.TempDir(), "rastreio.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer rb.Fechar()
	a.srv.UsarRastreio(rb)

	agora := domain.Now()
	cur := store.CompOf(agora)
	ini := agora.Add(-5 * time.Hour).Truncate(time.Minute)
	linhas := []*domain.Trip{
		{AutEmbarque: "37794393", Situacao: "EM VIAGEM", Documento: "101", EstadoDestinatario: "SP", PlacaVeiculo: "ABC-1D23", InicioViagem: &ini},
		{AutEmbarque: "37794394", Situacao: "EM VIAGEM", Documento: "201", EstadoDestinatario: "PR", PlacaVeiculo: "DEF4G56", PrevisaoInicio: &ini},
		{AutEmbarque: "37794395", Situacao: "ENTREGUE/COLETADO", Documento: "301", EstadoDestinatario: "SP", PlacaVeiculo: "GHI7J89"},
		{Situacao: "EM VIAGEM", Documento: "401", EstadoDestinatario: "SP"}, // sem AE: fora da consulta
	}
	if err := a.st.Write(ctx, store.Actor{Nome: "t"}, func(tx *store.Tx) error {
		if err := tx.EnsureComp(cur); err != nil {
			return err
		}
		for i, tr := range linhas {
			tr.Ano, tr.Mes, tr.Ordem, tr.CidadeOrigem = cur.Ano, cur.Mes, int64(i+1), "SINOP"
			if err := tx.InsertTrip(tr, "teste"); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	aes, err := rastreio.AEsDoPainel(a.st)(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(aes) != 3 || aes[0].Numero != "37794393" || aes[0].Placa != "ABC-1D23" || !aes[0].Inicio.Equal(ini) || aes[0].Entregue ||
		!aes[1].Inicio.Equal(ini) || !aes[2].Entregue {
		t.Fatalf("AEs do painel: %+v", aes)
	}

	id, err := rb.IniciarConsulta(ctx, agora)
	if err != nil {
		t.Fatal(err)
	}
	km := 1234.5
	if err := rb.Gravar(ctx, id, rastreio.Leitura{AE: "37794393", Placa: "ABC1D23", KmOpenTech: &km, KmCalculado: 1198.04, LidaEm: agora},
		rastreio.Viagem{AE: "37794393", Placa: "ABC1D23", KmCalculado: 1198.04}); err != nil {
		t.Fatal(err)
	}

	adm := a.usuario("adm", "senha-de-teste-1", store.PerfilAdmin)
	vis := a.usuario("vis", "senha-de-teste-1", store.PerfilVisualizacao)
	b := a.req(&adm, "GET", "/mapa?c="+cur.String(), "", nil).Body.String()
	if !strings.Contains(b, "OpenTech <b>1.234,5 km</b> · calculado <b>1.198,0 km</b>") || !strings.Contains(b, "ainda sem leitura da OpenTech") {
		t.Error("o administrador não vê o km percorrido nos cards do mapa")
	}
	if b := a.req(&vis, "GET", "/mapa?c="+cur.String(), "", nil).Body.String(); !strings.Contains(b, `id="mapa"`) || strings.Contains(b, "mpa-t-km") {
		t.Error("o km percorrido aparece para quem não tem o acesso")
	}
	// A grade de Administração → Usuários tem o acesso.
	if b := a.req(&adm, "GET", "/admin/usuarios", "", nil).Body.String(); !strings.Contains(b, `name="n_mapa_km"`) {
		t.Error("grade sem o acesso Km percorrido no trajeto")
	}
}

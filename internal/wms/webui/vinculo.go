package webui

import (
	"context"
	"strconv"
	"strings"

	"aslam/internal/domain"
	"aslam/internal/store"
	"aslam/internal/web"
	"aslam/internal/wms"
	"aslam/internal/wms/banco"
)

// ─────────────────────────────────────────────────────────────
//  HORÁRIOS DO WMS EM DADOS COMPLETOS: os carimbos que a tela do WMS
//  mostra aparecem em Administração → Dados completos, ligados às linhas
//  do painel pela AE. Ficam só no wms.db (nada é copiado); o administrador
//  do Aslam corrige ali, inclusive carga já concluída.
// ─────────────────────────────────────────────────────────────

// prefixoExterno: chave das colunas externas ("wms_h_chegada").
const prefixoExterno = "wms_"

// colunasDoPainel: nome e posição de cada carimbo em Dados completos, em
// ordem cronológica: os da unidade antes da NF-e; liberação e saída depois.
var colunasDoPainel = map[string]struct{ nome, apos string }{
	"h_chegada":          {"Chegada na Unidade", "dataPedido"},
	"h_peso_entrada":     {"Peso de Entrada", "dataPedido"},
	"h_peso_saida":       {"Peso de Saída", "dataPedido"},
	"h_faturamento":      {"Faturamento", "dataPedido"},
	"h_liberacao_viagem": {"Liberação para Viagem", "dataHoraNfe"},
	"h_saida":            {"Saída da Unidade", "dataHoraNfe"},
}

// ColunasExternas: os carimbos da tela do WMS (os escondidos, não:
// expensao-wms).
func (m *Modulo) ColunasExternas() []web.ColunaExterna {
	var out []web.ColunaExterna
	for _, cp := range wms.HorasNaTela() {
		c, ok := colunasDoPainel[cp.Chave]
		if !ok {
			continue
		}
		out = append(out, web.ColunaExterna{Key: prefixoExterno + cp.Chave, Header: c.nome, Apos: c.apos,
			Dica: "dd/mm/aaaa hh:mm", Tipo: "data", Origem: "WMS"})
	}
	return out
}

// cargaDaAE: a carga do WMS de uma AE. Havendo mais de uma, vale a última
// aberta (a AE é digitada na carga e pode ter sido repetida).
func cargaDaAE(porAE map[string][]*wms.Carga, ae string) *wms.Carga {
	cs := porAE[strings.ToUpper(strings.TrimSpace(ae))]
	if len(cs) == 0 {
		return nil
	}
	return cs[len(cs)-1]
}

// textoHora: o carimbo como Dados completos mostra as datas com hora.
func textoHora(c *wms.Carga, chave string) string {
	if t := c.Hora(chave); t != nil {
		return t.Format("02/01/2006 15:04:05")
	}
	return ""
}

// ValoresExternos: os carimbos da carga de cada AE.
func (m *Modulo) ValoresExternos(ctx context.Context, aes []string) (map[string]map[string]string, error) {
	porAE, err := m.svc.B.CargasPorAE(ctx, aes)
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]string{}
	for _, ae := range aes {
		k := domain.AeKey(ae)
		if _, feito := out[k]; feito {
			continue
		}
		c := cargaDaAE(porAE, ae)
		if c == nil {
			continue
		}
		vals := map[string]string{}
		for _, cp := range wms.HorasNaTela() {
			vals[prefixoExterno+cp.Chave] = textoHora(c, cp.Chave)
		}
		out[k] = vals
	}
	return out, nil
}

// GravarExternos: correção dos carimbos pelo administrador do Aslam, em
// Dados completos. Vale também para carga concluída (fora da tela do WMS).
// Grava no wms.db, com o log do WMS e a auditoria do Aslam.
func (m *Modulo) GravarExternos(ctx context.Context, u *store.User, clientID string, eds []web.EdicaoExterna, simular bool) (int, map[int]string, error) {
	erros := map[int]string{}
	if u == nil || !u.Pode("admin_dados", store.Edicao) {
		for i := range eds {
			erros[i] = "Corrigir os horários do WMS exige edição em Dados completos."
		}
		return 0, erros, nil
	}
	aes := make([]string, len(eds))
	for i, e := range eds {
		aes[i] = e.AE
	}
	porAE, err := m.svc.B.CargasPorAE(ctx, aes)
	if err != nil {
		return 0, nil, err
	}
	ativos, err := m.svc.B.Ativos(ctx)
	if err != nil {
		return 0, nil, err
	}
	type alteracao struct {
		antes, depois *wms.Carga
		linhas        []banco.LinhaLog
		ae            string
		audit         []store.AuditEntry
	}
	alts := map[int64]*alteracao{}
	var ordem []int64
	agora := domain.Now()
	for i, e := range eds {
		chave := strings.TrimPrefix(e.Key, prefixoExterno)
		cp, ok := wms.CampoPorChave(chave)
		if !ok || !cp.EhHora() || wms.HorasOcultas[chave] || !strings.HasPrefix(e.Key, prefixoExterno) {
			erros[i] = "Coluna do WMS desconhecida."
			continue
		}
		c := cargaDaAE(porAE, e.AE)
		if c == nil {
			erros[i] = "Nenhuma carga no WMS com a AE " + e.AE + "."
			continue
		}
		a := alts[c.ID]
		if a == nil {
			a = &alteracao{antes: c, depois: c.Clone(), ae: e.AE}
			alts[c.ID] = a
			ordem = append(ordem, c.ID)
		}
		if atual := textoHora(a.antes, chave); atual != strings.TrimSpace(e.Orig) {
			erros[i] = cp.Rotulo + " foi alterado no WMS por " + a.antes.AlteradoPor + " para \"" + atual + "\" depois que você abriu a tabela."
			continue
		}
		vc := wms.Contexto{Listas: ativos, Agora: agora}
		if t := a.antes.Hora("h_chegada"); t != nil {
			vc.DiaRef = t
		} else if d := a.antes.Data("data_carregamento"); d != nil {
			vc.DiaRef = d
		}
		novo, err := wms.Normalizar(cp, e.Valor, vc)
		if err != nil {
			erros[i] = err.Error()
			continue
		}
		if novo == a.depois.V[chave] {
			continue
		}
		anterior := wms.Exibir(cp, a.depois.V[chave])
		if novo == "" {
			delete(a.depois.V, chave)
		} else {
			a.depois.V[chave] = novo
		}
		a.linhas = append(a.linhas, banco.LinhaLog{CargaID: c.ID, Coluna: cp.Coluna, Campo: cp.Rotulo, Anterior: anterior,
			Novo: wms.Exibir(cp, novo), Resultado: banco.ResAutorizado, Detalhe: "correção do administrador em Dados completos"})
		a.audit = append(a.audit, store.AuditEntry{Acao: "editar_wms", Campo: "WMS · " + colunasDoPainel[chave].nome,
			Antes: a.antes.V[chave], Depois: novo, Detalhe: "carga " + strconv.FormatInt(c.ID, 10) + " do WMS · AE " + e.AE})
	}
	if len(erros) > 0 || simular {
		return 0, erros, nil
	}
	autor := banco.Autor{Login: u.Login, Nome: u.Nome, Grupo: wms.GrupoAdmin, ClientID: clientID}
	n := 0
	for _, id := range ordem {
		a := alts[id]
		if len(a.linhas) == 0 {
			continue
		}
		if err := m.svc.B.Escrever(ctx, autor, func(tx *banco.Tx) error {
			if err := tx.AtualizarCarga(a.antes, a.depois); err != nil {
				return err
			}
			for _, l := range a.linhas {
				if err := tx.Registrar(l); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			if wms.EhErroUsuario(err) {
				return n, map[int]string{0: err.Error()}, nil
			}
			return n, nil, err
		}
		n += len(a.linhas)
		ator := store.Actor{UserID: u.ID, Nome: u.Nome, ClientID: clientID}
		if err := m.aslam.Write(ctx, ator, func(tx *store.Tx) error {
			for _, e := range a.audit { // só auditoria: nenhum mês é tocado, o painel não recarrega
				if err := tx.Audit(e); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			m.host.Logf("WMS: auditoria da correção da carga %d: %v", id, err)
		}
	}
	return n, nil, nil
}

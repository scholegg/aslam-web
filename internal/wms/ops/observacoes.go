package ops

import (
	"context"
	"strings"

	"aslam/internal/wms"
	"aslam/internal/wms/banco"
)

// Comentar grava uma observação nova de uma filial da carga: a unidade
// inicial (com a permissão do campo Observações) ou um local complementar
// (com a de quem edita os locais, a do Romaneio). Nada é sobrescrito: cada
// observação fica com quem e quando, e vai também para o log. unidade
// vazia: a unidade inicial.
func (s *Servico) Comentar(ctx context.Context, q Quem, id int64, unidade, texto string) (*wms.Carga, error) {
	cp, _ := wms.CampoPorChave(wms.CampoObservacoes)
	var out *wms.Carga
	err := s.escrever(ctx, q, func(tx *banco.Tx) error {
		r, err := regrasTx(tx, q.Perfil)
		if err != nil {
			return err
		}
		c, err := tx.Carga(id)
		if err != nil {
			return err
		}
		unidade = strings.TrimSpace(unidade)
		if unidade == "" {
			unidade = c.V["unidade"]
		}
		campo := cp.Rotulo + " · " + unidade
		var d Decisao
		if strings.EqualFold(unidade, c.V["unidade"]) {
			unidade = c.V["unidade"]
			d = r.Campo(c, wms.CampoObservacoes)
		} else {
			ls, err := tx.Locais(id)
			if err != nil {
				return err
			}
			achou := false
			for _, l := range ls {
				if strings.EqualFold(l.Unidade, unidade) {
					unidade, achou = l.Unidade, true
				}
			}
			if !achou {
				return wms.Errof("%s não é local de carregamento da carga %d.", unidade, id)
			}
			d = r.PodeLocais(c)
		}
		if m := r.ObservacaoDeOutraUnidade(unidade); d.Pode && m != "" {
			d = Decisao{Motivo: m}
		}
		if !d.Pode {
			return &negado{msg: d.Motivo, linha: banco.LinhaLog{CargaID: id, Coluna: cp.Coluna, Campo: campo, Novo: strings.TrimSpace(texto), Detalhe: d.Motivo}}
		}
		vc, err := validacao(tx, s, c)
		if err != nil {
			return err
		}
		v, err := wms.Normalizar(cp, texto, vc)
		if err != nil {
			return err
		}
		if v == "" {
			return wms.Errof("Escreva a observação.")
		}
		if _, err := tx.IncluirObservacao(id, unidade, v); err != nil {
			return err
		}
		res := banco.ResAutorizado
		if d.ForaGrupo {
			res = banco.ResForaGrupo
		}
		out = c
		return tx.Registrar(banco.LinhaLog{CargaID: id, Coluna: cp.Coluna, Campo: campo, Anterior: "—", Novo: v, Resultado: res, Detalhe: "observação"})
	})
	return out, err
}

package ops

import (
	"context"
	"fmt"
	"strings"

	"aslam/internal/wms"
	"aslam/internal/wms/banco"
)

// Locais de carregamento complementares (24/11/2026): quem edita o
// Romaneio da carga inclui, altera e remove os locais (até wms.MaxLocais),
// cada um com unidade (do cadastro), romaneio e pedidos. Cada mudança vai
// para o log da carga.

// PodeLocais: a decisão de incluir ou alterar locais nesta carga (a do Romaneio).
func (r *Regras) PodeLocais(c *wms.Carga) Decisao { return r.Campo(c, "romaneio") }

// GravarLocal inclui (seq 0) ou altera (seq 2 ou 3) um local complementar.
// orig: o local como a tela mostrava (para a alteração; conflito se mudou).
// Devolve a carga e os locais como ficaram.
func (s *Servico) GravarLocal(ctx context.Context, q Quem, id int64, seq int, l, orig wms.Local) (*wms.Carga, []wms.Local, error) {
	var out *wms.Carga
	var ls []wms.Local
	err := s.escrever(ctx, q, func(tx *banco.Tx) error {
		c, atuais, d, err := s.lerLocais(tx, q, id)
		if err != nil {
			return err
		}
		campo := "Local de carregamento"
		if seq > 0 {
			campo = fmt.Sprintf("Local %d de carregamento", seq)
		}
		if !d.Pode {
			return &negado{msg: d.Motivo, linha: banco.LinhaLog{CargaID: id, Campo: campo, Novo: l.Unidade, Detalhe: d.Motivo}}
		}
		vc, err := validacao(tx, s, c)
		if err != nil {
			return err
		}
		novo, err := normalizarLocal(l, vc)
		if err != nil {
			return err
		}
		i := -1
		if seq > 0 {
			if i = indiceLocal(atuais, seq); i < 0 || !mesmoLocal(atuais[i], orig) {
				return conflitoLocal(c, seq)
			}
		} else if len(atuais) >= wms.MaxLocais {
			return wms.Errof("A carga %d já tem %d locais de carregamento além do inicial (%s).", id, wms.MaxLocais, c.V["unidade"])
		}
		// A unidade não se repete entre os locais (o inicial é a da carga).
		if strings.EqualFold(novo.Unidade, c.V["unidade"]) {
			return wms.Errof("%s já é o local inicial desta carga.", novo.Unidade)
		}
		for j, a := range atuais {
			if j != i && strings.EqualFold(a.Unidade, novo.Unidade) {
				return wms.Errof("A carga já carrega em %s (local %d).", novo.Unidade, a.Seq)
			}
		}
		anterior := "—"
		if i >= 0 {
			if mesmoLocal(atuais[i], novo) {
				out, ls = c, atuais
				return nil
			}
			anterior = atuais[i].Texto()
			novo.Seq = seq
			atuais[i] = novo
		} else {
			novo.Seq = len(atuais) + 2
			atuais = append(atuais, novo)
			campo = fmt.Sprintf("Local %d de carregamento", novo.Seq)
		}
		if err := tx.GravarLocais(c, atuais); err != nil {
			return err
		}
		out, ls = c, atuais
		return tx.Registrar(banco.LinhaLog{CargaID: id, Campo: campo, Anterior: anterior, Novo: novo.Texto(), Resultado: resultado(d)})
	})
	return out, ls, err
}

// RemoverLocal tira um local complementar (os seguintes sobem um número).
func (s *Servico) RemoverLocal(ctx context.Context, q Quem, id int64, seq int, orig wms.Local) (*wms.Carga, []wms.Local, error) {
	var out *wms.Carga
	var ls []wms.Local
	err := s.escrever(ctx, q, func(tx *banco.Tx) error {
		c, atuais, d, err := s.lerLocais(tx, q, id)
		if err != nil {
			return err
		}
		campo := fmt.Sprintf("Local %d de carregamento", seq)
		if !d.Pode {
			return &negado{msg: d.Motivo, linha: banco.LinhaLog{CargaID: id, Campo: campo, Novo: "remover", Detalhe: d.Motivo}}
		}
		i := indiceLocal(atuais, seq)
		if i < 0 || !mesmoLocal(atuais[i], orig) {
			return conflitoLocal(c, seq)
		}
		removido := atuais[i]
		atuais = append(atuais[:i:i], atuais[i+1:]...)
		for j := range atuais {
			atuais[j].Seq = j + 2
		}
		if err := tx.GravarLocais(c, atuais); err != nil {
			return err
		}
		out, ls = c, atuais
		return tx.Registrar(banco.LinhaLog{CargaID: id, Campo: campo, Anterior: removido.Texto(), Novo: "removido", Resultado: resultado(d)})
	})
	return out, ls, err
}

func (s *Servico) lerLocais(tx *banco.Tx, q Quem, id int64) (*wms.Carga, []wms.Local, Decisao, error) {
	r, err := regrasTx(tx, q.Perfil)
	if err != nil {
		return nil, nil, Decisao{}, err
	}
	c, err := tx.Carga(id)
	if err != nil {
		return nil, nil, Decisao{}, err
	}
	ls, err := tx.Locais(id)
	if err != nil {
		return nil, nil, Decisao{}, err
	}
	return c, ls, r.PodeLocais(c), nil
}

// normalizarLocal: a unidade pelo cadastro (obrigatória), o romaneio e os
// pedidos com as regras dos campos da carga.
func normalizarLocal(l wms.Local, vc wms.Contexto) (wms.Local, error) {
	cu, _ := wms.CampoPorChave("unidade")
	cr, _ := wms.CampoPorChave("romaneio")
	cpd, _ := wms.CampoPorChave(wms.CampoPedidos)
	var out wms.Local
	var err error
	if out.Unidade, err = wms.Normalizar(cu, l.Unidade, vc); err != nil {
		return out, err
	}
	if out.Unidade == "" {
		return out, wms.Errof("Escolha a unidade do local de carregamento.")
	}
	if out.Romaneio, err = wms.Normalizar(cr, l.Romaneio, vc); err != nil {
		return out, err
	}
	if out.Pedidos, err = wms.Normalizar(cpd, l.Pedidos, vc); err != nil {
		return out, err
	}
	for _, p := range []struct {
		chave string
		dest  *string
		bruto string
	}{{wms.CampoPesoPedido, &out.PesoPedido, l.PesoPedido}, {wms.CampoPesoMaximo, &out.PesoMaximo, l.PesoMaximo}} {
		cp, _ := wms.CampoPorChave(p.chave)
		if *p.dest, err = wms.Normalizar(cp, p.bruto, vc); err != nil {
			return out, err
		}
	}
	co, _ := wms.CampoPorChave(wms.CampoObservacoes)
	if out.Obs, err = wms.Normalizar(co, l.Obs, vc); err != nil {
		return out, err
	}
	return out, nil
}

// validarLocais: os locais da Nova carga, numerados (2, 3), com a unidade
// do cadastro, sem repetir a inicial nem entre si, até wms.MaxLocais.
func validarLocais(c *wms.Carga, ls []wms.Local, vc wms.Contexto) ([]wms.Local, error) {
	if len(ls) > wms.MaxLocais {
		return nil, wms.Errof("A carga tem no máximo %d locais de carregamento além do inicial.", wms.MaxLocais)
	}
	var out []wms.Local
	for i, l := range ls {
		n, err := normalizarLocal(l, vc)
		if err != nil {
			return nil, wms.Errof("Local %d de carregamento: %s", i+2, err.Error())
		}
		if strings.EqualFold(n.Unidade, c.V["unidade"]) {
			return nil, wms.Errof("Local %d de carregamento: %s já é o local inicial desta carga.", i+2, n.Unidade)
		}
		for _, a := range out {
			if strings.EqualFold(a.Unidade, n.Unidade) {
				return nil, wms.Errof("Local %d de carregamento: a carga já carrega em %s (local %d).", i+2, n.Unidade, a.Seq)
			}
		}
		n.Seq = i + 2
		out = append(out, n)
	}
	return out, nil
}

func indiceLocal(ls []wms.Local, seq int) int {
	for i, l := range ls {
		if l.Seq == seq {
			return i
		}
	}
	return -1
}

func mesmoLocal(a, b wms.Local) bool {
	return a.Unidade == b.Unidade && a.Romaneio == b.Romaneio && a.Pedidos == b.Pedidos && a.PesoPedido == b.PesoPedido && a.PesoMaximo == b.PesoMaximo
}

func conflitoLocal(c *wms.Carga, seq int) error {
	quem := c.AlteradoPor
	if quem == "" {
		quem = "outra pessoa"
	}
	return wms.Errof("O local %d desta carga foi alterado por %s às %s. Reabra a carga e confira.", seq, quem, c.AlteradoEm.Format("15:04"))
}

func resultado(d Decisao) string {
	if d.ForaGrupo {
		return banco.ResForaGrupo
	}
	return banco.ResAutorizado
}

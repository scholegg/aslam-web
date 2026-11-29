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

// PodeConfirmarLocal: a parte de um local complementar (os dados de
// carregamento daquela unidade) é preenchida e confirmada pelos usuários da
// própria unidade que editam o Romaneio, e pelo administrador.
func (r *Regras) PodeConfirmarLocal(c *wms.Carga, l wms.Local) Decisao {
	d := r.podeConfirmarCarga(c)
	if !d.Pode || r.Perfil.EhAdmin() || strings.EqualFold(r.Perfil.Unidade, l.Unidade) {
		return d
	}
	return Decisao{Motivo: "A parte de " + l.Unidade + " é preenchida e confirmada pelos usuários de " + l.Unidade + "."}
}

// UnidadeObservacoes: a unidade cujas observações o perfil vê e escreve
// (29/11/2026: cada unidade só as suas); vazia, todas: o administrador e
// quem não tem unidade no cadastro.
func (r *Regras) UnidadeObservacoes() string {
	if r.Perfil.EhAdmin() {
		return ""
	}
	return r.Perfil.Unidade
}

// ObservacaoDeOutraUnidade: a recusa de quem escreve na observação de uma
// unidade que não é a sua (vazia: pode).
func (r *Regras) ObservacaoDeOutraUnidade(unidade string) string {
	if u := r.UnidadeObservacoes(); u != "" && !strings.EqualFold(u, unidade) {
		return "Cada unidade escreve só as suas observações: as de " + unidade + " são escritas pelos usuários de " + unidade + "."
	}
	return ""
}

// podeConfirmarCarga: a opção Confirmação de carga da matriz (29/11/2026:
// só o PCP), fora da carga concluída, da manutenção e da edição retroativa.
func (r *Regras) podeConfirmarCarga(c *wms.Carga) Decisao {
	switch {
	case c != nil && c.Concluida():
		return Decisao{Motivo: "Carga concluída: só o administrador edita, em Administração → Dados completos."}
	case r.Perfil == nil || !r.Perfil.Ativo:
		return Decisao{Motivo: "Usuário inativo no WMS."}
	case r.Perfil.SoLeitura():
		return Decisao{Motivo: "O grupo Consulta é somente leitura."}
	case r.EmManutencao():
		return Decisao{Motivo: "Modo manutenção ativo: somente leitura até o administrador liberar."}
	case c != nil && !r.Perfil.EhAdmin() && r.Retroativa(c):
		return Decisao{Motivo: fmt.Sprintf("Carga com mais de %d dia(s): somente leitura (edição retroativa só pelo administrador).", r.Cfg.RetroativaDias)}
	case !r.Matriz.PodeConfirmarCarga(r.Perfil.Grupo):
		return Decisao{Motivo: "A confirmação de carga é do PCP (opção Confirmação de carga na matriz de permissões)."}
	}
	return Decisao{Pode: true}
}

// VePendentes: o card de locais pendentes de confirmação aparece só para
// quem tem a opção Confirmação de carga (o PCP).
func (r *Regras) VePendentes() bool {
	return r.Perfil != nil && r.Perfil.Ativo && r.Matriz.PodeConfirmarCarga(r.Perfil.Grupo)
}

// UnidadePendentes: a unidade cujas pendências o perfil acompanha (a dele;
// vazia, todas: o administrador e quem não tem unidade).
func (r *Regras) UnidadePendentes() string {
	if r.Perfil.EhAdmin() {
		return ""
	}
	return r.Perfil.Unidade
}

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
		} else if c.EhTransferencia() {
			return wms.Errof("A carga %d é uma transferência: sai só da unidade inicial (%s), sem locais de carregamento complementares.", id, c.V["unidade"])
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
			// A confirmação vale para a mesma unidade; trocada a unidade, a
			// nova unidade confirma a sua parte.
			if strings.EqualFold(atuais[i].Unidade, novo.Unidade) {
				novo.ConfirmadoEm, novo.ConfirmadoPor = atuais[i].ConfirmadoEm, atuais[i].ConfirmadoPor
			}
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

// ConfirmarLocal: a unidade de um local complementar preenche os dados de
// carregamento da sua parte (romaneio, pedidos, pesos e, se houver, a
// observação) e confirma. Só pendente; orig é o local como a janela viu.
func (s *Servico) ConfirmarLocal(ctx context.Context, q Quem, id int64, seq int, dados, orig wms.Local) (*wms.Carga, []wms.Local, error) {
	var out *wms.Carga
	var ls []wms.Local
	err := s.escrever(ctx, q, func(tx *banco.Tx) error {
		c, atuais, _, err := s.lerLocais(tx, q, id)
		if err != nil {
			return err
		}
		campo := fmt.Sprintf("Local %d de carregamento", seq)
		i := indiceLocal(atuais, seq)
		if i < 0 || !mesmoLocal(atuais[i], orig) {
			return conflitoLocal(c, seq)
		}
		l := atuais[i]
		if !l.Pendente() {
			return wms.Errof("A parte de %s já foi confirmada por %s em %s.", l.Unidade, l.ConfirmadoPor, l.ConfirmadoEm.Format("02/01 15:04"))
		}
		r, err := regrasTx(tx, q.Perfil)
		if err != nil {
			return err
		}
		d := r.PodeConfirmarLocal(c, l)
		if !d.Pode {
			return &negado{msg: d.Motivo, linha: banco.LinhaLog{CargaID: id, Campo: campo, Novo: "confirmar " + l.Unidade, Detalhe: d.Motivo}}
		}
		vc, err := validacao(tx, s, c)
		if err != nil {
			return err
		}
		dados.Unidade = l.Unidade
		novo, err := normalizarLocal(dados, vc)
		if err != nil {
			return err
		}
		novo.Seq, novo.ConfirmadoEm, novo.ConfirmadoPor = l.Seq, tx.Agora(), q.Perfil.Nome
		if novo.ConfirmadoPor == "" {
			novo.ConfirmadoPor = q.Perfil.Login
		}
		atuais[i] = novo
		if err := tx.GravarLocais(c, atuais); err != nil {
			return err
		}
		if novo.Obs != "" {
			if _, err := tx.IncluirObservacao(id, novo.Unidade, novo.Obs); err != nil {
				return err
			}
		}
		out, ls = c, atuais
		return tx.Registrar(banco.LinhaLog{CargaID: id, Campo: campo, Anterior: "pendente de confirmação",
			Novo: "confirmado · " + novo.Texto(), Resultado: resultado(d), Detalhe: "confirmação da unidade"})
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

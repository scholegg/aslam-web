// Package ops são as operações do WMS: apontar horário, alterar campo,
// abrir e excluir carga. Toda regra de permissão da planilha (macro de
// edição) é aplicada aqui, dentro da mesma transação que grava, e cada
// tentativa — autorizada ou negada — vai para o log.
package ops

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"aslam/internal/domain"
	"aslam/internal/wms"
	"aslam/internal/wms/banco"
)

// Servico junta o banco do WMS e as regras.
type Servico struct {
	B *banco.Banco
}

// Novo cria o serviço.
func Novo(b *banco.Banco) *Servico { return &Servico{B: b} }

// Quem faz a operação.
type Quem struct {
	Perfil   *wms.Perfil
	ClientID string
}

func (q Quem) autor() banco.Autor {
	return banco.Autor{Login: q.Perfil.Login, Nome: q.Perfil.Nome, Grupo: q.Perfil.Grupo, ClientID: q.ClientID}
}

// Regras: o que um perfil pode fazer, com a configuração e a matriz de
// um instante.
type Regras struct {
	Cfg    *banco.Config
	Matriz wms.Matriz
	Perfil *wms.Perfil
	Agora  time.Time
}

// Regras lê configuração e matriz atuais (para montar a tela).
func (s *Servico) Regras(ctx context.Context, p *wms.Perfil) (*Regras, error) {
	cfg, err := s.B.Config(ctx)
	if err != nil {
		return nil, err
	}
	m, err := s.B.Matriz(ctx)
	if err != nil {
		return nil, err
	}
	return &Regras{Cfg: cfg, Matriz: m, Perfil: p, Agora: domain.Now()}, nil
}

func regrasTx(tx *banco.Tx, p *wms.Perfil) (*Regras, error) {
	m, err := tx.Config()
	if err != nil {
		return nil, err
	}
	mat, err := tx.Matriz()
	if err != nil {
		return nil, err
	}
	return &Regras{Cfg: banco.ParseConfig(m), Matriz: mat, Perfil: p, Agora: tx.Agora()}, nil
}

// EmManutencao: o modo manutenção vale para este perfil (todos, menos o
// administrador, ficam somente leitura).
func (r *Regras) EmManutencao() bool {
	return r.Cfg.Manutencao.Vigente(r.Agora) && !r.Perfil.EhAdmin()
}

// Retroativa: carga mais antiga que o limite de edição retroativa.
func (r *Regras) Retroativa(c *wms.Carga) bool {
	d := c.Data("data_carregamento")
	if d == nil || r.Cfg.RetroativaDias < 0 {
		return false
	}
	hoje := time.Date(r.Agora.Year(), r.Agora.Month(), r.Agora.Day(), 0, 0, 0, 0, domain.Loc)
	return d.Before(hoje.AddDate(0, 0, -r.Cfg.RetroativaDias))
}

// Decisao sobre um campo de uma carga.
type Decisao struct {
	Pode      bool
	ForaGrupo bool   // liberado só porque o bloqueio fora do grupo está desligado
	Motivo    string // por que não pode (dica na tela e log)
	Carimbo   bool   // horário vazio: o botão é "apontar agora"
	Correcao  bool   // horário preenchido e o perfil é ADMIN: pode corrigir
	NaoAplica bool   // o campo não se aplica a esta carga (container da carga MI)
}

// Campo decide se o perfil pode preencher o campo nesta carga.
func (r *Regras) Campo(c *wms.Carga, chave string) Decisao {
	cp, ok := wms.CampoPorChave(chave)
	switch {
	case !ok || !cp.Editavel():
		return Decisao{Motivo: "Campo calculado: não é digitado."}
	case chave == "container" && c.ContainerNaoSeAplica():
		return Decisao{NaoAplica: true, Motivo: "Não se aplica: carga MI (mercado interno) não leva container."}
	case c != nil && c.Concluida():
		return Decisao{Motivo: "Carga concluída (Saída e CTe de todas as notas): só o administrador edita, em Administração → Dados completos."}
	case r.Perfil == nil || !r.Perfil.Ativo:
		return Decisao{Motivo: "Usuário inativo no WMS."}
	case r.Perfil.SoLeitura():
		return Decisao{Motivo: "O grupo Consulta é somente leitura."}
	case r.EmManutencao():
		return Decisao{Motivo: "Modo manutenção ativo: somente leitura até o administrador liberar."}
	// A Saída fica fora da regra: uma carga com mais dias no pátio que o
	// limite tem a Saída registrada por quem é habilitado nesse campo.
	case c != nil && !r.Perfil.EhAdmin() && chave != "h_saida" && r.Retroativa(c):
		return Decisao{Motivo: fmt.Sprintf("Carga com mais de %d dia(s): somente leitura (edição retroativa só pelo administrador).", r.Cfg.RetroativaDias)}
	}
	d := Decisao{Pode: true}
	if !r.Matriz.Pode(r.Perfil.Grupo, wms.PermissaoDe(chave)) {
		if r.Cfg.BloquearForaGrupo {
			return Decisao{Motivo: fmt.Sprintf("O campo %s (coluna %s) não é do grupo %s.", cp.Rotulo, cp.Coluna, r.Perfil.Grupo)}
		}
		d.ForaGrupo = true
	}
	if cp.EhHora() {
		vazio := c == nil || c.Vazio(chave)
		switch {
		case vazio:
			d.Carimbo = true
		case r.Perfil.EhAdmin():
			d.Correcao = true
		default:
			return Decisao{Motivo: fmt.Sprintf("%s já carimbado: só o administrador corrige.", cp.Rotulo)}
		}
	}
	return d
}

// PodeCriar: abrir carga nova.
func (r *Regras) PodeCriar() Decisao {
	switch {
	case r.Perfil == nil || !r.Perfil.Ativo || r.Perfil.SoLeitura():
		return Decisao{Motivo: "Seu grupo não abre cargas."}
	case r.EmManutencao():
		return Decisao{Motivo: "Modo manutenção ativo: somente leitura."}
	case !r.Matriz.PodeCriar(r.Perfil.Grupo):
		return Decisao{Motivo: "Só o PCP abre carga nova."}
	}
	return Decisao{Pode: true}
}

// PodeExcluir: só o administrador.
func (r *Regras) PodeExcluir() bool { return r.Perfil.EhAdmin() && r.Perfil.Ativo }

// ─────────────────────────────────────────────────────────────
//  OPERAÇÕES
// ─────────────────────────────────────────────────────────────

// negado: recusa de permissão. A transação é desfeita e a tentativa vai
// para o log numa transação própria.
type negado struct {
	msg   string
	linha banco.LinhaLog
}

func (n *negado) Error() string { return n.msg }

func (s *Servico) escrever(ctx context.Context, q Quem, fn func(tx *banco.Tx) error) error {
	err := s.B.Escrever(ctx, q.autor(), fn)
	var ng *negado
	if errors.As(err, &ng) {
		if e := s.B.RegistrarNegado(ctx, q.autor(), ng.linha); e != nil {
			return e
		}
		return &wms.Erro{Msg: ng.msg}
	}
	return err
}

func validacao(tx *banco.Tx, s *Servico, c *wms.Carga) (wms.Contexto, error) {
	ativos, err := s.B.Ativos(tx.Context())
	if err != nil {
		return wms.Contexto{}, err
	}
	vc := wms.Contexto{Listas: ativos, Agora: tx.Agora()}
	if c != nil {
		if t := c.Hora("h_chegada"); t != nil {
			vc.DiaRef = t
		} else if d := c.Data("data_carregamento"); d != nil {
			vc.DiaRef = d
		}
	}
	return vc, nil
}

// coerenciaHoras: nenhum carimbo antes da chegada.
func coerenciaHoras(c *wms.Carga) error {
	ch := c.Hora("h_chegada")
	if ch == nil {
		return nil
	}
	for _, cp := range wms.Horas() {
		if cp.Chave == "h_chegada" {
			continue
		}
		if t := c.Hora(cp.Chave); t != nil && t.Before(*ch) {
			return wms.Errof("%s (%s) ficaria antes da chegada (%s). Confira os horários.",
				cp.Rotulo, t.Format("02/01 15:04"), ch.Format("02/01 15:04"))
		}
	}
	return nil
}

// Alterar grava um campo. orig é o valor que a tela mostrava: se mudou
// nesse meio-tempo, a gravação é recusada (dois usuários no mesmo campo).
func (s *Servico) Alterar(ctx context.Context, q Quem, id int64, chave, bruto, orig string) (*wms.Carga, error) {
	cp, ok := wms.CampoPorChave(chave)
	if !ok || !cp.Editavel() {
		return nil, wms.Errof("Campo inválido.")
	}
	if chave == wms.CampoObservacoes {
		return nil, wms.Errof("As observações não se alteram: escreva uma nova (cada uma fica gravada com quem e quando).")
	}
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
		d := r.Campo(c, chave)
		if !d.Pode {
			return &negado{msg: d.Motivo, linha: banco.LinhaLog{CargaID: id, Coluna: cp.Coluna, Campo: cp.Rotulo,
				Anterior: wms.Exibir(cp, c.V[chave]), Novo: strings.TrimSpace(bruto), Detalhe: d.Motivo}}
		}
		if cp.EhHora() && !q.Perfil.EhAdmin() {
			// Planilha: horários são gravados pelos botões de apontamento,
			// não digitados. Só o administrador corrige à mão.
			return wms.Errof("%s é gravado pelo botão Apontar (hora do servidor), não digitado.", cp.Rotulo)
		}
		if c.V[chave] != orig {
			quem := c.AlteradoPor
			if quem == "" {
				quem = "outra pessoa"
			}
			return wms.Errof("%s desta carga foi alterado por %s às %s (agora: %s). Confira e tente de novo.",
				cp.Rotulo, quem, c.AlteradoEm.Format("15:04"), domain.OrDash(wms.Exibir(cp, c.V[chave])))
		}
		vc, err := validacao(tx, s, c)
		if err != nil {
			return err
		}
		novo, err := wms.Normalizar(cp, bruto, vc)
		if err != nil {
			return err
		}
		if novo == c.V[chave] {
			out = c
			return nil
		}
		if cp.EhHora() && novo == "" && !q.Perfil.EhAdmin() {
			return &negado{msg: "Só o administrador apaga um horário carimbado.", linha: banco.LinhaLog{CargaID: id, Coluna: cp.Coluna, Campo: cp.Rotulo}}
		}
		depois := c.Clone()
		depois.V[chave] = novo
		if cp.EhHora() {
			if err := coerenciaHoras(depois); err != nil {
				return err
			}
		}
		limpo := limparContainer(depois)
		if err := tx.AtualizarCarga(c, depois); err != nil {
			return err
		}
		res := banco.ResAutorizado
		if d.ForaGrupo {
			res = banco.ResForaGrupo
		}
		detalhe := ""
		if d.Correcao {
			detalhe = "correção de horário já carimbado"
		}
		out = depois
		if err := tx.Registrar(banco.LinhaLog{CargaID: id, Coluna: cp.Coluna, Campo: cp.Rotulo,
			Anterior: wms.Exibir(cp, c.V[chave]), Novo: wms.Exibir(cp, novo), Resultado: res, Detalhe: detalhe}); err != nil {
			return err
		}
		if limpo != nil {
			return tx.Registrar(*limpo)
		}
		return nil
	})
	return out, err
}

// limparContainer: a carga que passa a MI perde o container (não se
// aplica), na mesma gravação; a linha do log guarda o número anterior.
func limparContainer(depois *wms.Carga) *banco.LinhaLog {
	if !depois.ContainerNaoSeAplica() || depois.Vazio("container") {
		return nil
	}
	cp, _ := wms.CampoPorChave("container")
	ant := depois.V["container"]
	depois.V["container"] = ""
	return &banco.LinhaLog{CargaID: depois.ID, Coluna: cp.Coluna, Campo: cp.Rotulo, Anterior: wms.Exibir(cp, ant), Novo: "",
		Resultado: banco.ResAutorizado, Detalhe: "não se aplica: a carga passou a MI"}
}

// Mudanca: um campo de uma janela com vários campos (a janela Transporte).
// Orig é o valor que a tela mostrava, como no Alterar.
type Mudanca struct {
	Chave, Bruto, Orig string
}

// AlterarVarios grava vários campos da carga juntos, com as regras do
// Alterar campo a campo (permissão do grupo, conflito com outra pessoa,
// validação), numa transação só: se um campo é recusado, nenhum é gravado.
// Horários ficam de fora (são apontados). Devolve a carga e os rótulos dos
// campos que mudaram (vazio: nada mudou).
func (s *Servico) AlterarVarios(ctx context.Context, q Quem, id int64, ms []Mudanca) (*wms.Carga, []string, error) {
	var out *wms.Carga
	var mudaram []string
	err := s.escrever(ctx, q, func(tx *banco.Tx) error {
		mudaram = nil
		r, err := regrasTx(tx, q.Perfil)
		if err != nil {
			return err
		}
		c, err := tx.Carga(id)
		if err != nil {
			return err
		}
		vc, err := validacao(tx, s, c)
		if err != nil {
			return err
		}
		depois := c.Clone()
		var logs []banco.LinhaLog
		for _, m := range ms {
			cp, ok := wms.CampoPorChave(m.Chave)
			if !ok || !cp.Editavel() || cp.EhHora() {
				return wms.Errof("Campo inválido.")
			}
			d := r.Campo(c, m.Chave)
			if !d.Pode {
				return &negado{msg: cp.Rotulo + ": " + d.Motivo, linha: banco.LinhaLog{CargaID: id, Coluna: cp.Coluna, Campo: cp.Rotulo,
					Anterior: wms.Exibir(cp, c.V[m.Chave]), Novo: strings.TrimSpace(m.Bruto), Detalhe: d.Motivo}}
			}
			if c.V[m.Chave] != m.Orig {
				quem := c.AlteradoPor
				if quem == "" {
					quem = "outra pessoa"
				}
				return wms.Errof("%s desta carga foi alterado por %s às %s (agora: %s). Confira e tente de novo.",
					cp.Rotulo, quem, c.AlteradoEm.Format("15:04"), domain.OrDash(wms.Exibir(cp, c.V[m.Chave])))
			}
			novo, err := wms.Normalizar(cp, m.Bruto, vc)
			if err != nil {
				return err
			}
			if novo == c.V[m.Chave] {
				continue
			}
			depois.V[m.Chave] = novo
			res := banco.ResAutorizado
			if d.ForaGrupo {
				res = banco.ResForaGrupo
			}
			logs = append(logs, banco.LinhaLog{CargaID: id, Coluna: cp.Coluna, Campo: cp.Rotulo,
				Anterior: wms.Exibir(cp, c.V[m.Chave]), Novo: wms.Exibir(cp, novo), Resultado: res})
			mudaram = append(mudaram, cp.Rotulo)
		}
		if len(logs) == 0 {
			out = c
			return nil
		}
		if limpo := limparContainer(depois); limpo != nil {
			logs = append(logs, *limpo)
			mudaram = append(mudaram, limpo.Campo)
		}
		if err := tx.AtualizarCarga(c, depois); err != nil {
			return err
		}
		for _, l := range logs {
			if err := tx.Registrar(l); err != nil {
				return err
			}
		}
		out = depois
		return nil
	})
	return out, mudaram, err
}

// Apontar carimba o horário atual num campo de hora vazio (os botões de
// apontamento da planilha: hora, usuário e log).
func (s *Servico) Apontar(ctx context.Context, q Quem, id int64, chave string) (*wms.Carga, error) {
	cp, ok := wms.CampoPorChave(chave)
	if !ok || !cp.EhHora() {
		return nil, wms.Errof("Só campos de horário são apontados.")
	}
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
		if !c.Vazio(chave) {
			return wms.Errof("%s já foi apontado por %s às %s.", cp.Rotulo, c.AlteradoPor, wms.Exibir(cp, c.V[chave]))
		}
		d := r.Campo(c, chave)
		if !d.Pode {
			return &negado{msg: d.Motivo, linha: banco.LinhaLog{CargaID: id, Coluna: cp.Coluna, Campo: cp.Rotulo, Detalhe: "apontamento: " + d.Motivo}}
		}
		depois := c.Clone()
		depois.V[chave] = tx.Agora().Format(wms.LayoutHora)
		if err := coerenciaHoras(depois); err != nil {
			return err
		}
		if err := tx.AtualizarCarga(c, depois); err != nil {
			return err
		}
		res := banco.ResAutorizado
		if d.ForaGrupo {
			res = banco.ResForaGrupo
		}
		out = depois
		return tx.Registrar(banco.LinhaLog{CargaID: id, Coluna: cp.Coluna, Campo: cp.Rotulo,
			Anterior: "(vazio)", Novo: wms.Exibir(cp, depois.V[chave]), Resultado: res, Detalhe: "apontamento"})
	})
	return out, err
}

// Criar abre uma carga nova. Só os campos liberados ao grupo são aceitos;
// Unidade e Data Carregamento vêm preenchidas por padrão.
func (s *Servico) Criar(ctx context.Context, q Quem, valores map[string]string) (*wms.Carga, error) {
	return s.CriarComLocais(ctx, q, valores, nil, "")
}

// camposDoRecebimento: o que o Recebimento de uma transferência copia da
// carga de origem na abertura (o transporte, os horários, a AE e as
// observações são dele mesmo).
var camposDoRecebimento = []string{"data_carregamento", "data_entrega", "romaneio", wms.CampoPedidos, "cliente", "mercado",
	wms.CampoPesoPedido, wms.CampoPesoMaximo, wms.CampoTipoCarregamento, wms.CampoDestino}

// CriarComLocais abre a carga com os locais de carregamento complementares
// (a Nova carga, desde 26/11/2026), tudo na mesma transação: um local
// recusado e nada é gravado.
//
// destino (29/11/2026): com a carga marcada como transferência, a unidade de
// destino, onde nasce o Recebimento (tipo R) com os dados da carga e os
// seus próprios horários e campos.
func (s *Servico) CriarComLocais(ctx context.Context, q Quem, valores map[string]string, locais []wms.Local, destino string) (*wms.Carga, error) {
	var out *wms.Carga
	err := s.escrever(ctx, q, func(tx *banco.Tx) error {
		r, err := regrasTx(tx, q.Perfil)
		if err != nil {
			return err
		}
		if d := r.PodeCriar(); !d.Pode {
			return &negado{msg: d.Motivo, linha: banco.LinhaLog{Campo: "Nova carga", Detalhe: d.Motivo}}
		}
		c := wms.NovaCarga()
		vc, err := validacao(tx, s, nil)
		if err != nil {
			return err
		}
		for _, cp := range wms.Gravaveis() {
			bruto := strings.TrimSpace(valores[cp.Chave])
			if bruto == "" || cp.EhHora() {
				continue // horários só por apontamento, depois de criada
			}
			if d := r.Campo(nil, cp.Chave); !d.Pode {
				return &negado{msg: d.Motivo, linha: banco.LinhaLog{Coluna: cp.Coluna, Campo: cp.Rotulo, Novo: bruto, Detalhe: "nova carga: " + d.Motivo}}
			}
			v, err := wms.Normalizar(cp, bruto, vc)
			if err != nil {
				return err
			}
			c.V[cp.Chave] = v
		}
		if c.Vazio("unidade") {
			c.V["unidade"] = q.Perfil.Unidade
			if c.Vazio("unidade") {
				c.V["unidade"] = r.Cfg.UnidadePadrao
			}
		}
		if c.Vazio("data_carregamento") {
			c.V["data_carregamento"] = tx.Agora().Format(wms.LayoutData)
		}
		if c.Vazio("unidade") {
			return wms.Errof("Informe a unidade.")
		}
		if destino = strings.TrimSpace(destino); destino != "" {
			cu, _ := wms.CampoPorChave("unidade")
			if c.UnidadeDestino, err = wms.Normalizar(cu, destino, vc); err != nil {
				return wms.Errof("Transferência: %s", err.Error())
			}
			if strings.EqualFold(c.UnidadeDestino, c.V["unidade"]) {
				return wms.Errof("Transferência: a unidade de destino é a própria unidade da carga (%s).", c.V["unidade"])
			}
			// A transferência sai de um só local (29/11/2026): sem locais
			// de carregamento complementares.
			if len(locais) > 0 {
				return wms.Errof("Transferência: a carga sai só da unidade inicial; tire os locais de carregamento complementares.")
			}
		}
		// Cada unidade escreve só as suas observações (a do Embarque é da
		// unidade inicial; a de cada local, da unidade dele).
		if !c.Vazio(wms.CampoObservacoes) {
			if m := r.ObservacaoDeOutraUnidade(c.V["unidade"]); m != "" {
				return wms.Errof("Observações do Embarque: %s", m)
			}
		}
		for _, l := range locais {
			if strings.TrimSpace(l.Obs) == "" {
				continue
			}
			if m := r.ObservacaoDeOutraUnidade(strings.TrimSpace(l.Unidade)); m != "" {
				return wms.Errof("%s", m)
			}
		}
		var ls []wms.Local
		if len(locais) > 0 {
			if d := r.Campo(nil, "romaneio"); !d.Pode {
				return &negado{msg: d.Motivo, linha: banco.LinhaLog{Campo: "Locais de carregamento", Detalhe: "nova carga: " + d.Motivo}}
			}
			if ls, err = validarLocais(c, locais, vc); err != nil {
				return err
			}
		}
		id, err := tx.InserirCarga(c)
		if err != nil {
			return err
		}
		out = c
		if err := tx.Registrar(banco.LinhaLog{CargaID: id, Campo: "Carga", Novo: resumo(c), Resultado: banco.ResCriada}); err != nil {
			return err
		}
		if c.UnidadeDestino != "" {
			if err := criarRecebimento(tx, c); err != nil {
				return err
			}
		}
		if len(ls) == 0 {
			return nil
		}
		if err := tx.GravarLocais(c, ls); err != nil {
			return err
		}
		for _, l := range ls {
			if err := tx.Registrar(banco.LinhaLog{CargaID: id, Campo: fmt.Sprintf("Local %d de carregamento", l.Seq), Anterior: "—",
				Novo: l.Texto(), Resultado: banco.ResAutorizado}); err != nil {
				return err
			}
			if l.Obs == "" {
				continue
			}
			if _, err := tx.IncluirObservacao(id, l.Unidade, l.Obs); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

// criarRecebimento: o Recebimento da transferência na unidade de destino,
// com os dados da carga de origem (camposDoRecebimento).
func criarRecebimento(tx *banco.Tx, c *wms.Carga) error {
	rc := wms.NovaCarga()
	rc.Tipo, rc.CargaOrigem, rc.UnidadeOrigem = wms.TipoRecebimento, c.ID, c.V["unidade"]
	rc.V["unidade"] = c.UnidadeDestino
	for _, k := range camposDoRecebimento {
		if v := c.V[k]; v != "" {
			rc.V[k] = v
		}
	}
	rid, err := tx.InserirCarga(rc)
	if err != nil {
		return err
	}
	if err := tx.Registrar(banco.LinhaLog{CargaID: rid, Campo: "Recebimento", Novo: fmt.Sprintf("transferência da carga %d de %s", c.ID, c.V["unidade"]),
		Resultado: banco.ResCriada}); err != nil {
		return err
	}
	return tx.Registrar(banco.LinhaLog{CargaID: c.ID, Campo: "Transferência", Anterior: "—",
		Novo: fmt.Sprintf("para %s · recebimento carga %d", c.UnidadeDestino, rid), Resultado: banco.ResAutorizado})
}

// Excluir apaga a carga (só administrador); o log dela continua.
func (s *Servico) Excluir(ctx context.Context, q Quem, id int64, motivo string) error {
	return s.escrever(ctx, q, func(tx *banco.Tx) error {
		r, err := regrasTx(tx, q.Perfil)
		if err != nil {
			return err
		}
		c, err := tx.Carga(id)
		if err != nil {
			return err
		}
		if !r.PodeExcluir() {
			return &negado{msg: "Só o administrador exclui cargas.", linha: banco.LinhaLog{CargaID: id, Campo: "Carga", Anterior: resumo(c), Detalhe: "exclusão"}}
		}
		if err := tx.ExcluirCarga(id); err != nil {
			return err
		}
		return tx.Registrar(banco.LinhaLog{CargaID: id, Campo: "Carga", Anterior: resumo(c), Novo: "(excluída)", Resultado: banco.ResExcluida, Detalhe: strings.TrimSpace(motivo)})
	})
}

// resumo: identificação curta da carga para o log.
func resumo(c *wms.Carga) string {
	var p []string
	for _, k := range []string{"unidade", "data_carregamento", "romaneio", "placa_cavalo", "transportador"} {
		if v := c.V[k]; v != "" {
			cp, _ := wms.CampoPorChave(k)
			p = append(p, wms.Exibir(cp, v))
		}
	}
	return strings.Join(p, " · ")
}

// Autor: a forma do autor que o banco grava no log.
func (q Quem) Autor() banco.Autor { return q.autor() }

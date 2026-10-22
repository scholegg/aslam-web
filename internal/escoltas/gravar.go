package escoltas

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"aslam/internal/domain"
)

// escoltaTx lê a escolta dentro da gravação.
func (tx *Tx) escolta(id int64) (*Escolta, error) {
	es, err := ler(tx.ctx, tx, "WHERE id = ?", id)
	if err != nil {
		return nil, err
	}
	if len(es) == 0 {
		return nil, ErrNaoEncontrada
	}
	return es[0], nil
}

// conflito: a tela mostrava um valor que já mudou (outra pessoa gravou antes).
func conflito(e *Escolta, rotulo, agora string) error {
	quem := e.AtualizadoPor
	if quem == "" {
		quem = "outro usuário"
	}
	if agora == "" {
		agora = "vazio"
	}
	return erro("%s foi alterado por %s (agora: %s). A linha foi atualizada; confira e grave de novo.", rotulo, quem, agora)
}

func (tx *Tx) atualizar(e *Escolta, sets string, args ...any) error {
	args = append(args, fmtHora(tx.agora), tx.autor.Nome, e.ID)
	_, err := tx.ExecContext(tx.ctx, "UPDATE escoltas SET "+sets+", versao = versao + 1, atualizado_em = ?, atualizado_por = ? WHERE id = ?", args...)
	return err
}

// mudarSituacao troca a situação (com histórico); Finalizada sem data de
// finalização ganha a data de hoje.
func (tx *Tx) mudarSituacao(e *Escolta, nova Situacao) error {
	if e.Situacao == nova {
		return nil
	}
	if err := tx.atualizar(e, "situacao = ?", string(nova)); err != nil {
		return err
	}
	if err := tx.Historico(e, "situacao", e.Situacao.Nome(), nova.Nome()); err != nil {
		return err
	}
	if nova == Finalizada && e.DataFinalizacao == nil {
		hoje := tx.agora.Format("2006-01-02")
		if err := tx.atualizar(e, "data_finalizacao = ?", hoje); err != nil {
			return err
		}
		if err := tx.Historico(e, "data_finalizacao", "", tx.agora.Format("02/01/2006")); err != nil {
			return err
		}
	}
	e.Situacao = nova
	return nil
}

// GravarCampo altera um campo da escolta. orig é o valor que a tela
// mostrava: se outra pessoa mudou antes, nada é gravado. A reservada que
// ganha motorista, placas ou cliente passa a Em trânsito.
func (b *Banco) GravarCampo(ctx context.Context, autor Autor, id int64, chave, valor, orig string) (*Escolta, error) {
	c, ok := CampoPorChave(chave)
	if !ok {
		return nil, erro("Campo inválido.")
	}
	novo, err := ValorDoCampo(c, valor)
	if err != nil {
		return nil, err
	}
	err = b.Escrever(ctx, autor, func(tx *Tx) error {
		e, err := tx.escolta(id)
		if err != nil {
			return err
		}
		antes := e.Texto(chave)
		if limpar(antes) != limpar(orig) {
			return conflito(e, c.Rotulo, antes)
		}
		if err := tx.atualizar(e, c.Coluna+" = ?", novo); err != nil {
			return err
		}
		depois, err := tx.escolta(id)
		if err != nil {
			return err
		}
		if err := tx.Historico(e, chave, antes, depois.Texto(chave)); err != nil {
			return err
		}
		if depois.Situacao == Reservada && (depois.Motorista != "" || depois.Placas != "" || depois.Cliente != "") {
			return tx.mudarSituacao(depois, EmTransito)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return b.Escolta(ctx, id)
}

// MudarSituacao: o seletor de situação da linha (orig é a situação que a
// tela mostrava).
func (b *Banco) MudarSituacao(ctx context.Context, autor Autor, id int64, nova Situacao, orig string) (*Escolta, error) {
	if !nova.Valida() {
		return nil, erro("Situação inválida.")
	}
	err := b.Escrever(ctx, autor, func(tx *Tx) error {
		e, err := tx.escolta(id)
		if err != nil {
			return err
		}
		if string(e.Situacao) != orig {
			return conflito(e, "A situação", e.Situacao.Nome())
		}
		return tx.mudarSituacao(e, nova)
	})
	if err != nil {
		return nil, err
	}
	return b.Escolta(ctx, id)
}

// MarcarEntregue marca (ou desmarca) um documento da viagem como entregue.
// documentos são os da viagem no painel: com todos entregues a escolta
// fica Finalizada; uma entrega marcada com a escolta em trânsito ou no
// estacionamento a põe No cliente; desmarcar uma finalizada a volta para
// No cliente.
func (b *Banco) MarcarEntregue(ctx context.Context, autor Autor, id int64, documento string, entregue bool, documentos []string) (*Escolta, error) {
	documento = strings.TrimSpace(documento)
	da := false
	for _, d := range documentos {
		if d == documento {
			da = true
		}
	}
	if documento == "" || !da {
		return nil, erro("O documento %s não é da viagem desta escolta. Atualize a tela.", documento)
	}
	err := b.Escrever(ctx, autor, func(tx *Tx) error {
		e, err := tx.escolta(id)
		if err != nil {
			return err
		}
		if entregue {
			_, err = tx.ExecContext(ctx, `INSERT INTO documentos_entregues (escolta_id, documento, entregue_em, entregue_por) VALUES (?, ?, ?, ?)
				ON CONFLICT (escolta_id, documento) DO NOTHING`, id, documento, fmtHora(tx.agora), autor.Nome)
		} else {
			_, err = tx.ExecContext(ctx, "DELETE FROM documentos_entregues WHERE escolta_id = ? AND documento = ?", id, documento)
		}
		if err != nil {
			return err
		}
		antes, depois := "pendente", "entregue"
		if !entregue {
			antes, depois = depois, antes
		}
		if err := tx.Historico(e, "documento "+documento, antes, depois); err != nil {
			return err
		}
		// Entregas feitas: os documentos da viagem que estão marcados.
		feitas := int64(0)
		rows, err := tx.QueryContext(ctx, "SELECT documento FROM documentos_entregues WHERE escolta_id = ?", id)
		if err != nil {
			return err
		}
		marcados := map[string]bool{}
		for rows.Next() {
			var d string
			if err := rows.Scan(&d); err != nil {
				rows.Close()
				return err
			}
			marcados[d] = true
		}
		rows.Close()
		for _, d := range documentos {
			if marcados[d] {
				feitas++
			}
		}
		if err := tx.atualizar(e, "entregas_feitas = ?", feitas); err != nil {
			return err
		}
		switch {
		case feitas == int64(len(documentos)):
			return tx.mudarSituacao(e, Finalizada)
		case entregue && (e.Situacao == EmTransito || e.Situacao == Estacionamento || e.Situacao == Reservada):
			return tx.mudarSituacao(e, NoCliente)
		case !entregue && e.Situacao == Finalizada:
			return tx.mudarSituacao(e, NoCliente)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return b.Escolta(ctx, id)
}

// Reservar guarda n números SLC seguidos (a partir do maior já usado) na
// competência informada, como escoltas Reservadas.
func (b *Banco) Reservar(ctx context.Context, autor Autor, ano, mes, n int) ([]int64, error) {
	if n < 1 || n > 50 {
		return nil, erro("Reserve de 1 a 50 números por vez.")
	}
	if mes < 1 || mes > 12 || ano < 2000 || ano > 2100 {
		return nil, erro("Competência inválida.")
	}
	var slcs []int64
	err := b.Escrever(ctx, autor, func(tx *Tx) error {
		var max sql.NullInt64
		if err := tx.QueryRowContext(ctx, "SELECT MAX(slc) FROM escoltas").Scan(&max); err != nil {
			return err
		}
		for i := 1; i <= n; i++ {
			slc := max.Int64 + int64(i)
			res, err := tx.ExecContext(ctx, `INSERT INTO escoltas (ano, mes, slc, situacao, criado_em, atualizado_em, atualizado_por)
				VALUES (?, ?, ?, 'reservada', ?, ?, ?)`, ano, mes, slc, fmtHora(tx.agora), fmtHora(tx.agora), autor.Nome)
			if err != nil {
				return err
			}
			id, _ := res.LastInsertId()
			s := slc
			if err := tx.Historico(&Escolta{ID: id, SLC: &s}, "reservar", "", "SLC "+domain.FormatNumberBR(float64(slc), 0)); err != nil {
				return err
			}
			slcs = append(slcs, slc)
		}
		return nil
	})
	return slcs, err
}

// inserir grava uma escolta nova (importação).
func (tx *Tx) inserir(e *Escolta) error {
	var valor any
	if e.Valor != nil {
		valor = *e.Valor
	}
	ptr := func(n *int64) any {
		if n == nil {
			return nil
		}
		return *n
	}
	_, err := tx.ExecContext(tx.ctx, `INSERT INTO escoltas (ano, mes, slc, situacao, viagem, data_solicitacao, motorista, placas, cliente,
		ponto_encontro, unidade, data_agendamento, hora, qtd_entregas, entregas_feitas, valor, data_finalizacao, qtd_acl, observacao,
		criado_em, atualizado_em, atualizado_por) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.Ano, e.Mes, ptr(e.SLC), string(e.Situacao), e.Viagem, dataDB(e.DataSolicitacao), e.Motorista, e.Placas,
		e.Cliente, e.PontoEncontro, e.Unidade, dataDB(e.DataAgendamento), e.Hora, ptr(e.QtdEntregas),
		ptr(e.EntregasFeitas), valor, dataDB(e.DataFinalizacao), ptr(e.QtdACL), e.Observacao,
		fmtHora(tx.agora), fmtHora(tx.agora), tx.autor.Nome)
	return err
}

func dataDB(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.Format("2006-01-02")
}

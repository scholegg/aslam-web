package averbacao

import (
	"context"
	"database/sql"
	"strings"
)

// conflito: a tela mostrava um valor que já mudou (outra pessoa gravou antes).
func conflito(rotulo, quem, agora string) error {
	if quem == "" {
		quem = "outro usuário"
	}
	if agora == "" {
		agora = "vazio"
	}
	return erro("%s foi alterado por %s (agora: %s). A linha foi atualizada; confira e grave de novo.", rotulo, quem, agora)
}

// diaValido: a unidade existe e a data é aaaa-mm-dd.
func diaValido(unidade, data string) error {
	if _, ok := UnidadePorKey(unidade); !ok {
		return erro("Unidade inválida.")
	}
	if t, ok := lerData(data); !ok || t.Format("2006-01-02") != data {
		return erro("Data inválida.")
	}
	return nil
}

// GravarDia lança o averbado (ou o casco) da unidade no dia. orig é o
// valor que a tela mostrava: se outra pessoa mudou antes, nada é gravado.
func (b *Banco) GravarDia(ctx context.Context, autor Autor, unidade, data, campo, valor, orig string) error {
	if err := diaValido(unidade, data); err != nil {
		return err
	}
	rotulo := map[string]string{"averbado": "Averbado", "casco": "Casco"}[campo]
	if rotulo == "" {
		return erro("Campo inválido.")
	}
	novo, err := lerDinheiro(rotulo, valor)
	if err != nil {
		return err
	}
	return b.Escrever(ctx, autor, func(tx *Tx) error {
		var atual sql.NullFloat64
		var por string
		err := tx.QueryRowContext(ctx, "SELECT "+campo+", atualizado_por FROM dias WHERE unidade = ? AND data = ?", unidade, data).Scan(&atual, &por)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		var antes *float64
		if atual.Valid {
			v := atual.Float64
			antes = &v
		}
		if limpar(FmtValor(antes)) != limpar(orig) {
			return conflito(rotulo, por, FmtValor(antes))
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO dias (unidade, data, `+campo+`, atualizado_em, atualizado_por) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (unidade, data) DO UPDATE SET `+campo+` = excluded.`+campo+`, versao = versao + 1,
			atualizado_em = excluded.atualizado_em, atualizado_por = excluded.atualizado_por`,
			unidade, data, ptr(novo), fmtHora(tx.agora), autor.Nome); err != nil {
			return err
		}
		return tx.Historico(unidade, data, campo, FmtValor(antes), FmtValor(novo))
	})
}

// valorOcorrencia: o texto digitado convertido para o banco (nil = vazio).
func valorOcorrencia(campo, s string) (any, error) {
	s = limpar(s)
	switch campo {
	case "mercado":
		s = strings.ToUpper(s)
		if s != "" && s != "MI" && s != "ME" {
			return nil, erro("Mercado: MI (interno), ME (externo) ou vazio.")
		}
		return s, nil
	case "notas":
		if len([]rune(s)) > 200 {
			return nil, erro("Nota(s) fiscal(is): no máximo 200 caracteres.")
		}
		return s, nil
	case "motivo":
		if len([]rune(s)) > 300 {
			return nil, erro("Motivo: no máximo 300 caracteres.")
		}
		return s, nil
	case "valor":
		v, err := lerDinheiro("Valor NF", s)
		if err != nil || v == nil {
			return nil, err
		}
		return *v, nil
	case "data_averbacao":
		if s == "" {
			return nil, nil
		}
		t, ok := lerData(s)
		if !ok {
			return nil, erro("Data de averbação: digite a data como dd/mm/aaaa.")
		}
		return t.Format("2006-01-02"), nil
	}
	return nil, erro("Campo inválido.")
}

// IncluirOcorrencia registra uma ocorrência (nota, valor, motivo) no dia
// da unidade. Precisa de pelo menos a nota, o valor ou o motivo.
func (b *Banco) IncluirOcorrencia(ctx context.Context, autor Autor, unidade, data string, campos map[string]string) (int64, error) {
	if err := diaValido(unidade, data); err != nil {
		return 0, err
	}
	vals := map[string]any{}
	for _, c := range CamposOcorrencia {
		v, err := valorOcorrencia(c.Chave, campos[c.Chave])
		if err != nil {
			return 0, err
		}
		vals[c.Chave] = v
	}
	if vals["notas"] == "" && vals["motivo"] == "" && vals["valor"] == nil {
		return 0, erro("Informe a nota, o valor ou o motivo da ocorrência.")
	}
	var id int64
	err := b.Escrever(ctx, autor, func(tx *Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO ocorrencias (unidade, data, mercado, notas, valor, motivo, data_averbacao, criado_em, atualizado_em, atualizado_por)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, unidade, data, vals["mercado"], vals["notas"], vals["valor"], vals["motivo"], vals["data_averbacao"],
			fmtHora(tx.agora), fmtHora(tx.agora), autor.Nome)
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		o := &Ocorrencia{Notas: campos["notas"], Motivo: campos["motivo"]}
		return tx.Historico(unidade, data, "ocorrência incluída", "", strings.TrimSpace(o.Notas+" "+o.Motivo))
	})
	return id, err
}

// GravarOcorrencia altera um campo da ocorrência (orig: o que a tela mostrava).
func (b *Banco) GravarOcorrencia(ctx context.Context, autor Autor, id int64, campo, valor, orig string) (*Ocorrencia, error) {
	rotulo := ""
	for _, c := range CamposOcorrencia {
		if c.Chave == campo {
			rotulo = c.Rotulo
		}
	}
	if rotulo == "" {
		return nil, erro("Campo inválido.")
	}
	novo, err := valorOcorrencia(campo, valor)
	if err != nil {
		return nil, err
	}
	var o *Ocorrencia
	err = b.Escrever(ctx, autor, func(tx *Tx) error {
		ocs, err := lerOcorrencias(ctx, tx, "WHERE id = ?", id)
		if err != nil {
			return err
		}
		if len(ocs) == 0 {
			return ErrNaoEncontrada
		}
		o = ocs[0]
		antes := o.Texto(campo)
		if limpar(antes) != limpar(orig) {
			return conflito(rotulo, o.AtualizadoPor, antes)
		}
		if _, err := tx.ExecContext(ctx, "UPDATE ocorrencias SET "+campo+" = ?, versao = versao + 1, atualizado_em = ?, atualizado_por = ? WHERE id = ?",
			novo, fmtHora(tx.agora), autor.Nome, id); err != nil {
			return err
		}
		depois, err := lerOcorrencias(ctx, tx, "WHERE id = ?", id)
		if err != nil {
			return err
		}
		o = depois[0]
		return tx.Historico(o.Unidade, o.Data, "ocorrência "+campo, antes, o.Texto(campo))
	})
	if err != nil {
		return nil, err
	}
	return o, nil
}

// ExcluirOcorrencia apaga a ocorrência; devolve a unidade e o dia dela.
func (b *Banco) ExcluirOcorrencia(ctx context.Context, autor Autor, id int64) (*Ocorrencia, error) {
	var o *Ocorrencia
	err := b.Escrever(ctx, autor, func(tx *Tx) error {
		ocs, err := lerOcorrencias(ctx, tx, "WHERE id = ?", id)
		if err != nil {
			return err
		}
		if len(ocs) == 0 {
			return ErrNaoEncontrada
		}
		o = ocs[0]
		if _, err := tx.ExecContext(ctx, "DELETE FROM ocorrencias WHERE id = ?", id); err != nil {
			return err
		}
		return tx.Historico(o.Unidade, o.Data, "ocorrência excluída", strings.TrimSpace(o.Notas+" "+o.Motivo+" "+FmtValor(o.Valor)), "")
	})
	return o, err
}

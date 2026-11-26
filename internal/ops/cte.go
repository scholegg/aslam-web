package ops

import (
	"context"
	"fmt"
	"strings"

	"aslam/internal/danfe"
	"aslam/internal/store"
)

// ─────────────────────────────────────────────────────────────
//  CTe DO FRETE (WMS): os DACTEs em PDF importados na coluna Número CTe da
//  carga gravam o número do CT-e em cada nota do Faturamento dela que o
//  CT-e cita (pela chave de acesso da NF-e). A linha do painel que cita a
//  nota recebe o mesmo número no CTe do frete (Dados Fiscais); a nota que
//  ainda não está no painel o recebe quando aparece (aplicarEspera).
// ─────────────────────────────────────────────────────────────

// CTeGravado: um CT-e importado e as notas da carga que ele cobre.
type CTeGravado struct {
	Numero, Arquivo string
	Notas           []string
}

// ResultadoCTe: a importação dos DACTEs de uma carga.
type ResultadoCTe struct {
	Gravados []CTeGravado
	// SemNota: CT-e que não cita nenhuma nota do Faturamento da carga
	// ("CTe 123 (arquivo.pdf)"): conferido e não gravado.
	SemNota []string
	// Trocados: notas que já tinham outro CTe ("88607: 123 → 456").
	Trocados []string
	Mudou    []string // notas que receberam CTe (novo ou trocado)
	Notas    int      // notas do Faturamento da carga
	ComCTe   int      // delas, com CTe depois da importação
	Faltam   []string // notas ainda sem CTe
	// ArquivosIlegiveis e SemCTe: PDFs que o leitor não abriu, ou sem chave
	// de CT-e (quem lê preenche).
	ArquivosIlegiveis []string
	SemCTe            []string
}

// Completa: todas as notas da carga têm CTe.
func (r *ResultadoCTe) Completa() bool { return r.Notas > 0 && r.ComCTe == r.Notas }

// citaNota: o CT-e cita a nota do Faturamento (a chave dela, ou o número
// emitido pela mesma unidade; na remessa, também a venda que ela entrega).
// Nota de emitente que não é unidade não vale pelo número.
func citaNota(d store.DescargaNF, notas []danfe.NotaCitada) bool {
	for _, n := range notas {
		if d.Chave != "" && n.Chave == d.Chave {
			return true
		}
		uni := n.Unidade()
		if uni == "" || (d.Unidade != "" && uni != d.Unidade) {
			continue
		}
		if n.Numero == d.Numero || (d.NumeroVenda != "" && n.Numero == d.NumeroVenda) {
			return true
		}
	}
	return false
}

// ImportarCTesFrete grava o CTe do frete nas notas do Faturamento da carga
// que cada CT-e cita. O CT-e que não cita nenhuma nota da carga não é
// gravado (aviso). Sem notas no Faturamento, nada é gravado.
func ImportarCTesFrete(ctx context.Context, s *store.Store, actor store.Actor, ctes []*danfe.Dacte, cargaID int64) (*ResultadoCTe, error) {
	if len(ctes) == 0 {
		return nil, Userf("Nenhum CT-e foi lido nos PDFs.")
	}
	res := &ResultadoCTe{}
	err := s.Write(ctx, actor, func(tx *store.Tx) error {
		ds, err := tx.DescargasDaCargaTx(cargaID)
		if err != nil {
			return err
		}
		if len(ds) == 0 {
			return Userf("A carga %d não tem notas fiscais: registre o Faturamento (as DANFEs) antes de importar o CTe.", cargaID)
		}
		var mudadas []store.DescargaNF
		for _, c := range ctes {
			g := CTeGravado{Numero: c.Numero, Arquivo: c.Arquivo}
			for i := range ds {
				d := &ds[i]
				if !citaNota(*d, c.Notas) {
					continue
				}
				g.Notas = append(g.Notas, d.Numero)
				if d.CteFrete == c.Numero && d.CteChave == c.Chave {
					continue
				}
				if d.CteFrete != "" && d.CteFrete != c.Numero {
					res.Trocados = append(res.Trocados, d.Numero+": "+d.CteFrete+" → "+c.Numero)
				}
				if err := tx.GravarCTeDaDescarga(d.ID, c.Numero, c.Chave); err != nil {
					return err
				}
				d.CteFrete, d.CteChave = c.Numero, c.Chave
				res.Mudou = append(res.Mudou, d.Numero)
				mudadas = append(mudadas, *d)
			}
			if len(g.Notas) == 0 {
				res.SemNota = append(res.SemNota, fmt.Sprintf("CTe %s (%s)", c.Numero, c.Arquivo))
				continue
			}
			res.Gravados = append(res.Gravados, g)
		}
		for _, d := range ds {
			res.Notas++
			if d.CteFrete != "" {
				res.ComCTe++
			} else {
				res.Faltam = append(res.Faltam, d.Numero)
			}
		}
		if len(mudadas) == 0 {
			return nil
		}
		if _, err := cteNoPainel(tx, mudadas); err != nil {
			return err
		}
		var partes []string
		for _, g := range res.Gravados {
			partes = append(partes, "CTe "+g.Numero+": NF "+strings.Join(g.Notas, ", "))
		}
		return tx.Audit(store.AuditEntry{Acao: "cte_wms", Detalhe: fmt.Sprintf("CTe do frete do WMS (carga %d): %s", cargaID, strings.Join(partes, "; "))})
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// cteNoPainel: o CTe das notas do Faturamento vai para o CTe do frete da
// nota na linha do painel que a cita (da mesma unidade de origem). A nota
// que cai em mais de uma linha fica de fora (não há como saber qual).
// Devolve quantas notas do painel mudaram.
func cteNoPainel(tx *store.Tx, ds []store.DescargaNF) (int, error) {
	var nums []string
	for _, d := range ds {
		if d.CteFrete != "" {
			nums = append(nums, d.Numero)
		}
	}
	if len(nums) == 0 {
		return 0, nil
	}
	doPainel, err := tx.NotasDoPainelPorNumero(nums)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, d := range ds {
		if d.CteFrete == "" {
			continue
		}
		var achadas []store.NotaDaLinha
		for _, l := range doPainel {
			if l.Numero == d.Numero && (d.Unidade == "" || strings.TrimSpace(l.CidadeOrigem) == "" || mesmaCidade(l.CidadeOrigem, d.Unidade)) {
				achadas = append(achadas, l)
			}
		}
		if len(achadas) != 1 {
			continue
		}
		antes, err := tx.NotaForUpdate(achadas[0].ID)
		if err != nil {
			return n, err
		}
		if antes.CteFrete == d.CteFrete {
			continue
		}
		depois := antes
		depois.CteFrete = d.CteFrete
		if err := tx.AlterarNota(antes, depois, "cte_wms"); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

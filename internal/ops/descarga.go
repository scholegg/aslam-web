package ops

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"aslam/internal/danfe"
	"aslam/internal/domain"
	"aslam/internal/store"
)

// ─────────────────────────────────────────────────────────────
//  DESCARGA DO FATURAMENTO (WMS): as DANFEs importadas no relógio do
//  Faturamento gravam autorização, peso e pedido no painel (como o
//  Importar DANFE) e calculam a descarga de cada nota: o peso bruto em
//  toneladas × o R$/t do cliente (Administração → Clientes), em centavos.
//  O Valor Descarga de cada linha do painel é a soma das notas dela. A
//  nota que ainda não está no painel espera até 7 dias e é gravada quando
//  aparece; a de cliente sem R$/t fica sem valor até o cadastro.
// ─────────────────────────────────────────────────────────────

// acaoDescargaFaturamento: a auditoria do Valor Descarga gravado pelo
// Faturamento do WMS (e pelo cadastro do R$/t do cliente depois).
const acaoDescargaFaturamento = "descarga_faturamento"

// TonDosClientes: o R$/t de descarga de cada CNPJ do cadastro de clientes
// (sem o CNPJ ou sem valor: fora do mapa ou nil).
type TonDosClientes func(ctx context.Context, cnpjs []string) (map[string]*float64, error)

// NotaFaturamento: uma nota na tabela CALCULO DESCARGA.
type NotaFaturamento struct {
	Numero   string
	Peso     *float64 // peso bruto, kg
	Ton      *float64 // R$/t do cliente
	Valor    *float64 // R$
	CNPJ     string
	Fora     string // a descarga não se aplica: o motivo
	SemTon   bool   // cliente sem R$/t (à espera do cadastro)
	Zero     bool   // o R$/t do cliente é 0: sem valor de descarga
	NoPainel bool   // autorização, peso e pedido gravados no painel
}

// ComDescarga: a nota tem valor de descarga (R$/t maior que 0); só essas
// entram na tabela.
func (n NotaFaturamento) ComDescarga() bool { return n.Valor != nil && !n.Zero }

// Faturamento: o resultado da importação no Faturamento.
type Faturamento struct {
	Notas        []NotaFaturamento
	TotalPeso    float64 // das notas com descarga (as linhas da tabela)
	TotalValor   float64
	SemTon       []string // CNPJs de clientes sem R$/t (à espera do cadastro)
	Zerados      []string // CNPJs de clientes com R$/t 0
	ForaDoPainel []string // NFs que ainda não estão no painel
	VendasAOrdem []string // NFs de venda à ordem (CFOP 6118...), não registradas
	// ArquivosIlegiveis: PDFs que o leitor não abriu (quem lê preenche).
	ArquivosIlegiveis int
}

// MsgSemValor: o cliente tem R$/t 0 (o administrador cadastrou zero).
const MsgSemValor = "Sem Valor de Descarga!"

// Esperando: há cliente sem R$/t; o resultado espera o cadastro.
func (f *Faturamento) Esperando() bool { return len(f.SemTon) > 0 }

// somar põe a nota na tabela e nos totais.
func (f *Faturamento) somar(d store.DescargaNF, noPainel bool) {
	nf := NotaFaturamento{Numero: d.Numero, Peso: d.Peso, Ton: d.DescargaTon, Valor: d.Descarga, CNPJ: d.CNPJ, Fora: d.Fora, NoPainel: noPainel}
	nf.SemTon = d.CNPJ != "" && d.Descarga == nil && d.Peso != nil
	nf.Zero = d.DescargaTon != nil && *d.DescargaTon == 0
	if nf.SemTon && !contains(f.SemTon, d.CNPJ) {
		f.SemTon = append(f.SemTon, d.CNPJ)
	}
	if nf.Zero && !contains(f.Zerados, d.CNPJ) {
		f.Zerados = append(f.Zerados, d.CNPJ)
	}
	// O total soma o peso das notas com descarga (as linhas da tabela):
	// exportação, transferência, cliente com R$/t 0 ou ainda sem R$/t não;
	// a venda com remessa também não (o peso vai na remessa).
	if d.Peso != nil && nf.ComDescarga() {
		f.TotalPeso = math.Round((f.TotalPeso+*d.Peso)*1000) / 1000
	}
	if d.Descarga != nil {
		f.TotalValor = domain.Round2(f.TotalValor + *d.Descarga)
	}
	if !noPainel {
		f.ForaDoPainel = append(f.ForaDoPainel, d.Numero)
	}
	f.Notas = append(f.Notas, nf)
}

// FaturamentoDaCarga: o resultado do Faturamento de uma carga do WMS, como
// está agora no banco (a nota de cliente sem R$/t recebe o valor quando o
// administrador o cadastra). nil quando a carga não tem nota.
func FaturamentoDaCarga(ctx context.Context, s *store.Store, cargaID int64) (*Faturamento, error) {
	ds, err := s.DescargasDaCarga(ctx, cargaID)
	if err != nil || len(ds) == 0 {
		return nil, err
	}
	f := &Faturamento{}
	for _, d := range ds {
		f.somar(d, d.NoPainel)
	}
	return f, nil
}

// valorDescarga: o peso bruto (kg) em toneladas × R$/t, em centavos.
func valorDescarga(peso, ton float64) float64 { return domain.Round2(peso / 1000 * ton) }

// descargaDaNota: a nota lida, pronta para o banco (cliente, peso e, com o
// R$/t do cliente, o valor).
func descargaDaNota(n *danfe.Record, ton map[string]*float64, carga string, cargaID int64) (*store.DescargaNF, error) {
	dados, err := json.Marshal(n)
	if err != nil {
		return nil, err
	}
	d := &store.DescargaNF{Chave: n.Chave, Numero: n.NumeroNf, Unidade: n.Unidade, Dados: string(dados), Carga: carga, CargaID: cargaID}
	if n.IsRemessa() {
		d.NumeroVenda = n.RefVenda
	}
	if n.PesoBruto != nil {
		p := math.Round(*n.PesoBruto*1000) / 1000
		d.Peso = &p
	}
	cnpj, fora := n.Cliente()
	d.CNPJ, d.Fora = cnpj, fora.Motivo()
	if t := ton[cnpj]; cnpj != "" && t != nil && d.Peso != nil {
		v := valorDescarga(*d.Peso, *t)
		d.DescargaTon, d.Descarga = domain.FloatPtr(*t), &v
	}
	return d, nil
}

// ImportarFaturamento grava as notas lidas no Faturamento de uma carga do
// WMS (cargaID, com a AE em carga):
// a descarga de cada uma e, nas linhas do painel que já as citam,
// autorização, peso, pedido e o Valor Descarga (a soma das notas da linha).
// As que ainda não estão no painel ficam à espera. Na mesma passada, as
// notas de antes que esperavam o painel são tentadas de novo. A venda à
// ordem não é registrada (semVendaAOrdem), e o resultado da carga passa a
// ser só o desta importação.
func ImportarFaturamento(ctx context.Context, s *store.Store, actor store.Actor, notas []*danfe.Record, ton map[string]*float64, carga string, cargaID int64) (*Faturamento, error) {
	if len(notas) == 0 {
		return nil, Userf("Nenhuma nota fiscal foi lida nos PDFs.")
	}
	notas, vendas := semVendaAOrdem(notas)
	if len(notas) == 0 {
		return nil, Userf("NF %s: venda à ordem (CFOP 6118), que não entra no Faturamento. Importe a nota de remessa (CFOP 6923) da carga.",
			strings.Join(vendas, ", "))
	}
	f := &Faturamento{VendasAOrdem: vendas}
	err := s.Write(ctx, actor, func(tx *store.Tx) error {
		// Faturamento refeito na carga: as notas da importação de antes
		// saem do resultado dela (a descarga já gravada no painel fica).
		if err := tx.SoltarDescargasDaCarga(cargaID); err != nil {
			return err
		}
		vistas := map[string]bool{}
		var ds []*store.DescargaNF
		for _, n := range notas {
			// O mesmo PDF duas vezes no lote: a nota entra uma vez.
			if k := n.NumeroNf + "|" + n.Unidade + "|" + n.Chave; vistas[k] {
				continue
			} else {
				vistas[k] = true
			}
			d, err := descargaDaNota(n, ton, carga, cargaID)
			if err != nil {
				return err
			}
			if err := tx.GravarDescargaNF(d); err != nil {
				return err
			}
			ds = append(ds, d)
		}
		noPainel, err := aplicarEspera(tx)
		if err != nil {
			return err
		}
		for _, d := range ds {
			f.somar(*d, noPainel[d.ID])
		}
		detalhe := fmt.Sprintf("Faturamento do WMS (AE %s): %d nota(s), %d no painel, %d à espera do painel; descarga calculada R$ %s",
			carga, len(f.Notas), len(f.Notas)-len(f.ForaDoPainel), len(f.ForaDoPainel), domain.FormatNumberBR(f.TotalValor, 2))
		if len(vendas) > 0 {
			detalhe += "; venda à ordem não registrada: NF " + strings.Join(vendas, ", ")
		}
		return tx.Audit(store.AuditEntry{Acao: "faturamento_wms", Detalhe: detalhe})
	})
	if err != nil {
		return nil, err
	}
	return f, nil
}

// cnpjsDasNotas: os CNPJs dos clientes da descarga das notas, sem repetir.
func cnpjsDasNotas(notas []*danfe.Record) []string {
	var out []string
	vistos := map[string]bool{}
	for _, n := range notas {
		if c, _ := n.Cliente(); c != "" && !vistos[c] {
			vistos[c] = true
			out = append(out, c)
		}
	}
	return out
}

// descargaDoImportarDanfe: a regra do Faturamento do WMS no Importar DANFE
// da tela principal (depois de aplicarNoPainel). Cada nota que ficou numa
// linha do painel (não está sem linha nem ambígua) tem a descarga
// calculada, peso bruto em toneladas × R$/t do cliente, e gravada no banco
// da descarga; o Valor Descarga das linhas dela passa a ser a soma das
// notas. A venda à ordem não é registrada (a descarga vai na remessa), a
// nota sem linha não entra, e a de cliente sem R$/t recebe o valor quando
// o administrador o cadastra (PreencherDescarga). Nenhuma tabela CALCULO
// DESCARGA: o resultado só vai para a auditoria.
func descargaDoImportarDanfe(tx *store.Tx, res *DanfeResult, ton map[string]*float64) error {
	fora := map[string]bool{}
	for _, n := range res.DocumentosSemLinha {
		fora[n] = true
	}
	for _, a := range res.NotasAmbiguas {
		fora[a.NumeroNf] = true
	}
	notas, _ := semVendaAOrdem(res.Notas)
	vistas := map[string]bool{}
	var nums []string
	for _, n := range notas {
		k := n.NumeroNf + "|" + n.Unidade + "|" + n.Chave
		if fora[n.NumeroNf] || vistas[k] {
			continue
		}
		vistas[k] = true
		d, err := descargaDaNota(n, ton, "", 0)
		if err != nil {
			return err
		}
		if err := tx.GravarDescargaDanfe(d); err != nil {
			return err
		}
		res.DescargaNotas++
		if d.Descarga != nil {
			res.DescargaValor = domain.Round2(res.DescargaValor + *d.Descarga)
		} else if d.CNPJ != "" && d.Peso != nil && !contains(res.DescargaSemTon, d.CNPJ) {
			res.DescargaSemTon = append(res.DescargaSemTon, d.CNPJ)
		}
		nums = append(nums, d.Numero)
	}
	return recalcularLinhas(tx, nums, "importar_danfe")
}

// semVendaAOrdem tira do lote as vendas à ordem (5118/5119/6118/6119): não
// entram no Faturamento, porque a descarga e o peso são os da nota de
// remessa (5923/6923), que vai para quem recebe. A remessa do par guarda o
// nº da venda: a linha do painel pode citar só a venda.
func semVendaAOrdem(notas []*danfe.Record) ([]*danfe.Record, []string) {
	for venda, remessa := range parearVendaRemessa(notas) {
		if remessa.RefVenda == "" {
			remessa.RefVenda = venda.NumeroNf
		}
	}
	var resto []*danfe.Record
	var vendas []string
	for _, n := range notas {
		if !n.IsVendaAOrdem() {
			resto = append(resto, n)
		} else if !contains(vendas, n.NumeroNf) {
			vendas = append(vendas, n.NumeroNf)
		}
	}
	return resto, vendas
}

// aplicarEspera grava no painel as notas do Faturamento que ainda o
// esperavam e acerta o Valor Descarga das linhas delas. Devolve as que
// ficaram no painel (por id).
func aplicarEspera(tx *store.Tx) (map[int64]bool, error) {
	espera, err := tx.DescargasForaDoPainel()
	if err != nil || len(espera) == 0 {
		return map[int64]bool{}, err
	}
	recs := make([]*danfe.Record, 0, len(espera))
	porRec := map[*danfe.Record]store.DescargaNF{}
	var vendas []*danfe.Record
	for _, d := range espera {
		var n danfe.Record
		if err := json.Unmarshal([]byte(d.Dados), &n); err != nil {
			continue // dado ilegível: espera até expirar
		}
		recs = append(recs, &n)
		porRec[&n] = d
		// A venda à ordem não é registrada; a linha que cita só ela recebe
		// a remessa (peso e pedido da remessa, como no Importar DANFE).
		if n.IsRemessa() && d.NumeroVenda != "" {
			cfop := "6118"
			if n.Cfop == "5923" {
				cfop = "5118"
			}
			vendas = append(vendas, &danfe.Record{Arquivo: n.Arquivo, NumeroNf: d.NumeroVenda, Unidade: n.Unidade, Protocolo: n.Protocolo,
				Cfop: cfop, RefRemessa: n.NumeroNf, Placas: n.Placas})
		}
	}
	res := novoResultado(0)
	if _, err := aplicarNoPainel(tx, append(recs[:len(recs):len(recs)], vendas...), res); err != nil {
		return nil, err
	}
	fora := map[string]bool{}
	for _, n := range res.DocumentosSemLinha {
		fora[n] = true
	}
	for _, a := range res.NotasAmbiguas {
		fora[a.NumeroNf] = true
	}
	noPainel := map[int64]bool{}
	var marcar []int64
	var nums []string
	for _, n := range recs {
		d := porRec[n]
		if fora[n.NumeroNf] {
			continue
		}
		noPainel[d.ID] = true
		marcar = append(marcar, d.ID)
		nums = append(nums, d.Numero)
	}
	if err := tx.MarcarNoPainel(marcar); err != nil {
		return nil, err
	}
	// O CTe do frete já importado no WMS (DACTE) vai junto para o painel.
	var comCTe []store.DescargaNF
	for _, n := range recs {
		if d := porRec[n]; noPainel[d.ID] && d.CteFrete != "" {
			comCTe = append(comCTe, d)
		}
	}
	if _, err := cteNoPainel(tx, comCTe); err != nil {
		return nil, err
	}
	return noPainel, recalcularLinhas(tx, nums, acaoDescargaFaturamento)
}

// citam: as linhas que citam o número no Documento, da mesma unidade (a
// cidade de origem da linha é a unidade emitente da nota).
func citam(linhas []*domain.Trip, numero, unidade string) []*domain.Trip {
	var out []*domain.Trip
	for _, t := range linhas {
		if !contains(domain.NotasDaLinha(t.Documento), numero) {
			continue
		}
		if unidade != "" && strings.TrimSpace(t.CidadeOrigem) != "" && !mesmaCidade(t.CidadeOrigem, unidade) {
			continue
		}
		out = append(out, t)
	}
	return out
}

// recalcularLinhas: o Valor Descarga de cada linha do painel que cita estas
// notas passa a ser a soma das descargas calculadas das notas dela. A
// remessa que a linha não cita entra pela venda que ela entrega. Nota que
// cai em mais de uma linha não entra (não há como saber de qual). acao: a
// da auditoria da linha alterada.
func recalcularLinhas(tx *store.Tx, nums []string, acao string) error {
	if len(nums) == 0 {
		return nil
	}
	ds, err := tx.DescargasDasNotas(nums)
	if err != nil || len(ds) == 0 {
		return err
	}
	var cands []string
	for _, d := range ds {
		cands = append(cands, d.Numero)
		if d.NumeroVenda != "" {
			cands = append(cands, d.NumeroVenda)
		}
	}
	ids, err := tx.ViagensDasNotas(cands)
	if err != nil {
		return err
	}
	linhas := make([]*domain.Trip, 0, len(ids))
	var nfs []string
	for _, id := range ids {
		t, err := tx.TripForUpdate(id)
		if err != nil {
			return err
		}
		linhas = append(linhas, t)
		nfs = append(nfs, domain.NotasDaLinha(t.Documento)...)
	}
	// Todas as notas com descarga dessas linhas (não só as de agora).
	todas, err := tx.DescargasDasNotas(nfs)
	if err != nil {
		return err
	}
	proprias := make([]string, 0, len(todas))
	for _, d := range todas {
		proprias = append(proprias, d.Numero)
	}
	noPainel, err := tx.NotasNoPainel(proprias)
	if err != nil {
		return err
	}
	soma := map[int64]float64{}
	for _, d := range todas {
		alvo := citam(linhas, d.Numero, d.Unidade)
		if len(alvo) == 0 && d.NumeroVenda != "" && !noPainel[d.Numero] {
			alvo = citam(linhas, d.NumeroVenda, d.Unidade)
		}
		if len(alvo) != 1 {
			continue
		}
		soma[alvo[0].ID] += *d.Descarga
	}
	for _, t := range linhas {
		v, ok := soma[t.ID]
		if !ok {
			continue
		}
		v = domain.Round2(v)
		if t.GastosDescargas != nil && math.Abs(*t.GastosDescargas-v) < 0.005 {
			continue
		}
		after := t.Clone()
		after.GastosDescargas = &v
		if _, err := tx.UpdateTrip(t, after, acao); err != nil {
			return err
		}
	}
	return nil
}

// ReaplicarFaturamento: as notas do Faturamento que esperavam o painel são
// gravadas nas linhas que já as citam (com a descarga), as que passaram de
// 7 dias são descartadas, e as de clientes que ganharam o R$/t recebem o
// valor. Sem nada à espera, não escreve.
func ReaplicarFaturamento(ctx context.Context, s *store.Store, ton TonDosClientes) error {
	n, err := s.ContarForaDoPainel(ctx)
	if err != nil || n == 0 {
		return err
	}
	tons, err := tonDasEsperas(ctx, s, ton)
	if err != nil {
		return err
	}
	return s.Write(ctx, store.Actor{Nome: "sistema (Faturamento WMS)"}, func(tx *store.Tx) error {
		if _, err := tx.ExpirarDescargas(); err != nil {
			return err
		}
		nums, err := preencherSemTon(tx, nil, tons)
		if err != nil {
			return err
		}
		if err := recalcularLinhas(tx, nums, acaoDescargaFaturamento); err != nil {
			return err
		}
		_, err = aplicarEspera(tx)
		return err
	})
}

// tonDasEsperas: o R$/t dos clientes das notas ainda sem valor.
func tonDasEsperas(ctx context.Context, s *store.Store, ton TonDosClientes) (map[string]*float64, error) {
	if ton == nil {
		return nil, nil
	}
	sem, err := s.DescargasSemTon(ctx)
	if err != nil || len(sem) == 0 {
		return nil, err
	}
	var cnpjs []string
	vistos := map[string]bool{}
	for _, d := range sem {
		if !vistos[d.CNPJ] {
			vistos[d.CNPJ] = true
			cnpjs = append(cnpjs, d.CNPJ)
		}
	}
	return ton(ctx, cnpjs)
}

// preencherSemTon calcula a descarga das notas de clientes que esperavam o
// R$/t e já o têm em tons (cnpjs nil: de todos), e devolve os números delas.
func preencherSemTon(tx *store.Tx, cnpjs []string, tons map[string]*float64) ([]string, error) {
	if len(tons) == 0 {
		return nil, nil
	}
	sem, err := tx.DescargasSemTon(cnpjs)
	if err != nil {
		return nil, err
	}
	var nums []string
	for _, d := range sem {
		t := tons[d.CNPJ]
		if t == nil || d.Peso == nil {
			continue
		}
		if err := tx.GravarValorDescarga(d.ID, *t, valorDescarga(*d.Peso, *t)); err != nil {
			return nil, err
		}
		nums = append(nums, d.Numero)
	}
	return nums, nil
}

// PreencherDescarga: os clientes ganharam o R$/t (Administração →
// Clientes): as notas do Faturamento deles que esperavam o valor recebem a
// descarga, e as linhas do painel delas, o Valor Descarga. Devolve quantas
// notas foram calculadas.
func PreencherDescarga(ctx context.Context, s *store.Store, actor store.Actor, tons map[string]*float64) (int, error) {
	var cnpjs []string
	for c, t := range tons {
		if t != nil {
			cnpjs = append(cnpjs, c)
		}
	}
	if len(cnpjs) == 0 {
		return 0, nil
	}
	n := 0
	err := s.Write(ctx, actor, func(tx *store.Tx) error {
		nums, err := preencherSemTon(tx, cnpjs, tons)
		if err != nil || len(nums) == 0 {
			return err
		}
		n = len(nums)
		return recalcularLinhas(tx, nums, acaoDescargaFaturamento)
	})
	return n, err
}

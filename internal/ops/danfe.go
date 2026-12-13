package ops

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"aslam/internal/danfe"
	"aslam/internal/domain"
	"aslam/internal/store"
)

// DanfeFile é um PDF enviado. Abrir, quando informado, lê o arquivo só na
// hora de processá-lo (o lote não fica inteiro na memória).
type DanfeFile struct {
	Name  string
	Data  []byte
	Abrir func() ([]byte, error)
}

// CampoNaoLido: nota com campo ilegível ou número divergente.
type CampoNaoLido struct {
	NumeroNf string   `json:"numero_nf"`
	Arquivo  string   `json:"arquivo"`
	Campos   []string `json:"campos"`
	Detalhe  string   `json:"detalhe,omitempty"`
}

// LinhaIncompleta: soma parcial, pedido ausente ou peso duplicado.
type LinhaIncompleta struct {
	Competencia   string   `json:"aba"`
	Documento     string   `json:"documento"`
	NfsEsperadas  int      `json:"nfsEsperadas"`
	NfsLidas      int      `json:"nfsLidas"`
	NfsAusentes   []string `json:"nfsAusentesNoPdf"`
	NfsSemPeso    []string `json:"nfsSemPesoBruto"`
	NfsSemPedido  []string `json:"nfsSemPedido"`
	NfsDuplicadas []string `json:"nfsPesoDuplicado"`
	PesoAnterior  *float64 `json:"pesoAnterior"`
	PesoSomado    float64  `json:"pesoSomado"`
	PesoGravado   *float64 `json:"pesoGravado"`
	PesoParcial   bool     `json:"pesoParcial"`
}

// ParColapsado: venda e remessa por conta e ordem; a remessa manda.
type ParColapsado struct {
	Venda   string `json:"venda"`
	Remessa string `json:"remessa"`
	Motivo  string `json:"motivo"`
}

// NotaAmbigua: nota NÃO gravada por haver mais de uma viagem possível.
type NotaAmbigua struct {
	NumeroNf string   `json:"numero_nf"`
	Arquivo  string   `json:"arquivo"`
	Placas   []string `json:"placasDaNota"`
	Motivo   string   `json:"motivo"`
	Tipo     string   `json:"tipo"` // mesmo-mes | mes-sem-nf | sem-protocolo | ambigua
	Mes      string   `json:"mes,omitempty"`
	Linhas   []string `json:"linhas"`
}

// DanfeResult é o relatório da importação.
type DanfeResult struct {
	ArquivosLidos      int               `json:"arquivosLidos"`
	NotasEncontradas   int               `json:"notasEncontradas"`
	LinhasAtualizadas  int               `json:"linhasAtualizadas"`
	DocumentosSemLinha []string          `json:"documentosSemLinha"`
	CamposNaoLidos     []CampoNaoLido    `json:"camposNaoLidos"`
	PaginasIgnoradas   []string          `json:"paginasIgnoradas"`
	LinhasIncompletas  []LinhaIncompleta `json:"linhasIncompletas"`
	ParesColapsados    []ParColapsado    `json:"paresColapsados"`
	NotasAmbiguas      []NotaAmbigua     `json:"notasAmbiguas"`
	ArquivosComErro    []string          `json:"arquivosComErro"`
	// Desfeitas: notas tiradas da viagem em que tinham sido gravadas por
	// engano (viagem encerrada antes da autorização da nota).
	Desfeitas []string `json:"desfeitas"`
	// Notas: as notas lidas (o cadastro de clientes usa o destinatário e o
	// CFOP delas); não vão ao navegador.
	Notas []*danfe.Record `json:"-"`
	// A descarga das notas gravadas no painel (descargaDoImportarDanfe):
	// quantas foram para o banco da descarga, o total calculado e os CNPJs
	// dos clientes ainda sem R$/t. Não vão ao navegador.
	DescargaNotas  int      `json:"-"`
	DescargaValor  float64  `json:"-"`
	DescargaSemTon []string `json:"-"`
}

// Resumo: cópia com no máximo n itens em cada lista (e textos curtos), para
// mandar ao navegador num cabeçalho HTTP sem estourar o limite do proxy.
func (r *DanfeResult) Resumo(n int) *DanfeResult {
	c := *r
	corta := func(xs []string) []string {
		if len(xs) > n {
			xs = append(xs[:n:n], fmt.Sprintf("… e mais %d", len(xs)-n))
		}
		out := make([]string, len(xs))
		for i, x := range xs {
			if rs := []rune(x); len(rs) > 200 {
				x = string(rs[:200]) + "…"
			}
			out[i] = x
		}
		return out
	}
	c.DocumentosSemLinha = corta(c.DocumentosSemLinha)
	c.PaginasIgnoradas = corta(c.PaginasIgnoradas)
	c.ArquivosComErro = corta(c.ArquivosComErro)
	c.Desfeitas = corta(c.Desfeitas)
	if len(c.CamposNaoLidos) > n {
		c.CamposNaoLidos = c.CamposNaoLidos[:n:n]
	}
	if len(c.LinhasIncompletas) > n {
		c.LinhasIncompletas = c.LinhasIncompletas[:n:n]
	}
	if len(c.ParesColapsados) > n {
		c.ParesColapsados = c.ParesColapsados[:n:n]
	}
	if len(c.NotasAmbiguas) > n {
		c.NotasAmbiguas = c.NotasAmbiguas[:n:n]
	}
	return &c
}

// danfeLinha é um documento da base que cita a nota.
type danfeLinha struct {
	trip  *domain.Trip
	comp  store.Comp
	docs  []string
	placa string
}

func (l *danfeLinha) desc() string {
	s := l.comp.Label() + " · documento " + domain.OrDash(l.trip.Documento)
	if l.placa != "" {
		return s + " (placa " + l.placa + ")"
	}
	return s + " (sem placa)"
}

type atribuicao struct {
	numero  string
	nota    *danfe.Record // de onde vêm peso e pedido (a remessa, num par venda/remessa)
	propria *danfe.Record // a DANFE da própria NF: autorização e unidade
}

// ImportDanfe replica IMPORT_DANFE: lê os PDFs, escolhe UMA viagem por nota
// e grava, no banco fiscal, peso, autorização e unidade de cada
// nota; o Pedido vai para a linha. Nunca cria linha nova. Com ton (o R$/t
// dos clientes das notas), calcula a descarga das notas gravadas como o
// Faturamento do WMS (descargaDoImportarDanfe).
func ImportDanfe(ctx context.Context, s *store.Store, actor store.Actor, ex *danfe.Extractor, files []DanfeFile, ton TonDosClientes) (*DanfeResult, error) {
	if len(files) == 0 {
		return nil, Userf("Nenhum PDF de DANFE foi selecionado para importação.")
	}
	return gravarDanfes(ctx, s, actor, LerDanfes(ctx, ex, files), ton)
}

// gravarDanfes: a gravação do ImportDanfe, com as notas já lidas (res).
func gravarDanfes(ctx context.Context, s *store.Store, actor store.Actor, res *DanfeResult, ton TonDosClientes) (*DanfeResult, error) {
	var tons map[string]*float64
	if ton != nil && len(res.Notas) > 0 {
		var err error
		if tons, err = ton(ctx, cnpjsDasNotas(res.Notas)); err != nil {
			return nil, err
		}
	}
	err := s.Write(ctx, actor, func(tx *store.Tx) error {
		updated, err := aplicarNoPainel(tx, res.Notas, res)
		if err != nil {
			return err
		}
		detalhe := fmt.Sprintf("%d PDF(s), %d nota(s), %d linha(s) preenchida(s)", res.ArquivosLidos, len(res.Notas), updated)
		if ton != nil {
			if err := descargaDoImportarDanfe(tx, res, tons); err != nil {
				return err
			}
			detalhe += fmt.Sprintf("; descarga de %d nota(s) gravada, R$ %s", res.DescargaNotas, domain.FormatNumberBR(res.DescargaValor, 2))
			if len(res.DescargaSemTon) > 0 {
				detalhe += fmt.Sprintf(" (%d cliente(s) sem R$/t)", len(res.DescargaSemTon))
			}
		}
		return tx.Audit(store.AuditEntry{Acao: "importar_danfe", Detalhe: detalhe})
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// novoResultado: o resultado vazio de uma importação de n PDFs.
func novoResultado(n int) *DanfeResult {
	return &DanfeResult{ArquivosLidos: n, DocumentosSemLinha: []string{}, CamposNaoLidos: []CampoNaoLido{},
		PaginasIgnoradas: []string{}, LinhasIncompletas: []LinhaIncompleta{}, ParesColapsados: []ParColapsado{},
		NotasAmbiguas: []NotaAmbigua{}, ArquivosComErro: []string{}, Desfeitas: []string{}}
}

// LerDanfes: a leitura pura dos PDFs (as notas ficam em Notas). Um PDF
// ilegível não derruba o lote.
func LerDanfes(ctx context.Context, ex *danfe.Extractor, files []DanfeFile) *DanfeResult {
	res := novoResultado(len(files))
	var notas []*danfe.Record
	for _, f := range files {
		data := f.Data
		if f.Abrir != nil {
			var err error
			if data, err = f.Abrir(); err != nil {
				res.ArquivosComErro = append(res.ArquivosComErro, f.Name+": "+err.Error())
				continue
			}
		}
		pages, err := ex.Pages(ctx, data)
		if err != nil {
			res.ArquivosComErro = append(res.ArquivosComErro, f.Name+": "+err.Error())
			continue
		}
		notas, res.PaginasIgnoradas = danfe.ParseFile(f.Name, pages, notas, res.PaginasIgnoradas)
	}
	res.NotasEncontradas = len(notas)
	res.Notas = notas
	for _, n := range notas {
		if f := n.CamposNaoLidos(); len(f) > 0 {
			res.CamposNaoLidos = append(res.CamposNaoLidos, CampoNaoLido{NumeroNf: n.NumeroNf, Arquivo: n.Arquivo, Campos: f})
		}
		if len(n.Divergencias) > 0 {
			res.CamposNaoLidos = append(res.CamposNaoLidos, CampoNaoLido{NumeroNf: n.NumeroNf, Arquivo: n.Arquivo,
				Campos: []string{"numero_nf_divergente"}, Detalhe: strings.Join(n.Divergencias, "; ")})
		}
	}
	return res
}

// aplicarNoPainel grava as notas nas linhas do painel que as citam (uma
// linha por nota; ver aplicarDanfe) e conta as linhas preenchidas.
func aplicarNoPainel(tx *store.Tx, notas []*danfe.Record, res *DanfeResult) (int, error) {
	all, err := tx.AllTripsForUpdate()
	if err != nil {
		return 0, err
	}
	linhas := make([]*danfeLinha, 0, len(all))
	for _, t := range all {
		linhas = append(linhas, &danfeLinha{trip: t, comp: store.Comp{Ano: t.Ano, Mes: t.Mes},
			docs: danfe.ParseDocumentoCell(t.Documento), placa: danfe.NormalizePlaca(t.PlacaVeiculo)})
	}
	updated, err := aplicarDanfe(tx, notas, linhas, res)
	res.LinhasAtualizadas += updated
	return updated, err
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func placasOrdenadas(n *danfe.Record) []string {
	out := make([]string, 0, len(n.Placas))
	for p := range n.Placas {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func registrarAmbigua(res *DanfeResult, n *danfe.Record, linhas []*danfeLinha, motivo, tipo, mes string) {
	onde := make([]string, 0, len(linhas))
	for _, l := range linhas {
		onde = append(onde, l.desc())
	}
	res.NotasAmbiguas = append(res.NotasAmbiguas, NotaAmbigua{NumeroNf: n.NumeroNf, Arquivo: n.Arquivo,
		Placas: placasOrdenadas(n), Motivo: motivo, Tipo: tipo, Mes: mes, Linhas: onde})
}

// escolherLinha: número em UMA viagem -> ela; em mais de uma competência ->
// a do protocolo; mais de uma linha na competência -> desempate pela placa.
// Sem linha única, a nota não é gravada e vai para o relatório.
func escolherLinha(n *danfe.Record, cands []*danfeLinha, res *DanfeResult) *danfeLinha {
	if len(cands) == 1 {
		return cands[0]
	}
	// Unidades numeram as notas cada uma por si: o mesmo nº em linhas de
	// origens diferentes se resolve pela unidade emitente lida no PDF.
	if n.Unidade != "" {
		var daUnidade []*danfeLinha
		for _, c := range cands {
			if mesmaCidade(c.trip.CidadeOrigem, n.Unidade) {
				daUnidade = append(daUnidade, c)
			}
		}
		if len(daUnidade) == 1 {
			return daUnidade[0]
		}
		if len(daUnidade) > 1 {
			cands = daUnidade
		}
	}
	doMes := cands
	comps := map[store.Comp]bool{}
	for _, c := range cands {
		comps[c.comp] = true
	}
	if len(comps) > 1 {
		if n.Protocolo == nil {
			registrarAmbigua(res, n, cands, "número em mais de um mês e protocolo ilegível para apontar o mês", "sem-protocolo", "")
			return nil
		}
		alvo := store.CompOf(*n.Protocolo)
		doMes = nil
		for _, c := range cands {
			if c.comp == alvo {
				doMes = append(doMes, c)
			}
		}
		if len(doMes) == 0 {
			registrarAmbigua(res, n, cands, "número em outros meses, mas não no mês do protocolo", "mes-sem-nf", alvo.Label())
			return nil
		}
		if len(doMes) == 1 {
			return doMes[0]
		}
	}
	var pelaPlaca []*danfeLinha
	for _, c := range doMes {
		if c.placa != "" && n.Placas[c.placa] {
			pelaPlaca = append(pelaPlaca, c)
		}
	}
	if len(pelaPlaca) == 1 {
		return pelaPlaca[0]
	}
	motivo := "mais de uma linha com este nº no mesmo mês e com a placa da nota"
	if len(pelaPlaca) == 0 {
		motivo = "mais de uma linha com este nº no mesmo mês e nenhuma com a placa da nota"
	}
	registrarAmbigua(res, n, doMes, motivo, "mesmo-mes", doMes[0].comp.Label())
	return nil
}

// FolgaNotaDepoisDaViagem: a nota autorizada mais do que isso depois do fim
// da viagem não é dela (a folga cobre a nota refeita logo após a entrega).
const FolgaNotaDepoisDaViagem = 30 * 24 * time.Hour

// encerradaAntesDaNota: a viagem terminou (Saída do Cliente; sem ela, a
// Chegada) bem antes de a nota ser autorizada. As unidades numeram as notas
// cada uma por si, e o mesmo nº volta meses depois: a linha antiga que o
// cita não é candidata, nem sendo a única.
func encerradaAntesDaNota(t *domain.Trip, n *danfe.Record) bool {
	fim := t.SaidaCliente
	if fim == nil {
		fim = t.ChegadaCliente
	}
	return fim != nil && n.Protocolo != nil && n.Protocolo.Sub(*fim) > FolgaNotaDepoisDaViagem
}

// deOutroEmitente: a nota deste nº já está gravada na linha como de outra
// unidade emitente (devolve qual). As unidades numeram as notas cada uma
// por si: a DANFE de Sinop não entra na nota de Matupá de mesmo nº. Com a
// mesma autorização é a mesma DANFE (a unidade gravada estava errada) e a
// importação a corrige.
func deOutroEmitente(tx *store.Tx, l *danfeLinha, n *danfe.Record) (string, error) {
	if n.Unidade == "" {
		return "", nil
	}
	notas, err := tx.NotasDaViagem(l.trip.ID)
	if err != nil {
		return "", err
	}
	for _, nt := range notas {
		if nt.Numero != n.NumeroNf || nt.Unidade == "" || nt.Unidade == n.Unidade {
			continue
		}
		if nt.Autorizacao != nil && n.Protocolo != nil && math.Abs(nt.Autorizacao.Sub(*n.Protocolo).Seconds()) < 1 {
			continue
		}
		return nt.Unidade, nil
	}
	return "", nil
}

// desfazerNaEncerrada: a nota que uma importação anterior gravou, desta
// mesma DANFE (mesma autorização), numa viagem encerrada antes dela volta a
// ficar vazia, e os pedidos dela saem da linha.
func desfazerNaEncerrada(tx *store.Tx, n *danfe.Record, l *danfeLinha, pedidos []string, res *DanfeResult) error {
	notas, err := tx.NotasDaViagem(l.trip.ID)
	if err != nil {
		return err
	}
	for _, nt := range notas {
		if nt.Numero != n.NumeroNf || nt.Autorizacao == nil || math.Abs(nt.Autorizacao.Sub(*n.Protocolo).Seconds()) >= 1 {
			continue
		}
		limpa := nt
		limpa.Peso, limpa.Autorizacao = nil, nil
		if n.Unidade != "" && nt.Unidade == n.Unidade {
			limpa.Unidade = ""
		}
		if err := tx.AlterarNota(nt, limpa, "importar_danfe"); err != nil {
			return err
		}
		var ficam []string
		tirou := false
		for _, p := range strings.Split(l.trip.Pedido, "-") {
			if p = strings.TrimSpace(p); p == "" {
				continue
			}
			if contains(pedidos, p) {
				tirou = true
				continue
			}
			ficam = append(ficam, p)
		}
		if tirou {
			after := l.trip.Clone()
			after.Pedido = strings.Join(ficam, "-")
			if _, err := tx.UpdateTrip(l.trip, after, "importar_danfe"); err != nil {
				return err
			}
			l.trip = after
		}
		res.Desfeitas = append(res.Desfeitas, n.NumeroNf+" ("+l.desc()+")")
	}
	return nil
}

// mesmaCidade: "MATUPA" e "Matupá" são a mesma cidade.
func mesmaCidade(a, b string) bool {
	a, b = danfe.Flatten(a, " "), danfe.Flatten(b, " ")
	return a != "" && a == b
}

// parearVendaRemessa: só pareia por referência IMPRESSA numa das notas; o
// nº do pedido não serve (um pedido tem várias cargas).
func parearVendaRemessa(notas []*danfe.Record) map[*danfe.Record]*danfe.Record {
	pares := map[*danfe.Record]*danfe.Record{}
	usadas := map[*danfe.Record]bool{}
	for _, venda := range notas {
		if !venda.IsVendaTriangular() {
			continue
		}
		for _, x := range notas {
			if !x.IsRemessa() || usadas[x] {
				continue
			}
			if (venda.RefRemessa != "" && x.NumeroNf == venda.RefRemessa) || (x.RefVenda != "" && x.RefVenda == venda.NumeroNf) {
				usadas[x] = true
				pares[venda] = x
				break
			}
		}
	}
	return pares
}

func aplicarDanfe(tx *store.Tx, notas []*danfe.Record, linhas []*danfeLinha, res *DanfeResult) (int, error) {
	// ── 2) Uma linha por nota ──
	destino := map[*danfe.Record]*danfeLinha{}
	var ordemDestino []*danfe.Record
	var semCandidata []*danfe.Record
	encerradas := map[*danfe.Record][]*danfeLinha{}
	outroEmitente := map[*danfe.Record][]*danfeLinha{}
	unidadeGravada := map[*danfe.Record]string{}
	for _, n := range notas {
		var cands []*danfeLinha
		for _, l := range linhas {
			if !contains(l.docs, n.NumeroNf) {
				continue
			}
			if encerradaAntesDaNota(l.trip, n) {
				encerradas[n] = append(encerradas[n], l)
				continue
			}
			u, err := deOutroEmitente(tx, l, n)
			if err != nil {
				return 0, err
			}
			if u != "" {
				outroEmitente[n] = append(outroEmitente[n], l)
				unidadeGravada[n] = u
				continue
			}
			cands = append(cands, l)
		}
		if len(cands) == 0 {
			semCandidata = append(semCandidata, n)
			continue
		}
		if l := escolherLinha(n, cands, res); l != nil {
			destino[n] = l
			ordemDestino = append(ordemDestino, n)
		}
	}

	// Duas notas DISTINTAS com o mesmo nº na mesma linha: fica a que tem a
	// placa da linha; sem vencedora única, nenhuma é gravada.
	disputa := map[string][]*danfe.Record{}
	for _, n := range ordemDestino {
		k := fmt.Sprintf("%d|%s", destino[n].trip.ID, n.NumeroNf)
		disputa[k] = append(disputa[k], n)
	}
	for _, n := range ordemDestino {
		k := fmt.Sprintf("%d|%s", destino[n].trip.ID, n.NumeroNf)
		g := disputa[k]
		if len(g) <= 1 {
			continue
		}
		l := destino[n]
		var comPlaca []*danfe.Record
		for _, x := range g {
			if l.placa != "" && x.Placas[l.placa] {
				comPlaca = append(comPlaca, x)
			}
		}
		if len(comPlaca) == 1 && comPlaca[0] == n {
			continue
		}
		if _, ainda := destino[n]; ainda {
			delete(destino, n)
			registrarAmbigua(res, n, []*danfeLinha{l}, "outra nota com o mesmo número disputa esta viagem", "ambigua", "")
		}
	}

	pares := parearVendaRemessa(notas)
	vendaDaRemessa := map[*danfe.Record]*danfe.Record{}
	for venda, remessa := range pares {
		if _, ok := destino[venda]; ok {
			vendaDaRemessa[remessa] = venda
		}
	}

	// A gravação indevida de antes (nota numa viagem já encerrada) é desfeita.
	for _, n := range notas {
		pedidos := []string{n.NroPedido}
		if r, ok := pares[n]; ok {
			pedidos = append(pedidos, r.NroPedido)
		}
		for _, l := range encerradas[n] {
			if err := desfazerNaEncerrada(tx, n, l, pedidos, res); err != nil {
				return 0, err
			}
		}
	}

	porLinha := map[int64][]atribuicao{}
	linhaPorID := map[int64]*danfeLinha{}
	var ordemLinhas []int64
	for _, n := range ordemDestino {
		l, ok := destino[n]
		if !ok {
			continue
		}
		efetiva := n
		if remessa, ok := pares[n]; ok {
			efetiva = remessa
			res.ParesColapsados = append(res.ParesColapsados, ParColapsado{Venda: n.NumeroNf, Remessa: remessa.NumeroNf,
				Motivo: "Par venda/remessa — peso e pedido vieram da remessa"})
		} else if venda, ok := vendaDaRemessa[n]; ok && destino[venda].trip.ID != l.trip.ID {
			registrarAmbigua(res, n, []*danfeLinha{l}, "remessa já aplicada pela venda "+venda.NumeroNf+" em outra viagem", "ambigua", "")
			continue
		}
		id := l.trip.ID
		if _, ok := porLinha[id]; !ok {
			ordemLinhas = append(ordemLinhas, id)
			linhaPorID[id] = l
		}
		porLinha[id] = append(porLinha[id], atribuicao{numero: n.NumeroNf, nota: efetiva, propria: n})
	}

	for _, n := range semCandidata {
		if _, ok := vendaDaRemessa[n]; ok {
			continue
		}
		// A venda sem linha cuja remessa foi gravada: a linha cita só a
		// remessa, que traz o peso e o pedido.
		if remessa, ok := pares[n]; ok {
			if _, gravada := destino[remessa]; gravada {
				res.ParesColapsados = append(res.ParesColapsados, ParColapsado{Venda: n.NumeroNf, Remessa: remessa.NumeroNf,
					Motivo: "Par venda/remessa — a linha cita só a remessa"})
				continue
			}
		}
		if ls := encerradas[n]; len(ls) > 0 {
			registrarAmbigua(res, n, ls, "a viagem com este nº terminou antes da autorização da nota", "viagem-encerrada", "")
			continue
		}
		if ls := outroEmitente[n]; len(ls) > 0 {
			registrarAmbigua(res, n, ls, "a nota com este nº já está gravada como de "+unidadeGravada[n]+", e esta DANFE é de "+n.Unidade, "outro-emitente", "")
			continue
		}
		res.DocumentosSemLinha = append(res.DocumentosSemLinha, n.NumeroNf)
	}

	// ── 3) Gravação: cada linha recebe as SUAS notas ──
	atualizadas := 0
	for _, id := range ordemLinhas {
		tocou, err := gravarLinha(tx, linhaPorID[id], porLinha[id], res)
		if err != nil {
			return atualizadas, err
		}
		if tocou {
			atualizadas++
		}
	}
	return atualizadas, nil
}

// gravarLinha grava as notas da linha no banco fiscal: cada nota com o peso,
// a autorização e a unidade da SUA DANFE (reimportar dá o mesmo
// resultado). Nota cujo peso já foi contado em outra da linha (reemissão:
// mesmo pedido e peso; ou o par venda/remessa) fica com peso 0, para a
// soma da linha não dobrar. Pedidos concatenados com "-": lote completo
// substitui; parcial acrescenta.
func gravarLinha(tx *store.Tx, l *danfeLinha, atribs []atribuicao, res *DanfeResult) (bool, error) {
	before := l.trip
	porNumero := map[string]atribuicao{}
	for _, at := range atribs {
		if _, ok := porNumero[at.numero]; !ok {
			porNumero[at.numero] = at
		}
	}
	notas, err := tx.NotasDaViagem(before.ID)
	if err != nil {
		return false, err
	}

	ausentes := []string{}
	semPeso, semPedido, duplicadas := []string{}, []string{}, []string{}
	contadas := map[*danfe.Record]bool{}
	assinaturas := map[string]bool{}
	var efetivas []*danfe.Record
	soma, comPeso := 0.0, 0
	pesoFinal := 0.0
	algumPeso := false
	tocou := false
	for _, nt := range notas {
		at, ok := porNumero[nt.Numero]
		if !ok {
			ausentes = append(ausentes, nt.Numero)
			if nt.Peso != nil {
				pesoFinal += *nt.Peso
				algumPeso = true
			}
			continue
		}
		e := at.nota
		repetida := contadas[e]
		if !repetida {
			efetivas = append(efetivas, e)
		}
		depois := nt
		switch {
		case e.PesoBruto == nil:
			semPeso = append(semPeso, at.numero)
		default:
			if e.NroPedido == "" && !repetida {
				semPedido = append(semPedido, at.numero)
			}
			// Pedido e peso idênticos em notas distintas = reemissão: soma uma vez.
			ass := e.NroPedido + "|" + fmt.Sprintf("%.3f", *e.PesoBruto)
			if repetida || (e.NroPedido != "" && assinaturas[ass]) {
				if !repetida {
					duplicadas = append(duplicadas, at.numero)
				}
				depois.Peso = domain.FloatPtr(0)
			} else {
				v := math.Round(*e.PesoBruto*1000) / 1000
				depois.Peso = &v
				soma += v
				comPeso++
			}
			if e.NroPedido != "" {
				assinaturas[ass] = true
			}
		}
		contadas[e] = true
		if pr := at.propria.Protocolo; pr != nil {
			depois.Autorizacao = domain.TimePtr(*pr)
		} else if e.Protocolo != nil {
			depois.Autorizacao = domain.TimePtr(*e.Protocolo)
		}
		if at.propria.Unidade != "" {
			depois.Unidade = at.propria.Unidade
		}
		if depois.Peso != nil {
			pesoFinal += *depois.Peso
			algumPeso = true
		}
		if notaMudou(nt, depois) {
			if err := tx.AlterarNota(nt, depois, "importar_danfe"); err != nil {
				return false, err
			}
			tocou = true
		}
	}
	todasNoLote := len(ausentes) == 0
	pesoCompleto := todasNoLote && len(semPeso) == 0

	var pedidosLote []string
	for _, n := range efetivas {
		if n.NroPedido != "" && !contains(pedidosLote, n.NroPedido) {
			pedidosLote = append(pedidosLote, n.NroPedido)
		}
	}
	pedidoAtual := strings.TrimSpace(before.Pedido)
	pedidoFinal := pedidoAtual
	if len(pedidosLote) > 0 {
		if todasNoLote {
			pedidoFinal = strings.Join(pedidosLote, "-")
		} else {
			var juntos []string
			for _, p := range strings.Split(pedidoAtual, "-") {
				if p = strings.TrimSpace(p); p != "" && !contains(juntos, p) {
					juntos = append(juntos, p)
				}
			}
			for _, p := range pedidosLote {
				if !contains(juntos, p) {
					juntos = append(juntos, p)
				}
			}
			pedidoFinal = strings.Join(juntos, "-")
		}
	}
	if pedidoFinal != "" && pedidoFinal != pedidoAtual {
		after := before.Clone()
		after.Pedido = pedidoFinal
		if _, err := tx.UpdateTrip(before, after, "importar_danfe"); err != nil {
			return false, err
		}
		tocou = true
	}

	if len(ausentes) > 0 || len(semPeso) > 0 || len(semPedido) > 0 || len(duplicadas) > 0 {
		var gravado *float64
		if algumPeso {
			v := math.Round(pesoFinal*1000) / 1000
			gravado = &v
		}
		res.LinhasIncompletas = append(res.LinhasIncompletas, LinhaIncompleta{
			Competencia: l.comp.Label(), Documento: before.Documento, NfsEsperadas: len(notas), NfsLidas: len(efetivas),
			NfsAusentes: ausentes, NfsSemPeso: semPeso, NfsSemPedido: semPedido, NfsDuplicadas: duplicadas,
			PesoAnterior: before.Peso, PesoSomado: soma, PesoGravado: gravado, PesoParcial: comPeso > 0 && !pesoCompleto,
		})
	}
	return tocou, nil
}

// notaMudou: algo da DANFE difere do que a nota já tem (autorização com
// tolerância de 1 s, peso de meio grama).
func notaMudou(a, b store.Nota) bool {
	if a.Unidade != b.Unidade {
		return true
	}
	if (a.Peso == nil) != (b.Peso == nil) || (a.Peso != nil && math.Abs(*a.Peso-*b.Peso) > 0.0005) {
		return true
	}
	if (a.Autorizacao == nil) != (b.Autorizacao == nil) ||
		(a.Autorizacao != nil && math.Abs(a.Autorizacao.Sub(*b.Autorizacao).Seconds()) >= 1) {
		return true
	}
	return false
}

// Message monta o aviso como o painel antigo (importDanfePdf do script.js)
// e diz se é alerta (resultado parcial).
func (r *DanfeResult) Message() (string, bool) {
	listar := func(l []string) string {
		if len(l) <= 5 {
			return strings.Join(l, ", ")
		}
		return strings.Join(l[:5], ", ") + fmt.Sprintf(" (+%d)", len(l)-5)
	}
	partes := []string{
		fmt.Sprintf("DANFEs lidas: %d", r.NotasEncontradas),
		fmt.Sprintf("Linhas preenchidas: %d", r.LinhasAtualizadas),
		fmt.Sprintf("Pares venda/remessa: %d", len(r.ParesColapsados)),
		fmt.Sprintf("Linhas incompletas: %d", len(r.LinhasIncompletas)),
		fmt.Sprintf("Campos ilegíveis: %d", len(r.CamposNaoLidos)),
	}
	if len(r.DocumentosSemLinha) > 0 {
		partes = append(partes, "Sem viagem na planilha: NF "+listar(r.DocumentosSemLinha))
	}
	comMes := func(a NotaAmbigua) string {
		if a.Mes != "" {
			return a.NumeroNf + " (" + a.Mes + ")"
		}
		return a.NumeroNf
	}
	doTipo := func(tipo string) []string {
		var out []string
		for _, a := range r.NotasAmbiguas {
			if a.Tipo == tipo {
				out = append(out, comMes(a))
			}
		}
		return out
	}
	var outras []string
	for _, a := range r.NotasAmbiguas {
		if a.Tipo != "mesmo-mes" && a.Tipo != "mes-sem-nf" && a.Tipo != "sem-protocolo" && a.Tipo != "viagem-encerrada" && a.Tipo != "outro-emitente" {
			outras = append(outras, comMes(a))
		}
	}
	if l := doTipo("mesmo-mes"); len(l) > 0 {
		partes = append(partes, "Não gravadas — NF repetida no mesmo mês: NF "+listar(l))
	}
	if l := doTipo("mes-sem-nf"); len(l) > 0 {
		partes = append(partes, "Não gravadas — NF ausente no mês do protocolo: NF "+listar(l))
	}
	if l := doTipo("sem-protocolo"); len(l) > 0 {
		partes = append(partes, "Não gravadas — protocolo ilegível, NF em mais de um mês: NF "+listar(l))
	}
	if l := doTipo("viagem-encerrada"); len(l) > 0 {
		partes = append(partes, "Não gravadas — a viagem com este nº terminou antes da autorização da nota: NF "+listar(l))
	}
	if l := doTipo("outro-emitente"); len(l) > 0 {
		partes = append(partes, "Não gravadas — a nota com este nº já é de outra unidade emitente: NF "+listar(l))
	}
	if len(outras) > 0 {
		partes = append(partes, "Não gravadas (mais de uma viagem possível): NF "+listar(outras))
	}
	if len(r.Desfeitas) > 0 {
		partes = append(partes, "Gravação indevida desfeita (viagem encerrada antes da nota): NF "+listar(r.Desfeitas))
	}
	if len(r.ArquivosComErro) > 0 {
		partes = append(partes, fmt.Sprintf("PDFs ilegíveis: %d", len(r.ArquivosComErro)))
	}
	alerta := len(r.LinhasIncompletas) > 0 || len(r.CamposNaoLidos) > 0 || len(r.DocumentosSemLinha) > 0 ||
		len(r.NotasAmbiguas) > 0 || len(r.ArquivosComErro) > 0
	return strings.Join(partes, ". ") + ".", alerta
}

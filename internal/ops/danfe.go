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
	numero string
	nota   *danfe.Record
}

// ImportDanfe replica IMPORT_DANFE: lê os PDFs, escolhe UMA viagem por nota
// e grava Data/Horário NFe, Peso e Pedido. Nunca cria linha nova.
func ImportDanfe(ctx context.Context, s *store.Store, actor store.Actor, ex *danfe.Extractor, files []DanfeFile) (*DanfeResult, error) {
	if len(files) == 0 {
		return nil, Userf("Nenhum PDF de DANFE foi selecionado para importação.")
	}
	res := &DanfeResult{ArquivosLidos: len(files), DocumentosSemLinha: []string{}, CamposNaoLidos: []CampoNaoLido{},
		PaginasIgnoradas: []string{}, LinhasIncompletas: []LinhaIncompleta{}, ParesColapsados: []ParColapsado{},
		NotasAmbiguas: []NotaAmbigua{}, ArquivosComErro: []string{}}

	// ETAPA 1 — leitura pura dos PDFs. Um PDF ilegível não derruba o lote.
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

	for _, n := range notas {
		if f := n.CamposNaoLidos(); len(f) > 0 {
			res.CamposNaoLidos = append(res.CamposNaoLidos, CampoNaoLido{NumeroNf: n.NumeroNf, Arquivo: n.Arquivo, Campos: f})
		}
		if len(n.Divergencias) > 0 {
			res.CamposNaoLidos = append(res.CamposNaoLidos, CampoNaoLido{NumeroNf: n.NumeroNf, Arquivo: n.Arquivo,
				Campos: []string{"numero_nf_divergente"}, Detalhe: strings.Join(n.Divergencias, "; ")})
		}
	}

	err := s.Write(ctx, actor, func(tx *store.Tx) error {
		all, err := tx.AllTripsForUpdate()
		if err != nil {
			return err
		}
		linhas := make([]*danfeLinha, 0, len(all))
		for _, t := range all {
			linhas = append(linhas, &danfeLinha{trip: t, comp: store.Comp{Ano: t.Ano, Mes: t.Mes},
				docs: danfe.ParseDocumentoCell(t.Documento), placa: danfe.NormalizePlaca(t.PlacaVeiculo)})
		}
		updated, err := aplicarDanfe(tx, notas, linhas, res)
		res.LinhasAtualizadas = updated
		if err != nil {
			return err
		}
		return tx.Audit(store.AuditEntry{Acao: "importar_danfe", Detalhe: fmt.Sprintf(
			"%d PDF(s), %d nota(s), %d linha(s) preenchida(s)", len(files), len(notas), updated)})
	})
	if err != nil {
		return nil, err
	}
	return res, nil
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
	for _, n := range notas {
		var cands []*danfeLinha
		for _, l := range linhas {
			if contains(l.docs, n.NumeroNf) {
				cands = append(cands, l)
			}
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
		porLinha[id] = append(porLinha[id], atribuicao{numero: n.NumeroNf, nota: efetiva})
	}

	for _, n := range semCandidata {
		if _, ok := vendaDaRemessa[n]; ok {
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

// gravarLinha: o peso é a SOMA das notas da linha (reimportar dá o mesmo
// resultado); protocolo é o mais recente; pedidos concatenados com "-".
// Lote completo substitui; parcial só preenche vazio ou acrescenta.
func gravarLinha(tx *store.Tx, l *danfeLinha, atribs []atribuicao, res *DanfeResult) (bool, error) {
	before := l.trip
	var efetivas []*danfe.Record
	atendidos := map[string]bool{}
	for _, numero := range l.docs {
		for _, at := range atribs {
			if at.numero != numero {
				continue
			}
			atendidos[numero] = true
			dup := false
			for _, e := range efetivas {
				if e == at.nota {
					dup = true
					break
				}
			}
			if !dup {
				efetivas = append(efetivas, at.nota)
			}
		}
	}
	ausentes := []string{}
	for _, n := range l.docs {
		if !atendidos[n] {
			ausentes = append(ausentes, n)
		}
	}

	soma := 0.0
	comPeso := 0
	semPeso, semPedido, duplicadas := []string{}, []string{}, []string{}
	assinaturas := map[string]bool{}
	for _, n := range efetivas {
		if n.PesoBruto == nil {
			semPeso = append(semPeso, n.NumeroNf)
			continue
		}
		if n.NroPedido == "" {
			semPedido = append(semPedido, n.NumeroNf)
		}
		// Pedido e peso idênticos em notas distintas = reemissão: soma uma vez.
		ass := n.NroPedido + "|" + fmt.Sprintf("%.3f", *n.PesoBruto)
		if n.NroPedido != "" {
			if assinaturas[ass] {
				duplicadas = append(duplicadas, n.NumeroNf)
				continue
			}
			assinaturas[ass] = true
		}
		soma += *n.PesoBruto
		comPeso++
	}
	todasNoLote := len(ausentes) == 0
	pesoCompleto := todasNoLote && len(semPeso) == 0

	pesoAtual := before.Peso
	pesoFinal := pesoAtual
	if comPeso > 0 && (pesoCompleto || pesoAtual == nil) {
		v := math.Round(soma*1000) / 1000
		pesoFinal = &v
	}

	var protocoloLote *time.Time
	for _, n := range efetivas {
		if n.Protocolo != nil && (protocoloLote == nil || n.Protocolo.After(*protocoloLote)) {
			protocoloLote = n.Protocolo
		}
	}
	protocoloAtual := before.DataHoraNfe
	protocoloFinal := protocoloAtual
	if protocoloLote != nil && (todasNoLote || protocoloAtual == nil || protocoloLote.After(*protocoloAtual)) {
		protocoloFinal = protocoloLote
	}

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

	after := before.Clone()
	tocou := false
	if protocoloFinal != nil && (protocoloAtual == nil || math.Abs(protocoloFinal.Sub(*protocoloAtual).Seconds()) >= 1) {
		after.DataHoraNfe = domain.TimePtr(*protocoloFinal)
		tocou = true
	}
	if pesoFinal != nil && (pesoAtual == nil || math.Abs(*pesoFinal-*pesoAtual) > 0.0005) {
		after.Peso = domain.FloatPtr(*pesoFinal)
		tocou = true
	}
	if pedidoFinal != "" && pedidoFinal != pedidoAtual {
		after.Pedido = pedidoFinal
		tocou = true
	}
	if tocou {
		if _, err := tx.UpdateTrip(before, after, "importar_danfe"); err != nil {
			return false, err
		}
	}

	if len(ausentes) > 0 || len(semPeso) > 0 || len(semPedido) > 0 || len(duplicadas) > 0 {
		res.LinhasIncompletas = append(res.LinhasIncompletas, LinhaIncompleta{
			Competencia: l.comp.Label(), Documento: before.Documento, NfsEsperadas: len(l.docs), NfsLidas: len(efetivas),
			NfsAusentes: ausentes, NfsSemPeso: semPeso, NfsSemPedido: semPedido, NfsDuplicadas: duplicadas,
			PesoAnterior: pesoAtual, PesoSomado: soma, PesoGravado: pesoFinal, PesoParcial: comPeso > 0 && !pesoCompleto,
		})
	}
	return tocou, nil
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
		if a.Tipo != "mesmo-mes" && a.Tipo != "mes-sem-nf" && a.Tipo != "sem-protocolo" {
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
	if len(outras) > 0 {
		partes = append(partes, "Não gravadas (mais de uma viagem possível): NF "+listar(outras))
	}
	if len(r.ArquivosComErro) > 0 {
		partes = append(partes, fmt.Sprintf("PDFs ilegíveis: %d", len(r.ArquivosComErro)))
	}
	alerta := len(r.LinhasIncompletas) > 0 || len(r.CamposNaoLidos) > 0 || len(r.DocumentosSemLinha) > 0 ||
		len(r.NotasAmbiguas) > 0 || len(r.ArquivosComErro) > 0
	return strings.Join(partes, ". ") + ".", alerta
}

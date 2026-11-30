package webui

import (
	"net/http"
	"sort"
	"strconv"
	"strings"

	"aslam/internal/wms"
	"aslam/internal/wms/banco"
	"aslam/internal/wms/impressao"
)

// ─────────────────────────────────────────────────────────────
//  PROGRAMAÇÃO DE CARREGAMENTOS (30/11/2026): a folha A4 deitada, em PDF,
//  no modelo da planilha de programação da unidade, com as cargas que
//  estão na tela (unidade, aba, etapa, foco e busca; todas as páginas).
// ─────────────────────────────────────────────────────────────

// Títulos das seções que não vêm do tipo de carregamento.
const (
	secaoTransferencias = "TRANSFERÊNCIAS - DESCARGAS - TROCA DE NOTAS"
	secaoSemTipo        = "CARREGAMENTOS SEM TIPO"
)

func (m *Modulo) imprimir(q *req) {
	r, err := m.recortar(q)
	if err != nil {
		m.falha(q, err)
		return
	}
	obs, err := m.svc.B.ObservacoesDe(q.r.Context(), idsDe(r.Filtradas))
	if err != nil {
		m.falha(q, err)
		return
	}
	// Os tipos (a ordem das seções) e os pesos na ordem em que foram
	// incluídos na lista (a tela das listas é alfabética).
	todas, err := m.svc.B.Listas(q.r.Context())
	if err != nil {
		m.falha(q, err)
		return
	}
	f := montarFolha(r, obs, q.p, porInclusao(todas[wms.ListaTiposCarregamento]), porInclusao(todas[wms.ListaPesosReferencia]))
	nome := "programacao-carregamentos-" + r.Rg.Agora.Format("2006-01-02") + ".pdf"
	q.w.Header().Set("Content-Type", "application/pdf")
	q.w.Header().Set("Content-Disposition", `inline; filename="`+nome+`"`)
	q.w.Header().Set("Cache-Control", "no-store")
	q.w.WriteHeader(http.StatusOK)
	q.w.Write(impressao.PDF(f))
}

// montarFolha: a folha com as cargas do recorte, nas seções do modelo.
func montarFolha(r *recorte, obs map[int64][]wms.Observacao, p *wms.Perfil, tipos, pesos []string) impressao.Folha {
	rg, e := r.Rg, r.E
	unidade := "TODAS AS UNIDADES"
	if e.Unidade != "*" && e.Unidade != "" {
		unidade = "UNIDADE " + strings.ToUpper(nomeCidade(e.Unidade))
	}
	o := "CARREGAMENTOS"
	if e.Aba == AbaRecebimentos {
		o = "RECEBIMENTOS"
	}
	quem := p.Nome
	if quem == "" {
		quem = p.Login
	}
	f := impressao.Folha{
		Titulo:  "PROGRAMAÇÃO DE " + o + " " + unidade + " " + rg.Agora.Format("02/01/2006"),
		Filtros: filtrosDaTela(e),
		Emissao: "Emitido em " + rg.Agora.Format("02/01/2006 15:04") + " por " + quem + " · WMS Expedição",
		Vazio:   "Nenhuma carga com os filtros da tela.",
	}

	cargas := append([]*wms.Carga(nil), r.Filtradas...)
	sort.SliceStable(cargas, func(i, j int) bool {
		a, b := cargas[i].V["data_carregamento"], cargas[j].V["data_carregamento"]
		if a != b {
			return a < b
		}
		return cargas[i].ID < cargas[j].ID
	})
	porSecao := map[string][]impressao.Linha{}
	for _, c := range cargas {
		ls := r.Locais[c.ID]
		var parte *wms.Local
		if e.Unidade != "*" && e.Unidade != "" && !strings.EqualFold(c.V["unidade"], e.Unidade) {
			for i := range ls {
				if strings.EqualFold(ls[i].Unidade, e.Unidade) {
					parte = &ls[i]
				}
			}
		}
		ot := montarObs(c, ls, obs[c.ID], parte, rg)
		primeira := primeiraObs(ot)
		l := linhaFolha(c, parte, ot, primeira)
		porSecao[secaoDe(c)] = append(porSecao[secaoDe(c)], l)
		if primeira != nil {
			quemNota := strings.ToUpper(strings.TrimSpace(c.V["cliente"]))
			if quemNota == "" {
				quemNota = "CARGA " + strconv.FormatInt(c.ID, 10)
			}
			if rm := l.Romaneio; rm != "" {
				quemNota += " (ROMANEIO " + rm + ")"
			}
			f.Notas = append(f.Notas, quemNota+" - "+strings.ToUpper(strings.TrimSpace(primeira.Texto)))
		}
	}
	for _, s := range ordemSecoes(tipos, porSecao) {
		f.Secoes = append(f.Secoes, impressao.Secao{Titulo: s, Linhas: porSecao[s]})
	}
	f.Pesos = pesosReferencia(pesos, r.Ativos[wms.ListaTiposVeiculo])
	return f
}

// porInclusao: os itens ativos da lista na ordem em que foram incluídos.
func porInclusao(its []banco.ItemLista) []string {
	its = append([]banco.ItemLista(nil), its...)
	sort.Slice(its, func(i, j int) bool { return its[i].ID < its[j].ID })
	var out []string
	for _, it := range its {
		if it.Ativo {
			out = append(out, it.Valor)
		}
	}
	return out
}

// secaoDe: a seção da folha da carga (as transferências e os recebimentos
// têm a sua; as outras, a do tipo de carregamento).
func secaoDe(c *wms.Carga) string {
	if c.EhRecebimento() || c.EhTransferencia() {
		return secaoTransferencias
	}
	if t := strings.TrimSpace(c.V[wms.CampoTipoCarregamento]); t != "" {
		return "CARREGAMENTO " + strings.ToUpper(t)
	}
	return secaoSemTipo
}

// ordemSecoes: os tipos na ordem da lista (os que não estão mais nela, em
// ordem alfabética, depois), com as transferências logo após o primeiro
// tipo, como no modelo; as cargas sem tipo por último. Só as com carga.
func ordemSecoes(tipos []string, porSecao map[string][]impressao.Linha) []string {
	var ordem []string
	visto := map[string]bool{}
	add := func(s string) {
		if !visto[s] && len(porSecao[s]) > 0 {
			visto[s] = true
			ordem = append(ordem, s)
		}
	}
	var listados []string
	for _, t := range tipos {
		listados = append(listados, "CARREGAMENTO "+strings.ToUpper(t))
	}
	var outros []string
	for s := range porSecao {
		if s != secaoTransferencias && s != secaoSemTipo && !contem(listados, s) {
			outros = append(outros, s)
		}
	}
	sort.Strings(outros)
	todos := append(listados, outros...)
	transf := false
	for _, s := range todos {
		add(s)
		if len(ordem) > 0 && !transf {
			add(secaoTransferencias)
			transf = true
		}
	}
	add(secaoTransferencias)
	add(secaoSemTipo)
	return ordem
}

func contem(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

// linhaFolha: a carga no texto da folha.
func linhaFolha(c *wms.Carga, parte *wms.Local, ot ObsTela, primeira *wms.Observacao) impressao.Linha {
	up := func(k string) string { return strings.ToUpper(strings.TrimSpace(c.V[k])) }
	hora := func(k string) string {
		if t := c.Hora(k); t != nil {
			return t.Format("02/01 - 15:04")
		}
		return ""
	}
	l := impressao.Linha{Veiculo: up(wms.CampoTipoVeiculo), Cliente: up("cliente"), Mercado: up("mercado"), Destino: up(wms.CampoDestino),
		Romaneio: up("romaneio"), Container: up("container"), Motorista: up("motorista"), Transportadora: up("transportador"),
		HEntrada: hora("h_peso_entrada"), HSaida: hora("h_peso_saida")}
	if d := c.Data("data_carregamento"); d != nil {
		l.Data = d.Format("02/01")
	}
	if c.ContainerNaoSeAplica() {
		l.Container = strings.ToUpper(wms.NaoAplicavel) // carga MI: sem container
	}
	if parte != nil && parte.Romaneio != "" {
		l.Romaneio = strings.ToUpper(parte.Romaneio)
	}
	var placas []string
	for _, k := range []string{"placa_cavalo", "placa_carreta"} {
		if v := up(k); v != "" {
			placas = append(placas, v)
		}
	}
	l.Placa = strings.Join(placas, " / ") // com espaços: quebra entre as duas na célula
	switch {
	case l.Destino != "":
	case c.EhTransferencia():
		l.Destino = "VAI PARA " + strings.ToUpper(c.UnidadeDestino)
	case c.EhRecebimento():
		l.Destino = "VEM DE " + strings.ToUpper(c.UnidadeOrigem)
	}
	if l.Cliente == "" && (c.EhTransferencia() || c.EhRecebimento()) {
		l.Cliente = "TRANSFERÊNCIA"
	}
	st := c.Status()
	l.Status = strings.ToUpper(st.Descricao())
	if u := ot.Ultima; u != nil && (primeira == nil || u.ID != primeira.ID) {
		l.Status += " · " + strings.ToUpper(strings.TrimSpace(u.Texto))
	}
	l.Liberado = st.Codigo >= 11
	return l
}

// primeiraObs: a observação mais antiga que o usuário vê (a do embarque,
// escrita na abertura da carga).
func primeiraObs(ot ObsTela) *wms.Observacao {
	var p *wms.Observacao
	for gi := range ot.Grupos {
		for ii := range ot.Grupos[gi].Itens {
			o := &ot.Grupos[gi].Itens[ii]
			if p == nil || o.ID < p.ID {
				p = o
			}
		}
	}
	return p
}

// pesosReferencia: os itens "NOME: PESO" da lista; o nome que é um tipo de
// veículo fica azul, o resto (destinos) vermelho, como no modelo.
func pesosReferencia(itens, veiculos []string) []impressao.Peso {
	eVeiculo := map[string]bool{}
	for _, v := range veiculos {
		eVeiculo[wms.NormalizarBusca(v)] = true
	}
	var out []impressao.Peso
	for _, it := range itens {
		nome, valor, _ := strings.Cut(it, ":")
		nome, valor = strings.TrimSpace(nome), strings.TrimSpace(valor)
		if nome == "" {
			continue
		}
		out = append(out, impressao.Peso{Nome: nome, Valor: valor, Veiculo: eVeiculo[wms.NormalizarBusca(nome)]})
	}
	return out
}

// filtrosDaTela: os filtros além da unidade e da aba, para o leitor saber
// que a folha não é a lista inteira.
func filtrosDaTela(e Estado) string {
	var fs []string
	if e.Status > 0 {
		fs = append(fs, "etapa "+wms.InfoStatus(e.Status).Descricao)
	}
	switch e.Foco {
	case "patio":
		fs = append(fs, "no pátio agora")
	case "meta":
		fs = append(fs, "acima da meta de permanência")
	case "doc":
		fs = append(fs, "documentação / SIF")
	case "pend":
		fs = append(fs, "pendentes de confirmação")
	}
	if e.Q != "" {
		fs = append(fs, `busca "`+e.Q+`"`)
	}
	if len(fs) == 0 {
		return ""
	}
	return "Filtros da tela: " + strings.Join(fs, " · ")
}

// nomeCidade: "Matupá - MT" → "Matupá".
func nomeCidade(u string) string {
	if i := strings.LastIndex(u, " - "); i > 0 {
		return strings.TrimSpace(u[:i])
	}
	return u
}

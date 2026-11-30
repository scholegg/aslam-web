package webui

import (
	"net/http"
	"strconv"
	"strings"

	"aslam/internal/domain"
	"aslam/internal/wms"
	"aslam/internal/wms/banco"
	"aslam/internal/wms/ops"
)

// CampoTela: um campo no painel da carga.
type CampoTela struct {
	wms.Campo
	Valor    string   // como é exibido
	Orig     string   // valor canônico que a tela viu (conflito)
	Editar   string   // valor no campo do formulário
	Pode     bool     // pode alterar
	Motivo   string   // por que não pode
	Carimbo  bool     // horário vazio: botão Apontar
	Correcao bool     // horário preenchido: o administrador corrige à mão
	Opcoes   []string // listas
	Input    string   // text, date
	// NaoAplica: o campo não se aplica a esta carga (o container da carga MI):
	// inativo, com "Não aplicável" (30/11/2026).
	NaoAplica bool
}

// SecaoTela: grupo de campos do painel.
type SecaoTela struct {
	Titulo string
	Campos []CampoTela
}

// Detalhe: o painel de uma carga.
type Detalhe struct {
	C           *wms.Carga
	St          wms.Status
	Secoes      []SecaoTela
	Horas       []CampoTela
	Log         []banco.LinhaLog
	Perm        string
	PermAgora   string
	TempoEmb    string
	TempoDoc    string
	Est         wms.Estouros
	Metas       wms.Metas
	PodeExcluir bool
	Retro       bool
	Manut       bool
	Perfil      *wms.Perfil
	Criado      string
	Notas       NotasCarga // notas do Faturamento da carga e o CTe delas (X e Y)
	Transporte  bool       // pode alterar algum dado do transporte (botão Transporte)
	Locais      []wms.Local
	Obs         ObsTela // observações de cada filial, com a nova por filial
	PodeLocais  bool    // inclui e altera locais de carregamento (quem edita o Romaneio)
	MaxLocais   int     // wms.MaxLocais
	Fim         string  // unidade onde o carregamento termina (com locais complementares)
	// Pesos da carga toda (a unidade inicial e os locais), com locais.
	TotalPedido, TotalMaximo string
	// Confirmar: os locais pendentes que o perfil confirma (por seq).
	Confirmar map[int]bool
	// Recebimento: o da transferência desta carga (no destino), se houver.
	Recebimento *wms.Carga
}

// camposTransporte: os dados do transporte, fora da Nova carga desde
// 24/11/2026: ficam na janela Transporte (botão no painel da carga e na
// linha), além da edição na linha e no painel. O Número AE saiu da janela
// em 26/11/2026 (continua na linha e no painel da carga, fora da Nova carga).
var camposTransporte = []string{"container", "placa_cavalo", "placa_carreta", "motorista", "contato_motorista", "transportador", wms.CampoTipoVeiculo}

// foraDaNovaCarga: o transporte e o Número AE não entram na Nova carga.
func foraDaNovaCarga(chave string) bool { return chave == "numero_ae" || ehTransporte(chave) }

func ehTransporte(chave string) bool {
	for _, k := range camposTransporte {
		if k == chave {
			return true
		}
	}
	return false
}

var secoesDetalhe = []struct {
	titulo string
	chaves []string
}{
	{"Identificação da carga", []string{"unidade", "data_carregamento", "data_entrega", "romaneio", "pedidos", "cliente", wms.CampoDestino, "mercado",
		wms.CampoTipoCarregamento, "container", "transportador", "volume_previsto", "peso_maximo"}}, // Observações: bloco próprio, por filial
	{"Veículo", []string{wms.CampoTipoVeiculo, "placa_cavalo", "placa_carreta", "motorista", "contato_motorista"}},
	{"Fiscal e sanitário", []string{"numero_ae"}}, // X e Y: as notas do Faturamento, no bloco próprio
}

func campoTela(c *wms.Carga, cp wms.Campo, rg *ops.Regras, ativos map[string][]string) CampoTela {
	v := ""
	if c != nil {
		v = c.V[cp.Chave]
	}
	d := rg.Campo(c, cp.Chave)
	ct := CampoTela{Campo: cp, Valor: wms.Exibir(cp, v), Orig: v, Editar: wms.ParaEditar(cp, v), Pode: d.Pode, Motivo: d.Motivo,
		Carimbo: d.Carimbo, Correcao: d.Correcao, Input: "text", NaoAplica: d.NaoAplica}
	if d.NaoAplica {
		ct.Valor, ct.Editar = wms.NaoAplicavel, ""
	}
	if cp.Tipo == wms.TipoLista {
		ct.Opcoes = ativos[cp.Lista]
	}
	if cp.Tipo == wms.TipoMercado {
		ct.Opcoes = wms.Mercados
	}
	if cp.Tipo == wms.TipoData {
		ct.Input = "date"
		ct.Editar = v
	}
	return ct
}

func (m *Modulo) montarDetalhe(q *req, id int64) (*Detalhe, error) {
	ctx := q.r.Context()
	c, err := m.svc.B.Carga(ctx, id)
	if err != nil {
		return nil, err
	}
	rg, err := m.svc.Regras(ctx, q.p)
	if err != nil {
		return nil, err
	}
	ativos, err := m.svc.B.Ativos(ctx)
	if err != nil {
		return nil, err
	}
	d := &Detalhe{C: c, St: c.Status(), Est: c.Avaliar(rg.Cfg.Metas, rg.Agora), Metas: rg.Cfg.Metas, PodeExcluir: rg.PodeExcluir(),
		Retro: rg.Retroativa(c), Manut: rg.EmManutencao(), Perfil: q.p,
		Notas: montarNotas(c, m.notasDasCargas(ctx, []*wms.Carga{c}), q.p)}
	for _, s := range secoesDetalhe {
		st := SecaoTela{Titulo: s.titulo}
		for _, k := range s.chaves {
			cp, _ := wms.CampoPorChave(k)
			ct := campoTela(c, cp, rg, ativos)
			if ct.Pode && ehTransporte(k) {
				d.Transporte = true
			}
			st.Campos = append(st.Campos, ct)
		}
		d.Secoes = append(d.Secoes, st)
	}
	for _, cp := range wms.HorasNaTela() {
		d.Horas = append(d.Horas, campoTela(c, cp, rg, ativos))
	}
	if h, ok := c.Permanencia(); ok {
		d.Perm = domain.FormatNumberBR(h, 2)
	} else if h, ok := c.PermanenciaAteAgora(rg.Agora); ok {
		d.PermAgora = domain.FormatNumberBR(h, 2)
	}
	if h, ok := c.TempoEmbarque(); ok {
		d.TempoEmb = domain.FormatNumberBR(h, 2)
	}
	if h, ok := c.TempoDocumentacao(); ok {
		d.TempoDoc = domain.FormatNumberBR(h, 2)
	}
	if !c.CriadoEm.IsZero() {
		d.Criado = c.CriadoPor + " · " + c.CriadoEm.Format("02/01/2006 15:04")
	}
	locais, err := m.svc.B.LocaisDe(ctx, []int64{c.ID})
	if err != nil {
		return nil, err
	}
	d.Locais, d.MaxLocais = locais[c.ID], wms.MaxLocais
	d.PodeLocais = rg.PodeLocais(c).Pode
	if c.EhTransferencia() {
		if d.Recebimento, err = m.svc.B.RecebimentoDe(ctx, c.ID); err != nil {
			return nil, err
		}
	}
	d.Confirmar = map[int]bool{}
	for _, l := range d.Locais {
		if l.Pendente() && rg.PodeConfirmarLocal(c, l).Pode {
			d.Confirmar[l.Seq] = true
		}
	}
	obs, err := m.svc.B.ObservacoesDe(ctx, []int64{c.ID})
	if err != nil {
		return nil, err
	}
	d.Obs = montarObs(c, d.Locais, obs[c.ID], nil, rg)
	if len(d.Locais) > 0 {
		d.Fim = wms.UnidadeFinal(c, d.Locais)
		d.TotalPedido, d.TotalMaximo = pesoTotal(c, d.Locais, wms.CampoPesoPedido), pesoTotal(c, d.Locais, wms.CampoPesoMaximo)
	}
	d.Log, err = m.svc.B.Log(ctx, banco.FiltroLog{CargaID: id, Limite: 60})
	if u := rg.UnidadeObservacoes(); u != "" {
		d.Log = semObservacoesDeOutras(d.Log, c.V["unidade"], u)
	}
	return d, err
}

func idDe(q *req) (int64, bool) {
	id, err := strconv.ParseInt(q.r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

func (m *Modulo) detalhe(q *req) {
	id, ok := idDe(q)
	if !ok {
		m.falha(q, banco.ErrNaoEncontrado)
		return
	}
	d, err := m.montarDetalhe(q, id)
	if err != nil {
		m.falha(q, err)
		return
	}
	m.fragmento(q, "wms_detalhe", d)
}

// campoSalvar: um campo alterado no painel da carga.
func (m *Modulo) campoSalvar(q *req) {
	id, ok := idDe(q)
	if !ok {
		m.falha(q, banco.ErrNaoEncontrado)
		return
	}
	chave := q.r.FormValue("campo")
	c, err := m.svc.Alterar(q.r.Context(), q.quem(), id, chave, q.r.FormValue("valor"), q.r.FormValue("orig"))
	if err != nil {
		m.falha(q, err)
		return
	}
	// Faturamento apagado: as notas importadas com ele saem do Cálculo da
	// descarga (o próximo registro traz as suas).
	if chave == campoFaturamento && c.Vazio(campoFaturamento) {
		if err := m.host.SoltarFaturamento(q.r, id); err != nil {
			m.host.Falha(q.w, q.r, err, http.StatusInternalServerError)
			return
		}
	}
	c = m.concluirSeCompleta(q.r.Context(), q.quem().Autor(), c)
	cp, _ := wms.CampoPorChave(chave)
	if q.r.FormValue("origem") == "linha" {
		// A linha volta atualizada; status e indicadores podem mudar com um
		// horário corrigido: só o resumo é recarregado (a tabela fica).
		ev := map[string]any{}
		if cp.EhHora() {
			ev["wms-resumo"] = true
		}
		m.aviso(q, cp.Rotulo+" gravado.", "success", ev)
		m.linha(q, c)
		return
	}
	d, err := m.montarDetalhe(q, c.ID)
	if err != nil {
		m.falha(q, err)
		return
	}
	m.aviso(q, cp.Rotulo+" gravado.", "success", map[string]any{"wms-recarregar": true})
	m.fragmento(q, "wms_detalhe", d)
}

// apontar: carimba a hora atual (da tabela ou do painel da carga).
func (m *Modulo) apontar(q *req) {
	id, ok := idDe(q)
	if !ok {
		m.falha(q, banco.ErrNaoEncontrado)
		return
	}
	chave := q.r.FormValue("campo")
	c, err := m.svc.Apontar(q.r.Context(), q.quem(), id, chave)
	if err != nil {
		m.falha(q, err)
		return
	}
	c = m.concluirSeCompleta(q.r.Context(), q.quem().Autor(), c)
	cp, _ := wms.CampoPorChave(chave)
	msg := cp.Rotulo + " apontado às " + c.Hora(chave).Format("15:04") + " · carga " + strconv.FormatInt(id, 10) + " agora em " + c.Status().Descricao() + "."
	switch {
	case c.Concluida():
		msg = cp.Rotulo + " registrada às " + c.Hora(chave).Format("15:04") + ": a carga " + strconv.FormatInt(id, 10) + " saiu da unidade com as notas e CTe completos e deixa o painel."
	case chave == "h_saida":
		msg = cp.Rotulo + " registrada às " + c.Hora(chave).Format("15:04") + ": a carga " + strconv.FormatInt(id, 10) +
			" fica no painel (a conclusão automática está suspensa até a regra do início da viagem)."
	}
	if q.r.FormValue("origem") == "detalhe" {
		d, err := m.montarDetalhe(q, id)
		if err != nil {
			m.falha(q, err)
			return
		}
		m.aviso(q, msg, "success", map[string]any{"wms-recarregar": true})
		m.fragmento(q, "wms_detalhe", d)
		return
	}
	if q.r.FormValue("origem") == "linha" {
		// A linha volta com o horário no lugar do botão; os indicadores
		// e a contagem por status são recarregados em seguida (a tabela fica).
		m.aviso(q, msg, "success", map[string]any{"wms-resumo": true})
		m.linha(q, c)
		return
	}
	q.w.Header().Set("HX-Reswap", "none")
	m.aviso(q, msg, "success", map[string]any{"wms-recarregar": true})
	q.w.WriteHeader(http.StatusOK)
}

// NovaCarga: formulário de abertura.
type NovaCarga struct {
	Campos     []CampoTela
	Unidade    string
	Hoje       string
	PodeLocais bool     // inclui locais de carregamento (quem edita o Romaneio)
	Unidades   []string // para os locais
	MaxLocais  int
}

// depoisDe põe o campo chave logo depois de ancora (as colunas novas do
// catálogo, no fim, ficam junto das que elas completam).
func depoisDe(cs []CampoTela, chave, ancora string) []CampoTela {
	for i, ct := range cs {
		if ct.Chave != chave {
			continue
		}
		resto := append(cs[:i:i], cs[i+1:]...)
		for j, r := range resto {
			if r.Chave == ancora {
				return append(append(resto[:j+1:j+1], ct), resto[j+1:]...)
			}
		}
		return cs
	}
	return cs
}

func (m *Modulo) novaForm(q *req) {
	ctx := q.r.Context()
	rg, err := m.svc.Regras(ctx, q.p)
	if err != nil {
		m.falha(q, err)
		return
	}
	if d := rg.PodeCriar(); !d.Pode {
		m.falha(q, &wms.Erro{Msg: d.Motivo})
		return
	}
	ativos, err := m.svc.B.Ativos(ctx)
	if err != nil {
		m.falha(q, err)
		return
	}
	n := NovaCarga{Unidade: q.p.Unidade, Hoje: rg.Agora.Format(wms.LayoutData)}
	if n.Unidade == "" {
		n.Unidade = rg.Cfg.UnidadePadrao
	}
	for _, cp := range wms.Gravaveis() {
		if cp.EhHora() || foraDaNovaCarga(cp.Chave) {
			continue
		}
		ct := campoTela(nil, cp, rg, ativos)
		if !ct.Pode {
			continue
		}
		switch cp.Chave {
		case "unidade":
			ct.Editar = n.Unidade
		case "data_carregamento":
			ct.Editar = n.Hoje
		case wms.CampoObservacoes:
			ct.Rotulo = "Observações do Embarque" // da unidade inicial; cada local tem as suas
		}
		n.Campos = append(n.Campos, ct)
	}
	// Pedidos (AF) logo depois do Romaneio, e o Cliente (AH) e o MI/ME (AI)
	// depois deles; Peso Máximo (AG), do Peso Pedido.
	n.Campos = depoisDe(n.Campos, wms.CampoPedidos, "romaneio")
	n.Campos = depoisDe(n.Campos, "cliente", wms.CampoPedidos)
	n.Campos = depoisDe(n.Campos, wms.CampoDestino, "cliente")
	n.Campos = depoisDe(n.Campos, "mercado", wms.CampoDestino)
	n.Campos = depoisDe(n.Campos, wms.CampoTipoCarregamento, "mercado")
	n.Campos = depoisDe(n.Campos, "peso_maximo", "volume_previsto")
	// Locais de carregamento complementares, incluídos já na Nova carga.
	n.PodeLocais, n.Unidades, n.MaxLocais = rg.Campo(nil, "romaneio").Pode, ativos[wms.ListaUnidades], wms.MaxLocais
	m.fragmento(q, "wms_nova", n)
}

func (m *Modulo) novaSalvar(q *req) {
	q.r.Body = http.MaxBytesReader(q.w, q.r.Body, 64<<10)
	if err := q.r.ParseForm(); err != nil {
		m.falha(q, err)
		return
	}
	valores := map[string]string{}
	for _, cp := range wms.Gravaveis() {
		if foraDaNovaCarga(cp.Chave) {
			continue // a Nova carga não traz os dados do transporte (janela Transporte) nem a AE
		}
		valores[cp.Chave] = q.r.PostForm.Get(cp.Chave)
	}
	// MI/ME e o Tipo de carregamento (a seção da programação impressa,
	// 30/11/2026): obrigatórios na Nova carga para quem pode preenchê-los.
	for _, ob := range []struct{ chave, msg string }{
		{"mercado", "MI/ME: escolha MI (mercado interno) ou ME (mercado externo) para abrir a carga."},
		{wms.CampoTipoCarregamento, "Tipo de Carregamento: escolha o tipo (carne com osso, caixaria...) para abrir a carga."},
	} {
		if strings.TrimSpace(valores[ob.chave]) != "" {
			continue
		}
		rg, err := m.svc.Regras(q.r.Context(), q.p)
		if err != nil {
			m.falha(q, err)
			return
		}
		if rg.Campo(nil, ob.chave).Pode {
			m.falha(q, wms.Errof("%s", ob.msg))
			return
		}
	}
	// Locais de carregamento da Nova carga (o bloco em branco é ignorado).
	f := q.r.PostForm
	us, rs, ps, os := f["local_unidade"], f["local_romaneio"], f["local_pedidos"], f["local_obs"]
	pps, pms := f["local_peso_pedido"], f["local_peso_maximo"]
	var locais []wms.Local
	for i := range us {
		l := wms.Local{Unidade: strings.TrimSpace(us[i])}
		if i < len(rs) {
			l.Romaneio = rs[i]
		}
		if i < len(ps) {
			l.Pedidos = ps[i]
		}
		if i < len(os) {
			l.Obs = os[i]
		}
		if i < len(pps) {
			l.PesoPedido = pps[i]
		}
		if i < len(pms) {
			l.PesoMaximo = pms[i]
		}
		if l.Unidade == "" && strings.TrimSpace(l.Romaneio+l.Pedidos+l.Obs+l.PesoPedido+l.PesoMaximo) == "" {
			continue
		}
		locais = append(locais, l)
	}
	// Transferência (29/11/2026): com a marca, a unidade de destino é
	// obrigatória; o Recebimento nasce nela.
	destino := ""
	if f.Get("transferencia") != "" {
		if destino = strings.TrimSpace(f.Get("unidade_destino")); destino == "" {
			m.falha(q, wms.Errof("Transferência: escolha a unidade de destino."))
			return
		}
	}
	c, err := m.svc.CriarComLocais(q.r.Context(), q.quem(), valores, locais, destino)
	if err != nil {
		m.falha(q, err)
		return
	}
	// A carga aberta não abre o painel (26/11/2026): a tabela recarrega com ela.
	msg := "Carga " + strconv.FormatInt(c.ID, 10) + " aberta."
	if len(locais) > 0 {
		msg = "Carga " + strconv.FormatInt(c.ID, 10) + " aberta, com " + strconv.Itoa(len(locais)) + " local(is) de carregamento além do inicial."
	}
	if c.UnidadeDestino != "" {
		msg += " Transferência: o recebimento já aparece em " + c.UnidadeDestino + " (aba Recebimentos)."
	}
	q.w.Header().Set("HX-Reswap", "none")
	m.aviso(q, msg, "success", map[string]any{"wms-recarregar": true, "modal-fechar": "wmsNova", "wms-carga-nova": c.ID})
	q.w.WriteHeader(http.StatusOK)
}

// TransporteTela: a janela Transporte de uma carga.
type TransporteTela struct {
	C          *wms.Carga
	Campos     []CampoTela
	PodeGravar bool
	Aviso      string // somente leitura (manutenção, edição retroativa)
}

// transporteForm: a janela Transporte (Container, placas, Motorista e o contato,
// Transportador), com o que o grupo pode alterar.
func (m *Modulo) transporteForm(q *req) {
	id, ok := idDe(q)
	if !ok {
		m.falha(q, banco.ErrNaoEncontrado)
		return
	}
	ctx := q.r.Context()
	c, err := m.svc.B.Carga(ctx, id)
	if err != nil {
		m.falha(q, err)
		return
	}
	rg, err := m.svc.Regras(ctx, q.p)
	if err != nil {
		m.falha(q, err)
		return
	}
	ativos, err := m.svc.B.Ativos(ctx)
	if err != nil {
		m.falha(q, err)
		return
	}
	t := TransporteTela{C: c}
	for _, k := range camposTransporte {
		cp, _ := wms.CampoPorChave(k)
		ct := campoTela(c, cp, rg, ativos)
		if ct.Pode {
			t.PodeGravar = true
		}
		t.Campos = append(t.Campos, ct)
	}
	switch {
	case rg.EmManutencao():
		t.Aviso = "Modo manutenção ativo: somente leitura."
	case rg.Retroativa(c) && !q.p.EhAdmin():
		t.Aviso = "Carga mais antiga que o limite de edição retroativa: somente leitura."
	case !t.PodeGravar:
		t.Aviso = "O seu grupo não altera os dados do transporte desta carga."
	}
	m.fragmento(q, "wms_transporte", t)
}

// transporteSalvar grava a janela Transporte: só os campos que a pessoa
// mudou, todos juntos (se um é recusado, nenhum é gravado).
func (m *Modulo) transporteSalvar(q *req) {
	id, ok := idDe(q)
	if !ok {
		m.falha(q, banco.ErrNaoEncontrado)
		return
	}
	q.r.Body = http.MaxBytesReader(q.w, q.r.Body, 64<<10)
	if err := q.r.ParseForm(); err != nil {
		m.falha(q, err)
		return
	}
	var ms []ops.Mudanca
	for _, k := range camposTransporte {
		vs, ok := q.r.PostForm[k]
		if !ok || len(vs) == 0 {
			continue // campo que o grupo não altera: não veio no formulário
		}
		if strings.TrimSpace(vs[0]) == strings.TrimSpace(q.r.PostForm.Get("ed_"+k)) {
			continue // não mudou
		}
		ms = append(ms, ops.Mudanca{Chave: k, Bruto: vs[0], Orig: q.r.PostForm.Get("orig_" + k)})
	}
	q.w.Header().Set("HX-Reswap", "none")
	if len(ms) == 0 {
		m.aviso(q, "Nada mudou no transporte da carga "+strconv.FormatInt(id, 10)+".", "info", map[string]any{"modal-fechar": "wmsTransporte"})
		q.w.WriteHeader(http.StatusOK)
		return
	}
	c, mudaram, err := m.svc.AlterarVarios(q.r.Context(), q.quem(), id, ms)
	if err != nil {
		m.falha(q, err)
		return
	}
	msg := "Nada mudou no transporte da carga " + strconv.FormatInt(id, 10) + "."
	if len(mudaram) > 0 {
		msg = "Transporte da carga " + strconv.FormatInt(id, 10) + " gravado: " + strings.Join(mudaram, ", ") + "."
	}
	m.aviso(q, msg, "success", map[string]any{"modal-fechar": "wmsTransporte", "wms-transporte": c.ID, "wms-resumo": true})
	q.w.WriteHeader(http.StatusOK)
}

// LocalTela: a janela de um local de carregamento complementar.
type LocalTela struct {
	C        *wms.Carga
	L        wms.Local // em branco ao incluir
	Seq      int       // 0: incluir
	Unidades []string
	Locais   []wms.Local
	Titulo   string
}

// localForm: a janela para incluir (/locais/novo) ou alterar (/locais/{seq})
// um local de carregamento complementar.
func (m *Modulo) localForm(q *req) {
	id, ok := idDe(q)
	if !ok {
		m.falha(q, banco.ErrNaoEncontrado)
		return
	}
	ctx := q.r.Context()
	c, err := m.svc.B.Carga(ctx, id)
	if err != nil {
		m.falha(q, err)
		return
	}
	rg, err := m.svc.Regras(ctx, q.p)
	if err != nil {
		m.falha(q, err)
		return
	}
	if d := rg.PodeLocais(c); !d.Pode {
		m.falha(q, &wms.Erro{Msg: d.Motivo})
		return
	}
	locais, err := m.svc.B.LocaisDe(ctx, []int64{id})
	if err != nil {
		m.falha(q, err)
		return
	}
	ativos, err := m.svc.B.Ativos(ctx)
	if err != nil {
		m.falha(q, err)
		return
	}
	t := LocalTela{C: c, Locais: locais[id], Unidades: ativos[wms.ListaUnidades]}
	if s := q.r.PathValue("seq"); s != "" {
		seq, _ := strconv.Atoi(s)
		achou := false
		for _, l := range t.Locais {
			if l.Seq == seq {
				t.L, t.Seq, achou = l, seq, true
			}
		}
		if !achou {
			m.falha(q, &wms.Erro{Msg: "Local de carregamento não encontrado: reabra a carga."})
			return
		}
	} else {
		m.falha(q, &wms.Erro{Msg: "Os locais de carregamento são incluídos na Nova carga."})
		return
	}
	t.Titulo = "Incluir local de carregamento · carga " + strconv.FormatInt(id, 10)
	if t.Seq > 0 {
		t.Titulo = "Local " + strconv.Itoa(t.Seq) + " de carregamento · carga " + strconv.FormatInt(id, 10)
	}
	m.fragmento(q, "wms_local", t)
}

func localDoForm(q *req, prefixo string) wms.Local {
	f := q.r.PostForm
	return wms.Local{Unidade: f.Get(prefixo + "unidade"), Romaneio: f.Get(prefixo + "romaneio"), Pedidos: f.Get(prefixo + "pedidos"),
		PesoPedido: f.Get(prefixo + "peso_pedido"), PesoMaximo: f.Get(prefixo + "peso_maximo")}
}

// localSalvar inclui (seq 0) ou altera um local de carregamento complementar.
func (m *Modulo) localSalvar(q *req) {
	id, ok := idDe(q)
	if !ok {
		m.falha(q, banco.ErrNaoEncontrado)
		return
	}
	q.r.Body = http.MaxBytesReader(q.w, q.r.Body, 64<<10)
	if err := q.r.ParseForm(); err != nil {
		m.falha(q, err)
		return
	}
	seq, _ := strconv.Atoi(q.r.PostForm.Get("seq"))
	if seq <= 0 {
		// Desde 26/11/2026 os locais são incluídos só na Nova carga.
		m.falha(q, &wms.Erro{Msg: "Os locais de carregamento são incluídos na Nova carga."})
		return
	}
	_, ls, err := m.svc.GravarLocal(q.r.Context(), q.quem(), id, seq, localDoForm(q, ""), localDoForm(q, "orig_"))
	if err != nil {
		m.falha(q, err)
		return
	}
	msg := "Local de carregamento gravado na carga " + strconv.FormatInt(id, 10) + "."
	if len(ls) > 0 && seq == 0 {
		msg = "Local " + strconv.Itoa(ls[len(ls)-1].Seq) + " de carregamento incluído na carga " + strconv.FormatInt(id, 10) + ": " + ls[len(ls)-1].Unidade + "."
	}
	q.w.Header().Set("HX-Reswap", "none")
	m.aviso(q, msg, "success", map[string]any{"modal-fechar": "wmsLocal", "wms-carga": id})
	q.w.WriteHeader(http.StatusOK)
}

// localRemover tira um local complementar (os seguintes sobem um número).
func (m *Modulo) localRemover(q *req) {
	id, ok := idDe(q)
	if !ok {
		m.falha(q, banco.ErrNaoEncontrado)
		return
	}
	q.r.Body = http.MaxBytesReader(q.w, q.r.Body, 64<<10)
	if err := q.r.ParseForm(); err != nil {
		m.falha(q, err)
		return
	}
	seq, _ := strconv.Atoi(q.r.PathValue("seq"))
	if _, _, err := m.svc.RemoverLocal(q.r.Context(), q.quem(), id, seq, localDoForm(q, "orig_")); err != nil {
		m.falha(q, err)
		return
	}
	q.w.Header().Set("HX-Reswap", "none")
	m.aviso(q, "Local "+strconv.Itoa(seq)+" de carregamento removido da carga "+strconv.FormatInt(id, 10)+".", "success",
		map[string]any{"modal-fechar": "wmsLocal", "wms-carga": id})
	q.w.WriteHeader(http.StatusOK)
}

func (m *Modulo) excluir(q *req) {
	id, ok := idDe(q)
	if !ok {
		m.falha(q, banco.ErrNaoEncontrado)
		return
	}
	if err := m.svc.Excluir(q.r.Context(), q.quem(), id, q.r.FormValue("motivo")); err != nil {
		m.falha(q, err)
		return
	}
	q.w.Header().Set("HX-Reswap", "none")
	m.aviso(q, "Carga "+strconv.FormatInt(id, 10)+" excluída.", "success", map[string]any{"wms-recarregar": true, "modal-fechar": "wmsCarga"})
	q.w.WriteHeader(http.StatusOK)
}

// sinal: a tela do administrador que abriu a manutenção avisa que segue aberta.
func (m *Modulo) sinal(q *req) {
	ok, err := m.svc.B.SinalManutencao(q.r.Context(), q.p.Login)
	if err != nil {
		m.falha(q, err)
		return
	}
	q.w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if ok {
		q.w.Write([]byte("ok"))
		return
	}
	q.w.Write([]byte(strings.TrimSpace("livre")))
}

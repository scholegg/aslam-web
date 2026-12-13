package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"strings"

	"aslam/internal/domain"
	"aslam/internal/ops"
	"aslam/internal/store"
)

// ─────────────────────────────────────────────────────────────
//  ADMINISTRAÇÃO → DADOS COMPLETOS: as 44 colunas de um mês, com edição
// ─────────────────────────────────────────────────────────────

type dadosMes struct {
	Comp  store.Comp
	Nome  string
	Docs  int
	Atual bool
}

type dadosAno struct {
	Ano   int
	Meses []dadosMes
}

type dadosColuna struct {
	Key, Header, Letra, Dica string
	Tipo                     string // data, num ou texto: ordem dos valores no filtro
	Calc                     bool
	SoLeitura                bool   // vem da importação: aparece, mas não se edita aqui
	Ext                      bool   // coluna de um módulo (horários do WMS), ligada pela AE
	Mascara                  string // "datahora": o editor põe / espaço e : sozinho (00/00/0000 00:00:00)
	Largura                  int    // px
}

// mascaraDataHora: colunas em que o editor da célula formata a data e a hora
// enquanto se digitam os números.
var mascaraDataHora = map[string]bool{"previsaoEntrega": true, "chegadaCliente": true, "saidaCliente": true}

type dadosLinha struct {
	ID, Versao int64
	N          int
	Celulas    []string
	Bloq       []string // por célula: motivo de não editar aqui (vazio = editável)
}

type dadosView struct {
	Anos    []dadosAno
	Comp    store.Comp
	Colunas []dadosColuna
	NLinhas int           // linhas do mês
	Corpo   template.HTML // as linhas da tabela (corpoDados)
	Largura int           // da tabela inteira, em px
	Editar  bool
	Ok      string
}

// letraColuna: 1 → A, 27 → AA (como no Excel).
func letraColuna(n int) string {
	s := ""
	for n > 0 {
		n--
		s = string(rune('A'+n%26)) + s
		n /= 26
	}
	return s
}

func dicaColuna(f domain.Field) string {
	switch f.Kind {
	case domain.KDate:
		return "dd/mm/aaaa"
	case domain.KDateTime:
		return "dd/mm/aaaa hh:mm:ss"
	case domain.KNumber:
		return "ex.: 1234,56"
	case domain.KInt:
		return "número inteiro"
	}
	return ""
}

// dadosColunas: as 44 colunas da planilha e, logo depois do campo indicado
// em cada uma, as colunas externas dos módulos (com a fonte de cada uma).
func (s *Server) dadosColunas() ([]dadosColuna, int, map[string]FonteExterna) {
	externas := map[string][]ColunaExterna{}
	dono := map[string]FonteExterna{}
	for _, fe := range s.fontesExternas() {
		for _, c := range fe.ColunasExternas() {
			externas[c.Apos] = append(externas[c.Apos], c)
			dono[c.Key] = fe
		}
	}
	cols := make([]dadosColuna, 0, len(domain.Fields)+len(dono))
	total := 56 // coluna do número da linha
	for _, f := range domain.Fields {
		w := int(f.Width*7) + 18
		if w < 70 {
			w = 70
		}
		if w > 320 {
			w = 320
		}
		tipo := "texto"
		switch f.Kind {
		case domain.KDate, domain.KDateTime:
			tipo = "data"
		case domain.KNumber, domain.KInt:
			tipo = "num"
		}
		c := dadosColuna{Key: f.Key, Header: f.Header, Letra: letraColuna(f.Col), Dica: dicaColuna(f), Tipo: tipo, Calc: f.Formula,
			SoLeitura: domain.SoLeituraNaTabela[f.Key], Largura: w}
		if mascaraDataHora[f.Key] {
			c.Mascara = "datahora"
		}
		cols = append(cols, c)
		total += w
		for _, c := range externas[f.Key] {
			cols = append(cols, dadosColuna{Key: c.Key, Header: c.Header, Letra: c.Origem, Dica: c.Dica, Tipo: c.Tipo, Ext: true, Largura: 170})
			total += 170
		}
	}
	return cols, total, dono
}

func (s *Server) handleDados(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	v := dadosView{Editar: q.Get("editar") == "1", Ok: s.lerAviso(w, r).Ok}
	comps, err := s.st.Competencias(ctx)
	if err != nil {
		s.fail(w, r, err, http.StatusInternalServerError)
		return
	}
	pedido, _ := store.ParseComp(q.Get("c"))
	for _, ci := range comps {
		if len(v.Anos) == 0 || v.Anos[len(v.Anos)-1].Ano != ci.Ano {
			v.Anos = append(v.Anos, dadosAno{Ano: ci.Ano})
		}
		a := &v.Anos[len(v.Anos)-1]
		a.Meses = append(a.Meses, dadosMes{Comp: ci.Comp, Nome: domain.MonthName(ci.Mes), Docs: ci.Docs, Atual: ci.Comp == pedido})
		if ci.Comp == pedido {
			v.Comp = pedido
		}
	}
	if v.Comp.Valid() {
		trips, err := s.st.Trips(ctx, v.Comp)
		if err != nil {
			s.fail(w, r, err, http.StatusInternalServerError)
			return
		}
		var dono map[string]FonteExterna
		v.Colunas, v.Largura, dono = s.dadosColunas()
		externos := s.valoresExternos(ctx, dono, trips)
		linhas := make([]dadosLinha, len(trips))
		for i, t := range trips {
			cel := make([]string, len(v.Colunas))
			var bloq []string
			travar := func(j int, motivo string) {
				if bloq == nil {
					bloq = make([]string, len(v.Colunas))
				}
				bloq[j] = motivo
			}
			ae := domain.AeKey(t.AutEmbarque)
			for j, c := range v.Colunas {
				if c.Ext {
					vals, ok := externos[dono[c.Key]][ae]
					switch {
					case ae == "":
						travar(j, "A linha não tem Aut. de embarque: sem ligação com o WMS.")
					case !ok:
						travar(j, "Nenhuma carga no WMS com a AE "+t.AutEmbarque+".")
					default:
						cel[j] = vals[c.Key]
					}
					continue
				}
				cel[j] = ops.TextoCelula(*domain.FieldByKey(c.Key), t)
				if m := bloqueioDaNota(t, c.Key); m != "" {
					travar(j, m)
				}
			}
			linhas[i] = dadosLinha{ID: t.ID, Versao: t.Versao, N: i + 1, Celulas: cel, Bloq: bloq}
		}
		v.NLinhas = len(linhas)
		v.Corpo = corpoDados(linhas, v.Colunas, userOf(r).Nivel("admin_dados") >= store.AcessoTotal)
	}
	s.page(w, r, "admin_dados", "Dados completos", v)
}

// escHTML escapa como o html/template (texto e valor de atributo entre
// aspas), para que corpoDados saia igual ao que o modelo escrevia.
var escHTML = strings.NewReplacer("\x00", "�", `"`, "&#34;", "&", "&amp;", "'", "&#39;", "+", "&#43;", "<", "&lt;", ">", "&gt;")

// acoesLinhaDados: os botões Duplicar e Excluir no número da linha (só com
// acesso total; aparecem na edição).
var acoesLinhaDados = `<span class="acoes"><button type="button" data-dup title="Duplicar linha" aria-label="Duplicar linha">` + string(iconSVG("copiar")) +
	`</button><button type="button" data-del title="Excluir linha" aria-label="Excluir linha">` + string(iconSVG("lixeira")) + `</button></span>`

// corpoDados: as <tr> da tabela, escritas aqui e não no modelo HTML. Um mês
// cheio passa de 50 mil células, e o modelo gastava quase todo o tempo da
// página (cerca de 240 ms de CPU em março de 2026) avaliando cada célula. O
// HTML é o mesmo que o modelo gerava: TestCorpoDadosIgualAoModelo compara.
func corpoDados(linhas []dadosLinha, cols []dadosColuna, acoes bool) template.HTML {
	if len(linhas) == 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(len(linhas) * (len(cols)*20 + 800))
	for k, l := range linhas {
		if k > 0 {
			b.WriteString("\n                ")
		}
		b.WriteString(`<tr data-id="`)
		b.WriteString(strconv.FormatInt(l.ID, 10))
		b.WriteString(`" data-versao="`)
		b.WriteString(strconv.FormatInt(l.Versao, 10))
		b.WriteString(`"><td class="rn"><span class="n">`)
		b.WriteString(strconv.Itoa(l.N))
		b.WriteString(`</span>`)
		if acoes {
			b.WriteString(acoesLinhaDados)
		}
		b.WriteString(`</td>`)
		for i, c := range l.Celulas {
			b.WriteString(`<td`)
			switch {
			case cols[i].Calc:
				b.WriteString(` class="calc"`)
			case cols[i].SoLeitura:
				b.WriteString(` class="ro"`)
			case l.Bloq != nil && l.Bloq[i] != "":
				b.WriteString(` class="bloq" title="`)
				escHTML.WriteString(&b, l.Bloq[i])
				b.WriteByte('"')
			}
			b.WriteByte('>')
			escHTML.WriteString(&b, c)
			b.WriteString(`</td>`)
		}
		b.WriteString(`</tr>`)
	}
	return template.HTML(b.String())
}

// bloqueioDaNota: peso e autorização ficam na nota; numa linha com várias
// notas (ou sem Documento) eles se editam em Dados Fiscais.
func bloqueioDaNota(t *domain.Trip, key string) string {
	if !domain.CamposDaNota[key] || t.NotasTotal == 1 {
		return ""
	}
	if t.NotasTotal == 0 {
		return "A linha não tem Documento (número da nota): informe o Documento primeiro."
	}
	return fmt.Sprintf("Esta linha tem %d notas: edite nota a nota em Administração → Dados Fiscais.", t.NotasTotal)
}

// valoresExternos: os valores das colunas externas das AEs do mês, por
// fonte. Uma fonte com erro fica vazia (a tabela abre do mesmo jeito).
func (s *Server) valoresExternos(ctx context.Context, dono map[string]FonteExterna, trips []*domain.Trip) map[FonteExterna]map[string]map[string]string {
	out := map[FonteExterna]map[string]map[string]string{}
	if len(dono) == 0 {
		return out
	}
	var aes []string
	for _, t := range trips {
		if t.AutEmbarque != "" {
			aes = append(aes, t.AutEmbarque)
		}
	}
	for _, fe := range dono {
		if _, feito := out[fe]; feito {
			continue
		}
		vals, err := fe.ValoresExternos(ctx, aes)
		if err != nil {
			s.logf("Dados completos: colunas externas: %v", err)
			vals = map[string]map[string]string{}
		}
		out[fe] = vals
	}
	return out
}

// Corpo do POST /admin/dados/gravar (JSON enviado pela tela).
type dadosGravarReq struct {
	Comp    string `json:"comp"`
	Edicoes []struct {
		ID    int64  `json:"id"`
		Campo string `json:"campo"`
		Valor string `json:"valor"`
		Orig  string `json:"orig"`
	} `json:"edicoes"`
	Novas []struct {
		Tmp     string            `json:"tmp"`
		Apos    int64             `json:"apos"`
		Origem  int64             `json:"origem"`
		Valores map[string]string `json:"valores"`
	} `json:"novas"`
	Exclusoes []struct {
		ID     int64 `json:"id"`
		Versao int64 `json:"versao"`
	} `json:"exclusoes"`
}

type dadosGravarResp struct {
	Ok    bool             `json:"ok"`
	Msg   string           `json:"msg"`
	Erros []ops.TabelaErro `json:"erros,omitempty"`
}

func (s *Server) handleDadosGravar(w http.ResponseWriter, r *http.Request) {
	responder := func(status int, resp dadosGravarResp) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(resp)
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<20)
	var req dadosGravarReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		responder(http.StatusBadRequest, dadosGravarResp{Msg: "Não foi possível ler as alterações enviadas. Recarregue a página."})
		return
	}
	comp, ok := store.ParseComp(req.Comp)
	if !ok || !comp.Valid() {
		responder(http.StatusBadRequest, dadosGravarResp{Msg: "Competência inválida."})
		return
	}
	if (len(req.Novas) > 0 || len(req.Exclusoes) > 0) && !userOf(r).Pode("admin_dados", store.AcessoTotal) {
		responder(http.StatusForbidden, dadosGravarResp{Msg: "Incluir e excluir linhas exige acesso total em Dados completos."})
		return
	}
	g := ops.TabelaGravacao{Comp: comp}
	// Colunas externas (horários do WMS): vão para o banco do módulo.
	_, _, dono := s.dadosColunas()
	porFonte := map[FonteExterna][]EdicaoExterna{}
	var ordemFontes []FonteExterna
	var errosExt ops.ErrosTabela
	for _, e := range req.Edicoes {
		fe, ok := dono[e.Campo]
		if !ok {
			g.Edicoes = append(g.Edicoes, ops.TabelaEdicao{ID: e.ID, Campo: e.Campo, Valor: e.Valor, Orig: e.Orig})
			continue
		}
		t, err := s.st.Trip(r.Context(), e.ID)
		if err != nil || t.Ano != comp.Ano || t.Mes != comp.Mes {
			errosExt = append(errosExt, ops.TabelaErro{ID: e.ID, Msg: "Esta linha não existe mais neste mês. Recarregue a tabela."})
			continue
		}
		if _, visto := porFonte[fe]; !visto {
			ordemFontes = append(ordemFontes, fe)
		}
		porFonte[fe] = append(porFonte[fe], EdicaoExterna{ID: e.ID, AE: t.AutEmbarque, Key: e.Campo, Valor: e.Valor, Orig: e.Orig})
	}
	for _, n := range req.Novas {
		for k := range n.Valores {
			if _, ext := dono[k]; ext {
				delete(n.Valores, k) // linha nova ainda não tem carga no WMS
			}
		}
		g.Novas = append(g.Novas, ops.TabelaNova{Tmp: n.Tmp, Apos: n.Apos, Origem: n.Origem, Valores: n.Valores})
	}
	for _, x := range req.Exclusoes {
		g.Exclusoes = append(g.Exclusoes, ops.TabelaExclusao{ID: x.ID, Versao: x.Versao})
	}
	u, cid := userOf(r), clientID(r)
	gravarExternos := func(simular bool) (int, error) {
		total := 0
		for _, fe := range ordemFontes {
			eds := porFonte[fe]
			n, errs, err := fe.GravarExternos(r.Context(), u, cid, eds, simular)
			if err != nil {
				return total, err
			}
			for i, msg := range errs {
				errosExt = append(errosExt, ops.TabelaErro{ID: eds[i].ID, Campo: eds[i].Key, Msg: msg})
			}
			total += n
		}
		return total, nil
	}
	if _, err := gravarExternos(true); err != nil {
		code := errorCode()
		s.logf("ERRO [%s] conferir colunas externas %s: %v", code, comp, err)
		responder(http.StatusInternalServerError, dadosGravarResp{Msg: "Erro interno ao gravar (código " + code + "). Nada foi gravado."})
		return
	}
	if len(errosExt) > 0 {
		responder(http.StatusUnprocessableEntity, dadosGravarResp{Msg: "Nada foi gravado: corrija as células marcadas e grave de novo.", Erros: errosExt})
		return
	}
	res, err := ops.GravarTabela(r.Context(), s.st, actorOf(r), g)
	if err == nil && len(ordemFontes) > 0 {
		// Já conferidas: só falha se alguém mudou o WMS neste meio-tempo.
		n, errExt := gravarExternos(false)
		res.Externas = n
		if errExt != nil || len(errosExt) > 0 {
			if errExt != nil {
				s.logf("ERRO gravar colunas externas %s: %v", comp, errExt)
			}
			responder(http.StatusUnprocessableEntity, dadosGravarResp{Msg: "As células da planilha foram gravadas, mas os horários do WMS marcados não: recarregue a tabela e confira.", Erros: errosExt})
			return
		}
	}
	var erros ops.ErrosTabela
	switch {
	case errors.As(err, &erros):
		responder(http.StatusUnprocessableEntity, dadosGravarResp{Msg: "Nada foi gravado: corrija as células marcadas e grave de novo.", Erros: erros})
	case err != nil && ops.IsUserError(err):
		responder(http.StatusUnprocessableEntity, dadosGravarResp{Msg: err.Error()})
	case err != nil:
		code := errorCode()
		s.logf("ERRO [%s] gravar tabela %s: %v", code, comp, err)
		responder(http.StatusInternalServerError, dadosGravarResp{Msg: "Erro interno ao gravar (código " + code + "). Nada foi gravado."})
	default:
		msg := strings.TrimSpace(res.Mensagem())
		s.avisar(w, msg, "") // a página recarregada mostra o aviso
		responder(http.StatusOK, dadosGravarResp{Ok: true, Msg: msg})
	}
}

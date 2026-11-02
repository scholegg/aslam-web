// Package opentech é o cliente do Web Service da OpenTech (SIL/GR): SOAP
// 1.1 sobre o ASMX, com a chave de acesso do sgrLogin guardada e renovada
// quando a OpenTech a recusa. Só os métodos de leitura que o rastreio usa:
// posição da frota, trilha do veículo e km percorrido por viagem (AE).
// A documentação resumida está em docs/opentech-api.md.
package opentech

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"aslam/internal/domain"
)

// URLProducao: endereço de produção do Web Service.
const URLProducao = "https://ws.opentechgr.com.br/sgropentech/sgropentech.asmx"

// Namespace dos métodos (o padrão dos serviços ASMX).
const Namespace = "http://tempuri.org/"

// Config: acesso ao Web Service. PAS e Cliente zerados: o cliente usa o
// primeiro PAS do usuário e a primeira empresa desse PAS.
type Config struct {
	URL                     string
	Usuario, Senha, Dominio string
	PAS, Cliente            int
	Timeout                 time.Duration
}

// Cliente do Web Service. Seguro para uso concorrente.
type Cliente struct {
	cfg  Config
	http *http.Client

	mu      sync.Mutex
	chave   string
	pas     int
	cliente int

	vmu   sync.Mutex
	veics map[string]int // placa → código do veículo (sgrConsultaVeic)

	// As respostas em lote que a sincronização do painel e o rastreio usam
	// na mesma consulta (validadeLote).
	rmu         sync.Mutex
	restantes   []Restante // a última resposta do sgrRetornaDocumentosReferenciaTempo
	restantesEm time.Time
	relacao     []AEResumo // a última relação de AEs (RelacaoAEs)
	relacaoEm   time.Time
}

// Novo monta o cliente (não conecta: o login acontece na primeira chamada).
func Novo(cfg Config) *Cliente {
	if cfg.URL == "" {
		cfg.URL = URLProducao
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = 60 * time.Second
	}
	return &Cliente{cfg: cfg, http: &http.Client{Timeout: cfg.Timeout}, pas: cfg.PAS, cliente: cfg.Cliente}
}

// Erro devolvido pela OpenTech (ReturnDescription ou SOAP Fault).
type Erro struct {
	Metodo, Msg string
}

func (e *Erro) Error() string { return "OpenTech " + e.Metodo + ": " + e.Msg }

// Linha: uma linha de tabela do ReturnDataset, pelos nomes das colunas em
// maiúsculas (VLLAT, CDVIAG...).
type Linha map[string]string

// Resultado: o sgrData de uma chamada.
type Resultado struct {
	Linhas    []Linha            // linhas da primeira tabela do dataset
	Tabelas   map[string][]Linha // todas as tabelas, pelo nome (sgrViagem, sgrDocumentos...)
	Descricao string             // ReturnDescription
	ID        string             // ReturnID
	Chave     string             // ReturnKey
}

// Param: um parâmetro do método, na ordem do WSDL.
type Param struct {
	Nome  string
	Valor any // string, int, float64 ou time.Time
}

func fmtValor(v any) string {
	switch x := v.(type) {
	case time.Time:
		return x.In(domain.Loc).Format("2006-01-02T15:04:05")
	case int:
		return strconv.Itoa(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	}
	return fmt.Sprint(v)
}

// Chamar executa um método e devolve o sgrData, sem interpretar a descrição.
func (c *Cliente) Chamar(ctx context.Context, metodo string, params ...Param) (*Resultado, error) {
	var corpo bytes.Buffer
	corpo.WriteString(`<?xml version="1.0" encoding="utf-8"?>` +
		`<soap:Envelope xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xmlns:xsd="http://www.w3.org/2001/XMLSchema" xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/">` +
		`<soap:Body><` + metodo + ` xmlns="` + Namespace + `">`)
	for _, p := range params {
		corpo.WriteString("<" + p.Nome + ">")
		xml.EscapeText(&corpo, []byte(fmtValor(p.Valor)))
		corpo.WriteString("</" + p.Nome + ">")
	}
	corpo.WriteString(`</` + metodo + `></soap:Body></soap:Envelope>`)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.URL, &corpo)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "text/xml; charset=utf-8")
	req.Header.Set("SOAPAction", `"`+Namespace+metodo+`"`)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("OpenTech %s: %w", metodo, err)
	}
	defer resp.Body.Close()
	dados, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, fmt.Errorf("OpenTech %s: %w", metodo, err)
	}
	res, falha, err := lerResposta(dados)
	if falha != "" {
		return nil, &Erro{metodo, falha}
	}
	if err != nil {
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("OpenTech %s: HTTP %d", metodo, resp.StatusCode)
		}
		return nil, fmt.Errorf("OpenTech %s: resposta ilegível: %w", metodo, err)
	}
	return res, nil
}

type respostaSOAP struct {
	Body struct {
		Fault *struct {
			Code   string `xml:"faultcode"`
			String string `xml:"faultstring"`
		} `xml:"Fault"`
		Metodo struct {
			Result struct {
				Dataset struct {
					XML []byte `xml:",innerxml"`
				} `xml:"ReturnDataset"`
				Descricao string `xml:"ReturnDescription"`
				ID        string `xml:"ReturnID"`
				Chave     string `xml:"ReturnKey"`
			} `xml:",any"`
		} `xml:",any"`
	} `xml:"Body"`
}

// lerResposta lê o envelope; falha é o texto do SOAP Fault.
func lerResposta(dados []byte) (*Resultado, string, error) {
	var env respostaSOAP
	if err := xml.Unmarshal(dados, &env); err != nil {
		return nil, "", err
	}
	if f := env.Body.Fault; f != nil {
		msg := strings.TrimSpace(f.String)
		if msg == "" {
			msg = strings.TrimSpace(f.Code)
		}
		return nil, msg, nil
	}
	r := env.Body.Metodo.Result
	linhas, tabelas, err := lerDataset(r.Dataset.XML)
	if err != nil {
		return nil, "", err
	}
	return &Resultado{Linhas: linhas, Tabelas: tabelas, Descricao: strings.TrimSpace(r.Descricao), ID: strings.TrimSpace(r.ID), Chave: strings.TrimSpace(r.Chave)}, "", nil
}

// lerDataset lê o DataSet .NET (xs:schema + diffgr:diffgram): as linhas de
// cada tabela do NewDataSet (coluna → texto), pelo nome da tabela, e as da
// primeira tabela à parte. O esquema é ignorado.
func lerDataset(x []byte) ([]Linha, map[string][]Linha, error) {
	if len(bytes.TrimSpace(x)) == 0 {
		return nil, nil, nil
	}
	d := xml.NewDecoder(bytes.NewReader(x))
	var (
		primeira string
		tabelas  = map[string][]Linha{}
		tabela   string
		prof     int // profundidade relativa ao diffgram (0 = fora)
		linha    Linha
		coluna   string
		texto    strings.Builder
		noDiff   bool
	)
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return tabelas[primeira], tabelas, nil
		}
		if err != nil {
			return nil, nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			nome := t.Name.Local
			if !noDiff {
				switch nome {
				case "schema":
					if err := d.Skip(); err != nil {
						return nil, nil, err
					}
				case "diffgram":
					noDiff, prof = true, 0
				}
				continue
			}
			prof++
			switch prof {
			case 1: // NewDataSet
			case 2: // linha de uma tabela
				if nome == "before" || nome == "errors" { // trechos do diffgram, não são linhas
					if err := d.Skip(); err != nil {
						return nil, nil, err
					}
					prof--
					continue
				}
				if primeira == "" {
					primeira = nome
				}
				tabela, linha = nome, Linha{}
			case 3:
				coluna = strings.ToUpper(nome)
				texto.Reset()
			}
		case xml.CharData:
			if noDiff && prof == 3 {
				texto.Write(t)
			}
		case xml.EndElement:
			if !noDiff {
				continue
			}
			switch prof {
			case 0:
				noDiff = false
				continue
			case 2:
				if linha != nil {
					tabelas[tabela] = append(tabelas[tabela], linha)
				}
				linha = nil
			case 3:
				if linha != nil {
					linha[coluna] = strings.TrimSpace(texto.String())
				}
			}
			prof--
		}
	}
}

// ─────────────────────────────────────────────────────────────
//  LOGIN E CONTEXTO (PAS e cliente)
// ─────────────────────────────────────────────────────────────

func chaveInvalida(desc string) bool {
	d := strings.ToLower(desc)
	return strings.Contains(d, "chave") && (strings.Contains(d, "inválida") || strings.Contains(d, "invalida") || strings.Contains(d, "expirada"))
}

// semDados: descrição que só diz que não há linhas (não é erro).
func semDados(desc string) bool {
	d := strings.ToLower(desc)
	return strings.Contains(d, "não foram encontrad") || strings.Contains(d, "nao foram encontrad") ||
		strings.Contains(d, "nenhum") || strings.Contains(d, "não existe") || strings.Contains(d, "nao existe")
}

// contexto devolve a chave, o PAS e o cliente, com login se preciso.
func (c *Cliente) contexto(ctx context.Context, renovar bool) (string, int, int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if renovar {
		c.chave = ""
	}
	if c.chave == "" {
		r, err := c.Chamar(ctx, "sgrLogin", Param{"usuario", c.cfg.Usuario}, Param{"senha", c.cfg.Senha}, Param{"dominio", c.cfg.Dominio})
		if err != nil {
			return "", 0, 0, err
		}
		if r.Chave == "" {
			msg := r.Descricao
			if msg == "" {
				msg = "login sem chave de acesso"
			}
			return "", 0, 0, &Erro{"sgrLogin", msg}
		}
		c.chave = r.Chave
	}
	if c.pas == 0 {
		r, err := c.Chamar(ctx, "sgrListaPASUsuario", Param{"chaveacesso", c.chave})
		if err != nil {
			return "", 0, 0, err
		}
		if c.pas = primeiroCodigo(r.Linhas, "CDPAS"); c.pas == 0 {
			return "", 0, 0, &Erro{"sgrListaPASUsuario", descOu(r.Descricao, "nenhum PAS para o usuário")}
		}
	}
	if c.cliente == 0 {
		r, err := c.Chamar(ctx, "sgrListaEmpresasPASUsuario", Param{"chaveacesso", c.chave}, Param{"cdpas", c.pas})
		if err != nil {
			return "", 0, 0, err
		}
		if c.cliente = primeiroCodigo(r.Linhas, "CDCLI"); c.cliente == 0 {
			return "", 0, 0, &Erro{"sgrListaEmpresasPASUsuario", descOu(r.Descricao, "nenhuma empresa no PAS")}
		}
	}
	return c.chave, c.pas, c.cliente, nil
}

func descOu(desc, padrao string) string {
	if desc != "" {
		return desc
	}
	return padrao
}

func primeiroCodigo(ls []Linha, col string) int {
	for _, l := range ls {
		if n, err := strconv.Atoi(l[col]); err == nil && n > 0 {
			return n
		}
	}
	return 0
}

// consultar chama um método de leitura com chave, PAS e cliente (nessa
// ordem, antes de params), renovando a chave uma vez se a OpenTech a
// recusar. Descrição sem linhas que não seja "nada encontrado" é erro.
func (c *Cliente) consultar(ctx context.Context, metodo string, params ...Param) ([]Linha, error) {
	r, err := c.consultarTudo(ctx, metodo, params...)
	if err != nil {
		return nil, err
	}
	return r.Linhas, nil
}

// consultarTudo: como consultar, com todas as tabelas do dataset.
func (c *Cliente) consultarTudo(ctx context.Context, metodo string, params ...Param) (*Resultado, error) {
	for tentativa := 0; ; tentativa++ {
		chave, pas, cli, err := c.contexto(ctx, tentativa > 0)
		if err != nil {
			return nil, err
		}
		ps := append([]Param{{"chaveacesso", chave}, {"cdpas", pas}, {"cdcliente", cli}}, params...)
		r, err := c.Chamar(ctx, metodo, ps...)
		if err != nil {
			return nil, err
		}
		if chaveInvalida(r.Descricao) && tentativa == 0 {
			continue
		}
		if len(r.Linhas) == 0 && r.Descricao != "" && !semDados(r.Descricao) && !strings.EqualFold(r.Descricao, "ok") {
			return nil, &Erro{metodo, r.Descricao}
		}
		return r, nil
	}
}

// ─────────────────────────────────────────────────────────────
//  MÉTODOS DO RASTREIO
// ─────────────────────────────────────────────────────────────

// Posicao: um ponto do veículo.
type Posicao struct {
	AE         string // CDVIAG (vazio: veículo sem viagem)
	Placa      string // cavalo, sem hífen
	Em         time.Time
	Lat, Lng   float64
	Velocidade *float64 // km/h, quando a OpenTech informa
	Referencia string   // texto da posição (POSICAO da frota, DISTANCIA da trilha)
}

// ufs: as siglas dos estados, para conferir a cidade de referência.
var ufs = map[string]bool{"AC": true, "AL": true, "AM": true, "AP": true, "BA": true, "CE": true, "DF": true, "ES": true, "GO": true,
	"MA": true, "MG": true, "MS": true, "MT": true, "PA": true, "PB": true, "PE": true, "PI": true, "PR": true, "RJ": true, "RN": true,
	"RO": true, "RR": true, "RS": true, "SC": true, "SE": true, "SP": true, "TO": true}

// distanciaRef: o fim do texto da posição (" À UMA DISTÂNCIA DE 3,381 KM (S)",
// ou em minúsculas no sgrRetornaDocumentosReferenciaTempo).
var distanciaRef = regexp.MustCompile(`(?i)\s+[àa]\s+uma\s+dist[âa]ncia\b`)

// CidadeReferencia: a cidade e a UF do texto da posição da OpenTech
// ("<referência> - CIDADE/UF À UMA DISTÂNCIA DE X KM (S)"): o trecho antes
// da distância, depois do último " - ". "MIGUEL ANTONIO DE OLIVEIRA AMPERE
// M E - AMPERE/PR À UMA DISTÂNCIA DE 3,381 KM" → "AMPERE/PR". Texto sem
// cidade (só o nome do cliente, "MINERVA S.A", por exemplo): vazio; o Mapa
// mostra o texto.
func CidadeReferencia(texto string) string {
	s := texto
	if loc := distanciaRef.FindStringIndex(s); loc != nil {
		s = s[:loc[0]]
	}
	if i := strings.LastIndex(s, " - "); i >= 0 {
		s = s[i+3:]
	}
	i := strings.LastIndex(s, "/")
	if i < 0 {
		return ""
	}
	cidade := strings.Join(strings.Fields(s[:i]), " ")
	uf := strings.ToUpper(strings.TrimSpace(s[i+1:]))
	if cidade == "" || !ufs[uf] || strings.ContainsAny(cidade, "/0123456789") {
		return ""
	}
	return strings.ToUpper(cidade) + "/" + uf
}

// PosicaoFrota: a posição atual de cada veículo, com a AE em andamento
// (sgrRetornaPosicaoFrota, posicaoatual = 1).
func (c *Cliente) PosicaoFrota(ctx context.Context) ([]Posicao, error) {
	ls, err := c.consultar(ctx, "sgrRetornaPosicaoFrota", Param{"dtposicao", domain.Now()}, Param{"posicaoatual", 1})
	if err != nil {
		return nil, err
	}
	var out []Posicao
	for _, l := range ls {
		p, ok := posicao(l, "DTPOSICAO")
		if !ok {
			continue
		}
		p.Placa = Placa(l["NRPLACACAVALO"])
		p.Referencia = l["POSICAO"]
		out = append(out, p)
	}
	return out, nil
}

// Situações da AE na OpenTech (FLSITUACAO).
const (
	AENova        = 0
	AEEmAndamento = 1
	AEEncerrada   = 2
	AECancelada   = 3
)

// SituacaoAE: a situação da AE, o fim, a ignição do veículo, o cavalo e o
// km percorrido (sgrRetornaAEV3, tabela sgrViagem).
type SituacaoAE struct {
	Codigo       int
	Descricao    string
	Fim          *time.Time
	Ignicao      string   // "Ligado", "Desligado"... (vazio: não informada)
	Placa        string   // NRPLACACAVALO
	KmPercorrido *float64 // vlKMPercorrido (fora da documentação), em km: o do sgrRetornaQuilometragemVeiculo da AE, arredondado a 10 m
}

// SituacaoDaAE consulta a AE na OpenTech (sgrRetornaAEV3).
func (c *Cliente) SituacaoDaAE(ctx context.Context, ae string) (*SituacaoAE, error) {
	n, err := strconv.Atoi(strings.TrimSpace(ae))
	if err != nil || n <= 0 {
		return nil, &Erro{"sgrRetornaAEV3", "AE " + ae + " não é um número de viagem da OpenTech"}
	}
	r, err := c.consultarTudo(ctx, "sgrRetornaAEV3", Param{"cdviag", n})
	if err != nil {
		return nil, err
	}
	ls := r.Tabelas["sgrViagem"]
	if len(ls) == 0 {
		ls = r.Linhas
	}
	if len(ls) == 0 {
		return nil, &Erro{"sgrRetornaAEV3", descOu(r.Descricao, "AE "+ae+" não encontrada")}
	}
	l := ls[0]
	cod, err := strconv.Atoi(l["FLSITUACAO"])
	if err != nil {
		return nil, &Erro{"sgrRetornaAEV3", "AE " + ae + " sem situação"}
	}
	s := &SituacaoAE{Codigo: cod, Descricao: l["DSFLSITUACAO"], Ignicao: l["DSIGNICAO"], Placa: Placa(l["NRPLACACAVALO"])}
	if fim, ok := Data(l["DTFIM"]); ok {
		s.Fim = &fim
	}
	if km, ok := numero(l["VLKMPERCORRIDO"]); ok {
		s.KmPercorrido = &km
	}
	if s.Ignicao == "" {
		switch l["FLIGNICAO"] {
		case "1":
			s.Ignicao = "Ligado"
		case "0":
			s.Ignicao = "Desligado"
		}
	}
	return s, nil
}

// AEsEmAndamento: as AEs em andamento na OpenTech. Com a relação de AEs da
// sincronização do painel desta consulta (RelacaoAEs, que traz a situação de
// cada uma), sem chamada; senão, numa chamada
// (sgrRelRelacaoAutorizacaoEmbarqueV2 só com flAndamento; a previsão de
// início entre 180 dias atrás e 30 dias à frente). Em produção, todas as que
// a lista traz estão em andamento no sgrRetornaAEV3, e as duas listas
// trouxeram as mesmas 74 AEs (31/10/2026).
func (c *Cliente) AEsEmAndamento(ctx context.Context) (map[string]bool, error) {
	c.rmu.Lock()
	rel, em := c.relacao, c.relacaoEm
	c.rmu.Unlock()
	if rel != nil && time.Since(em) < validadeLote {
		out := map[string]bool{}
		for _, a := range rel {
			if strings.Contains(strings.ToUpper(a.Situacao), "ANDAMENTO") {
				out[a.AE] = true
			}
		}
		return out, nil
	}
	agora := domain.Now()
	ls, err := c.consultar(ctx, "sgrRelRelacaoAutorizacaoEmbarqueV2", Param{"nrAE", 0}, Param{"cdCidadeOrigem", 0}, Param{"cdCidadeDestino", 0},
		Param{"cdMot1", 0}, Param{"cdCavalo", 0}, Param{"cdCarreta1", 0}, Param{"cdCarreta2", 0},
		Param{"flAndamento", true}, Param{"flAguardandoIni", false}, Param{"flConcluida", false}, Param{"flCancelada", false},
		Param{"dtPrevInicio", agora.AddDate(0, 0, -180)}, Param{"dtPrevFim", agora.AddDate(0, 0, 30)}, Param{"flVinculo", ""})
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, l := range ls {
		if n, err := strconv.Atoi(strings.TrimSpace(l["NRAE"])); err == nil && n > 0 {
			out[strconv.Itoa(n)] = true
		}
	}
	return out, nil
}

// DesviosDeRota: as AEs com desvio de rota registrado pela central de
// rastreamento a partir de desde (sgrRelNaoConformidades, os tipos com
// "DESVIO DE ROTA" no nome: DESVIO DE ROTA, código 58, e INFORMATIVO -
// DESVIO DE ROTA, 1345), com o horário do registro mais recente. Uma
// chamada para o período (13 a 16 s em produção, 01/11/2026). A OpenTech
// não tem o "em desvio agora" nem informa a volta à rota: só o registro.
func (c *Cliente) DesviosDeRota(ctx context.Context, desde, ate time.Time) (map[string]time.Time, error) {
	ls, err := c.consultar(ctx, "sgrRelNaoConformidades", Param{"cdViag", 0}, Param{"cdMot", 0}, Param{"cdVeic", 0}, Param{"cdTpNConf", 0},
		Param{"dtIni", desde}, Param{"dtFim", ate})
	if err != nil {
		return nil, err
	}
	out := map[string]time.Time{}
	for _, l := range ls {
		if !strings.Contains(strings.ToUpper(l["DSTIPONCONF"]), "DESVIO DE ROTA") {
			continue
		}
		ae := aeDe(l["CDVIAG"])
		em, ok := Data(l["DTNCONF"])
		if ae == "" || !ok || em.Before(desde) {
			continue
		}
		if em.After(out[ae]) {
			out[ae] = em
		}
	}
	return out, nil
}

// UltimaPosicao: a última posição do veículo (sgrRetornaUltimaPosicaoVeiculo);
// nil quando a OpenTech não tem posição da placa.
func (c *Cliente) UltimaPosicao(ctx context.Context, placa string) (*Posicao, error) {
	ls, err := c.consultar(ctx, "sgrRetornaUltimaPosicaoVeiculo", Param{"nrplaca", Placa(placa)})
	if err != nil {
		return nil, err
	}
	var ult *Posicao
	for _, l := range ls {
		p, ok := posicao(l, "DTPOSICAO")
		if !ok || (ult != nil && !p.Em.After(ult.Em)) {
			continue
		}
		p.Placa = Placa(placa)
		ult = &p
	}
	return ult, nil
}

// codigoVeiculo: o código do veículo na OpenTech (sgrConsultaVeic),
// guardado por placa enquanto o servidor roda.
func (c *Cliente) codigoVeiculo(ctx context.Context, placa string) (int, error) {
	placa = Placa(placa)
	c.vmu.Lock()
	cod, ok := c.veics[placa]
	c.vmu.Unlock()
	if ok {
		return cod, nil
	}
	ls, err := c.consultar(ctx, "sgrConsultaVeic", Param{"cdpaisorigem", 1}, Param{"nrplaca", placa})
	if err != nil {
		return 0, err
	}
	if cod = primeiroCodigo(ls, "CDVEIC"); cod == 0 {
		return 0, &Erro{"sgrConsultaVeic", "veículo " + placa + " não encontrado"}
	}
	c.vmu.Lock()
	if c.veics == nil {
		c.veics = map[string]int{}
	}
	c.veics[placa] = cod
	c.vmu.Unlock()
	return cod, nil
}

// Trilha: as posições do veículo na viagem (AE) desde a data até agora, em
// ordem cronológica, com a velocidade e a cidade de referência de cada uma
// (sgrRelHistViagem com Cidade: o histórico do período numa chamada só,
// DISTANCIA "1639 - NOVA ERA/MG À UMA DISTÂNCIA DE 1,463 KM (S)"; o
// sgrRetornaPosicaoVeiculo devolve só uns 5 minutos a partir da data). ae
// vazio: o veículo em qualquer viagem.
func (c *Cliente) Trilha(ctx context.Context, placa, ae string, desde time.Time) ([]Posicao, error) {
	veic, err := c.codigoVeiculo(ctx, placa)
	if err != nil {
		return nil, err
	}
	viag, _ := strconv.Atoi(strings.TrimSpace(ae))
	ls, err := c.consultar(ctx, "sgrRelHistViagem", Param{"cdVeic", veic}, Param{"cdCarreta1", 0}, Param{"cdViag", viag},
		Param{"nrControleCarga", ""}, Param{"Cidade", true}, Param{"PtoApoio", false}, Param{"PtoRef", false},
		Param{"DtInicial", desde}, Param{"DtFinal", domain.Now()}, Param{"cdtransp", 0})
	if err != nil {
		return nil, err
	}
	var out []Posicao
	for _, l := range ls {
		p, ok := posicao(l, "DTPOS")
		if !ok {
			continue
		}
		p.Placa = Placa(placa)
		if v, ok := numero(l["VLVELOCIDADE"]); ok {
			p.Velocidade = &v
		}
		p.Referencia = strings.TrimSpace(l["DISTANCIA"])
		out = append(out, p)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Em.Before(out[j].Em) })
	return out, nil
}

// KmPercorrido: km rodado pelo veículo em cada viagem (AE) do período,
// pela OpenTech (sgrRetornaQuilometragemVeiculo, que devolve metros).
func (c *Cliente) KmPercorrido(ctx context.Context, placa string, ini, fim time.Time) (map[string]float64, error) {
	ls, err := c.consultar(ctx, "sgrRetornaQuilometragemVeiculo", Param{"nrplaca", Placa(placa)}, Param{"dtini", ini}, Param{"dtfim", fim})
	if err != nil {
		return nil, err
	}
	out := map[string]float64{}
	for _, l := range ls {
		m, ok := numero(l["VLKMPERCORRIDO"])
		if !ok {
			continue
		}
		out[domain.AeKey(l["VIAGEM"])] += m / 1000
	}
	return out, nil
}

func posicao(l Linha, colData string) (Posicao, bool) {
	lat, ok1 := numero(l["VLLAT"])
	lng, ok2 := numero(l["VLLONG"])
	em, ok3 := Data(l[colData])
	if !ok1 || !ok2 || !ok3 || (lat == 0 && lng == 0) {
		return Posicao{}, false
	}
	ae := domain.AeKey(l["CDVIAG"])
	if ae == "0" {
		ae = ""
	}
	return Posicao{AE: ae, Em: em, Lat: lat, Lng: lng}, true
}

// Placa: "ABC-1D23" → "ABC1D23".
func Placa(s string) string {
	s = strings.ToUpper(s)
	return strings.Map(func(r rune) rune {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}
		return -1
	}, s)
}

func numero(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	if strings.Contains(s, ",") && !strings.Contains(s, ".") {
		s = strings.Replace(s, ",", ".", 1)
	}
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil
}

// Data lê as datas do DataSet ("2026-10-29T10:15:00-03:00", com ou sem
// fuso e frações; sem fuso vale o horário de Brasília).
func Data(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, true
	}
	for _, l := range []string{"2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05", "2006-01-02T15:04", "2006-01-02 15:04", "02/01/2006 15:04:05", "02/01/2006 15:04"} {
		if t, err := time.ParseInLocation(l, s, domain.Loc); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// ErrSemCredenciais: usuário, senha ou domínio da OpenTech faltando.
var ErrSemCredenciais = errors.New("credenciais da OpenTech não configuradas")

// Validar confere se a configuração tem o necessário para o login.
func (cfg Config) Validar() error {
	if cfg.Usuario == "" || cfg.Senha == "" || cfg.Dominio == "" {
		return ErrSemCredenciais
	}
	return nil
}

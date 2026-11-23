package opentech

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"aslam/internal/domain"
)

// resposta monta o envelope como o ASMX devolve: sgrData com o DataSet
// (xs:schema + diffgram) e as propriedades de retorno.
func resposta(metodo, linhas, desc, chave string) string {
	ds := ""
	if linhas != "" {
		ds = `<xs:schema id="NewDataSet" xmlns="" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:msdata="urn:schemas-microsoft-com:xml-msdata">` +
			`<xs:element name="NewDataSet"><xs:complexType><xs:choice><xs:element name="Table"><xs:complexType><xs:sequence>` +
			`<xs:element name="VLLAT" type="xs:double" minOccurs="0"/></xs:sequence></xs:complexType></xs:element></xs:choice></xs:complexType></xs:element></xs:schema>` +
			`<diffgr:diffgram xmlns:msdata="urn:schemas-microsoft-com:xml-msdata" xmlns:diffgr="urn:schemas-microsoft-com:xml-diffgram-v1">` +
			`<NewDataSet xmlns="">` + linhas + `</NewDataSet></diffgr:diffgram>`
	}
	return `<?xml version="1.0" encoding="utf-8"?><soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xmlns:xsd="http://www.w3.org/2001/XMLSchema">` +
		`<soap:Body><` + metodo + `Response xmlns="http://tempuri.org/"><` + metodo + `Result>` +
		`<ReturnDataset>` + ds + `</ReturnDataset><ReturnDescription>` + desc + `</ReturnDescription><ReturnID>0</ReturnID><ReturnKey>` + chave + `</ReturnKey>` +
		`</` + metodo + `Result></` + metodo + `Response></soap:Body></soap:Envelope>`
}

type falso struct {
	mu      sync.Mutex
	logins  int
	veics   int // chamadas a sgrConsultaVeic
	chave   string
	params  map[string]map[string]string // método → parâmetros da última chamada
	corpos  map[string]string            // método → o pedido inteiro da última chamada
	recusar bool                         // recusa a chave uma vez
}

func (f *falso) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	corpo, _ := io.ReadAll(r.Body)
	acao := strings.Trim(r.Header.Get("SOAPAction"), `"`)
	metodo := strings.TrimPrefix(acao, Namespace)
	// Parâmetros do método: os filhos do elemento do método no Body.
	var env struct {
		Body struct {
			Metodo struct {
				XMLName xml.Name
				Params  []struct {
					XMLName xml.Name
					Valor   string `xml:",chardata"`
				} `xml:",any"`
			} `xml:",any"`
		} `xml:"Body"`
	}
	if err := xml.Unmarshal(corpo, &env); err != nil || env.Body.Metodo.XMLName.Local != metodo || env.Body.Metodo.XMLName.Space != Namespace {
		http.Error(w, "envelope errado", 500)
		return
	}
	ps := map[string]string{}
	for _, p := range env.Body.Metodo.Params {
		ps[p.XMLName.Local] = p.Valor
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.params == nil {
		f.params, f.corpos = map[string]map[string]string{}, map[string]string{}
	}
	f.params[metodo] = ps
	f.corpos[metodo] = string(corpo)
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	if metodo == "sgrLogin" {
		f.logins++
		if ps["senha"] != "s3nha" {
			io.WriteString(w, resposta(metodo, "", "Usuário/Senha incorretos ou usuário inativo!", ""))
			return
		}
		f.chave = "CHAVE" + string(rune('0'+f.logins))
		io.WriteString(w, resposta(metodo, `<Table><dsNomeUsuario>Integração</dsNomeUsuario></Table>`, "", f.chave))
		return
	}
	if metodo == "sgrFalha" {
		w.WriteHeader(500)
		io.WriteString(w, `<?xml version="1.0" encoding="utf-8"?><soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body><soap:Fault><faultcode>soap:Server</faultcode><faultstring>Server was unable to process request.</faultstring></soap:Fault></soap:Body></soap:Envelope>`)
		return
	}
	if ps["chaveacesso"] != f.chave || f.recusar {
		f.recusar = false
		io.WriteString(w, resposta(metodo, "", "Chave de Acesso inválida!", ""))
		return
	}
	switch metodo {
	case "sgrListaPASUsuario":
		io.WriteString(w, resposta(metodo, `<Table diffgr:id="Table1" msdata:rowOrder="0" xmlns:diffgr="urn:schemas-microsoft-com:xml-diffgram-v1" xmlns:msdata="urn:schemas-microsoft-com:xml-msdata"><CDPAS>77</CDPAS><DSPAS>Matriz</DSPAS></Table>`, "", ""))
	case "sgrListaEmpresasPASUsuario":
		io.WriteString(w, resposta(metodo, `<Table><CDCLI>4321</CDCLI><DSNOME>Aslam</DSNOME></Table>`, "", ""))
	case "sgrRetornaPosicaoFrota":
		io.WriteString(w, resposta(metodo,
			`<Table><NRPLACACAVALO>ABC1D23</NRPLACACAVALO><CDVIAG>37794393</CDVIAG><DTPOSICAO>2026-10-29T10:15:00-03:00</DTPOSICAO><POSICAO>2 km de Itu/SP</POSICAO><VLLAT>-23.264</VLLAT><VLLONG>-47.299</VLLONG></Table>`+
				`<Table><NRPLACACAVALO>XYZ9K88</NRPLACACAVALO><CDVIAG>0</CDVIAG><DTPOSICAO>2026-10-29T10:10:00</DTPOSICAO><VLLAT>-22.9</VLLAT><VLLONG>-43.2</VLLONG></Table>`+
				`<Table><NRPLACACAVALO>SEM0000</NRPLACACAVALO><DTPOSICAO>2026-10-29T10:10:00</DTPOSICAO><VLLAT>0</VLLAT><VLLONG>0</VLLONG></Table>`, "", ""))
	case "sgrConsultaVeic":
		f.veics++
		switch ps["nrplaca"] {
		case "ABC1D23":
			io.WriteString(w, resposta(metodo, `<Table><CDVEIC>1356075</CDVEIC><NRPLACA>ABC1D23</NRPLACA></Table>`, "", ""))
		case "NADA000":
			io.WriteString(w, resposta(metodo, `<Table><CDVEIC>999</CDVEIC><NRPLACA>NADA000</NRPLACA></Table>`, "", ""))
		default:
			io.WriteString(w, resposta(metodo, "", "Não foram encontrados veículos para a placa informada.", ""))
		}
	case "sgrRelHistViagem":
		// Histórico da viagem (tabela sgrTB), como a OpenTech devolve.
		if ps["cdVeic"] == "999" {
			io.WriteString(w, resposta(metodo, "", "Não foram encontradas posições para o período informado.", ""))
			return
		}
		io.WriteString(w, resposta(metodo,
			`<sgrTB><CDVIAG>37794393</CDVIAG><NRPLACACAVALO>ABC1D23   </NRPLACACAVALO><FLIGNICAO>1</FLIGNICAO><DTPOS>2026-10-29T10:00:00-03:00</DTPOS><IGNICAO>LIGADO</IGNICAO><VLLAT>-23.3</VLLAT><VLLONG>-47.3</VLLONG><VLVELOCIDADE>72</VLVELOCIDADE><DISTANCIA>4810 - ITU/SP À UMA DISTÂNCIA DE 2,104 KM (NO)</DISTANCIA></sgrTB>`+
				`<sgrTB><CDVIAG>37794393</CDVIAG><NRPLACACAVALO>ABC1D23   </NRPLACACAVALO><DTPOS>2026-10-29T09:00:00-03:00</DTPOS><VLLAT>-23.5</VLLAT><VLLONG>-47.4</VLLONG><VLVELOCIDADE>0</VLVELOCIDADE></sgrTB>`, "", ""))
	case "sgrRelRelacaoAutorizacaoEmbarqueV2":
		// Relatório das AEs (tabela sgrTB), como a OpenTech devolve com flAndamento.
		if ps["flCancelada"] == "true" && ps["flAndamento"] == "false" {
			// Só as canceladas (AEsCanceladas), com uma linha sem AE e uma que não diz cancelada.
			io.WriteString(w, resposta(metodo, `<sgrTB><NRAE>37950408</NRAE><NRPLACACAVALO>QCR9J05   </NRPLACACAVALO><SITUACAO>CANCELADA</SITUACAO></sgrTB>`+
				`<sgrTB><NRAE>37618703</NRAE><SITUACAO>CANCELADA</SITUACAO></sgrTB><sgrTB><NRAE>0</NRAE><SITUACAO>CANCELADA</SITUACAO></sgrTB>`+
				`<sgrTB><NRAE>37705219</NRAE><SITUACAO>EM ANDAMENTO</SITUACAO></sgrTB>`, "", ""))
			return
		}
		if ps["flAndamento"] != "true" {
			io.WriteString(w, resposta(metodo, "", "Não existem Autorizações para o período informado!", ""))
			return
		}
		linhas := `<sgrTB><CLIENTE>VALE GRANDE</CLIENTE><DSCIDORIGDEST>MATUPA/CABO FRIO</DSCIDORIGDEST><NRAE>37705219</NRAE><NRPLACACAVALO>STK6A67    </NRPLACACAVALO><NRPLACACARRETA>TKC0F92    </NRPLACACARRETA>` +
			`<SITUACAO>EM ANDAMENTO</SITUACAO><DTPREVINIDB>2026-10-17T06:00:00-03:00</DTPREVINIDB><DTINIDB>2026-10-17T07:08:00-03:00</DTINIDB><DSTRANSPORTADORA>PRODELOG TRANSP LTDA</DSTRANSPORTADORA></sgrTB>` +
			`<sgrTB><NRAE>37752126</NRAE><SITUACAO>EM ANDAMENTO</SITUACAO></sgrTB>` +
			`<sgrTB><NRAE>0</NRAE></sgrTB>`
		if ps["flAguardandoIni"] == "true" {
			linhas += `<sgrTB><NRAE>37867067</NRAE><SITUACAO>AGUARDANDO</SITUACAO><DTPREVINIDB>2026-10-30T15:00:00-03:00</DTPREVINIDB></sgrTB>` +
				`<sgrTB><NRAE>37618703</NRAE><SITUACAO>CANCELADA</SITUACAO></sgrTB>` // defesa: cancelada nunca entra
		}
		io.WriteString(w, resposta(metodo, linhas, "", ""))
	case "sgrRelColetaEntregaListaEntregas":
		io.WriteString(w, resposta(metodo, `<sgrDocumentos><CDVIAG>37705219</CDVIAG><NRDOC>202885 E 90444</NRDOC><FLSITUACAO>1</FLSITUACAO><DSSITUACAO>ENTREGUE/COLETADO</DSSITUACAO>`+
			`<DTPREVISTA>2026-10-21T08:00:00-03:00</DTPREVISTA><DTREALIZADA>2026-10-21T11:51:40-03:00</DTREALIZADA><DSNOME>COPROSUL</DSNOME></sgrDocumentos>`+
			`<sgrDocumentos><CDVIAG>0</CDVIAG><NRDOC>1</NRDOC></sgrDocumentos>`, "", ""))
	case "sgrRelColetaseEntregas":
		io.WriteString(w, resposta(metodo, `<sgrTB><cdDoc>9</cdDoc><cdViag>37705219</cdViag><dsNome>COPROSUL</dsNome><dtChegadaCli>2026-10-20T12:54:06-03:00</dtChegadaCli>`+
			`<dtSaidaCli>2026-10-21T11:51:40-03:00</dtSaidaCli><PrevChegadaCli>2026-10-21T08:00:00-03:00</PrevChegadaCli></sgrTB>`, "", ""))
	case "sgrRetornaDocumentosReferenciaTempo":
		io.WriteString(w, resposta(metodo, `<docs><VIAGEM>37705219</VIAGEM><DOCUMENTO>202889</DOCUMENTO><VLDISTANCIARESTANTE>165.4</VLDISTANCIARESTANTE><DATAPREVENTREGA>2026-10-31T07:00:00-03:00</DATAPREVENTREGA>`+
			`<DATAULTIMAPOSICAO>2026-11-01T21:24:54-03:00</DATAULTIMAPOSICAO><REFERENCIAPOSICAO>Pátio Prodelog Transportes LTDA - JUNDIAI/SP  à uma distância de 0,077 km's (L)</REFERENCIAPOSICAO></docs>`+
			`<docs><VIAGEM>37705220</VIAGEM><DOCUMENTO>202890</DOCUMENTO></docs>`, "", ""))
	case "sgrRetornaAEV3":
		// Várias tabelas no dataset (sgrProdutos antes da sgrViagem, de propósito).
		switch ps["cdviag"] {
		case "37794393":
			io.WriteString(w, resposta(metodo, `<sgrProdutos><CDPROD>1</CDPROD><DSPROD>SOJA</DSPROD></sgrProdutos>`+
				`<sgrViagem><CDVIAG>37794393</CDVIAG><FLSITUACAO>2</FLSITUACAO><DSFLSITUACAO>Encerrada</DSFLSITUACAO><DTFIM>2026-10-29T12:30:00-03:00</DTFIM><FLIGNICAO>0</FLIGNICAO><DSIGNICAO>Desligado</DSIGNICAO></sgrViagem>`+
				`<sgrDocumentos><NRDOC>101</NRDOC></sgrDocumentos>`, "", ""))
		case "37705219":
			io.WriteString(w, resposta(metodo, `<sgrViagem><CDVIAG>37705219</CDVIAG><FLSITUACAO>1</FLSITUACAO><DSCIDORIGEM>MATUPA</DSCIDORIGEM><DSMOTORISTA1>FRANCK DURAES</DSMOTORISTA1>`+
				`<NRPLACACAVALO>STK6A67    </NRPLACACAVALO><NRPLACACARRETA>TKC0F92</NRPLACACARRETA><DSNOMETRANSP>PRODELOG</DSNOMETRANSP><DTPREVINI>2026-10-17T06:00:00-03:00</DTPREVINI></sgrViagem>`+
				`<sgrDocumentos><NRDOC>202885 E 90444</NRDOC><FLSITUACAO>1</FLSITUACAO><DSSITUACAO>ENTREGUE/COLETADO</DSSITUACAO><DSNOME>COPROSUL</DSNOME><DSNOMECID>SAO PAULO/SP</DSNOMECID>`+
				`<NRCGCCPF>44077378000169</NRCGCCPF><DTPREVISTA>2026-10-21T08:00:00-03:00</DTPREVISTA><DTREALIZADA>2026-10-21T11:51:40.5-03:00</DTREALIZADA></sgrDocumentos>`+
				`<sgrDocumentos><NRDOC>202889</NRDOC><FLSITUACAO>4</FLSITUACAO><DSSITUACAO>EM VIAGEM</DSSITUACAO><DSNOMECID>CABO FRIO/RJ</DSNOMECID></sgrDocumentos>`, "", ""))
		case "37794394":
			io.WriteString(w, resposta(metodo, `<sgrViagem><CDVIAG>37794394</CDVIAG><FLSITUACAO>1</FLSITUACAO><DSFLSITUACAO>Em andamento</DSFLSITUACAO><FLIGNICAO>1</FLIGNICAO>`+
				`<NRPLACACAVALO>RYW9C28   </NRPLACACAVALO><vlKMPercorrido>2342.19</vlKMPercorrido></sgrViagem>`, "", ""))
		default:
			io.WriteString(w, resposta(metodo, "", "Autorização de Embarque não encontrada!", ""))
		}
	case "sgrRetornaUltimaPosicaoVeiculo":
		if ps["nrplaca"] == "NADA000" {
			io.WriteString(w, resposta(metodo, "", "Não foram encontradas posições para a placa e período informado.", ""))
			return
		}
		io.WriteString(w, resposta(metodo,
			`<Table><NRPLACA>ABC1D23</NRPLACA><DTPOSICAO>2026-10-29T10:20:00-03:00</DTPOSICAO><VLLAT>-23.25</VLLAT><VLLONG>-47.29</VLLONG></Table>`, "", ""))
	case "sgrIncluirDocumentoAE":
		if ps["cdclienteopentech"] != "4321" || ps["cdviagem"] == "" {
			io.WriteString(w, resposta(metodo, "", "Não foi possível incluir o Documento na Autorização de Embarque.", ""))
			return
		}
		io.WriteString(w, resposta(metodo, `<Table><CDVIAG>`+ps["cdviagem"]+`</CDVIAG></Table>`, "", ""))
	case "sgrListaTipoDocumento":
		io.WriteString(w, resposta(metodo, `<Table><CDDOC>1</CDDOC><DSDOCUMENTO>NOTA FISCAL</DSDOCUMENTO></Table><Table><CDDOC>2</CDDOC><DSDOCUMENTO>CT-E</DSDOCUMENTO></Table>`, "", ""))
	case "sgrListaTiposOperacao":
		io.WriteString(w, resposta(metodo, `<Table><CDTPOP>3</CDTPOP><DSTPOP>ENTREGA</DSTPOP></Table>`, "", ""))
	case "sgrListaProdutos":
		io.WriteString(w, resposta(metodo, `<Table><CDPROD>7</CDPROD><DSPROD>CARNE BOVINA</DSPROD></Table>`, "", ""))
	case "sgrRetornaQuilometragemVeiculo":
		io.WriteString(w, resposta(metodo,
			`<Table><VIAGEM>37794393</VIAGEM><VLKMPERCORRIDO>152340.5</VLKMPERCORRIDO></Table>`+
				`<Table><VIAGEM>37794393</VIAGEM><VLKMPERCORRIDO>1000</VLKMPERCORRIDO></Table>`+
				`<Table><VIAGEM>37000001</VIAGEM><VLKMPERCORRIDO>5000</VLKMPERCORRIDO></Table>`, "", ""))
	default:
		io.WriteString(w, resposta(metodo, "", "Houve um erro pesquisar as posições. Tente novamente!", ""))
	}
}

func novoFalso(t *testing.T, senha string) (*Cliente, *falso) {
	t.Helper()
	f := &falso{}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return Novo(Config{URL: srv.URL, Usuario: "integra", Senha: senha, Dominio: "aslam"}), f
}

func TestLoginContextoEFrota(t *testing.T) {
	c, f := novoFalso(t, "s3nha")
	ctx := context.Background()
	ps, err := c.PosicaoFrota(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// O ponto em 0,0 (sem sinal) fica de fora; CDVIAG 0 é veículo sem AE.
	if len(ps) != 2 {
		t.Fatalf("posições: %+v", ps)
	}
	p := ps[0]
	if p.AE != "37794393" || p.Placa != "ABC1D23" || p.Lat != -23.264 || p.Lng != -47.299 || p.Referencia != "2 km de Itu/SP" {
		t.Errorf("posição: %+v", p)
	}
	if want := time.Date(2026, 10, 29, 13, 15, 0, 0, time.UTC); !p.Em.Equal(want) {
		t.Errorf("horário: %v", p.Em)
	}
	if ps[1].AE != "" {
		t.Errorf("CDVIAG 0 deveria ficar sem AE: %+v", ps[1])
	}
	// Login, PAS e empresa descobertos e repassados.
	fr := f.params["sgrRetornaPosicaoFrota"]
	if fr["chaveacesso"] != "CHAVE1" || fr["cdpas"] != "77" || fr["cdcliente"] != "4321" || fr["posicaoatual"] != "1" || fr["dtposicao"] == "" {
		t.Errorf("parâmetros da frota: %v", fr)
	}
	if f.params["sgrLogin"]["dominio"] != "aslam" || f.params["sgrListaEmpresasPASUsuario"]["cdpas"] != "77" {
		t.Errorf("login/empresas: %v", f.params)
	}

	// Chave recusada: novo login e a chamada repetida uma vez.
	f.recusar = true
	if _, err := c.PosicaoFrota(ctx); err != nil {
		t.Fatal(err)
	}
	if f.logins != 2 || f.params["sgrRetornaPosicaoFrota"]["chaveacesso"] != "CHAVE2" {
		t.Errorf("renovação da chave: logins=%d %v", f.logins, f.params["sgrRetornaPosicaoFrota"])
	}
}

func TestTrilhaEKm(t *testing.T) {
	c, f := novoFalso(t, "s3nha")
	ctx := context.Background()
	desde := time.Date(2026, 10, 29, 8, 0, 0, 0, domain.Loc)
	ps, err := c.Trilha(ctx, "abc-1d23", "37794393", desde)
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 2 || !ps[0].Em.Before(ps[1].Em) || ps[1].Velocidade == nil || *ps[1].Velocidade != 72 || ps[0].AE != "37794393" || ps[0].Placa != "ABC1D23" ||
		ps[1].Referencia != "4810 - ITU/SP À UMA DISTÂNCIA DE 2,104 KM (NO)" || ps[0].Referencia != "" {
		t.Errorf("trilha (em ordem cronológica): %+v", ps)
	}
	// Histórico da viagem: o código do veículo (sgrConsultaVeic), a AE, o
	// período e a cidade de referência de cada ponto, nos parâmetros do WSDL.
	if p := f.params["sgrRelHistViagem"]; p["cdVeic"] != "1356075" || p["cdViag"] != "37794393" || p["DtInicial"] != "2026-10-29T08:00:00" ||
		p["DtFinal"] == "" || p["Cidade"] != "true" || p["PtoApoio"] != "false" || p["PtoRef"] != "false" || p["cdCarreta1"] != "0" || p["cdtransp"] != "0" || p["cdcliente"] != "4321" {
		t.Errorf("parâmetros da trilha: %v", p)
	}
	if p := f.params["sgrConsultaVeic"]; p["nrplaca"] != "ABC1D23" || p["cdpaisorigem"] != "1" {
		t.Errorf("parâmetros do veículo: %v", p)
	}
	// O código do veículo fica guardado: a 2ª trilha não consulta de novo.
	if _, err := c.Trilha(ctx, "ABC1D23", "37794393", desde); err != nil || f.veics != 1 {
		t.Errorf("código do veículo consultado %d vezes (%v)", f.veics, err)
	}
	// "Nada encontrado" não é erro; veículo desconhecido, sim.
	if ps, err := c.Trilha(ctx, "NADA000", "", desde); err != nil || len(ps) != 0 {
		t.Errorf("sem posições: %v %v", ps, err)
	}
	if _, err := c.Trilha(ctx, "ZZZ9Z99", "", desde); err == nil {
		t.Error("trilha de veículo desconhecido sem erro")
	}

	ult, err := c.UltimaPosicao(ctx, "abc-1d23")
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 10, 29, 10, 20, 0, 0, domain.Loc); ult == nil || !ult.Em.Equal(want) || ult.Lat != -23.25 || ult.Lng != -47.29 || ult.Placa != "ABC1D23" ||
		f.params["sgrRetornaUltimaPosicaoVeiculo"]["nrplaca"] != "ABC1D23" || f.params["sgrRetornaUltimaPosicaoVeiculo"]["cdcliente"] != "4321" {
		t.Errorf("última posição: %+v %v", ult, f.params["sgrRetornaUltimaPosicaoVeiculo"])
	}
	if ult, err := c.UltimaPosicao(ctx, "NADA000"); err != nil || ult != nil {
		t.Errorf("sem última posição: %+v %v", ult, err)
	}

	kms, err := c.KmPercorrido(ctx, "ABC1D23", desde, desde.Add(5*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	// Metros → km, somando as linhas da mesma AE (troca de cavalo).
	if got := kms["37794393"]; got < 153.34 || got > 153.341 || kms["37000001"] != 5 {
		t.Errorf("km: %v", kms)
	}
	if p := f.params["sgrRetornaQuilometragemVeiculo"]; p["dtini"] != "2026-10-29T08:00:00" || p["dtfim"] != "2026-10-29T13:00:00" {
		t.Errorf("período do km: %v", p)
	}
}

func TestErros(t *testing.T) {
	ctx := context.Background()
	c, _ := novoFalso(t, "errada")
	_, err := c.PosicaoFrota(ctx)
	var e *Erro
	if !errors.As(err, &e) || e.Metodo != "sgrLogin" || !strings.Contains(e.Msg, "incorretos") {
		t.Errorf("login recusado: %v", err)
	}

	c, _ = novoFalso(t, "s3nha")
	if _, err := c.consultar(ctx, "sgrOutro"); err == nil || !strings.Contains(err.Error(), "Houve um erro") {
		t.Errorf("descrição de erro sem linhas: %v", err)
	}
	if _, err := c.Chamar(ctx, "sgrFalha"); err == nil || !strings.Contains(err.Error(), "unable to process") {
		t.Errorf("SOAP Fault: %v", err)
	}
	if err := (Config{Usuario: "u", Senha: "s"}).Validar(); err != ErrSemCredenciais {
		t.Errorf("sem domínio: %v", err)
	}
}

// Situação da AE (sgrRetornaAEV3): a tabela sgrViagem entre as outras do
// dataset, com o fim e a ignição.
func TestSituacaoDaAE(t *testing.T) {
	c, f := novoFalso(t, "s3nha")
	ctx := context.Background()
	s, err := c.SituacaoDaAE(ctx, "37794393")
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 10, 29, 12, 30, 0, 0, domain.Loc); s.Codigo != AEEncerrada || s.Descricao != "Encerrada" || s.Fim == nil || !s.Fim.Equal(want) || s.Ignicao != "Desligado" {
		t.Errorf("AE encerrada: %+v", s)
	}
	if f.params["sgrRetornaAEV3"]["cdviag"] != "37794393" || f.params["sgrRetornaAEV3"]["cdcliente"] != "4321" {
		t.Errorf("parâmetros: %v", f.params["sgrRetornaAEV3"])
	}
	if s.KmPercorrido != nil || s.Placa != "" {
		t.Errorf("AE sem km nem cavalo no detalhe: %+v", s)
	}
	// O km percorrido do detalhe (vlKMPercorrido, fora da documentação) e o cavalo.
	if s, err := c.SituacaoDaAE(ctx, "37794394"); err != nil || s.Codigo != AEEmAndamento || s.Fim != nil || s.Ignicao != "Ligado" ||
		s.KmPercorrido == nil || *s.KmPercorrido != 2342.19 || s.Placa != "RYW9C28" {
		t.Errorf("AE em andamento (ignição só pelo código): %+v %v", s, err)
	}
	if _, err := c.SituacaoDaAE(ctx, "1"); err == nil || !strings.Contains(err.Error(), "não encontrada") {
		t.Errorf("AE inexistente: %v", err)
	}
	if _, err := c.SituacaoDaAE(ctx, "AE001"); err == nil {
		t.Error("AE não numérica aceita")
	}
}

// As AEs em andamento numa chamada (sgrRelRelacaoAutorizacaoEmbarqueV2):
// só o filtro de em andamento, e o período da previsão de início.
func TestAEsEmAndamento(t *testing.T) {
	c, f := novoFalso(t, "s3nha")
	aes, err := c.AEsEmAndamento(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(aes) != 2 || !aes["37705219"] || !aes["37752126"] {
		t.Errorf("AEs em andamento: %v", aes)
	}
	p := f.params["sgrRelRelacaoAutorizacaoEmbarqueV2"]
	if p["flAndamento"] != "true" || p["flAguardandoIni"] != "false" || p["flConcluida"] != "false" || p["flCancelada"] != "false" ||
		p["nrAE"] != "0" || p["cdCavalo"] != "0" || p["dtPrevInicio"] == "" || p["dtPrevInicio"] >= p["dtPrevFim"] || p["cdcliente"] != "4321" {
		t.Errorf("parâmetros: %v", p)
	}
}

// As AEs canceladas do período, numa chamada da mesma relação só com o
// filtro de canceladas.
func TestAEsCanceladas(t *testing.T) {
	c, f := novoFalso(t, "s3nha")
	desde, ate := time.Date(2026, 10, 1, 0, 0, 0, 0, domain.Loc), time.Date(2027, 1, 7, 0, 0, 0, 0, domain.Loc)
	aes, err := c.AEsCanceladas(context.Background(), desde, ate)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(aes, ",") != "37950408,37618703" {
		t.Errorf("canceladas: %v", aes)
	}
	p := f.params["sgrRelRelacaoAutorizacaoEmbarqueV2"]
	if p["flCancelada"] != "true" || p["flAndamento"] != "false" || p["flAguardandoIni"] != "false" || p["flConcluida"] != "false" ||
		p["dtPrevInicio"] != "2026-10-01T00:00:00" || p["dtPrevFim"] != "2027-01-07T00:00:00" {
		t.Errorf("parâmetros: %v", p)
	}
}

// A cidade de referência sai do texto da posição, nos formatos que a
// OpenTech devolve em produção.
func TestCidadeReferencia(t *testing.T) {
	for _, c := range []struct{ texto, quer string }{
		{"MIGUEL ANTONIO DE OLIVEIRA AMPERE M E - AMPERE/PR À UMA DISTÂNCIA DE 3,381 KM", "AMPERE/PR"},
		{"1639 - NOVA ERA/MG À UMA DISTÂNCIA DE 1,463 KM (S)", "NOVA ERA/MG"},                       // sgrRelHistViagem, Cidade
		{"ESTADO DE MINAS - ENTREGA - NOVA ERA/MG À UMA DISTÂNCIA DE 0,072 KM (NO)", "NOVA ERA/MG"}, // ponto de apoio
		{"1757 - RIBEIRAO DAS NEVES/MG À UMA DISTÂNCIA DE 8,555 KM (S)", "RIBEIRAO DAS NEVES/MG"},
		// sgrRetornaDocumentosReferenciaTempo: em minúsculas, com barras no nome do ponto.
		{"POSTO MASUT / TREVÃO / SHELL - RONDONOPOLIS/MT à uma distância de 0,434 km's (L)", "RONDONOPOLIS/MT"},
		{"A P MARAJO (VARZEA GRANDE) - VARZEA GRANDE/MT à uma distância de 0,014 km's (NO)", "VARZEA GRANDE/MT"},
		{"5302 - GUAJARÁ-MIRIM/RO À UMA DISTÂNCIA DE 0,9 KM (L)", "GUAJARÁ-MIRIM/RO"}, // hífen no nome da cidade
		{"  2201 -  são   joão del rei/mg   À UMA DISTÂNCIA DE 1 KM", "SÃO JOÃO DEL REI/MG"},
		{"NOVA ERA/MG", "NOVA ERA/MG"},
		// Sem cidade: o nome do cliente, texto vazio, UF que não existe, número no lugar da cidade.
		{"MINERVA S.A", ""},
		{"", ""},
		{"1639 - NOVA ERA/XX À UMA DISTÂNCIA DE 1,463 KM (S)", ""},
		{"1639/MG À UMA DISTÂNCIA DE 1 KM", ""},
	} {
		if got := CidadeReferencia(c.texto); got != c.quer {
			t.Errorf("CidadeReferencia(%q) = %q, quer %q", c.texto, got, c.quer)
		}
	}
}

func TestDataEPlaca(t *testing.T) {
	for _, s := range []string{"2026-10-29T10:15:00-03:00", "2026-10-29T10:15:00", "2026-10-29T10:15:00.000", "2026-10-29 10:15:00", "29/10/2026 10:15"} {
		got, ok := Data(s)
		if want := time.Date(2026, 10, 29, 10, 15, 0, 0, domain.Loc); !ok || !got.Equal(want) {
			t.Errorf("Data(%q) = %v %v", s, got, ok)
		}
	}
	if Placa(" abc-1d23 ") != "ABC1D23" {
		t.Error("placa")
	}
	if v, ok := numero("-23,5"); !ok || v != -23.5 {
		t.Error("número com vírgula")
	}
}

// Métodos do painel: o relatório de AEs (sem cancelada), o detalhe da AE
// com os documentos, entregas, chegadas e saídas e a distância restante.
func TestMetodosPainel(t *testing.T) {
	c, f := novoFalso(t, "s3nha")
	ctx := context.Background()
	desde, ate := time.Date(2026, 9, 1, 0, 0, 0, 0, domain.Loc), time.Date(2026, 12, 15, 0, 0, 0, 0, domain.Loc)
	aes, err := c.RelacaoAEs(ctx, desde, ate)
	if err != nil {
		t.Fatal(err)
	}
	if len(aes) != 3 || aes[0].AE != "37705219" || aes[0].Origem != "MATUPA" || aes[0].Transportadora != "PRODELOG TRANSP LTDA" || aes[0].Placa != "STK6A67" ||
		aes[0].Carreta != "TKC0F92" || aes[0].PrevInicio == nil || aes[0].Inicio == nil || aes[2].Situacao != "AGUARDANDO" {
		t.Errorf("relação de AEs: %+v", aes)
	}
	if p := f.params["sgrRelRelacaoAutorizacaoEmbarqueV2"]; p["flAguardandoIni"] != "true" || p["flConcluida"] != "true" || p["flCancelada"] != "false" || p["dtPrevInicio"] != "2026-09-01T00:00:00" {
		t.Errorf("parâmetros da relação: %v", p)
	}
	// As em andamento saem da relação da sincronização, sem outra chamada.
	f.mu.Lock()
	delete(f.params, "sgrRelRelacaoAutorizacaoEmbarqueV2")
	f.mu.Unlock()
	if and, err := c.AEsEmAndamento(ctx); err != nil || len(and) != 2 || !and["37705219"] || !and["37752126"] || f.params["sgrRelRelacaoAutorizacaoEmbarqueV2"] != nil {
		t.Errorf("em andamento pela relação: %v %v (chamou de novo? %v)", and, err, f.params["sgrRelRelacaoAutorizacaoEmbarqueV2"] != nil)
	}
	d, err := c.DetalheAE(ctx, "37705219")
	if err != nil {
		t.Fatal(err)
	}
	if d.Origem != "MATUPA" || d.Motorista != "FRANCK DURAES" || d.Placa != "STK6A67" || d.CodSituacao != AEEmAndamento || len(d.Documentos) != 2 {
		t.Fatalf("detalhe: %+v", d)
	}
	if doc := d.Documentos[0]; doc.Numero != "202885 E 90444" || doc.Cidade != "SAO PAULO" || doc.UF != "SP" || doc.Realizada == nil || doc.CodSituacao != 1 || doc.Destinatario != "COPROSUL" {
		t.Errorf("documento: %+v", doc)
	}
	es, err := c.Entregas(ctx, desde, ate)
	if err != nil || len(es) != 1 || es[0].Documento != "202885 E 90444" || es[0].Situacao != "ENTREGUE/COLETADO" || es[0].Prevista == nil {
		t.Errorf("entregas: %+v %v", es, err)
	}
	if p := f.params["sgrRelColetaEntregaListaEntregas"]; p["tiporelatorio"] != "P" || p["dtinicial"] != "2026-09-01T00:00:00" {
		t.Errorf("parâmetros das entregas: %v", p)
	}
	cs, err := c.ChegadasSaidas(ctx, desde, ate, "stk-6a67")
	if err != nil || len(cs) != 1 || cs[0].AE != "37705219" || cs[0].Chegada == nil || cs[0].Saida == nil || cs[0].Destinatario != "COPROSUL" ||
		f.params["sgrRelColetaseEntregas"]["placa"] != "STK6A67" {
		t.Errorf("chegadas e saídas: %+v %v", cs, err)
	}
	if _, err := c.ChegadasSaidas(ctx, desde, ate, ""); err == nil {
		t.Error("chegadas e saídas sem placa (a OpenTech traria todos os clientes)")
	}
	rs, err := c.DistanciasRestantes(ctx)
	if err != nil || len(rs) != 1 || rs[0].Km != 165.4 || rs[0].Documento != "202889" || rs[0].Prevista == nil || rs[0].Prevista.Hour() != 7 {
		t.Errorf("distâncias restantes: %+v %v", rs, err)
	}
	// O texto da posição como o monitoramento mostra (espaços repetidos saem).
	if len(rs) == 1 && (rs[0].Referencia != "Pátio Prodelog Transportes LTDA - JUNDIAI/SP à uma distância de 0,077 km's (L)" || rs[0].PosicaoEm == nil || rs[0].PosicaoEm.Minute() != 24) {
		t.Errorf("texto da posição: %q %v", rs[0].Referencia, rs[0].PosicaoEm)
	}
	if got := CidadeReferencia(rs[0].Referencia); got != "JUNDIAI/SP" {
		t.Errorf("cidade do pátio: %q", got)
	}
	// O painel e o rastreio pedem na mesma consulta: a 2ª vem da 1ª.
	f.mu.Lock()
	delete(f.params, "sgrRetornaDocumentosReferenciaTempo")
	f.mu.Unlock()
	if rs2, err := c.DistanciasRestantes(ctx); err != nil || len(rs2) != 1 || f.params["sgrRetornaDocumentosReferenciaTempo"] != nil {
		t.Errorf("distâncias restantes de novo: %+v %v (chamou de novo? %v)", rs2, err, f.params["sgrRetornaDocumentosReferenciaTempo"] != nil)
	}
	for in, quer := range map[string][2]string{"SAO PAULO/SP": {"SAO PAULO", "SP"}, "DUQUE DE CAXIAS - RJ": {"DUQUE DE CAXIAS", "RJ"}, "CACU GO": {"CACU", "GO"}, "SEM UF": {"SEM UF", ""}} {
		if c, u := CidadeUF(in); c != quer[0] || u != quer[1] {
			t.Errorf("CidadeUF(%q) = %q %q", in, c, u)
		}
	}
}

// Inclusão de documento na AE (sgrIncluirDocumentoAE): os parâmetros na
// ordem do WSDL (o cliente em cdclienteopentech), o documento com os 42
// campos na ordem da classe sgrDocumentoAE, o produto dentro de produtos,
// o valor com ponto e 2 casas, a data zero como o mínimo do .NET e o texto
// escapado. Com a chave recusada, renova e repete.
func TestIncluirDocumentosAE(t *testing.T) {
	c, f := novoFalso(t, "s3nha")
	doc := NovoDocumento{Numero: "92055", Tipo: 1, Valor: 12345.6, TipoOperacao: 3, CNPJDestinatario: "01060735000416",
		Nome: "CLIENTE & CIA", Produtos: []Produto{{Codigo: 7, Valor: 12345.6}}}
	r, err := c.IncluirDocumentosAE(context.Background(), 38026766, []NovoDocumento{doc})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Linhas) != 1 || r.Linhas[0]["CDVIAG"] != "38026766" {
		t.Fatalf("retorno: %+v", r)
	}
	corpo := f.corpos["sgrIncluirDocumentoAE"]
	ordem := func(nomes ...string) {
		t.Helper()
		ant := -1
		for _, n := range nomes {
			i := strings.Index(corpo[ant+1:], n)
			if i < 0 {
				t.Fatalf("pedido sem %s, ou fora da ordem:\n%s", n, corpo)
			}
			ant += 1 + i
		}
	}
	ordem(`<sgrIncluirDocumentoAE xmlns="http://tempuri.org/">`, "<chaveacesso>CHAVE1</chaveacesso>", "<cdpas>77</cdpas>",
		"<cdclienteopentech>4321</cdclienteopentech>", "<cdviagem>38026766</cdviagem>", "<documentos><sgrDocumentoAE>")
	// Os campos da classe, na ordem do WSDL de produção (23/11/2026).
	campos := []string{"nrDoc", "tpDoc", "valorDoc", "tpOperacao", "dtPrevista", "cdCidIBGE", "dsRua", "nrRua", "complementoRua",
		"dsBairro", "nrCep", "nrFone1", "nrFone2", "nrCnpjCPFEmbarcador", "cdEmbarcadorCliente", "nrCnpjCPFEmitente",
		"nrCnpjCPFDestinatario", "nrCnpjCpfDestinatarioSequencia", "Latitude", "Longitude", "dsNome", "qtVolumes", "qtPecas",
		"nrControleCliente1", "nrControleCliente2", "nrControleCliente3", "nrControleCliente4", "nrControleCliente5",
		"nrControleCliente6", "nrControleCliente7", "nrControleCliente8", "nrControleCliente9", "nrControleCliente10",
		"produtos", "vlCubagem", "vlPeso", "cdTransp", "flTrocaNota", "cdTrocaNota", "cdProgramacaoDestinatario", "flReentrega"}
	tags := make([]string, len(campos))
	for i, n := range campos {
		tags[i] = "<" + n + ">"
	}
	ordem(tags...)
	for _, s := range []string{"<nrDoc>92055</nrDoc>", "<valorDoc>12345.60</valorDoc>", "<dtPrevista>0001-01-01T00:00:00</dtPrevista>",
		"<nrCnpjCPFDestinatario>01060735000416</nrCnpjCPFDestinatario>", "<dsNome>CLIENTE &amp; CIA</dsNome>", "<Latitude>0</Latitude>",
		"<produtos><sgrProduto><cdprod>7</cdprod><valor>12345.60</valor></sgrProduto></produtos>", "<flReentrega>0</flReentrega>"} {
		if !strings.Contains(corpo, s) {
			t.Errorf("pedido sem %s", s)
		}
	}
	if strings.Contains(corpo, "dtPrevistaSaida") || strings.Contains(corpo, "cdprodutocliente") {
		t.Error("campos opcionais vazios foram no pedido")
	}
	// A previsão informada vai no horário de Brasília, sem fuso.
	doc.Previsao = DataHora(time.Date(2026, 11, 24, 8, 0, 0, 0, domain.Loc))
	env, err := EnvelopeIncluirDocumentosAE("CHAVE", 77, 4321, 38026766, []NovoDocumento{doc})
	if err != nil || !strings.Contains(string(env), "<dtPrevista>2026-11-24T08:00:00</dtPrevista>") {
		t.Errorf("previsão no pedido: %v\n%s", err, env)
	}
	// Chave recusada: renova e repete (a recusada não gravou nada).
	f.recusar = true
	if _, err := c.IncluirDocumentosAE(context.Background(), 38026766, []NovoDocumento{doc}); err != nil || f.logins != 2 {
		t.Errorf("renovação da chave: %v, %d logins", err, f.logins)
	}
}

// As tabelas de códigos que a inclusão pede: tipos de documento e de
// operação (só a chave) e os produtos do cliente (chave, PAS e cliente).
func TestTabelasDaInclusao(t *testing.T) {
	c, f := novoFalso(t, "s3nha")
	ctx := context.Background()
	if ls, err := c.TiposDocumento(ctx); err != nil || len(ls) != 2 || ls[0]["DSDOCUMENTO"] != "NOTA FISCAL" {
		t.Errorf("tipos de documento: %v %v", ls, err)
	}
	if ps := f.params["sgrListaTipoDocumento"]; len(ps) != 1 || ps["chaveacesso"] == "" {
		t.Errorf("parâmetros do sgrListaTipoDocumento: %v", ps)
	}
	if ls, err := c.TiposOperacao(ctx); err != nil || len(ls) != 1 || ls[0]["CDTPOP"] != "3" {
		t.Errorf("tipos de operação: %v %v", ls, err)
	}
	if ls, err := c.Produtos(ctx); err != nil || len(ls) != 1 || ls[0]["CDPROD"] != "7" || f.params["sgrListaProdutos"]["cdcliente"] != "4321" {
		t.Errorf("produtos: %v %v", ls, err)
	}
}

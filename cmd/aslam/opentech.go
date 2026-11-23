package main

// aslam opentech: as tabelas de códigos que a inclusão de documento pede e
// o teste de inclusão de um documento (nota fiscal) numa AE da OpenTech.
// O incluir-documento só GRAVA com -enviar; sem ele, mostra o pedido como
// seria enviado e não conecta em nada. As credenciais vêm do ambiente (no
// Fly, os secrets da máquina), como as da consulta do rastreio.

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"aslam/internal/domain"
	"aslam/internal/opentech"
)

func cmdOpentech(args []string) error {
	if len(args) == 0 {
		usage()
		return errors.New("informe tabelas ou incluir-documento")
	}
	switch args[0] {
	case "tabelas":
		return cmdOpentechTabelas(args[1:])
	case "incluir-documento":
		return cmdOpentechIncluir(args[1:])
	}
	usage()
	return fmt.Errorf("subcomando desconhecido: %s", args[0])
}

// cmdOpentechTabelas: os códigos de tipo de documento, tipo de operação e
// produto do cliente (só leitura).
func cmdOpentechTabelas(args []string) error {
	fs := flag.NewFlagSet("opentech tabelas", flag.ExitOnError)
	fs.Parse(args)
	cfg := configOpenTech()
	if err := cfg.Validar(); err != nil {
		return err
	}
	ot := opentech.Novo(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	pas, cli, err := ot.Contexto(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("PAS %d, cliente %d\n", pas, cli)
	for _, t := range []struct {
		titulo string
		ler    func(context.Context) ([]opentech.Linha, error)
	}{
		{"Tipos de documento (-tipo: CDDOC)", ot.TiposDocumento},
		{"Tipos de operação (-operacao: CDTPOP)", ot.TiposOperacao},
		{"Produtos (-produto: CDPROD)", ot.Produtos},
	} {
		ls, err := t.ler(ctx)
		fmt.Printf("\n%s\n", t.titulo)
		if err != nil {
			fmt.Println("  erro:", err)
			continue
		}
		if len(ls) == 0 {
			fmt.Println("  (nenhum)")
		}
		for _, l := range ls {
			fmt.Println("  " + linhaTexto(l))
		}
	}
	return nil
}

// linhaTexto: as colunas da linha, em ordem alfabética ("CDDOC=1 DSDOCUMENTO=NOTA FISCAL").
func linhaTexto(l opentech.Linha) string {
	cols := make([]string, 0, len(l))
	for k := range l {
		cols = append(cols, k)
	}
	sort.Strings(cols)
	partes := make([]string, len(cols))
	for i, k := range cols {
		partes[i] = k + "=" + l[k]
	}
	return strings.Join(partes, " ")
}

// cmdOpentechIncluir: monta a inclusão de um documento na AE com os dados do
// cadastro manual do portal (número, tipo, CNPJ, tipo de operação, produto e
// valor) e, só com -enviar, grava pelo sgrIncluirDocumentoAE. Os outros
// campos obrigatórios na documentação vão em branco ou 0, a menos que sejam
// informados: o teste mostra o que a OpenTech exige de fato.
func cmdOpentechIncluir(args []string) error {
	fs := flag.NewFlagSet("opentech incluir-documento", flag.ExitOnError)
	ae := fs.Int("ae", 0, "número da AE (CDVIAG) que recebe o documento")
	nf := fs.String("nf", "", "número do documento (nota fiscal), até 20 caracteres")
	tipo := fs.Int("tipo", 0, "tipo de documento (CDDOC, de: aslam opentech tabelas)")
	operacao := fs.Int("operacao", 0, "tipo de operação (CDTPOP, de: aslam opentech tabelas)")
	cnpj := fs.String("cnpj", "", "CNPJ/CPF do destinatário (só os números contam)")
	produto := fs.Int("produto", 0, "código do produto (CDPROD, de: aslam opentech tabelas)")
	valor := fs.String("valor", "", "valor total do produto (e do documento), em reais: 12.345,60")
	previsao := fs.String("previsao", "", "previsão de entrega, dd/mm/aaaa hh:mm (vazio: não informada)")
	cidade := fs.Int("cidade-ibge", 0, "código IBGE da cidade de entrega (0: não informado)")
	nome := fs.String("nome", "", "nome do destinatário (vazio: não informado)")
	rua := fs.String("rua", "", "rua do endereço de entrega (vazio: não informada)")
	numero := fs.String("numero", "", "número do endereço de entrega (vazio: não informado)")
	volumes := fs.Int("volumes", 0, "quantidade de volumes")
	pecas := fs.Int("pecas", 0, "quantidade de peças")
	peso := fs.Int("peso", 0, "peso total do documento, em kg")
	cnpjEmb := fs.String("cnpj-embarcador", "", "CNPJ/CPF do embarcador (vazio: não informado)")
	enviar := fs.Bool("enviar", false, "GRAVA o documento na OpenTech; sem ele, só mostra o pedido")
	fs.Parse(args)

	var falta []string
	if *ae <= 0 {
		falta = append(falta, "-ae")
	}
	if strings.TrimSpace(*nf) == "" {
		falta = append(falta, "-nf")
	}
	if *tipo <= 0 {
		falta = append(falta, "-tipo")
	}
	if *operacao <= 0 {
		falta = append(falta, "-operacao")
	}
	if *produto <= 0 {
		falta = append(falta, "-produto")
	}
	if strings.TrimSpace(*valor) == "" {
		falta = append(falta, "-valor")
	}
	if len(falta) > 0 {
		return fmt.Errorf("informe %s", strings.Join(falta, ", "))
	}
	if utf8.RuneCountInString(strings.TrimSpace(*nf)) > 20 {
		return errors.New("-nf: o número do documento tem no máximo 20 caracteres")
	}
	v, ok := domain.ParseDecimalInput(*valor)
	if !ok || v <= 0 {
		return fmt.Errorf("-valor inválido: %q (ex.: 12.345,60)", *valor)
	}
	var prev time.Time
	if s := strings.TrimSpace(*previsao); s != "" {
		t, err := time.ParseInLocation("02/01/2006 15:04", s, domain.Loc)
		if err != nil {
			return fmt.Errorf("-previsao inválida: %q (dd/mm/aaaa hh:mm)", s)
		}
		prev = t
	}
	doc := opentech.NovoDocumento{
		Numero: strings.TrimSpace(*nf), Tipo: *tipo, Valor: opentech.Decimal(v), TipoOperacao: *operacao,
		Previsao: opentech.DataHora(prev), CidadeIBGE: *cidade, Rua: strings.TrimSpace(*rua), NumeroRua: strings.TrimSpace(*numero),
		CNPJEmbarcador: domain.SoDigitos(*cnpjEmb), CNPJDestinatario: domain.SoDigitos(*cnpj), Nome: strings.TrimSpace(*nome),
		Volumes: *volumes, Pecas: *pecas, Peso: *peso,
		Produtos: []opentech.Produto{{Codigo: *produto, Valor: opentech.Decimal(v)}},
	}
	fmt.Printf("Documento %s na AE %d: tipo %d, operação %d, CNPJ %s, produto %d, valor R$ %s\n",
		doc.Numero, *ae, doc.Tipo, doc.TipoOperacao, valorOu(doc.CNPJDestinatario, "(não informado)"), *produto, domain.FmtNumber2(v))
	fmt.Printf("Previsão %s, cidade IBGE %d, destinatário %s, endereço %s, volumes %d, peças %d, peso %d kg\n",
		valorOu(fmtPrev(prev), "(não informada)"), doc.CidadeIBGE, valorOu(doc.Nome, "(não informado)"),
		valorOu(strings.TrimSpace(doc.Rua+" "+doc.NumeroRua), "(não informado)"), doc.Volumes, doc.Pecas, doc.Peso)

	cfg := configOpenTech()
	if !*enviar {
		env, err := opentech.EnvelopeIncluirDocumentosAE("CHAVE-DO-SGRLOGIN", cfg.PAS, cfg.Cliente, *ae, []opentech.NovoDocumento{doc})
		if err != nil {
			return err
		}
		fmt.Println("\nPedido (sgrIncluirDocumentoAE), como seria enviado; PAS e cliente 0 são buscados no login:")
		fmt.Println(xmlEmLinhas(string(env)))
		fmt.Println("\nSimulação: nada foi enviado à OpenTech. Para gravar, repita com -enviar.")
		return nil
	}
	if err := cfg.Validar(); err != nil {
		return err
	}
	ot := opentech.Novo(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	fmt.Println("\nEnviando à OpenTech (sgrIncluirDocumentoAE)...")
	r, err := ot.IncluirDocumentosAE(ctx, *ae, []opentech.NovoDocumento{doc})
	if err != nil {
		return err
	}
	fmt.Printf("ReturnID: %s\nReturnDescription: %s\n", valorOu(r.ID, "(vazio)"), valorOu(r.Descricao, "(vazio)"))
	for nome, ls := range r.Tabelas {
		for _, l := range ls {
			fmt.Printf("%s: %s\n", nome, linhaTexto(l))
		}
	}
	for _, l := range r.Linhas {
		if l["CDVIAG"] != "" {
			fmt.Printf("\nIncluído: o documento %s está na AE %s.\n", doc.Numero, l["CDVIAG"])
			return nil
		}
	}
	return fmt.Errorf("a OpenTech não confirmou a inclusão: %s", valorOu(r.Descricao, "sem descrição"))
}

func valorOu(s, padrao string) string {
	if strings.TrimSpace(s) == "" {
		return padrao
	}
	return s
}

func fmtPrev(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.In(domain.Loc).Format("02/01/2006 15:04")
}

// xmlEmLinhas: o pedido com um elemento por linha e recuo pela profundidade,
// para conferir (o conteúdo é o mesmo que vai na chamada).
func xmlEmLinhas(x string) string {
	brutas := strings.Split(strings.ReplaceAll(x, "><", ">\n<"), "\n")
	// O elemento vazio ("<dsRua></dsRua>") fica numa linha só.
	var partes []string
	for i := 0; i < len(brutas); i++ {
		p := brutas[i]
		if i+1 < len(brutas) && strings.HasPrefix(p, "<") && !strings.HasPrefix(p, "</") && strings.HasSuffix(p, ">") &&
			brutas[i+1] == "</"+strings.TrimPrefix(p, "<") {
			p += brutas[i+1]
			i++
		}
		partes = append(partes, p)
	}
	var b strings.Builder
	prof := 0
	for _, p := range partes {
		fecha := strings.HasPrefix(p, "</")
		if fecha && prof > 0 {
			prof--
		}
		b.WriteString(strings.Repeat("  ", prof) + p + "\n")
		abre := strings.HasPrefix(p, "<") && !fecha && !strings.HasPrefix(p, "<?") && !strings.HasSuffix(p, "/>") && !strings.Contains(p, "</")
		if abre {
			prof++
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

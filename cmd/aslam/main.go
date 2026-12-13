// Comando aslam: servidor web e tarefas de administração.
//
//	aslam serve                         sobe o site
//	aslam usuario criar -login -nome -perfil
//	aslam usuario senha -login
//	aslam usuario convite -login
//	aslam importar-planilha -arquivo -ano [-modo] [-simular]
//	aslam backup -destino arquivo.db
//	aslam wms backup -destino arquivo.db
//	aslam wms importar-planilha -arquivo X.xlsx [-simular]
//	aslam escoltas backup -destino arquivo.db
//	aslam escoltas importar-planilha -arquivo X.xlsx [-ano 2026] [-simular] [-substituir]
//	aslam clientes backup -destino arquivo.db
//	aslam orcamento backup -destino arquivo.db
//	aslam rastreio backup -destino arquivo.db
//	aslam rastreio consultar
//	aslam rastreio importar-mes -mes 01/2026 [-simular]
//	aslam versao
//
// Configuração por variáveis de ambiente (ver deploy/aslam.env.example);
// as flags de "serve" têm precedência.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // fuso embutido: o VPS pode não ter /usr/share/zoneinfo

	averbacaoui "aslam/internal/averbacao/webui"
	"aslam/internal/clientes"
	"aslam/internal/domain"
	"aslam/internal/escoltas"
	escoltasui "aslam/internal/escoltas/webui"
	"aslam/internal/opentech"
	"aslam/internal/ops"
	"aslam/internal/orcamento"
	orcamentoui "aslam/internal/orcamento/webui"
	"aslam/internal/planilha"
	"aslam/internal/rastreio"
	"aslam/internal/sincronia"
	"aslam/internal/store"
	"aslam/internal/web"
	"aslam/internal/wms/banco"
	wmsops "aslam/internal/wms/ops"
	wmsplanilha "aslam/internal/wms/planilha"
	"aslam/internal/wms/webui"
	webassets "aslam/web"
	averbacaoassets "aslam/web/averbacao"
	escoltasassets "aslam/web/escoltas"
	orcamentoassets "aslam/web/orcamento"
	wmsassets "aslam/web/wms"

	"golang.org/x/term"
)

var version = "dev"

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envBool(key string, def bool) bool {
	v := strings.ToLower(env(key, ""))
	switch v {
	case "1", "true", "sim", "yes", "on":
		return true
	case "0", "false", "nao", "não", "no", "off":
		return false
	}
	return def
}

func envInt(key string, def int) int {
	if n, err := strconv.Atoi(env(key, "")); err == nil {
		return n
	}
	return def
}

func usage() {
	fmt.Fprint(os.Stderr, `Aslam — Controle de Viagens

Uso:
  aslam serve [flags]                       sobe o servidor web
  aslam usuario criar -login L -nome N -perfil admin|operador|consulta|visualizacao|visualizacao_relatorios [-sem-senha]
  aslam usuario senha -login L              redefine a senha
  aslam usuario convite -login L            gera um código de convite (30 minutos, uso único) para o usuário cadastrar a senha
  aslam importar-planilha -arquivo X.xlsx [-ano 2026] [-modo recusar|substituir|acrescentar] [-simular]
  aslam backup -destino arquivo.db          cópia consistente do banco (e do banco fiscal, em arquivo-fiscal.db)
  aslam wms backup -destino arquivo.db      cópia consistente do banco do WMS
  aslam wms importar-planilha -arquivo X.xlsx [-simular]
                                            importa a aba CARGAS da planilha do WMS
  aslam escoltas backup -destino arquivo.db cópia consistente do banco do Controle de Escoltas
  aslam escoltas importar-planilha -arquivo X.xlsx [-ano 2026] [-simular] [-substituir]
                                            importa as abas mensais da planilha de escoltas do RJ
  aslam clientes backup -destino arquivo.db cópia consistente do banco de clientes (Administração → Clientes)
  aslam orcamento backup -destino arquivo.db
                                            cópia consistente do banco do Orçamento de Logística MI
  aslam rastreio backup -destino arquivo.db cópia consistente do banco do rastreio (km das AEs pela OpenTech)
  aslam rastreio consultar                  faz uma consulta à OpenTech agora (sem esperar os 40 minutos)
  aslam rastreio consultar -conferir-dias N a mesma consulta, conferindo a chegada e a saída das notas sem saída de até N dias atrás
  aslam rastreio importar-mes -mes MM/AAAA [-simular]  importa pela OpenTech as notas de um mês passado (só naquele mês)
  aslam viagem excluir -id N -ae AE         exclui uma linha do painel (a AE confere que é a linha certa)
  aslam versao

O WMS de Expedição (/wms) usa um banco próprio: ASLAM_WMS_DB (padrão dados/wms.db).
O Controle de Escoltas (/escoltas) também: ASLAM_ESCOLTAS_DB (padrão dados/escoltas.db).
E o cadastro de clientes (Administração → Clientes): ASLAM_CLIENTES_DB (padrão dados/clientes.db).
O Orçamento de Logística MI (/orcamento): ASLAM_ORCAMENTO_DB (padrão dados/orcamento.db).
O km percorrido das AEs (OpenTech) fica em ASLAM_RASTREIO_DB (padrão dados/rastreio.db); a consulta
roda a cada ASLAM_RASTREIO_MINUTOS (padrão 40), de ASLAM_RASTREIO_INICIO a ASLAM_RASTREIO_FIM
(padrão 05:00 às 19:00, horário de ASLAM_TZ) e nos horários de ASLAM_RASTREIO_EXTRA (padrão 23:00;
separados por vírgula; vazio, nenhum), quando ASLAM_OPENTECH_USUARIO, ASLAM_OPENTECH_SENHA e
ASLAM_OPENTECH_DOMINIO estão definidas (opcionais: ASLAM_OPENTECH_URL, ASLAM_OPENTECH_PAS, ASLAM_OPENTECH_CLIENTE).
Peso e autorização de cada NF, CTe, descarga e diferença ficam no banco fiscal:
ASLAM_FISCAL_DB (padrão: fiscal.db na pasta do banco), anexado ao banco principal.

A senha é pedida no terminal (ou lida de ASLAM_SENHA, para scripts).
`)
}

func main() {
	log.SetFlags(log.LstdFlags)
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	if tz := env("ASLAM_TZ", "America/Sao_Paulo"); tz != "" {
		if loc, err := time.LoadLocation(tz); err == nil {
			domain.SetLocation(loc)
		} else {
			log.Fatalf("fuso inválido %q: %v", tz, err)
		}
	}
	var err error
	switch os.Args[1] {
	case "serve":
		err = cmdServe(os.Args[2:])
	case "usuario":
		err = cmdUsuario(os.Args[2:])
	case "importar-planilha":
		err = cmdImportar(os.Args[2:])
	case "backup":
		err = cmdBackup(os.Args[2:])
	case "wms":
		err = cmdWMS(os.Args[2:])
	case "escoltas":
		err = cmdEscoltas(os.Args[2:])
	case "clientes":
		err = cmdClientes(os.Args[2:])
	case "orcamento":
		err = cmdOrcamento(os.Args[2:])
	case "rastreio":
		err = cmdRastreio(os.Args[2:])
	case "viagem":
		err = cmdViagem(os.Args[2:])
	case "versao", "version", "-v", "--version":
		fmt.Println("aslam", version)
	case "-h", "--help", "help", "ajuda":
		usage()
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "erro:", err)
		os.Exit(1)
	}
}

// openStore abre o banco com o banco fiscal (ASLAM_FISCAL_DB; vazio =
// fiscal.db na pasta do banco). ASLAM_FISCAL_RECOPIAR=1 só quando o
// fiscal.db se perdeu sem backup (recopia os valores antigos das viagens).
func openStore(path string) (*store.Store, error) {
	return openStoreFiscal(path, env("ASLAM_FISCAL_DB", ""))
}

func openStoreFiscal(path, fiscal string) (*store.Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, err
	}
	if fiscal != "" {
		if err := os.MkdirAll(filepath.Dir(fiscal), 0o750); err != nil {
			return nil, err
		}
	}
	return store.OpenCom(path, store.Opcoes{Fiscal: fiscal, RecopiarFiscal: envBool("ASLAM_FISCAL_RECOPIAR", false)})
}

func cmdServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", env("ASLAM_ADDR", "127.0.0.1:8080"), "endereço de escuta")
	dbPath := fs.String("db", env("ASLAM_DB", "dados/aslam.db"), "arquivo do banco SQLite")
	dev := fs.Bool("dev", envBool("ASLAM_DEV", false), "modo desenvolvimento (relê templates do disco)")
	webDir := fs.String("web", env("ASLAM_WEB_DIR", "web"), "pasta web/ (só no modo dev)")
	secure := fs.Bool("cookie-seguro", envBool("ASLAM_COOKIE_SECURE", true), "cookie só em HTTPS (desligue apenas em teste local)")
	proxy := fs.Bool("proxy", envBool("ASLAM_TRUST_PROXY", true), "confiar no IP informado pelo proxy (Caddy, Nginx, Fly.io)")
	ipHeader := fs.String("ip-header", env("ASLAM_IP_HEADER", ""), "cabeçalho com o IP do cliente (Fly-Client-IP no Fly.io; vazio usa X-Forwarded-For)")
	horas := fs.Int("sessao-horas", envInt("ASLAM_SESSION_HOURS", 12), "duração da sessão em horas")
	backupDir := fs.String("backup-dir", env("ASLAM_BACKUP_DIR", "dados/backups"), "pasta dos backups diários")
	backupKeep := fs.Int("backup-manter", envInt("ASLAM_BACKUP_KEEP", 14), "quantos backups diários manter (0 desliga)")
	backupHour := fs.Int("backup-hora", envInt("ASLAM_BACKUP_HOUR", 2), "hora do backup diário (0-23)")
	upload := fs.Int("upload-mb", envInt("ASLAM_UPLOAD_MB", 50), "tamanho máximo de upload, em MB")
	wmsDB := fs.String("wms-db", env("ASLAM_WMS_DB", "dados/wms.db"), "arquivo do banco do WMS de Expedição (separado do aslam.db)")
	escoltasDB := fs.String("escoltas-db", env("ASLAM_ESCOLTAS_DB", "dados/escoltas.db"), "arquivo do banco do Controle de Escoltas (separado do aslam.db)")
	clientesDB := fs.String("clientes-db", env("ASLAM_CLIENTES_DB", "dados/clientes.db"), "arquivo do banco de clientes (Administração → Clientes)")
	orcamentoDB := fs.String("orcamento-db", env("ASLAM_ORCAMENTO_DB", "dados/orcamento.db"), "arquivo do banco do Orçamento de Logística MI")
	rastreioDB := fs.String("rastreio-db", env("ASLAM_RASTREIO_DB", "dados/rastreio.db"), "arquivo do banco do rastreio (km das AEs pela OpenTech)")
	fiscalDB := fs.String("fiscal-db", env("ASLAM_FISCAL_DB", ""), "arquivo do banco fiscal (vazio: fiscal.db na pasta do -db)")
	fs.Parse(args)

	logger := log.New(os.Stdout, "", log.LstdFlags)
	st, err := openStoreFiscal(*dbPath, *fiscalDB)
	if err != nil {
		return err
	}
	logger.Printf("banco fiscal: %s", st.ArquivoFiscal())
	defer st.Close()

	if n, _ := st.CountUsers(context.Background()); n == 0 {
		logger.Printf("ATENÇÃO: nenhum usuário cadastrado. Crie o administrador com:\n  aslam usuario criar -login admin -nome \"Administrador\" -perfil admin")
	}

	wb, err := banco.Abrir(*wmsDB)
	if err != nil {
		return err
	}
	defer wb.Fechar()
	eb, err := escoltas.Abrir(*escoltasDB)
	if err != nil {
		return err
	}
	defer eb.Fechar()
	cb, err := clientes.Abrir(*clientesDB)
	if err != nil {
		return err
	}
	defer cb.Fechar()
	rb, err := rastreio.Abrir(*rastreioDB)
	if err != nil {
		return err
	}
	defer rb.Fechar()
	ob, err := orcamento.Abrir(*orcamentoDB)
	if err != nil {
		return err
	}
	defer ob.Fechar()

	srv, err := web.New(web.Config{
		Addr: *addr, CookieSecure: *secure, SessionTTL: time.Duration(*horas) * time.Hour,
		Dev: *dev, WebDir: *webDir, MaxUploadMB: int64(*upload), TrustedProxy: *proxy, IPHeader: *ipHeader, BackupDir: *backupDir,
	}, st, webassets.FS, logger)
	if err != nil {
		return err
	}
	defer srv.Close()
	srv.UsarClientes(cb)
	srv.UsarRastreio(rb)
	modWMS := webui.Novo(wmsops.Novo(wb), st, wmsassets.FS, *backupDir)
	srv.AdicionarModulo(modWMS)
	defer modWMS.Encerrar()
	srv.AdicionarModulo(escoltasui.Novo(eb, st, escoltasassets.FS))
	srv.AdicionarModulo(averbacaoui.Novo(averbacaoassets.FS))
	srv.AdicionarModulo(orcamentoui.Novo(ob, orcamentoassets.FS))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *backupKeep > 0 {
		st.ScheduleBackups(ctx, *backupDir, *backupKeep, *backupHour, logger.Printf)
		wb.AgendarBackups(ctx, *backupDir, *backupKeep, *backupHour, logger.Printf)
		eb.AgendarBackups(ctx, *backupDir, *backupKeep, *backupHour, logger.Printf)
		cb.AgendarBackups(ctx, *backupDir, *backupKeep, *backupHour, logger.Printf)
		rb.AgendarBackups(ctx, *backupDir, *backupKeep, *backupHour, logger.Printf)
		ob.AgendarBackups(ctx, *backupDir, *backupKeep, *backupHour, logger.Printf)
	}
	srv.IniciarFaturamento(ctx)
	if ot, col, err := coletorRastreio(rb, st, logger.Printf, 0, true); err != nil {
		logger.Printf("rastreio: consulta à OpenTech desligada (%v)", err)
	} else {
		srv.UsarOpenTech(ot) // o Relatório de Km confere a situação das AEs
		srv.UsarPausa(col)   // o seletor de pausa em Dados completos e Dados Fiscais
		col.AoTerminar(srv.AvisarRastreio)
		col.Iniciar(ctx)
		srv.VigiarConsultas(ctx, 30*time.Second) // a consulta manual (aslam rastreio consultar) também recarrega o mapa
		extra := ""
		if x := rastreio.TextoExtras(col.Extras()); x != "" {
			extra = " e às " + x
		}
		logger.Printf("rastreio: consulta à OpenTech a cada %v, das %s%s (horário de %s); a que falhar, de novo em %v, até %d vezes",
			col.Intervalo(), col.Janela(), extra, domain.Loc, rastreio.EsperaNovaTentativa, rastreio.MaxNovasTentativas)
	}
	if !*secure {
		logger.Printf("ATENÇÃO: cookie sem a flag Secure (-cookie-seguro=false). Use só em teste local.")
	}
	return srv.ListenAndServe(ctx)
}

// readPassword pede a senha sem eco, ou lê ASLAM_SENHA.
func readPassword(prompt string, confirm bool) (string, error) {
	if p := os.Getenv("ASLAM_SENHA"); p != "" {
		return p, nil
	}
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		return strings.TrimRight(line, "\r\n"), err
	}
	fmt.Fprint(os.Stderr, prompt)
	b, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	if confirm {
		fmt.Fprint(os.Stderr, "Repita a senha: ")
		b2, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", err
		}
		if string(b) != string(b2) {
			return "", errors.New("as senhas não conferem")
		}
	}
	return string(b), nil
}

func cmdUsuario(args []string) error {
	if len(args) == 0 {
		usage()
		return errors.New("informe criar, senha ou convite")
	}
	fs := flag.NewFlagSet("usuario", flag.ExitOnError)
	dbPath := fs.String("db", env("ASLAM_DB", "dados/aslam.db"), "arquivo do banco")
	login := fs.String("login", "", "login")
	nome := fs.String("nome", "", "nome completo")
	perfil := fs.String("perfil", store.PerfilOperador, "modelo de acesso (preenche a grade): admin, operador, consulta, visualizacao ou visualizacao_relatorios")
	semSenha := fs.Bool("sem-senha", false, "criar sem senha: o usuário cadastra a dele com o código de convite, que sai na tela")
	fs.Parse(args[1:])
	if *login == "" {
		return errors.New("informe -login")
	}
	st, err := openStore(*dbPath)
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := context.Background()
	actor := store.Actor{Nome: "linha de comando"}

	switch args[0] {
	case "criar":
		if *nome == "" {
			*nome = *login
		}
		senha := ""
		if !*semSenha {
			if senha, err = readPassword("Senha (mínimo 8 caracteres): ", true); err != nil {
				return err
			}
			if senha == "" {
				return errors.New("informe a senha (ou use -sem-senha para o usuário cadastrar a dele com um código de convite)")
			}
		}
		u, err := st.CreateUser(ctx, actor, *login, *nome, senha, *perfil, false)
		if err != nil {
			return err
		}
		if !u.SemSenha {
			fmt.Printf("Usuário %q criado (perfil %s).\n", u.Login, u.Perfil)
			break
		}
		fmt.Printf("Usuário %q criado sem senha (perfil %s).\n", u.Login, u.Perfil)
		return imprimirConvite(ctx, st, actor, u)
	case "senha":
		u, err := st.UserByLogin(ctx, *login)
		if err != nil {
			return fmt.Errorf("usuário %q não encontrado", *login)
		}
		senha, err := readPassword("Nova senha: ", true)
		if err != nil {
			return err
		}
		if err := st.SetPassword(ctx, actor, u.ID, senha, false, ""); err != nil {
			return err
		}
		fmt.Printf("Senha de %q redefinida; as sessões abertas foram encerradas.\n", u.Login)
	case "convite":
		u, err := st.UserByLogin(ctx, *login)
		if err != nil {
			return fmt.Errorf("usuário %q não encontrado", *login)
		}
		return imprimirConvite(ctx, st, actor, u)
	default:
		return fmt.Errorf("subcomando desconhecido: %s", args[0])
	}
	return nil
}

// imprimirConvite gera o código de convite do usuário e o mostra (uma vez
// só: no banco fica o hash).
func imprimirConvite(ctx context.Context, st *store.Store, actor store.Actor, u *store.User) error {
	c, err := st.GerarConvite(ctx, actor, u.ID)
	if err != nil {
		return err
	}
	fmt.Printf("Código de convite de %q: %s\nVale até %s, uma única vez. Passe ao usuário, de forma reservada, o código e o endereço do cadastro (o do site seguido de /primeiro-acesso; a tela de entrada não tem link para ele): lá, ele digita o login, o código e a senha nova.\n",
		u.Login, c.Codigo, c.Expira.Format("02/01/2006 15:04"))
	return nil
}

func cmdImportar(args []string) error {
	fs := flag.NewFlagSet("importar-planilha", flag.ExitOnError)
	dbPath := fs.String("db", env("ASLAM_DB", "dados/aslam.db"), "arquivo do banco")
	arquivo := fs.String("arquivo", "", "pasta de trabalho .xlsx do sistema antigo")
	ano := fs.Int("ano", 0, "ano das abas JANEIRO..DEZEMBRO (0: automático, pelas datas)")
	modo := fs.String("modo", string(planilha.ModoRecusar), "recusar | substituir | acrescentar (competência que já tem dados)")
	simular := fs.Bool("simular", false, "só mostra o relatório, sem gravar")
	fs.Parse(args)
	if *arquivo == "" {
		return errors.New("informe -arquivo")
	}
	f, err := os.Open(*arquivo)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := openStore(*dbPath)
	if err != nil {
		return err
	}
	defer st.Close()
	rep, err := planilha.Importar(context.Background(), st, store.Actor{Nome: "linha de comando"}, f, filepath.Base(*arquivo), *ano, planilha.Modo(*modo), *simular)
	if err != nil {
		return err
	}
	printReport(rep)
	return nil
}

func printReport(rep *planilha.Report) {
	if rep.Simulacao {
		fmt.Println("SIMULAÇÃO — nada foi gravado.")
	}
	ano := "automático"
	if rep.Ano != 0 {
		ano = strconv.Itoa(rep.Ano)
	}
	fmt.Printf("Arquivo: %s · ano %s\n\n", rep.Arquivo, ano)
	for _, a := range rep.Abas {
		comp := "—"
		if a.Comp.Mes != 0 {
			comp = a.Comp.Label()
			if a.PorData {
				comp = "pela data → " + comp
			}
		}
		fmt.Printf("%-10s %s: %d linha(s), %d importada(s), %d vazia(s) ignorada(s), %d AE(s)\n",
			a.Aba, comp, a.Linhas, a.Importadas, a.Vazias, a.AEs)
		t := a.Totais
		fmt.Printf("           cards agora: entregue %d · em viagem %d · aguardando %d · possível atraso %d · em atraso %d · devoluções %d · alertas %d\n",
			t.Entregue, t.EmViagem, t.AguardandoDescarga, t.PossivelAtraso, t.EmAtraso, t.Devolucoes, t.Alerts)
		if a.Recusada != "" {
			fmt.Printf("           NÃO GRAVADA: %s (use -modo substituir ou acrescentar)\n", a.Recusada)
		}
		if a.Aviso != "" {
			fmt.Printf("           ao gravar: %s\n", a.Aviso)
		}
		if a.SemData > 0 {
			fmt.Printf("           %d linha(s) sem data para definir o mês ficaram de fora\n", a.SemData)
		}
		if a.LinhaCab > 1 {
			fmt.Printf("           cabeçalho na linha %d\n", a.LinhaCab)
		}
		if a.FormulaDifs > 0 {
			fmt.Printf("           %d linha(s) com Valor Autorizado diferente do recalculado\n", a.FormulaDifs)
		}
		if a.SemanasCalc {
			fmt.Println("           semanas calculadas pela menor data da AE")
		}
		if len(a.SemColunas) > 0 {
			fmt.Printf("           colunas ausentes na aba: %s\n", strings.Join(a.SemColunas, ", "))
		}
		if len(a.Ignoradas) > 0 {
			fmt.Printf("           colunas sem correspondência, ignoradas: %s\n", strings.Join(a.Ignoradas, ", "))
		}
		for _, an := range a.Anomalias {
			fmt.Printf("           valor ilegível: %s\n", an)
		}
	}
	if len(rep.Ignoradas) > 0 {
		fmt.Printf("\nAbas não lidas: %s\n", strings.Join(rep.Ignoradas, ", "))
	}
	fmt.Printf("Cálculos de descarga: %d\n", rep.Calculos)
}

func cmdBackup(args []string) error {
	fs := flag.NewFlagSet("backup", flag.ExitOnError)
	dbPath := fs.String("db", env("ASLAM_DB", "dados/aslam.db"), "arquivo do banco")
	dest := fs.String("destino", "", "arquivo de destino")
	fs.Parse(args)
	if *dest == "" {
		return errors.New("informe -destino")
	}
	st, err := openStore(*dbPath)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.Backup(context.Background(), *dest); err != nil {
		return err
	}
	fmt.Println("Backup gravado em", *dest)
	fiscal := strings.TrimSuffix(*dest, ".db") + "-fiscal.db"
	if err := st.BackupFiscal(context.Background(), fiscal); err != nil {
		return fmt.Errorf("backup do banco fiscal: %w", err)
	}
	fmt.Println("Backup do banco fiscal gravado em", fiscal)
	return nil
}

func cmdWMS(args []string) error {
	if len(args) == 0 {
		usage()
		return errors.New("informe backup ou importar-planilha")
	}
	fs := flag.NewFlagSet("wms", flag.ExitOnError)
	dbPath := fs.String("db", env("ASLAM_WMS_DB", "dados/wms.db"), "arquivo do banco do WMS")
	dest := fs.String("destino", "", "arquivo de destino (backup)")
	arquivo := fs.String("arquivo", "", "planilha .xlsx do WMS (importar-planilha)")
	simular := fs.Bool("simular", false, "só mostra o relatório, sem gravar")
	fs.Parse(args[1:])
	wb, err := banco.Abrir(*dbPath)
	if err != nil {
		return err
	}
	defer wb.Fechar()
	ctx := context.Background()
	switch args[0] {
	case "backup":
		if *dest == "" {
			return errors.New("informe -destino")
		}
		if err := wb.Backup(ctx, *dest); err != nil {
			return err
		}
		fmt.Println("Backup do WMS gravado em", *dest)
	case "importar-planilha":
		if *arquivo == "" {
			return errors.New("informe -arquivo")
		}
		f, err := os.Open(*arquivo)
		if err != nil {
			return err
		}
		defer f.Close()
		rel, err := wmsplanilha.Importar(ctx, wb, banco.Autor{Login: "linha de comando", Nome: "linha de comando"}, f, filepath.Base(*arquivo), *simular)
		if err != nil {
			return err
		}
		if rel.Simulacao {
			fmt.Println("SIMULAÇÃO — nada foi gravado.")
		}
		fmt.Printf("Aba %s (cabeçalho na linha %d): %d linha(s) com dados, %d importada(s), %d erro(s)\n", rel.Aba, rel.LinhaCab, rel.Lidas, rel.Importadas, len(rel.Erros))
		for _, e := range rel.Erros {
			fmt.Println("  ", e)
		}
		if len(rel.SemColuna) > 0 {
			fmt.Println("Colunas não encontradas:", strings.Join(rel.SemColuna, ", "))
		}
		if len(rel.ListasNovas) > 0 {
			fmt.Println("Listas:", strings.Join(rel.ListasNovas, ", "))
		}
	default:
		return fmt.Errorf("subcomando desconhecido: %s", args[0])
	}
	return nil
}

func cmdEscoltas(args []string) error {
	if len(args) == 0 {
		usage()
		return errors.New("informe backup ou importar-planilha")
	}
	fs := flag.NewFlagSet("escoltas", flag.ExitOnError)
	dbPath := fs.String("db", env("ASLAM_ESCOLTAS_DB", "dados/escoltas.db"), "arquivo do banco do Controle de Escoltas")
	dest := fs.String("destino", "", "arquivo de destino (backup)")
	arquivo := fs.String("arquivo", "", "planilha .xlsx das escoltas (importar-planilha)")
	ano := fs.Int("ano", 0, "ano das abas mensais (0: o ano do nome do arquivo)")
	simular := fs.Bool("simular", false, "só mostra o relatório, sem gravar")
	substituir := fs.Bool("substituir", false, "apaga as escoltas do banco e grava as da planilha")
	fs.Parse(args[1:])
	eb, err := escoltas.Abrir(*dbPath)
	if err != nil {
		return err
	}
	defer eb.Fechar()
	ctx := context.Background()
	switch args[0] {
	case "backup":
		if *dest == "" {
			return errors.New("informe -destino")
		}
		if err := eb.Backup(ctx, *dest); err != nil {
			return err
		}
		fmt.Println("Backup das escoltas gravado em", *dest)
	case "importar-planilha":
		if *arquivo == "" {
			return errors.New("informe -arquivo")
		}
		f, err := os.Open(*arquivo)
		if err != nil {
			return err
		}
		defer f.Close()
		rel, err := escoltas.Importar(ctx, eb, escoltas.Autor{Login: "linha de comando", Nome: "linha de comando"}, f, filepath.Base(*arquivo), *ano, *simular, *substituir)
		if err != nil {
			return err
		}
		if rel.Simulacao {
			fmt.Println("SIMULAÇÃO — nada foi gravado.")
		}
		fmt.Printf("%s · ano %d · %d escolta(s)\n", rel.Arquivo, rel.Ano, rel.Total)
		for _, a := range rel.Abas {
			fmt.Printf("  %-10s %3d\n", a.Nome, a.Linhas)
		}
		for _, st := range escoltas.Situacoes {
			fmt.Printf("  %-18s %3d\n", st.Nome(), rel.PorSit[st])
		}
		if len(rel.Repetidos) > 0 {
			fmt.Println("Nº SLC em mais de uma linha (importadas todas):", rel.Repetidos)
		}
		if len(rel.Ignoradas) > 0 {
			fmt.Println("Abas ignoradas (não são de mês):", strings.Join(rel.Ignoradas, ", "))
		}
	default:
		usage()
		return fmt.Errorf("subcomando desconhecido: %s", args[0])
	}
	return nil
}

// coletorRastreio monta o cliente da OpenTech com as credenciais do
// ambiente e o coletor que o usa (sem elas, a consulta fica desligada): a
// cada consulta, primeiro o painel (notas novas e atualizadas,
// internal/sincronia; a primeira do dia confere todas as notas sem saída),
// depois as posições e o km das AEs do painel.
//
// conferirDias > 0 (aslam rastreio consultar -conferir-dias): a consulta é
// completa e volta esses dias na previsão das notas sem saída, para
// recuperar as antigas. retomarDia: a conferência completa que já rodou
// hoje (em outro processo, ou antes de o servidor reiniciar) não roda de
// novo na primeira consulta, que assim não demora mais que as outras.
// configOpenTech: o acesso à OpenTech pelas variáveis de ambiente (no Fly,
// secrets).
func configOpenTech() (opentech.Config, error) {
	cfg := opentech.Config{
		URL:     env("ASLAM_OPENTECH_URL", opentech.URLProducao),
		Usuario: env("ASLAM_OPENTECH_USUARIO", ""),
		Senha:   os.Getenv("ASLAM_OPENTECH_SENHA"),
		Dominio: env("ASLAM_OPENTECH_DOMINIO", ""),
		PAS:     envInt("ASLAM_OPENTECH_PAS", 0),
		Cliente: envInt("ASLAM_OPENTECH_CLIENTE", 0),
	}
	return cfg, cfg.Validar()
}

func coletorRastreio(rb *rastreio.Banco, st *store.Store, logf func(string, ...any), conferirDias int, retomarDia bool) (*opentech.Cliente, *rastreio.Coletor, error) {
	cfg, err := configOpenTech()
	if err != nil {
		return nil, nil, err
	}
	janela, err := rastreio.ParseJanela(env("ASLAM_RASTREIO_INICIO", "05:00"), env("ASLAM_RASTREIO_FIM", "19:00"))
	if err != nil {
		return nil, nil, fmt.Errorf("janela do rastreio: %w", err)
	}
	intervalo := time.Duration(envInt("ASLAM_RASTREIO_MINUTOS", 40)) * time.Minute
	extras, err := rastreio.ParseExtras(env("ASLAM_RASTREIO_EXTRA", "23:00"))
	if err != nil {
		return nil, nil, fmt.Errorf("horário extra do rastreio: %w", err)
	}
	ot := opentech.Novo(cfg)
	col := rastreio.NovoColetor(rb, ot, rastreio.AEsDoPainel(st), intervalo, logf).ComJanela(janela).ComExtras(extras)
	var conferidoEm string // dia da última sincronização completa
	if retomarDia {
		if em, ok, err := rb.UltimoPainelSemErro(context.Background()); err != nil {
			logf("rastreio: última sincronização do painel: %v", err)
		} else if ok {
			// A primeira sincronização sem erro do dia é a completa.
			conferidoEm = em.In(domain.Loc).Format("2006-01-02")
		}
	}
	col.AntesDeLer(func(ctx context.Context) (rastreio.ResumoPainel, error) {
		agora := domain.Now()
		dia := agora.In(domain.Loc).Format("2006-01-02")
		r, err := sincronia.SincronizarCom(ctx, st, ot, agora, dia != conferidoEm || conferirDias > 0, conferirDias)
		if r == nil {
			return rastreio.ResumoPainel{}, err
		}
		if err == nil {
			conferidoEm = dia
		}
		for ae, n := range r.Canceladas {
			logf("painel pela OpenTech: AE %s cancelada na OpenTech: %d nota(s) excluída(s) do painel", ae, n)
		}
		for _, a := range r.Avisos {
			logf("painel pela OpenTech: %s", a)
		}
		return rastreio.ResumoPainel{Texto: r.Texto(), Novas: r.Novas, Alteradas: r.Alteradas}, err
	})
	return ot, col, nil
}

// cmdRastreio: backup do rastreio.db, uma consulta à OpenTech agora ou a
// importação de um mês passado para o painel.
func cmdRastreio(args []string) error {
	if len(args) == 0 || (args[0] != "backup" && args[0] != "consultar" && args[0] != "importar-mes") {
		usage()
		return errors.New("informe backup, consultar ou importar-mes")
	}
	fs := flag.NewFlagSet("rastreio", flag.ExitOnError)
	dbPath := fs.String("db", env("ASLAM_RASTREIO_DB", "dados/rastreio.db"), "arquivo do banco do rastreio")
	dest := fs.String("destino", "", "arquivo de destino (backup)")
	principal := fs.String("db-principal", env("ASLAM_DB", "dados/aslam.db"), "banco principal (as AEs do painel, para consultar)")
	fiscal := fs.String("fiscal-db", env("ASLAM_FISCAL_DB", ""), "banco fiscal (vazio: fiscal.db na pasta do banco principal)")
	conferir := fs.Int("conferir-dias", 0, "consultar: conferir a chegada e a saída das notas sem saída com a previsão de entrega de até tantos dias atrás (0: os 15 da conferência do dia)")
	mesTxt := fs.String("mes", "", "importar-mes: o mês, MM/AAAA")
	simular := fs.Bool("simular", false, "importar-mes: consulta a OpenTech e mostra o que gravaria, sem gravar (nem as chegadas e saídas)")
	fs.Parse(args[1:])
	if args[0] == "importar-mes" {
		return importarMesOpenTech(*principal, *fiscal, *mesTxt, *simular)
	}
	rb, err := rastreio.Abrir(*dbPath)
	if err != nil {
		return err
	}
	defer rb.Fechar()
	ctx := context.Background()
	if args[0] == "backup" {
		if *dest == "" {
			return errors.New("informe -destino")
		}
		if err := rb.Backup(ctx, *dest); err != nil {
			return err
		}
		fmt.Println("Backup do rastreio gravado em", *dest)
		return nil
	}
	st, err := openStoreFiscal(*principal, *fiscal)
	if err != nil {
		return err
	}
	defer st.Close()
	_, col, err := coletorRastreio(rb, st, log.Printf, *conferir, false)
	if err != nil {
		return err
	}
	r, err := col.Consultar(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("Consulta %d: %d AE(s) lida(s), %d com erro. %s\n", r.Consulta, r.AEs, r.Erros, r.Painel)
	if r.PrimeiroErro != "" {
		fmt.Println("Primeiro erro:", r.PrimeiroErro)
	}
	return nil
}

// importarMesOpenTech: as notas de um mês passado pela OpenTech
// (sincronia.SincronizarMes), só naquele mês.
func importarMesOpenTech(principal, fiscal, mesTxt string, simular bool) error {
	var mes store.Comp
	if _, err := fmt.Sscanf(strings.TrimSpace(mesTxt), "%d/%d", &mes.Mes, &mes.Ano); err != nil || !mes.Valid() {
		return errors.New("informe -mes MM/AAAA")
	}
	cfg, err := configOpenTech()
	if err != nil {
		return err
	}
	st, err := openStoreFiscal(principal, fiscal)
	if err != nil {
		return err
	}
	defer st.Close()
	modo := "gravando"
	if simular {
		modo = "simulação, sem gravar"
	}
	log.Printf("importação de %s pela OpenTech (%s)", mes.Label(), modo)
	r, err := sincronia.SincronizarMes(context.Background(), st, opentech.Novo(cfg), mes, domain.Now(), simular, log.Printf)
	if r != nil {
		for _, a := range r.Avisos {
			log.Printf("aviso: %s", a)
		}
		fmt.Printf("%s: %d AE(s) na OpenTech, %d detalhada(s) (%d sem detalhe), %d placa(s) para chegada e saída.\n",
			mes.Label(), r.AEs, r.Detalhadas, r.SemDetalhe, r.Placas)
		if r.Bloqueadas > 0 {
			fmt.Printf("%d AE(s) com a cidade de origem bloqueada (%s) ficaram fora.\n", r.Bloqueadas, strings.Join(sincronia.OrigensBloqueadas, ", "))
		}
		if simular {
			fmt.Printf("Simulação: %d nota(s) nova(s) a gravar; %d já no mês; %d já em outro mês (não mexidas); %d aviso(s). Nada foi gravado.\n",
				r.Novas, r.Existentes, r.ForaDoMes, len(r.Avisos))
		} else {
			fmt.Printf("Gravado: %d nota(s) nova(s), %d atualizada(s); %d já em outro mês (não mexidas); %d aviso(s).\n",
				r.Novas, r.Alteradas, r.ForaDoMes, len(r.Avisos))
		}
	}
	return err
}

// cmdViagem: excluir uma linha do painel pelo id (linha duplicada), com a
// AE da linha como conferência; vai para a auditoria como a exclusão em
// Administração → Dados completos (a sincronização não a recria).
func cmdViagem(args []string) error {
	if len(args) == 0 || args[0] != "excluir" {
		usage()
		return errors.New("informe excluir")
	}
	fs := flag.NewFlagSet("viagem", flag.ExitOnError)
	dbPath := fs.String("db", env("ASLAM_DB", "dados/aslam.db"), "banco principal")
	fiscal := fs.String("fiscal-db", env("ASLAM_FISCAL_DB", ""), "banco fiscal (vazio: fiscal.db na pasta do banco principal)")
	id := fs.Int64("id", 0, "id da linha")
	ae := fs.String("ae", "", "AE da linha (conferência)")
	fs.Parse(args[1:])
	if *id <= 0 || strings.TrimSpace(*ae) == "" {
		return errors.New("informe -id e -ae")
	}
	st, err := openStoreFiscal(*dbPath, *fiscal)
	if err != nil {
		return err
	}
	defer st.Close()
	t, err := ops.ExcluirLinha(context.Background(), st, store.Actor{Nome: "Linha de comando"}, *id, *ae)
	if err != nil {
		return err
	}
	fmt.Printf("Linha %d excluída: AE %s, documento %s, competência %02d/%d.\n", t.ID, t.AutEmbarque, t.Documento, t.Mes, t.Ano)
	return nil
}

func cmdClientes(args []string) error {
	if len(args) == 0 || args[0] != "backup" {
		usage()
		return errors.New("informe backup")
	}
	fs := flag.NewFlagSet("clientes", flag.ExitOnError)
	dbPath := fs.String("db", env("ASLAM_CLIENTES_DB", "dados/clientes.db"), "arquivo do banco de clientes")
	dest := fs.String("destino", "", "arquivo de destino (backup)")
	fs.Parse(args[1:])
	if *dest == "" {
		return errors.New("informe -destino")
	}
	cb, err := clientes.Abrir(*dbPath)
	if err != nil {
		return err
	}
	defer cb.Fechar()
	if err := cb.Backup(context.Background(), *dest); err != nil {
		return err
	}
	fmt.Println("Backup dos clientes gravado em", *dest)
	return nil
}

func cmdOrcamento(args []string) error {
	if len(args) == 0 || args[0] != "backup" {
		usage()
		return errors.New("informe backup")
	}
	fs := flag.NewFlagSet("orcamento", flag.ExitOnError)
	dbPath := fs.String("db", env("ASLAM_ORCAMENTO_DB", "dados/orcamento.db"), "arquivo do banco do Orçamento de Logística MI")
	dest := fs.String("destino", "", "arquivo de destino (backup)")
	fs.Parse(args[1:])
	if *dest == "" {
		return errors.New("informe -destino")
	}
	ob, err := orcamento.Abrir(*dbPath)
	if err != nil {
		return err
	}
	defer ob.Fechar()
	if err := ob.Backup(context.Background(), *dest); err != nil {
		return err
	}
	fmt.Println("Backup do orçamento gravado em", *dest)
	return nil
}

// Comando aslam: servidor web e tarefas de administração.
//
//	aslam serve                         sobe o site
//	aslam usuario criar -login -nome -perfil
//	aslam usuario senha -login
//	aslam importar-planilha -arquivo -ano [-modo] [-simular]
//	aslam backup -destino arquivo.db
//	aslam wms backup -destino arquivo.db
//	aslam wms importar-planilha -arquivo X.xlsx [-simular]
//	aslam escoltas backup -destino arquivo.db
//	aslam escoltas importar-planilha -arquivo X.xlsx [-ano 2026] [-simular] [-substituir]
//	aslam averbacao backup -destino arquivo.db
//	aslam averbacao importar -arquivo X.xlsx [-controle] [-simular]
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
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // fuso embutido: o VPS pode não ter /usr/share/zoneinfo

	"aslam/internal/averbacao"
	averbacaoui "aslam/internal/averbacao/webui"
	"aslam/internal/domain"
	"aslam/internal/escoltas"
	escoltasui "aslam/internal/escoltas/webui"
	"aslam/internal/planilha"
	"aslam/internal/store"
	"aslam/internal/web"
	"aslam/internal/wms/banco"
	wmsops "aslam/internal/wms/ops"
	wmsplanilha "aslam/internal/wms/planilha"
	"aslam/internal/wms/webui"
	webassets "aslam/web"
	averbacaoassets "aslam/web/averbacao"
	escoltasassets "aslam/web/escoltas"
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
  aslam usuario criar -login L -nome N -perfil admin|operador|visualizacao|visualizacao_relatorios [-sem-senha]
  aslam usuario senha -login L              redefine a senha
  aslam importar-planilha -arquivo X.xlsx [-ano 2026] [-modo recusar|substituir|acrescentar] [-simular]
  aslam backup -destino arquivo.db          cópia consistente do banco (e do banco fiscal, em arquivo-fiscal.db)
  aslam wms backup -destino arquivo.db      cópia consistente do banco do WMS
  aslam wms importar-planilha -arquivo X.xlsx [-simular]
                                            importa a aba CARGAS da planilha do WMS
  aslam escoltas backup -destino arquivo.db cópia consistente do banco do Controle de Escoltas
  aslam escoltas importar-planilha -arquivo X.xlsx [-ano 2026] [-simular] [-substituir]
                                            importa as abas mensais da planilha de escoltas do RJ
  aslam averbacao backup -destino arquivo.db cópia consistente do banco do Controle de Averbação
  aslam averbacao importar -arquivo X.xlsx [-controle] [-simular]
                                            importa o relatório de notas de saída do ERP (com -controle,
                                            também o averbado, o casco e as ocorrências da planilha)
  aslam versao

O WMS de Expedição (/wms) usa um banco próprio: ASLAM_WMS_DB (padrão dados/wms.db).
O Controle de Escoltas (/escoltas) também: ASLAM_ESCOLTAS_DB (padrão dados/escoltas.db).
E o Controle de Averbação (/averbacao): ASLAM_AVERBACAO_DB (padrão dados/averbacao.db).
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
	case "averbacao":
		err = cmdAverbacao(os.Args[2:])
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
	averbacaoDB := fs.String("averbacao-db", env("ASLAM_AVERBACAO_DB", "dados/averbacao.db"), "arquivo do banco do Controle de Averbação (separado do aslam.db)")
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
	ab, err := averbacao.Abrir(*averbacaoDB)
	if err != nil {
		return err
	}
	defer ab.Fechar()

	srv, err := web.New(web.Config{
		Addr: *addr, CookieSecure: *secure, SessionTTL: time.Duration(*horas) * time.Hour,
		Dev: *dev, WebDir: *webDir, MaxUploadMB: int64(*upload), TrustedProxy: *proxy, IPHeader: *ipHeader, BackupDir: *backupDir,
	}, st, webassets.FS, logger)
	if err != nil {
		return err
	}
	defer srv.Close()
	modWMS := webui.Novo(wmsops.Novo(wb), st, wmsassets.FS, *backupDir)
	srv.AdicionarModulo(modWMS)
	defer modWMS.Encerrar()
	srv.AdicionarModulo(escoltasui.Novo(eb, st, escoltasassets.FS))
	srv.AdicionarModulo(averbacaoui.Novo(ab, averbacaoassets.FS))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *backupKeep > 0 {
		st.ScheduleBackups(ctx, *backupDir, *backupKeep, *backupHour, logger.Printf)
		wb.AgendarBackups(ctx, *backupDir, *backupKeep, *backupHour, logger.Printf)
		eb.AgendarBackups(ctx, *backupDir, *backupKeep, *backupHour, logger.Printf)
		ab.AgendarBackups(ctx, *backupDir, *backupKeep, *backupHour, logger.Printf)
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
		return errors.New("informe criar ou senha")
	}
	fs := flag.NewFlagSet("usuario", flag.ExitOnError)
	dbPath := fs.String("db", env("ASLAM_DB", "dados/aslam.db"), "arquivo do banco")
	login := fs.String("login", "", "login")
	nome := fs.String("nome", "", "nome completo")
	perfil := fs.String("perfil", store.PerfilOperador, "modelo de acesso (preenche a grade): admin, operador, visualizacao ou visualizacao_relatorios")
	semSenha := fs.Bool("sem-senha", false, "criar sem senha: o usuário cadastra a dele no primeiro acesso")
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
				return errors.New("informe a senha (ou use -sem-senha para o usuário cadastrar no primeiro acesso)")
			}
		}
		u, err := st.CreateUser(ctx, actor, *login, *nome, senha, *perfil, false)
		if err != nil {
			return err
		}
		if u.SemSenha {
			fmt.Printf("Usuário %q criado sem senha (perfil %s): ele cadastra a senha no primeiro acesso.\n", u.Login, u.Perfil)
		} else {
			fmt.Printf("Usuário %q criado (perfil %s).\n", u.Login, u.Perfil)
		}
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
	default:
		return fmt.Errorf("subcomando desconhecido: %s", args[0])
	}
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

func cmdAverbacao(args []string) error {
	if len(args) == 0 {
		usage()
		return errors.New("informe backup ou importar")
	}
	fs := flag.NewFlagSet("averbacao", flag.ExitOnError)
	dbPath := fs.String("db", env("ASLAM_AVERBACAO_DB", "dados/averbacao.db"), "arquivo do banco do Controle de Averbação")
	dest := fs.String("destino", "", "arquivo de destino (backup)")
	arquivo := fs.String("arquivo", "", "relatório .xlsx de notas de saída do ERP (importar)")
	controle := fs.Bool("controle", false, "também importa o averbado, o casco e as ocorrências da aba de controle da planilha")
	simular := fs.Bool("simular", false, "só mostra o relatório, sem gravar")
	fs.Parse(args[1:])
	ab, err := averbacao.Abrir(*dbPath)
	if err != nil {
		return err
	}
	defer ab.Fechar()
	ctx := context.Background()
	switch args[0] {
	case "backup":
		if *dest == "" {
			return errors.New("informe -destino")
		}
		if err := ab.Backup(ctx, *dest); err != nil {
			return err
		}
		fmt.Println("Backup da averbação gravado em", *dest)
	case "importar":
		if *arquivo == "" {
			return errors.New("informe -arquivo")
		}
		f, err := os.Open(*arquivo)
		if err != nil {
			return err
		}
		defer f.Close()
		rel, err := averbacao.Importar(ctx, ab, averbacao.Autor{Login: "linha de comando", Nome: "linha de comando"}, f, filepath.Base(*arquivo), *controle, *simular)
		if err != nil {
			return err
		}
		if rel.Simulacao {
			fmt.Println("SIMULAÇÃO — nada foi gravado.")
		}
		fmt.Printf("%s · emissão de %s a %s · %d nota(s) em %d linha(s): %d nova(s), %d atualizada(s), %d colada(s) em dobro\n",
			rel.Arquivo, averbacao.FmtData(rel.De), averbacao.FmtData(rel.Ate), rel.Notas, rel.Linhas, rel.NotasNovas, rel.NotasAtualizadas, rel.NotasEmDobro)
		for _, u := range averbacao.Unidades {
			fmt.Printf("  %-12s %4d nota(s)\n", u.Nome, rel.PorUnidade[u.Key])
		}
		if len(rel.Ignoradas) > 0 {
			var es []string
			for e, n := range rel.Ignoradas {
				es = append(es, fmt.Sprintf("%d (%d linhas)", e, n))
			}
			sort.Strings(es)
			fmt.Println("Outras empresas (ignoradas):", strings.Join(es, ", "))
		}
		if *controle {
			fmt.Printf("Controle: %d dia(s) com averbado/casco, %d ocorrência(s); %d dia(s) já lançados ficaram como estavam\n",
				rel.DiasControle, rel.OcorrenciasControle, rel.DiasJaLancados)
			for _, d := range rel.Diferencas {
				u, _ := averbacao.UnidadePorKey(d.Unidade)
				fmt.Printf("  faturamento diferente da planilha: %s %-12s planilha %s · calculado %s\n", averbacao.FmtData(d.Data), u.Nome,
					domain.FormatNumberBR(d.Planilha, 2), domain.FormatNumberBR(d.Calculado, 2))
			}
		}
	default:
		usage()
		return fmt.Errorf("subcomando desconhecido: %s", args[0])
	}
	return nil
}

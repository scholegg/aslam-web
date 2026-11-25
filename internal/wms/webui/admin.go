package webui

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"aslam/internal/domain"
	"aslam/internal/store"
	"aslam/internal/web"
	"aslam/internal/wms"
	"aslam/internal/wms/banco"
	"aslam/internal/wms/planilha"
)

// Admin: dados comuns das páginas de administração do WMS.
type Admin struct {
	Aba     string
	Ok      string
	Erro    string
	Negados int // tentativas negadas nas últimas 24 h
	Sinal   int // manutenção aberta por este administrador: intervalo do sinal (s)
	Dados   any
}

func (m *Modulo) admin(q *req, aba, titulo string, dados any) {
	a := Admin{Aba: aba, Dados: dados}
	a.Ok, a.Erro = m.host.LerAviso(q.w, q.r)
	a.Negados, _ = m.svc.B.ContarNegados(q.r.Context(), domain.Now().Add(-24*time.Hour))
	if cfg, err := m.svc.B.Config(q.r.Context()); err == nil && cfg.Manutencao.Vigente(domain.Now()) && strings.EqualFold(cfg.Manutencao.Por, q.p.Login) {
		a.Sinal = cfg.IntervaloVerificacao
	}
	m.pagina(q, "wms_admin_"+aba, titulo, a)
}

// voltar: PRG das páginas de administração, com a mensagem na URL.
func (m *Modulo) voltar(q *req, destino string, ok string, err error) {
	erro := ""
	if err != nil {
		ok = ""
		var e *wms.Erro
		switch {
		case errors.As(err, &e):
			erro = e.Msg
		case errors.Is(err, banco.ErrNaoEncontrado):
			erro = "Registro não encontrado."
		default:
			code := strings.ToUpper(strconv.FormatInt(domain.Now().UnixNano()%1e8, 36))
			m.host.Logf("ERRO WMS [%s] %s %s: %v", code, q.r.Method, q.r.URL.Path, err)
			erro = "Não foi possível concluir (código " + code + "). O detalhe foi gravado no log."
		}
	}
	m.host.Avisar(q.w, ok, erro)
	http.Redirect(q.w, q.r, destino, http.StatusSeeOther)
}

func (m *Modulo) adminRaiz(q *req) {
	http.Redirect(q.w, q.r, "/wms/admin/usuarios", http.StatusSeeOther)
}

// ── Usuários ──

// LinhaUsuario: usuário do Aslam e o cadastro dele no WMS.
type LinhaUsuario struct {
	Login, Nome, PerfilAslam string
	Nivel                    int    // nível na tela WMS da grade do Aslam
	NivelNome                string // "Edição"...
	Cad                      *banco.Usuario
	AtivoAslam               bool
}

type telaUsuarios struct {
	Linhas   []LinhaUsuario
	Grupos   []string
	Unidades []string
	Orfaos   []banco.Usuario // cadastro do WMS sem usuário no Aslam
}

func (m *Modulo) adminUsuarios(q *req) {
	ctx := q.r.Context()
	us, err := m.aslam.Users(ctx)
	if err != nil {
		m.falha(q, err)
		return
	}
	cads, err := m.svc.B.Usuarios(ctx)
	if err != nil {
		m.falha(q, err)
		return
	}
	ativos, err := m.svc.B.Ativos(ctx)
	if err != nil {
		m.falha(q, err)
		return
	}
	porLogin := map[string]*banco.Usuario{}
	for i := range cads {
		porLogin[strings.ToLower(cads[i].Login)] = &cads[i]
	}
	// ADMIN e Consulta vêm do nível na grade do Aslam (Acesso total e
	// Visualização); aqui se escolhe o grupo de quem tem Edição.
	t := telaUsuarios{Unidades: ativos[wms.ListaUnidades]}
	for _, g := range wms.Grupos {
		if g != wms.GrupoAdmin && g != wms.GrupoConsulta {
			t.Grupos = append(t.Grupos, g)
		}
	}
	vistos := map[string]bool{}
	for _, u := range us {
		k := strings.ToLower(u.Login)
		vistos[k] = true
		n := u.Nivel("wms")
		t.Linhas = append(t.Linhas, LinhaUsuario{Login: u.Login, Nome: u.Nome, PerfilAslam: u.PerfilNome(), Nivel: n, NivelNome: store.NomeNivel(n),
			Cad: porLogin[k], AtivoAslam: u.Ativo})
	}
	sort.SliceStable(t.Linhas, func(i, j int) bool {
		a, b := t.Linhas[i].Nivel > 0, t.Linhas[j].Nivel > 0
		if a != b {
			return a
		}
		return strings.ToLower(t.Linhas[i].Nome) < strings.ToLower(t.Linhas[j].Nome)
	})
	for _, c := range cads {
		if !vistos[strings.ToLower(c.Login)] {
			t.Orfaos = append(t.Orfaos, c)
		}
	}
	m.admin(q, "usuarios", "Usuários do WMS", t)
}

func (m *Modulo) adminUsuarioSalvar(q *req) {
	login := strings.TrimSpace(q.r.FormValue("login"))
	u, err := m.aslam.UserByLogin(q.r.Context(), login)
	if err != nil {
		m.voltar(q, "/wms/admin/usuarios", "", wms.Errof("Usuário %q não existe no Aslam.", login))
		return
	}
	cad := banco.Usuario{Login: u.Login, Grupo: q.r.FormValue("grupo"), Unidade: strings.TrimSpace(q.r.FormValue("unidade")),
		Ativo: true, PodeCTe: q.r.FormValue("pode_cte") == "1"}
	if cad.Grupo == wms.GrupoAdmin || cad.Grupo == wms.GrupoConsulta {
		m.voltar(q, "/wms/admin/usuarios", "", wms.Errof("Administrador e Consulta vêm do nível do WMS na Administração do Aslam (Acesso total e Visualização)."))
		return
	}
	err = m.svc.B.Escrever(q.r.Context(), q.quem().Autor(), func(tx *banco.Tx) error { return tx.SalvarUsuario(cad) })
	m.voltar(q, "/wms/admin/usuarios", "Cadastro de "+u.Nome+" gravado.", err)
}

func (m *Modulo) adminUsuarioRemover(q *req) {
	login := strings.TrimSpace(q.r.FormValue("login"))
	if strings.EqualFold(login, q.p.Login) {
		m.voltar(q, "/wms/admin/usuarios", "", wms.Errof("Você não pode remover o seu próprio cadastro."))
		return
	}
	err := m.svc.B.Escrever(q.r.Context(), q.quem().Autor(), func(tx *banco.Tx) error { return tx.RemoverUsuario(login) })
	m.voltar(q, "/wms/admin/usuarios", login+" removido do WMS.", err)
}

// ── Permissões (matriz grupo × colunas) ──

type telaPermissoes struct {
	Campos []wms.Campo
	Grupos []string
	Matriz wms.Matriz
}

func (m *Modulo) adminPermissoes(q *req) {
	mat, err := m.svc.B.Matriz(q.r.Context())
	if err != nil {
		m.falha(q, err)
		return
	}
	var campos []wms.Campo
	for _, c := range wms.Gravaveis() {
		// expensao-wms: fora da tela. Os Pedidos seguem a permissão do Romaneio.
		if !wms.HorasOcultas[c.Chave] && c.Chave != wms.CampoPedidos {
			campos = append(campos, c)
		}
	}
	m.admin(q, "permissoes", "Permissões do WMS", telaPermissoes{Campos: campos, Grupos: wms.Grupos[1:], Matriz: mat})
}

func (m *Modulo) adminPermissoesSalvar(q *req) {
	if err := q.r.ParseForm(); err != nil {
		m.voltar(q, "/wms/admin/permissoes", "", err)
		return
	}
	atual, err := m.svc.B.Matriz(q.r.Context())
	if err != nil {
		m.voltar(q, "/wms/admin/permissoes", "", err)
		return
	}
	err = m.svc.B.Escrever(q.r.Context(), q.quem().Autor(), func(tx *banco.Tx) error {
		for _, g := range wms.Grupos[1:] {
			campos := q.r.PostForm["p_"+g]
			// Os carimbos escondidos (expensao-wms) não estão na tela: o grupo
			// mantém o que já tinha neles, para quando voltarem.
			for k := range wms.HorasOcultas {
				if atual.Pode(g, k) {
					campos = append(campos, k)
				}
			}
			if err := tx.SalvarGrupo(g, campos); err != nil {
				return err
			}
		}
		return nil
	})
	m.voltar(q, "/wms/admin/permissoes", "Matriz de permissões gravada.", err)
}

// ── Listas ──

type telaListas struct {
	Ordem  []string
	Listas map[string][]banco.ItemLista
}

func (m *Modulo) adminListas(q *req) {
	ls, err := m.svc.B.Listas(q.r.Context())
	if err != nil {
		m.falha(q, err)
		return
	}
	m.admin(q, "listas", "Listas do WMS", telaListas{Ordem: wms.ListasOrdem, Listas: ls})
}

func (m *Modulo) adminListaAdicionar(q *req) {
	lista, valor := q.r.FormValue("lista"), q.r.FormValue("valor")
	err := m.svc.B.Escrever(q.r.Context(), q.quem().Autor(), func(tx *banco.Tx) error { return tx.AdicionarItem(lista, valor) })
	m.voltar(q, "/wms/admin/listas", strings.TrimSpace(valor)+" incluído.", err)
}

func (m *Modulo) adminListaAtivar(q *req) {
	id, _ := strconv.ParseInt(q.r.PathValue("id"), 10, 64)
	ativo := q.r.FormValue("ativo") == "1"
	err := m.svc.B.Escrever(q.r.Context(), q.quem().Autor(), func(tx *banco.Tx) error { return tx.AtivarItem(id, ativo) })
	m.voltar(q, "/wms/admin/listas", "Lista atualizada.", err)
}

// ── Parâmetros e manutenção ──

type telaParametros struct {
	Params   []ParamTela
	Cfg      *banco.Config
	Unidades []string
	Vigente  bool
	Expirada bool
	Versao   int
	Agora    string
	Expira   string
}

// ParamTela: um parâmetro na tela.
type ParamTela struct {
	Chave, Rotulo, Obs, Tipo, Valor string
}

func (m *Modulo) adminParametros(q *req) {
	ctx := q.r.Context()
	cfg, err := m.svc.B.Config(ctx)
	if err != nil {
		m.falha(q, err)
		return
	}
	ativos, err := m.svc.B.Ativos(ctx)
	if err != nil {
		m.falha(q, err)
		return
	}
	agora := domain.Now()
	t := telaParametros{Cfg: cfg, Unidades: ativos[wms.ListaUnidades], Vigente: cfg.Manutencao.Vigente(agora),
		Versao: m.svc.B.VersaoEstrutura(ctx), Agora: agora.Format("15:04")}
	t.Expirada = cfg.Manutencao.Ativa && !t.Vigente
	if t.Vigente {
		t.Expira = cfg.Manutencao.Sinal.Add(banco.ExpiraManutencao).Format("15:04")
	}
	for _, p := range banco.Parametros {
		t.Params = append(t.Params, ParamTela{Chave: p.Chave, Rotulo: p.Rotulo, Obs: p.Obs, Tipo: p.Tipo, Valor: cfg.Bruto[p.Chave]})
	}
	m.admin(q, "parametros", "Parâmetros do WMS", t)
}

func (m *Modulo) adminParametrosSalvar(q *req) {
	if err := q.r.ParseForm(); err != nil {
		m.voltar(q, "/wms/admin/parametros", "", err)
		return
	}
	novos := map[string]string{}
	for _, p := range banco.Parametros {
		v := strings.TrimSpace(q.r.PostForm.Get(p.Chave))
		switch p.Tipo {
		case "numero":
			f, err := strconv.ParseFloat(strings.ReplaceAll(v, ",", "."), 64)
			if err != nil || f < 0 || f > 10000 {
				m.voltar(q, "/wms/admin/parametros", "", wms.Errof("%s: informe um número maior ou igual a zero.", p.Rotulo))
				return
			}
			v = strconv.FormatFloat(f, 'f', -1, 64)
		case "simnao":
			if v != "SIM" && v != "NÃO" {
				v = "SIM"
			}
		case "email":
			if v != "" && (!strings.Contains(v, "@") || len(v) > 200) {
				m.voltar(q, "/wms/admin/parametros", "", wms.Errof("E-mail inválido."))
				return
			}
		}
		novos[p.Chave] = v
	}
	err := m.svc.B.Escrever(q.r.Context(), q.quem().Autor(), func(tx *banco.Tx) error { return tx.SalvarConfig(novos) })
	m.voltar(q, "/wms/admin/parametros", "Parâmetros gravados.", err)
}

func (m *Modulo) adminManutencao(q *req) {
	acao := q.r.FormValue("acao")
	motivo := strings.TrimSpace(q.r.FormValue("motivo"))
	err := m.svc.B.Escrever(q.r.Context(), q.quem().Autor(), func(tx *banco.Tx) error {
		if acao == "iniciar" {
			if motivo == "" {
				return wms.Errof("Informe o motivo: ele aparece para os demais usuários.")
			}
			return tx.IniciarManutencao(motivo)
		}
		return tx.EncerrarManutencao("encerrada por " + q.p.Login)
	})
	ok := "Manutenção encerrada: edição liberada."
	if acao == "iniciar" {
		ok = "Manutenção iniciada: os demais usuários estão em somente leitura enquanto esta tela ou o WMS ficar aberto com você."
	}
	m.voltar(q, "/wms/admin/parametros", ok, err)
}

// ── Log ──

type telaLog struct {
	Linhas     []banco.LinhaLog
	Resultado  string
	Usuario    string
	Carga      string
	Resultados []string
	Mais       string // URL da próxima página
}

func (m *Modulo) adminLog(q *req) {
	v := q.r.URL.Query()
	f := banco.FiltroLog{Resultado: v.Get("res"), Usuario: strings.TrimSpace(v.Get("usuario")), Limite: 200}
	f.CargaID, _ = strconv.ParseInt(v.Get("carga"), 10, 64)
	f.Antes, _ = strconv.ParseInt(v.Get("antes"), 10, 64)
	ls, err := m.svc.B.Log(q.r.Context(), f)
	if err != nil {
		m.falha(q, err)
		return
	}
	t := telaLog{Linhas: ls, Resultado: f.Resultado, Usuario: f.Usuario, Carga: v.Get("carga"),
		Resultados: []string{banco.ResAutorizado, banco.ResForaGrupo, banco.ResNegado, banco.ResCriada, banco.ResExcluida, banco.ResImportada, banco.ResConfig, banco.ResCadastro}}
	if len(ls) == f.Limite {
		nv := url.Values{}
		for k, vs := range v {
			nv[k] = vs
		}
		nv.Set("antes", strconv.FormatInt(ls[len(ls)-1].ID, 10))
		t.Mais = "/wms/admin/log?" + nv.Encode()
	}
	m.admin(q, "log", "Log do WMS", t)
}

// ── Importar planilha ──

func (m *Modulo) adminImportar(q *req) {
	m.admin(q, "importar", "Importar planilha do WMS", (*planilha.Relatorio)(nil))
}

func (m *Modulo) adminImportarEnviar(q *req) {
	q.r.Body = http.MaxBytesReader(q.w, q.r.Body, 30<<20)
	if err := q.r.ParseMultipartForm(8 << 20); err != nil {
		m.voltar(q, "/wms/admin/importar", "", wms.Errof("Arquivo grande demais (máximo 30 MB) ou envio interrompido."))
		return
	}
	file, hdr, err := q.r.FormFile("arquivo")
	if err != nil {
		m.voltar(q, "/wms/admin/importar", "", wms.Errof("Escolha o arquivo .xlsx."))
		return
	}
	defer file.Close()
	simular := q.r.FormValue("simular") == "1"
	rel, err := planilha.Importar(q.r.Context(), m.svc.B, q.quem().Autor(), file, filepath.Base(hdr.Filename), simular)
	if err != nil {
		m.voltar(q, "/wms/admin/importar", "", err)
		return
	}
	m.admin(q, "importar", "Importar planilha do WMS", rel)
}

// ── Backup ──

func (m *Modulo) adminBackup(q *req) {
	// Um de cada vez: a cópia ocupa a conexão de escrita.
	if !m.backupMu.TryLock() {
		m.host.Falha(q.w, q.r, web.MsgUsuario("Já há uma cópia do banco do WMS em andamento. Aguarde e tente de novo."), http.StatusConflict)
		return
	}
	defer m.backupMu.Unlock()
	dir, err := os.MkdirTemp(m.backupDir, "wms-download-")
	if err != nil {
		dir, err = os.MkdirTemp("", "wms-download-")
		if err != nil {
			m.falha(q, err)
			return
		}
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "wms.db")
	if err := m.svc.B.Backup(q.r.Context(), path); err != nil {
		m.falha(q, err)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		m.falha(q, err)
		return
	}
	defer f.Close()
	m.host.Logf("WMS: cópia do banco baixada por %s", q.p.Login)
	nome := "wms-" + domain.Now().Format("20060102-150405") + ".db"
	// A cópia tem todos os dados: nada de cache no navegador.
	q.w.Header().Set("Content-Type", "application/octet-stream")
	q.w.Header().Set("Content-Disposition", `attachment; filename="`+nome+`"`)
	q.w.Header().Set("Cache-Control", "no-store")
	io.Copy(q.w, f)
}

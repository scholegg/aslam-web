package web

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"runtime/debug"
	"strings"

	"aslam/internal/ops"
	"aslam/internal/planilha"
	"aslam/internal/store"
)

func (s *Server) readUpload(w http.ResponseWriter, r *http.Request, maxMB int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxMB<<20)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return &userMsg{fmt.Sprintf("Arquivo grande demais (limite de %d MB).", maxMB)}
		}
		return &userMsg{"Não foi possível ler o arquivo enviado."}
	}
	return nil
}

// ── CSV: 1) prévia dos meses ──────────────────────────────

type csvPreviewView struct {
	Token       string
	FileName    string
	Months      []ops.PreviewMonth
	InvalidRows int
}

func (s *Server) handleCSVUpload(w http.ResponseWriter, r *http.Request) {
	if err := s.readUpload(w, r, s.cfg.MaxUploadMB); err != nil {
		s.fail(w, r, err, http.StatusBadRequest)
		return
	}
	file, hdr, err := r.FormFile("arquivo")
	if err != nil {
		s.fail(w, r, &userMsg{"Importação cancelada."}, http.StatusBadRequest)
		return
	}
	defer file.Close()
	if !strings.EqualFold(filepath.Ext(hdr.Filename), ".csv") {
		s.fail(w, r, &userMsg{"Arquivo inválido. Selecione um arquivo no formato .CSV."}, http.StatusBadRequest)
		return
	}
	data, err := io.ReadAll(file)
	if err != nil {
		s.fail(w, r, err, http.StatusBadRequest)
		return
	}
	f, err := ops.LoadCSV(data)
	if err != nil {
		s.fail(w, r, err, http.StatusUnprocessableEntity)
		return
	}
	p := ops.PreviewCSV(f)
	if len(p.Months) == 0 {
		s.fail(w, r, &userMsg{"Nenhum mês válido foi encontrado no CSV pela coluna Previsão início (BRA)."}, http.StatusUnprocessableEntity)
		return
	}
	tok, err := s.uploads.put(userOf(r).ID, filepath.Base(hdr.Filename), data)
	if err != nil {
		s.fail(w, r, err, http.StatusServiceUnavailable)
		return
	}
	s.fragment(w, r, "modal_import_meses", csvPreviewView{Token: tok, FileName: filepath.Base(hdr.Filename), Months: p.Months, InvalidRows: p.InvalidRows})
}

// ── CSV: 2) importação do mês escolhido ───────────────────

func (s *Server) handleCSVConfirm(w http.ResponseWriter, r *http.Request) {
	comp, ok := store.ParseComp(r.FormValue("comp"))
	if !ok {
		s.fail(w, r, &userMsg{"Mês inválido para importação."}, http.StatusBadRequest)
		return
	}
	up, ok := s.uploads.take(userOf(r).ID, r.FormValue("token"))
	if !ok {
		s.fail(w, r, &userMsg{"Nenhum arquivo CSV foi selecionado para importação (ou a seleção expirou). Escolha o arquivo de novo."}, http.StatusGone)
		return
	}
	f, err := ops.LoadCSV(up.data)
	if err != nil {
		s.fail(w, r, err, http.StatusUnprocessableEntity)
		return
	}
	res, err := ops.ImportCSV(r.Context(), s.st, actorOf(r), f, comp, up.name)
	if err != nil {
		s.fail(w, r, err, http.StatusUnprocessableEntity)
		return
	}
	t := toastOK(res.Message())
	if res.Skipped > 0 {
		t = toastWarn(res.Message()) // importação parcial não é sucesso pleno (B24)
	}
	s.done(w, triggers{"toast": t, "modal-fechar": "importMonthModal", "painel-ir": map[string]any{"c": comp.String()}})
}

func (s *Server) handleCSVCancel(w http.ResponseWriter, r *http.Request) {
	s.uploads.drop(userOf(r).ID, r.FormValue("token"))
	s.done(w, triggers{"toast": toast{Msg: "Importação cancelada. Nenhum mês foi selecionado."}, "modal-fechar": "importMonthModal"})
}

// ── DANFE ─────────────────────────────────────────────────

// Limites do lote de DANFEs. Cada PDF é lido só na hora de processar (o
// lote não fica todo na memória), e um lote por vez no servidor: o leitor de
// PDF é pesado e a gravação segura o banco.
const (
	maxDanfeArquivoMB = 10
	maxDanfeArquivos  = 1000
)

func (s *Server) handleDanfe(w http.ResponseWriter, r *http.Request) {
	if !s.danfeMu.TryLock() {
		s.fail(w, r, &userMsg{"Já há uma importação de DANFE em andamento. Aguarde terminar e envie de novo."}, http.StatusConflict)
		return
	}
	defer s.danfeMu.Unlock()
	// O PDFium devolve a memória ao fim do lote, não só no próximo GC.
	defer debug.FreeOSMemory()
	if err := s.readUpload(w, r, s.cfg.MaxUploadMB*4); err != nil {
		s.fail(w, r, err, http.StatusBadRequest)
		return
	}
	var files []ops.DanfeFile
	for _, fh := range r.MultipartForm.File["arquivos"] {
		if !strings.EqualFold(filepath.Ext(fh.Filename), ".pdf") {
			continue
		}
		if len(files) == maxDanfeArquivos {
			s.fail(w, r, &userMsg{fmt.Sprintf("Envie no máximo %d PDFs por vez.", maxDanfeArquivos)}, http.StatusBadRequest)
			return
		}
		fh := fh
		files = append(files, ops.DanfeFile{Name: filepath.Base(fh.Filename), Abrir: func() ([]byte, error) {
			if fh.Size > maxDanfeArquivoMB<<20 {
				return nil, fmt.Errorf("arquivo com mais de %d MB", maxDanfeArquivoMB)
			}
			f, err := fh.Open()
			if err != nil {
				return nil, err
			}
			defer f.Close()
			return io.ReadAll(io.LimitReader(f, maxDanfeArquivoMB<<20))
		}})
	}
	if len(files) == 0 {
		s.fail(w, r, &userMsg{"Importação de DANFE cancelada."}, http.StatusBadRequest)
		return
	}
	res, err := ops.ImportDanfe(r.Context(), s.st, actorOf(r), s.pdf, files)
	if err != nil {
		s.fail(w, r, err, http.StatusUnprocessableEntity)
		return
	}
	msg, alerta := res.Message()
	// A parte de Clientes, a mesma do botão de Administração → Clientes, só
	// para quem tem acesso total em Clientes: os CNPJs dos destinatários
	// entram no cadastro e a janela abre para os novos. As viagens já estão
	// gravadas: um erro aqui só vai no aviso.
	var janela *janelaClientesView
	if s.cli != nil && userOf(r).Pode("admin_clientes", store.AcessoTotal) && len(res.Notas) > 0 {
		ci, err := s.cadastrarClientes(r, res.Notas, fmt.Sprintf("importação de %d DANFE(s) na tela principal", len(files)))
		if err != nil {
			s.logf("clientes na importação de DANFE: %v", err)
			msg += " Clientes: os CNPJs não foram cadastrados; importe as mesmas DANFEs em Administração → Clientes."
			alerta = true
		} else {
			msg += " " + ci.textoPainel()
			alerta = alerta || ci.nadaNovo()
			janela = ci.janela
		}
	}
	t := toastOK(msg)
	if alerta {
		t = toastWarn(msg)
	}
	// O detalhe (o que não foi gravado e por quê) vai ao console do navegador,
	// como no painel antigo.
	// Resumido: o detalhe vai num cabeçalho HTTP, que tem limite de tamanho.
	tr := triggers{"toast": t, "viagens-changed": 0, "danfe-detalhes": res.Resumo(20)}
	if janela == nil {
		s.done(w, tr)
		return
	}
	trigger(w, tr)
	s.fragment(w, r, "modal_clientes", *janela)
}

// ── Exportação .xlsx ──────────────────────────────────────

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var comps []store.Comp
	nome := ""
	if c, ok := store.ParseComp(q.Get("c")); ok && q.Get("ano") == "" {
		comps = []store.Comp{c}
		nome = fmt.Sprintf("Aslam-%s-%d.xlsx", c.Label()[:strings.Index(c.Label(), "/")], c.Ano)
	} else {
		var ano int
		fmt.Sscan(q.Get("ano"), &ano)
		all, err := s.st.Competencias(r.Context())
		if err != nil {
			s.fail(w, r, err, http.StatusInternalServerError)
			return
		}
		for _, ci := range all {
			if ci.Ano == ano {
				comps = append(comps, ci.Comp)
			}
		}
		if len(comps) == 0 {
			s.fail(w, r, &userMsg{fmt.Sprintf("Não há competências de %d para exportar.", ano)}, http.StatusNotFound)
			return
		}
		nome = fmt.Sprintf("Aslam-%d.xlsx", ano)
	}
	var data []planilha.CompData
	for _, c := range comps {
		trips, err := s.st.Trips(r.Context(), c)
		if err != nil {
			s.fail(w, r, err, http.StatusInternalServerError)
			return
		}
		data = append(data, planilha.CompData{Comp: c, Trips: trips})
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", `attachment; filename="`+asciiName(nome)+`"`)
	w.Header().Set("Cache-Control", "no-store")
	if err := planilha.ExportPainel(w, data); err != nil {
		s.logf("exportação: %v", err)
	}
}

func asciiName(s string) string {
	r := strings.NewReplacer("Ç", "C", "ç", "c", "\"", "")
	return r.Replace(s)
}

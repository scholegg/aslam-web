package danfe

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/klippa-app/go-pdfium"
	"github.com/klippa-app/go-pdfium/requests"
	"github.com/klippa-app/go-pdfium/webassembly"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"
)

// Extractor lê o texto das páginas com o PDFium (o mesmo motor do Chrome),
// compilado para WebAssembly: sem CGO e sem binário externo no servidor.
// O texto sai na ordem do content stream, com quebras de linha, como o
// ContentOrderTextExtractor do PdfPig usado no sistema antigo.
//
// Um PDF hostil (60 KB com um content stream comprimido) chegava a GBs de
// memória e dezenas de segundos de CPU. Por isso a instância do PDFium tem
// teto de memória, cada arquivo tem prazo (estourado, a execução é
// interrompida e a instância descartada) e há um limite de páginas.
type Extractor struct {
	once sync.Once
	pool pdfium.Pool
	err  error
}

const (
	memoriaPDFium = 2048 // páginas de 64 KiB: 128 MiB por instância
	prazoPorPDF   = 15 * time.Second
	MaxPaginasPDF = 50 // uma DANFE tem poucas páginas

	maxCaracteresPagina = 100_000
)

// NewExtractor cria o extrator; o PDFium só sobe na primeira DANFE.
func NewExtractor() *Extractor { return &Extractor{} }

func (e *Extractor) init() {
	e.once.Do(func() {
		e.pool, e.err = webassembly.Init(webassembly.Config{
			Context: context.Background(),
			// Uma instância por vez e nenhuma ociosa guardando memória.
			MinIdle:  0,
			MaxIdle:  0,
			MaxTotal: 1,
			RuntimeConfig: wazero.NewRuntimeConfig().
				WithCoreFeatures(api.CoreFeaturesV2 | experimental.CoreFeaturesExceptionHandling).
				WithMemoryLimitPages(memoriaPDFium).
				WithCloseOnContextDone(true),
			// Nenhum diretório montado: o PDF entra só pela memória.
			FSConfig: wazero.NewFSConfig(),
			Stdout:   io.Discard,
			Stderr:   io.Discard,
		})
	})
}

// Pages devolve o texto de cada página. Respeita o ctx e o prazo por arquivo.
func (e *Extractor) Pages(ctx context.Context, data []byte) ([]string, error) {
	e.init()
	if e.err != nil {
		return nil, fmt.Errorf("PDFium indisponível: %w", e.err)
	}
	ctx, cancel := context.WithTimeout(ctx, prazoPorPDF)
	defer cancel()
	inst, err := e.pool.GetInstanceWithContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("leitor de PDF ocupado: %w", err)
	}
	type resultado struct {
		pages []string
		err   error
	}
	fim := make(chan resultado, 1)
	go func() {
		p, err := extrair(inst, data)
		fim <- resultado{p, err}
	}()
	select {
	case r := <-fim:
		inst.Close()
		if r.err != nil && strings.Contains(r.err.Error(), "wasm") {
			// Estouro do teto de memória ou erro interno do PDFium: o detalhe
			// (pilha do WebAssembly) não interessa a quem importou.
			return nil, errors.New("PDF ilegível ou pesado demais para uma DANFE")
		}
		return r.pages, r.err
	case <-ctx.Done():
		// Interrompe o WebAssembly em andamento e descarta a instância.
		inst.Kill()
		return nil, fmt.Errorf("PDF demorou demais para ser lido (mais de %d s)", int(prazoPorPDF.Seconds()))
	}
}

func extrair(inst pdfium.Pdfium, data []byte) (pages []string, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("PDF ilegível: %v", r)
		}
	}()

	doc, err := inst.OpenDocument(&requests.OpenDocument{File: &data})
	if err != nil {
		return nil, fmt.Errorf("PDF ilegível ou protegido: %w", err)
	}
	defer inst.FPDF_CloseDocument(&requests.FPDF_CloseDocument{Document: doc.Document})

	cnt, err := inst.FPDF_GetPageCount(&requests.FPDF_GetPageCount{Document: doc.Document})
	if err != nil {
		return nil, err
	}
	if cnt.PageCount > MaxPaginasPDF {
		return nil, fmt.Errorf("PDF com %d páginas (o limite é %d)", cnt.PageCount, MaxPaginasPDF)
	}
	for i := 0; i < cnt.PageCount; i++ {
		pag := requests.Page{ByIndex: &requests.PageByIndex{Document: doc.Document, Index: i}}
		// Conta os caracteres antes de trazer o texto: uma página de DANFE
		// tem poucos milhares; um PDF forjado, milhões (e GBs de memória).
		tp, err := inst.FPDFText_LoadPage(&requests.FPDFText_LoadPage{Page: pag})
		if err != nil {
			return nil, fmt.Errorf("página %d: %w", i+1, err)
		}
		n, err := inst.FPDFText_CountChars(&requests.FPDFText_CountChars{TextPage: tp.TextPage})
		inst.FPDFText_ClosePage(&requests.FPDFText_ClosePage{TextPage: tp.TextPage})
		if err != nil {
			return nil, fmt.Errorf("página %d: %w", i+1, err)
		}
		if n.Count > maxCaracteresPagina {
			return nil, fmt.Errorf("página %d com texto grande demais para uma DANFE (%d caracteres)", i+1, n.Count)
		}
		txt, err := inst.GetPageText(&requests.GetPageText{Page: pag})
		if err != nil {
			return nil, fmt.Errorf("página %d: %w", i+1, err)
		}
		pages = append(pages, txt.Text)
	}
	return pages, nil
}

// Close encerra o PDFium.
func (e *Extractor) Close() {
	if e.pool != nil {
		e.pool.Close()
	}
}

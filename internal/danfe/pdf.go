package danfe

import (
	"context"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/klippa-app/go-pdfium"
	"github.com/klippa-app/go-pdfium/requests"
	"github.com/klippa-app/go-pdfium/webassembly"
	"github.com/tetratelabs/wazero"
)

// Extractor lê o texto das páginas com o PDFium (o mesmo motor do Chrome),
// compilado para WebAssembly: sem CGO e sem binário externo no servidor.
// O texto sai na ordem do content stream, com quebras de linha, como o
// ContentOrderTextExtractor do PdfPig usado no sistema antigo.
type Extractor struct {
	once sync.Once
	pool pdfium.Pool
	err  error
}

// NewExtractor cria o extrator; o PDFium só sobe na primeira DANFE.
func NewExtractor() *Extractor { return &Extractor{} }

func (e *Extractor) init() {
	e.once.Do(func() {
		e.pool, e.err = webassembly.Init(webassembly.Config{
			Context:  context.Background(),
			MinIdle:  1,
			MaxIdle:  1,
			MaxTotal: 2,
			// Nenhum diretório montado: o PDF entra só pela memória.
			FSConfig: wazero.NewFSConfig(),
			Stdout:   io.Discard,
			Stderr:   io.Discard,
		})
	})
}

// Pages devolve o texto de cada página.
func (e *Extractor) Pages(data []byte) (pages []string, err error) {
	e.init()
	if e.err != nil {
		return nil, fmt.Errorf("PDFium indisponível: %w", e.err)
	}
	inst, err := e.pool.GetInstance(2 * time.Minute)
	if err != nil {
		return nil, err
	}
	defer inst.Close()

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
	for i := 0; i < cnt.PageCount; i++ {
		txt, err := inst.GetPageText(&requests.GetPageText{Page: requests.Page{
			ByIndex: &requests.PageByIndex{Document: doc.Document, Index: i},
		}})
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

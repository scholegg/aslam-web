package impressao

import (
	"bytes"
	"compress/zlib"
	"io"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/text/encoding/charmap"
)

// textoDoPDF: o texto das páginas (os fluxos descomprimidos, em UTF-8).
func textoDoPDF(t *testing.T, pdf []byte) string {
	t.Helper()
	var sb strings.Builder
	for _, m := range regexp.MustCompile(`(?s)stream\n(.*?)\nendstream`).FindAllSubmatch(pdf, -1) {
		r, err := zlib.NewReader(bytes.NewReader(m[1]))
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r)
		u, _ := charmap.Windows1252.NewDecoder().Bytes(b)
		sb.WriteString(strings.NewReplacer(`\(`, "(", `\)`, ")", `\\`, `\`).Replace(string(u)))
	}
	return sb.String()
}

func folhaDeTeste(n int) Folha {
	f := Folha{Titulo: "PROGRAMAÇÃO DE CARREGAMENTOS UNIDADE MATUPÁ 30/11/2026", Emissao: "Emitido em 30/11/2026 15:42 por Teste",
		Notas: []string{"CLIENTE A (ROMANEIO RM-1) - INICIA EM MATUPÁ E FINALIZA EM SINOP"},
		Pesos: []Peso{{Nome: "CARRETA", Valor: "50.925", Veiculo: true}, {Nome: "MÉXICO", Valor: "27.000 LÍQUIDO"}}}
	s := Secao{Titulo: "CARREGAMENTO CARNE COM OSSO"}
	for i := 0; i < n; i++ {
		s.Linhas = append(s.Linhas, Linha{Data: "30/11", Veiculo: "CARRETA", Cliente: "CLIENTE A", Mercado: "MI", Destino: "CURITIBA - PR",
			Romaneio: "RM-1", Motorista: "MOTORISTA FICTÍCIO DE TESTE", Transportadora: "TRANSP", Placa: "ABC1D23 / DEF4G56",
			HEntrada: "30/11 - 03:57", Status: "AGUARDANDO DOCUMENTAÇÃO · AG CTE E DCPOA", Liberado: i == 0})
	}
	f.Secoes = []Secao{s, {Titulo: "TRANSFERÊNCIAS - DESCARGAS - TROCA DE NOTAS", Linhas: []Linha{{Data: "30/11", Cliente: "TRANSFERÊNCIA", Destino: "VAI PARA SINOP - MT"}}}}
	return f
}

func TestFolhaUmaPagina(t *testing.T) {
	pdf := PDF(folhaDeTeste(5))
	if !bytes.HasPrefix(pdf, []byte("%PDF-1.4")) || !bytes.HasSuffix(pdf, []byte("%%EOF\n")) {
		t.Fatal("não é um PDF")
	}
	if !bytes.Contains(pdf, []byte("/MediaBox [0 0 841.89 595.28]")) {
		t.Error("não é A4 deitado")
	}
	txt := textoDoPDF(t, pdf)
	for _, s := range []string{"PROGRAMAÇÃO DE CARREGAMENTOS UNIDADE MATUPÁ 30/11/2026", "CARREGAMENTO CARNE COM OSSO", "TRANSFERÊNCIAS - DESCARGAS - TROCA DE NOTAS",
		"HR ENTR.", "STATUS", "CURITIBA - PR", "VAI PARA", "INICIA EM MATUPÁ E FINALIZA EM SINOP", "27.000 LÍQUIDO", "página 1 de 1", "Emitido em"} {
		if !strings.Contains(txt, s) {
			t.Errorf("folha sem %q", s)
		}
	}
	if strings.Contains(txt, "continuação") {
		t.Error("continuação numa folha de uma página")
	}
}

// Muitas cargas: a seção continua na página seguinte, com o título, a
// faixa e o cabeçalho de novo; o pé diz "página x de n".
func TestFolhaVariasPaginas(t *testing.T) {
	txt := textoDoPDF(t, PDF(folhaDeTeste(90)))
	if !strings.Contains(txt, "CARREGAMENTO CARNE COM OSSO (continuação)") || !strings.Contains(txt, "(continuação)") {
		t.Error("sem a continuação da seção")
	}
	if !strings.Contains(txt, "página 1 de 3") && !strings.Contains(txt, "página 1 de 2") && !strings.Contains(txt, "página 1 de 4") {
		t.Errorf("numeração das páginas: %v", regexp.MustCompile(`página \d+ de \d+`).FindAllString(txt, -1))
	}
	if n := strings.Count(txt, "STATUS"); n < 3 {
		t.Errorf("cabeçalho repetido só %d vez(es)", n)
	}
}

func TestFolhaVazia(t *testing.T) {
	txt := textoDoPDF(t, PDF(Folha{Titulo: "PROGRAMAÇÃO", Vazio: "Nenhuma carga com os filtros da tela.", Filtros: `Filtros da tela: busca "x"`}))
	if !strings.Contains(txt, "Nenhuma carga com os filtros da tela.") || !strings.Contains(txt, `Filtros da tela: busca "x"`) {
		t.Error("folha vazia sem o aviso ou os filtros")
	}
}

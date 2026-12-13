package web

import (
	"html/template"
	"strings"
	"testing"
)

// modeloAntigoDados: o laço das linhas como estava em admin_dados.html até
// corpoDados assumir as linhas (copiado sem mudar nada). O teste garante que
// a tabela sai igual, caractere por caractere.
const modeloAntigoDados = `{{$v := .}}{{$nivel := .Nivel}}` +
	`{{range $v.Linhas}}{{$l := .}}<tr data-id="{{.ID}}" data-versao="{{.Versao}}"><td class="rn"><span class="n">{{.N}}</span>{{if ge $nivel 3}}<span class="acoes"><button type="button" data-dup title="Duplicar linha" aria-label="Duplicar linha">{{icon "copiar"}}</button><button type="button" data-del title="Excluir linha" aria-label="Excluir linha">{{icon "lixeira"}}</button></span>{{end}}</td>{{range $i, $c := .Celulas}}<td{{if (index $v.Colunas $i).Calc}} class="calc"{{else if (index $v.Colunas $i).SoLeitura}} class="ro"{{else if $l.Bloq}}{{with index $l.Bloq $i}} class="bloq" title="{{.}}"{{end}}{{end}}>{{$c}}</td>{{end}}</tr>
                {{end}}`

func TestCorpoDadosIgualAoModelo(t *testing.T) {
	modelo := template.Must(template.New("linhas").Funcs(template.FuncMap{"icon": iconSVG}).Parse(modeloAntigoDados))
	cols := []dadosColuna{
		{Key: "a"}, {Key: "calc", Calc: true}, {Key: "ro", SoLeitura: true}, {Key: "ext", Ext: true}, {Key: "b"}, {Key: "c"},
	}
	// Textos que o escape trata de um jeito especial: aspas, &, <, >, +,
	// apóstrofo, NUL, bytes fora do UTF-8, acentos, não-caracteres e quebra
	// de linha.
	estranhos := []string{`a"b`, `<script>alert('x')</script>`, "R$ 1.234,56 + 7", "\x00nulo", "\xff\xfe inválido", "Ação — ç ü 🚚",
		"﷐￿", "linha 1\nlinha 2\r\n", "", "  espaços  ", "&amp; já escapado", "=1+1", "SANTOS/SP"}
	var linhas []dadosLinha
	for i := 0; i < 8; i++ {
		cel := make([]string, len(cols))
		for j := range cel {
			cel[j] = estranhos[(i*len(cols)+j)%len(estranhos)]
		}
		l := dadosLinha{ID: int64(9000000000 + i), Versao: int64(i * 7), N: i + 1, Celulas: cel}
		switch i % 4 {
		case 1: // célula bloqueada, também numa coluna calculada e numa só de leitura (o modelo dá preferência a elas)
			l.Bloq = []string{"", "não vale: calculada", "não vale: só leitura", "Nenhuma carga no WMS com a AE 35380041.", `Esta linha tem 2 notas: "edite" em Administração → Dados Fiscais & <aqui> + 'ali'`, ""}
		case 2: // Bloq com todas vazias
			l.Bloq = make([]string, len(cols))
		case 3:
			l.Bloq = []string{"A linha não tem Documento (número da nota): informe o Documento primeiro.", "", "", "", "", "\x00\xff"}
		}
		linhas = append(linhas, l)
	}
	for _, nivel := range []int{1, 2, 3} {
		var b strings.Builder
		if err := modelo.Execute(&b, map[string]any{"Linhas": linhas, "Colunas": cols, "Nivel": nivel}); err != nil {
			t.Fatal(err)
		}
		// O modelo da página escreve "\n" e a indentação depois do Corpo.
		novo := string(corpoDados(linhas, cols, nivel >= 3)) + "\n                "
		if novo != b.String() {
			antigo := b.String()
			i := 0
			for i < len(novo) && i < len(antigo) && novo[i] == antigo[i] {
				i++
			}
			ini := max(0, i-80)
			t.Fatalf("nível %d: HTML diferente a partir do byte %d\nmodelo: %q\nnovo:   %q", nivel, i, antigo[ini:min(len(antigo), i+80)], novo[ini:min(len(novo), i+80)])
		}
		if nivel == 3 && !strings.Contains(novo, `data-del title="Excluir linha"`) {
			t.Fatal("acesso total sem os botões da linha")
		}
		if nivel < 3 && strings.Contains(novo, "data-dup") {
			t.Fatalf("nível %d com os botões da linha", nivel)
		}
	}
	if corpoDados(nil, cols, true) != "" {
		t.Fatal("mês sem linhas deve dar corpo vazio")
	}
}

// Um mês cheio (março de 2026 teve 939 linhas × 54 colunas): o corpo é
// montado sem passar pelo modelo.
func BenchmarkCorpoDados(b *testing.B) {
	cols := make([]dadosColuna, 54)
	for j := range cols {
		cols[j] = dadosColuna{Key: "c", Calc: j%9 == 0, SoLeitura: j%13 == 0}
	}
	linhas := make([]dadosLinha, 939)
	for i := range linhas {
		cel := make([]string, len(cols))
		for j := range cel {
			if j%2 == 0 {
				cel[j] = "13/03/2026 08:15:00"
			}
		}
		linhas[i] = dadosLinha{ID: int64(i + 1), Versao: 3, N: i + 1, Celulas: cel}
		if i%3 == 0 {
			linhas[i].Bloq = make([]string, len(cols))
			linhas[i].Bloq[5] = "Esta linha tem 2 notas: edite nota a nota em Administração → Dados Fiscais."
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		corpoDados(linhas, cols, true)
	}
}

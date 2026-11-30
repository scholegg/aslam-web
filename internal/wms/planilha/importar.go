package planilha

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"aslam/internal/domain"
	"aslam/internal/wms"
	"aslam/internal/wms/banco"

	"github.com/xuri/excelize/v2"
)

// Relatorio da importação.
type Relatorio struct {
	Simulacao    bool
	Aba          string
	LinhaCab     int
	Lidas        int      // linhas com algum dado
	Importadas   int      // cargas gravadas (ou que seriam, na simulação)
	Erros        []string // "linha 7: Placa Cavalo inválida..."
	SemColuna    []string // colunas da planilha que não foram encontradas
	ListasNovas  []string // valores incluídos no cadastro de listas
	IDsIgnorados bool     // o arquivo trazia IDs: as cargas ganham IDs novos
}

// cabecalhos aceitos (normalizados) → chave do campo.
var cabecalhos = func() map[string]string {
	m := map[string]string{}
	for _, c := range wms.Campos {
		m[domain.NormalizeHeader(c.Rotulo)] = c.Chave
	}
	m["H INICIO EMBARQUE"] = "h_inicio_embarque"
	m["H PESO SAIDA"] = "h_peso_saida"
	m["H LIBERACAO VIAGEM"] = "h_liberacao_viagem"
	m["H SAIDA"] = "h_saida"
	m["STATUS DO VEICULO"] = "status"
	m["PERMANENCIA (H)"] = "permanencia"
	m["NUMERO CTE"] = "numero_cte"
	m["NUMERO AE"] = "numero_ae"
	m["VOLUME PREVISTO"] = "volume_previsto" // título da coluna AD até 26/11/2026
	m["CLIENTES"] = "cliente"
	m["MERCADO"] = "mercado"
	m["MI ME"] = "mercado"
	m["MI/ME"] = "mercado"
	m["CONTATO DO MOTORISTA"] = "contato_motorista"
	m["CONTATO"] = "contato_motorista"
	// Títulos da planilha de programação de carregamentos (30/11/2026).
	for t, k := range map[string]string{"Tipo Caminhão": "tipo_veiculo", "Tipo Veículo": "tipo_veiculo", "Destino": "destino",
		"Tipo Carregamento": "tipo_carregamento"} {
		m[domain.NormalizeHeader(t)] = k
	}
	return m
}()

// Limites de uma importação.
const (
	maxDescompactado = 200 << 20 // bytes de XML depois de descompactar o .xlsx
	maxLinhas        = 20000     // linhas de carga por arquivo
	maxErros         = 200       // erros listados no relatório
	maxColunas       = 100       // a planilha do WMS tem 29 (A:AC)
)

// lerAba lê as linhas de uma aba cortando as colunas além de maxColunas: uma
// célula solta na coluna XFD faria cada linha virar 16 mil células.
func lerAba(f *excelize.File, aba string) ([][]string, error) {
	it, err := f.Rows(aba)
	if err != nil {
		return nil, err
	}
	defer it.Close()
	var rows [][]string
	for it.Next() {
		if len(rows) > maxLinhas+50 {
			return nil, wms.Errof("A aba %s tem mais de %d linhas; divida o arquivo.", aba, maxLinhas)
		}
		cols, err := it.Columns()
		if err != nil {
			return nil, err
		}
		if len(cols) > maxColunas {
			cols = append([]string(nil), cols[:maxColunas]...)
		}
		rows = append(rows, cols)
	}
	for len(rows) > 0 && len(rows[len(rows)-1]) == 0 {
		rows = rows[:len(rows)-1]
	}
	return rows, it.Error()
}

// listasPlanilha: cabeçalhos da aba _LISTAS que alimentam o cadastro.
var listasPlanilha = map[string]string{
	"UNIDADES":        wms.ListaUnidades,
	"TRANSPORTADORES": wms.ListaTransportadores,
	"MOTORISTAS":      wms.ListaMotoristas,
}

// Importar lê a aba CARGAS (e a _LISTAS, se houver) e grava as cargas como
// novas, numa transação: ou entra tudo, ou nada. Linhas com erro impedem a
// gravação e são listadas no relatório.
func Importar(ctx context.Context, b *banco.Banco, autor banco.Autor, r io.Reader, nomeArquivo string, simular bool) (*Relatorio, error) {
	// Teto do conteúdo descompactado: um .xlsx de 1 MB pode virar GBs de
	// XML (bomba de zip) e travar o servidor lendo a planilha.
	f, err := excelize.OpenReader(r, excelize.Options{UnzipSizeLimit: maxDescompactado})
	if err != nil {
		return nil, wms.Errof("Não foi possível abrir o arquivo: envie um .xlsx ou .xlsm.")
	}
	defer f.Close()
	rel := &Relatorio{Simulacao: simular}

	// _LISTAS
	novasListas := map[string][]string{}
	for _, aba := range f.GetSheetList() {
		if domain.NormalizeHeader(aba) != "_LISTAS" {
			continue
		}
		rows, err := lerAba(f, aba)
		if err != nil || len(rows) == 0 {
			break
		}
		for col, h := range rows[0] {
			lista, ok := listasPlanilha[domain.NormalizeHeader(h)]
			if !ok {
				continue
			}
			for _, row := range rows[1:] {
				if col < len(row) && strings.TrimSpace(row[col]) != "" {
					novasListas[lista] = append(novasListas[lista], strings.TrimSpace(row[col]))
				}
			}
		}
	}

	// CARGAS: a aba com esse nome ou a primeira com cabeçalho reconhecível.
	var rows [][]string
	abas := f.GetSheetList()
	for _, preferida := range []bool{true, false} {
		for _, aba := range abas {
			if preferida != (domain.NormalizeHeader(aba) == Aba) {
				continue
			}
			rs, err := lerAba(f, aba)
			if err != nil {
				continue
			}
			for i := 0; i < len(rs) && i < 15; i++ {
				n := 0
				for _, h := range rs[i] {
					if _, ok := cabecalhos[domain.NormalizeHeader(h)]; ok {
						n++
					}
				}
				if n >= 5 {
					rel.Aba, rel.LinhaCab, rows = aba, i+1, rs
					break
				}
			}
			if rows != nil {
				break
			}
		}
		if rows != nil {
			break
		}
	}
	if rows == nil {
		return nil, wms.Errof("Não encontrei a aba CARGAS (cabeçalho com Unidade, Data Carregamento, Placa Cavalo...).")
	}
	colDe := map[string]int{}
	for i, h := range rows[rel.LinhaCab-1] {
		if k, ok := cabecalhos[domain.NormalizeHeader(h)]; ok {
			if _, dup := colDe[k]; !dup {
				colDe[k] = i
			}
		}
	}
	for _, c := range wms.Gravaveis() {
		if _, ok := colDe[c.Chave]; !ok {
			rel.SemColuna = append(rel.SemColuna, c.Coluna+" "+c.Rotulo)
		}
	}

	ativos, err := b.Ativos(ctx)
	if err != nil {
		return nil, err
	}
	for l, vs := range novasListas {
		ativos[l] = append(ativos[l], vs...)
	}
	if len(rows)-rel.LinhaCab > maxLinhas {
		return nil, wms.Errof("A aba %s tem %d linhas; o limite por importação é %d. Divida o arquivo.", rel.Aba, len(rows)-rel.LinhaCab, maxLinhas)
	}
	agora := domain.Now()
	var cargas []*wms.Carga
	for i, row := range rows[rel.LinhaCab:] {
		lin := rel.LinhaCab + 1 + i
		cel := func(k string) string {
			if c, ok := colDe[k]; ok && c < len(row) {
				return strings.TrimSpace(row[c])
			}
			return ""
		}
		vazia := true
		for _, cp := range wms.Gravaveis() {
			if cel(cp.Chave) != "" {
				vazia = false
				break
			}
		}
		if vazia {
			continue
		}
		rel.Lidas++
		if cel("id") != "" {
			rel.IDsIgnorados = true
		}
		c := wms.NovaCarga()
		ok := true
		vc := wms.Contexto{Listas: ativos, Agora: agora}
		// Datas antes: o dia do carregamento completa os horários "hh:mm".
		ordem := append([]wms.Campo{}, wms.Gravaveis()...)
		for _, cp := range ordem {
			if cp.EhHora() {
				continue
			}
			v, err := wms.Normalizar(cp, cel(cp.Chave), vc)
			if err != nil {
				rel.Erros = append(rel.Erros, fmt.Sprintf("linha %d: %s", lin, err.Error()))
				ok = false
				continue
			}
			if v != "" {
				c.V[cp.Chave] = v
			}
		}
		if d := c.Data("data_carregamento"); d != nil {
			vc.DiaRef = d
		} else {
			hoje := time.Date(agora.Year(), agora.Month(), agora.Day(), 0, 0, 0, 0, domain.Loc)
			vc.DiaRef = &hoje
		}
		for _, cp := range wms.Horas() {
			v, err := wms.Normalizar(cp, cel(cp.Chave), vc)
			if err != nil {
				rel.Erros = append(rel.Erros, fmt.Sprintf("linha %d: %s", lin, err.Error()))
				ok = false
				continue
			}
			if v != "" {
				c.V[cp.Chave] = v
			}
		}
		virarDia(c)
		// O dia seguinte pode cair no futuro: a mesma regra da digitação.
		for _, cp := range wms.Horas() {
			if t := c.Hora(cp.Chave); t != nil && t.After(agora.Add(5*time.Minute)) {
				rel.Erros = append(rel.Erros, fmt.Sprintf("linha %d: %s no futuro (%s) ao passar da meia-noite: confira a data e a hora.", lin, cp.Rotulo, t.Format("02/01/2006 15:04")))
				ok = false
			}
		}
		if c.Vazio("unidade") {
			rel.Erros = append(rel.Erros, fmt.Sprintf("linha %d: sem Unidade.", lin))
			ok = false
		}
		if ok {
			cargas = append(cargas, c)
		}
	}
	rel.Importadas = len(cargas)
	if n := len(rel.Erros); n > maxErros {
		rel.Erros = append(rel.Erros[:maxErros], fmt.Sprintf("… e mais %d erro(s).", n-maxErros))
	}
	if len(rel.Erros) > 0 || simular {
		if len(rel.Erros) > 0 {
			rel.Importadas = 0
		}
		for l, vs := range novasListas {
			for _, v := range vs {
				rel.ListasNovas = append(rel.ListasNovas, wms.ListasNomes[l]+": "+v)
			}
		}
		return rel, nil
	}
	err = b.Escrever(ctx, autor, func(tx *banco.Tx) error {
		for _, l := range wms.ListasOrdem {
			for _, v := range novasListas[l] {
				if err := tx.AdicionarItem(l, v); err != nil {
					if wms.EhErroUsuario(err) {
						continue // já cadastrado
					}
					return err
				}
				rel.ListasNovas = append(rel.ListasNovas, wms.ListasNomes[l]+": "+v)
			}
		}
		for _, c := range cargas {
			id, err := tx.InserirCarga(c)
			if err != nil {
				return err
			}
			if err := tx.Registrar(banco.LinhaLog{CargaID: id, Campo: "Carga", Novo: nomeArquivo, Resultado: banco.ResImportada}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return rel, nil
}

// virarDia: a planilha guardava só a hora. Um horário menor que o da
// chegada é do dia seguinte (carga que virou a meia-noite).
func virarDia(c *wms.Carga) {
	ch := c.Hora("h_chegada")
	if ch == nil {
		return
	}
	for _, cp := range wms.Horas() {
		if t := c.Hora(cp.Chave); t != nil && cp.Chave != "h_chegada" && t.Before(*ch) {
			c.V[cp.Chave] = t.AddDate(0, 0, 1).Format(wms.LayoutHora)
		}
	}
}

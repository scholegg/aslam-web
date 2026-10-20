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
	return m
}()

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
	f, err := excelize.OpenReader(r)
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
		rows, err := f.GetRows(aba)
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
			rs, err := f.GetRows(aba)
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
		if c.Vazio("unidade") {
			rel.Erros = append(rel.Erros, fmt.Sprintf("linha %d: sem Unidade.", lin))
			ok = false
		}
		if ok {
			cargas = append(cargas, c)
		}
	}
	rel.Importadas = len(cargas)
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

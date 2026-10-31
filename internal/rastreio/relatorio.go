package rastreio

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"sort"
	"sync"
	"time"

	"aslam/internal/domain"
	"aslam/internal/opentech"
)

// ─────────────────────────────────────────────────────────────
//  RELATÓRIO DE KM (botão do Mapa de Entregas): as regras do relatório da
//  extensão do Edge, com o km rodado da OpenTech no lugar do km restante.
//  Kms é quanto a AE rodou desde a primeira consulta do dia; a situação de
//  cada AE é conferida na OpenTech na hora: a encerrada vai para Viagens
//  concluídas (as encerradas no dia que ainda não saíram num relatório de
//  quem gera) e a cancelada sai das duas listas.
// ─────────────────────────────────────────────────────────────

// Regras de cor do Kms.
const (
	KmDestaque = 50.0 // Kms em verde a partir daqui; abaixo, amarelo
	KmParado   = 5.0  // velocidade 0 e menos que isto: Kms repete o total
)

// prazoSituacoes: o tempo para conferir a situação das AEs na OpenTech; o
// que não voltar nele fica como não conferido.
var prazoSituacoes = 45 * time.Second

// ErrSemConsulta: ainda não há consulta à OpenTech gravada.
var ErrSemConsulta = errors.New("ainda não há consulta à OpenTech gravada: o relatório usa o km rodado das consultas")

// ViagemPainel: a AE no painel (os dados das colunas do relatório).
type ViagemPainel struct {
	AE, Placa, Carreta, Motorista, Transportadora string
	Destinatario                                  string // próximo destinatário: a 1ª nota não entregue ("CLIENTE - CIDADE/UF")
	Previsao                                      string // previsão de entrega dessa nota ("29/10 18:00")
}

// FonteSituacao: a situação da AE na OpenTech (o cliente; nos testes, um falso).
type FonteSituacao interface {
	SituacaoDaAE(ctx context.Context, ae string) (*opentech.SituacaoAE, error)
}

// LinhaRelatorio: uma AE no relatório.
type LinhaRelatorio struct {
	ViagemPainel
	Velocidade  *float64
	Ignicao     string
	KmTotal     *float64   // km rodado da viagem (OpenTech) na última leitura
	Kms         *float64   // quanto rodou desde a primeira consulta do dia
	MostraTotal bool       // Kms repete o km total (não há o que comparar)
	Vermelha    bool       // velocidade 0
	Fim         *time.Time // encerramento na OpenTech (concluídas)
}

// TextoKms: o que vai na coluna Kms.
func (l LinhaRelatorio) TextoKms() string {
	switch {
	case l.MostraTotal:
		return FmtKm(*l.KmTotal)
	case l.Kms != nil:
		return FmtKm(*l.Kms)
	}
	return "-"
}

// KmAlto / KmBaixo: a cor própria da coluna Kms (verde ou amarelo); fora
// das duas, Kms vai na cor da linha.
func (l LinhaRelatorio) KmAlto() bool  { return !l.MostraTotal && l.Kms != nil && *l.Kms >= KmDestaque }
func (l LinhaRelatorio) KmBaixo() bool { return !l.MostraTotal && l.Kms != nil && *l.Kms < KmDestaque }

// FmtKm: 1234.56 → "1.234,6".
func FmtKm(v float64) string { return domain.FormatNumberBR(v, 1) }

// Relatorio: o relatório pronto para o PDF.
type Relatorio struct {
	Em            time.Time
	Nome          string     // quem gerou
	Consulta      time.Time  // a última consulta à OpenTech (a das linhas)
	PrimeiraDoDia *time.Time // a primeira consulta do dia (base do Kms)
	Linhas        []LinhaRelatorio
	Concluidas    []LinhaRelatorio
	NaoConferidas int  // AEs sem a situação da OpenTech (ficaram na lista principal)
	SemOpenTech   bool // gerado sem acesso à OpenTech: nada conferido
}

// GerarRelatorio monta o relatório com a última consulta gravada e grava
// as AEs listadas como concluídas (para não repetirem nos próximos de quem
// gerou). painel: as AEs do painel, na ordem da tela; fonte nil: sem
// acesso à OpenTech.
func GerarRelatorio(ctx context.Context, b *Banco, fonte FonteSituacao, painel []ViagemPainel, login, nome string, agora time.Time) (*Relatorio, error) {
	agora = agora.In(domain.Loc)
	id, emConsulta, err := b.ultimaConsultaComLeituras(ctx)
	if err != nil {
		return nil, err
	}
	if id == 0 {
		return nil, ErrSemConsulta
	}
	dia := time.Date(agora.Year(), agora.Month(), agora.Day(), 0, 0, 0, 0, domain.Loc)
	rel := &Relatorio{Em: agora, Nome: nome, Consulta: emConsulta, SemOpenTech: fonte == nil}
	if p, err := b.primeiraConsultaDesde(ctx, dia); err != nil {
		return nil, err
	} else if p != nil && p.Before(emConsulta) {
		rel.PrimeiraDoDia = p
	}

	principais, err := b.aesDaConsulta(ctx, id)
	if err != nil {
		return nil, err
	}
	doDia, err := b.aesDesde(ctx, dia)
	if err != nil {
		return nil, err
	}
	// As concluídas hoje na OpenTech que o coletor deixou de ler (sem
	// leitura no dia) também vão para as concluídas.
	concluidasHoje, err := b.listaAEs(ctx, "SELECT ae FROM situacoes WHERE codigo = ? AND fim >= ? ORDER BY fim", opentech.AEEncerrada, fmtHora(dia))
	if err != nil {
		return nil, err
	}
	naUltima, vista := map[string]bool{}, map[string]bool{}
	for _, ae := range principais {
		naUltima[ae], vista[ae] = true, true
	}
	candidatas := append([]string(nil), principais...)
	for _, ae := range append(doDia, concluidasHoje...) {
		if !vista[ae] {
			vista[ae] = true
			candidatas = append(candidatas, ae)
		}
	}
	leituras, err := b.UltimasLeituras(ctx, candidatas)
	if err != nil {
		return nil, err
	}
	primeiras, err := b.primeirasKmDesde(ctx, dia)
	if err != nil {
		return nil, err
	}
	listadas, err := b.concluidasListadas(ctx, login, dia)
	if err != nil {
		return nil, err
	}
	situacoes := map[string]*opentech.SituacaoAE{}
	if fonte != nil {
		situacoes = conferirSituacoes(ctx, fonte, candidatas)
	}

	// Ordem: a do painel; as AEs que não estão nele, no fim.
	porAE := map[string]ViagemPainel{}
	var ordem []string
	for _, v := range painel {
		ae := domain.AeKey(v.AE)
		if _, ok := porAE[ae]; ae == "" || ok {
			continue
		}
		porAE[ae] = v
		ordem = append(ordem, ae)
	}
	var fora []string
	for _, ae := range candidatas {
		if _, ok := porAE[ae]; !ok {
			fora = append(fora, ae)
			porAE[ae] = ViagemPainel{AE: ae}
		}
	}
	sort.Strings(fora)
	ehCandidata := map[string]bool{}
	for _, ae := range candidatas {
		ehCandidata[ae] = true
	}

	var concluidas []string
	for _, ae := range append(ordem, fora...) {
		if !ehCandidata[ae] {
			continue
		}
		l := leituras[ae]
		linha := LinhaRelatorio{ViagemPainel: porAE[ae], KmTotal: l.KmPercorrido, Velocidade: l.Velocidade}
		linha.Vermelha = l.Velocidade != nil && *l.Velocidade == 0
		if p, ok := primeiras[ae]; ok && l.KmPercorrido != nil && p.em.Before(l.LidaEm) {
			d := *l.KmPercorrido - p.km
			linha.Kms = &d
		}
		linha.MostraTotal = l.KmPercorrido != nil && (linha.Kms == nil || *linha.Kms == 0 || (linha.Vermelha && math.Abs(*linha.Kms) < KmParado))
		sit := situacoes[ae]
		if sit != nil {
			linha.Ignicao = sit.Ignicao
		}
		switch {
		case sit != nil && sit.Codigo == opentech.AECancelada:
			// cancelada: fora das duas listas
		case sit != nil && sit.Codigo == opentech.AEEncerrada:
			if sit.Fim != nil && mesmoDia(*sit.Fim, agora) && !listadas[ae] {
				linha.Fim = sit.Fim
				rel.Concluidas = append(rel.Concluidas, linha)
				concluidas = append(concluidas, ae)
			}
		case naUltima[ae]:
			if sit == nil && fonte != nil {
				rel.NaoConferidas++
			}
			rel.Linhas = append(rel.Linhas, linha)
		}
	}
	if err := b.gravarRelatorio(context.WithoutCancel(ctx), agora, login, len(rel.Linhas), concluidas); err != nil {
		return nil, err
	}
	return rel, nil
}

func mesmoDia(a, b time.Time) bool {
	a, b = a.In(domain.Loc), b.In(domain.Loc)
	return a.Year() == b.Year() && a.YearDay() == b.YearDay()
}

// conferirSituacoes pergunta à OpenTech a situação de cada AE, quatro por
// vez, dentro do prazo; a que falhar fica de fora do mapa.
func conferirSituacoes(ctx context.Context, fonte FonteSituacao, aes []string) map[string]*opentech.SituacaoAE {
	ctx, cancel := context.WithTimeout(ctx, prazoSituacoes)
	defer cancel()
	var (
		mu   sync.Mutex
		out  = map[string]*opentech.SituacaoAE{}
		wg   sync.WaitGroup
		fila = make(chan string)
	)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ae := range fila {
				s, err := fonte.SituacaoDaAE(ctx, ae)
				if err != nil || s == nil {
					continue
				}
				mu.Lock()
				out[ae] = s
				mu.Unlock()
			}
		}()
	}
	for _, ae := range aes {
		if ctx.Err() != nil {
			break
		}
		fila <- ae
	}
	close(fila)
	wg.Wait()
	return out
}

// ─────────────────────────────────────────────────────────────
//  CONSULTAS DO RELATÓRIO
// ─────────────────────────────────────────────────────────────

func (b *Banco) ultimaConsultaComLeituras(ctx context.Context) (int64, time.Time, error) {
	var (
		id int64
		em string
	)
	err := b.r.QueryRowContext(ctx, `SELECT c.id, c.iniciada_em FROM consultas c
		WHERE EXISTS (SELECT 1 FROM leituras l WHERE l.consulta_id = c.id) ORDER BY c.id DESC LIMIT 1`).Scan(&id, &em)
	if err == sql.ErrNoRows {
		return 0, time.Time{}, nil
	}
	if err != nil {
		return 0, time.Time{}, err
	}
	t, _ := parseHora(em)
	return id, t, nil
}

func (b *Banco) primeiraConsultaDesde(ctx context.Context, desde time.Time) (*time.Time, error) {
	var s sql.NullString
	if err := b.r.QueryRowContext(ctx, "SELECT MIN(iniciada_em) FROM consultas WHERE iniciada_em >= ?", fmtHora(desde)).Scan(&s); err != nil {
		return nil, err
	}
	if t, ok := parseHora(s.String); ok {
		return &t, nil
	}
	return nil, nil
}

func (b *Banco) listaAEs(ctx context.Context, query string, args ...any) ([]string, error) {
	rows, err := b.r.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var ae string
		if err := rows.Scan(&ae); err != nil {
			return nil, err
		}
		out = append(out, ae)
	}
	return out, rows.Err()
}

func (b *Banco) aesDaConsulta(ctx context.Context, consulta int64) ([]string, error) {
	return b.listaAEs(ctx, "SELECT ae FROM leituras WHERE consulta_id = ? ORDER BY id", consulta)
}

func (b *Banco) aesDesde(ctx context.Context, desde time.Time) ([]string, error) {
	return b.listaAEs(ctx, "SELECT ae FROM leituras WHERE lida_em >= ? GROUP BY ae ORDER BY MIN(id)", fmtHora(desde))
}

type kmEm struct {
	km float64
	em time.Time
}

// primeirasKmDesde: o km da OpenTech da primeira leitura de cada AE desde
// a data (a primeira consulta do dia em que a AE teve km).
func (b *Banco) primeirasKmDesde(ctx context.Context, desde time.Time) (map[string]kmEm, error) {
	rows, err := b.r.QueryContext(ctx, `SELECT ae, km_percorrido, lida_em FROM leituras WHERE id IN
		(SELECT MIN(id) FROM leituras WHERE lida_em >= ? AND km_percorrido IS NOT NULL GROUP BY ae)`, fmtHora(desde))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]kmEm{}
	for rows.Next() {
		var (
			ae, em string
			km     float64
		)
		if err := rows.Scan(&ae, &km, &em); err != nil {
			return nil, err
		}
		t, _ := parseHora(em)
		out[ae] = kmEm{km, t}
	}
	return out, rows.Err()
}

// concluidasListadas: as AEs que os relatórios do usuário desde a data já
// listaram como concluídas.
func (b *Banco) concluidasListadas(ctx context.Context, login string, desde time.Time) (map[string]bool, error) {
	aes, err := b.listaAEs(ctx, `SELECT rc.ae FROM relatorio_concluidas rc JOIN relatorios r ON r.id = rc.relatorio_id
		WHERE r.usuario = ? AND r.gerado_em >= ?`, login, fmtHora(desde))
	out := map[string]bool{}
	for _, ae := range aes {
		out[ae] = true
	}
	return out, err
}

func (b *Banco) gravarRelatorio(ctx context.Context, em time.Time, login string, viagens int, concluidas []string) error {
	tx, err := b.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	r, err := tx.ExecContext(ctx, "INSERT INTO relatorios (gerado_em, usuario, viagens) VALUES (?, ?, ?)", fmtHora(em), login, viagens)
	if err != nil {
		return err
	}
	id, err := r.LastInsertId()
	if err != nil {
		return err
	}
	for _, ae := range concluidas {
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO relatorio_concluidas (relatorio_id, ae) VALUES (?, ?)", id, ae); err != nil {
			return err
		}
	}
	return tx.Commit()
}

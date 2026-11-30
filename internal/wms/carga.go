package wms

import (
	"strconv"
	"strings"
	"time"

	"aslam/internal/domain"
)

// Formatos canônicos dos valores (o que vai ao banco e ao log).
const (
	LayoutData = "2006-01-02"
	LayoutHora = domain.DBTimeLayout // 2006-01-02T15:04:05, horário local
)

// Carga é uma linha da aba CARGAS. Os valores ficam na forma canônica
// (texto) em V, pela chave do campo; status e permanência são calculados.
type Carga struct {
	ID          int64
	Versao      int64 // sobe a cada gravação (detecção de edição concorrente)
	V           map[string]string
	CriadoPor   string
	CriadoEm    time.Time
	AlteradoPor string
	AlteradoEm  time.Time
	// ConcluidaEm: a carga saiu do WMS (Saída registrada e todas as notas do
	// Faturamento com CTe; suspensa desde 26/11/2026). Depois disso só o
	// administrador edita, em Dados completos.
	ConcluidaEm time.Time
	// Transferência e Recebimento (29/11/2026, migração 013): Tipo "R" é o
	// Recebimento criado na unidade de destino de uma transferência (com
	// CargaOrigem e UnidadeOrigem); a carga de origem (embarque) guarda a
	// UnidadeDestino. Fixados na abertura, não se alteram.
	Tipo           string
	UnidadeDestino string
	CargaOrigem    int64
	UnidadeOrigem  string
}

// TipoRecebimento: a carga é o Recebimento de uma transferência.
const TipoRecebimento = "R"

// EhRecebimento: a carga é o Recebimento (aba Recebimentos do destino).
func (c *Carga) EhRecebimento() bool { return c.Tipo == TipoRecebimento }

// NaoAplicavel: o texto do campo que não se aplica à carga.
const NaoAplicavel = "Não aplicável"

// ContainerNaoSeAplica: a carga MI (mercado interno, marcada na Nova carga)
// não leva container (30/11/2026): o campo fica inativo na janela
// Transporte, na linha e no painel, e "Não aplicável" na programação
// impressa. A ME e a carga sem MI/ME seguem com o container.
func (c *Carga) ContainerNaoSeAplica() bool { return c != nil && c.V["mercado"] == "MI" }

// EhTransferencia: a carga (embarque) é uma transferência para outra unidade.
func (c *Carga) EhTransferencia() bool { return !c.EhRecebimento() && c.UnidadeDestino != "" }

// Concluida: a carga já saiu da tela do WMS.
func (c *Carga) Concluida() bool { return !c.ConcluidaEm.IsZero() }

// NovaCarga: carga vazia.
func NovaCarga() *Carga { return &Carga{V: map[string]string{}} }

// Clone: cópia independente (antes/depois de uma alteração).
func (c *Carga) Clone() *Carga {
	n := *c
	n.V = make(map[string]string, len(c.V))
	for k, v := range c.V {
		n.V[k] = v
	}
	return &n
}

// Valor: forma canônica de qualquer campo, inclusive os calculados.
func (c *Carga) Valor(chave string) string {
	switch chave {
	case "id":
		return strconv.FormatInt(c.ID, 10)
	case "status":
		return c.Status().Rotulo()
	case "permanencia":
		if h, ok := c.Permanencia(); ok {
			return strconv.FormatFloat(h, 'f', 2, 64)
		}
		return ""
	case "alterado_por":
		return c.AlteradoPor
	case "alterado_em":
		if c.AlteradoEm.IsZero() {
			return ""
		}
		return c.AlteradoEm.Format(LayoutHora)
	}
	return c.V[chave]
}

// Vazio: o campo não tem valor.
func (c *Carga) Vazio(chave string) bool { return strings.TrimSpace(c.V[chave]) == "" }

// Hora lê um carimbo (nil se vazio ou ilegível).
func (c *Carga) Hora(chave string) *time.Time {
	s := strings.TrimSpace(c.V[chave])
	if s == "" {
		return nil
	}
	t, err := time.ParseInLocation(LayoutHora, s, domain.Loc)
	if err != nil {
		return nil
	}
	return &t
}

// Data lê um campo de data (nil se vazio ou ilegível).
func (c *Carga) Data(chave string) *time.Time {
	s := strings.TrimSpace(c.V[chave])
	if s == "" {
		return nil
	}
	t, err := time.ParseInLocation(LayoutData, s, domain.Loc)
	if err != nil {
		return nil
	}
	return &t
}

// NoPatio: chegou e ainda não saiu ("Veículos no pátio agora").
func (c *Carga) NoPatio() bool { return !c.Vazio("h_chegada") && c.Vazio("h_saida") }

// TextoBusca: tudo o que a busca da tela procura, sem acentos e em maiúsculas.
func (c *Carga) TextoBusca() string {
	var b strings.Builder
	b.WriteString(strconv.FormatInt(c.ID, 10))
	for _, k := range []string{"unidade", "romaneio", "pedidos", "container", "placa_cavalo", "placa_carreta", "motorista",
		"transportador", "nota_fiscal", "numero_cte", "numero_ae", "cliente", "mercado"} {
		b.WriteByte(' ')
		b.WriteString(c.V[k])
	}
	b.WriteByte(' ')
	b.WriteString(c.Status().Rotulo())
	return NormalizarBusca(b.String())
}

// NormalizarBusca: maiúsculas, sem acentos e sem hífen (placas digitadas
// com ou sem "-" se encontram).
func NormalizarBusca(s string) string {
	return strings.ReplaceAll(domain.NormalizeStatus(s), "-", "")
}

package webui

import (
	"context"
	"strconv"

	"aslam/internal/web"
	"aslam/internal/wms/banco"
)

// UltimasAtividades: a última ação de cada usuário no WMS (login em
// minúsculas), para a tela Administração → Acessos do Aslam. Tentativas
// negadas não contam: não alteraram nada.
func (m *Modulo) UltimasAtividades(ctx context.Context) (map[string]web.Atividade, error) {
	linhas, err := m.svc.B.UltimasAcoes(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]web.Atividade, len(linhas))
	for login, l := range linhas {
		a := web.Atividade{Em: l.Em, Tela: "WMS", Descricao: descricaoLog(l)}
		if l.CargaID == 0 {
			a.Tela = "WMS · Administração"
		}
		out[login] = a
	}
	return out, nil
}

func descricaoLog(l banco.LinhaLog) string {
	d := l.Campo
	switch l.Resultado {
	case banco.ResCriada, banco.ResExcluida, banco.ResImportada:
		d = l.Resultado
	}
	if l.CargaID > 0 {
		if d != "" {
			d += " · "
		}
		d += "carga " + strconv.FormatInt(l.CargaID, 10)
	}
	return d
}

package store

import (
	"context"
	"strings"
)

// Apresentacoes: as apresentações (tour guiado) que existem, uma por tela;
// "admin" apresenta a navegação da Administração e "wms_admin" a do WMS.
var Apresentacoes = []string{"painel", "mapa", "relatorios", "wms", "wms_admin", "escoltas", "averbacao", "orcamento", "admin", "admin_usuarios", "admin_acessos",
	"admin_parametros", "admin_auditoria", "admin_dados", "admin_fiscais", "admin_clientes", "admin_migracao"}

func apresentacaoValida(k string) bool {
	for _, a := range Apresentacoes {
		if a == k {
			return true
		}
	}
	return false
}

// ViuApresentacao: o usuário já viu (ou pulou) a apresentação da tela.
func (u *User) ViuApresentacao(k string) bool {
	return u != nil && strings.Contains(" "+u.Apresentacoes+" ", " "+k+" ")
}

// MarcarApresentacoes grava as apresentações como vistas (as desconhecidas
// são ignoradas). Não entra na auditoria: não muda dado do sistema.
func (s *Store) MarcarApresentacoes(ctx context.Context, id int64, chaves []string) error {
	var atual string
	if err := s.w.QueryRowContext(ctx, "SELECT apresentacoes FROM usuarios WHERE id = ?", id).Scan(&atual); err != nil {
		return ErrNotFound
	}
	vistas := map[string]bool{}
	for _, k := range strings.Fields(atual) {
		vistas[k] = true
	}
	for _, k := range chaves {
		if apresentacaoValida(k) {
			vistas[k] = true
		}
	}
	var out []string
	for _, k := range Apresentacoes {
		if vistas[k] {
			out = append(out, k)
		}
	}
	_, err := s.w.ExecContext(ctx, "UPDATE usuarios SET apresentacoes = ? WHERE id = ?", strings.Join(out, " "), id)
	return err
}

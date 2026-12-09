// Package orcamentoassets embute os templates do Orçamento de Logística
// (/orcamento). O script fica em web/static/orcamento e vai junto com os
// estáticos do Aslam.
package orcamentoassets

import "embed"

//go:embed templates
var FS embed.FS

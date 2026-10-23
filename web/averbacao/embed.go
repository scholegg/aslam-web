// Package averbacaoassets embute os templates do Controle de Averbação
// (/averbacao). O script fica em web/static/averbacao e vai junto com os
// estáticos do Aslam.
package averbacaoassets

import "embed"

//go:embed templates
var FS embed.FS

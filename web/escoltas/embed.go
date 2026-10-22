// Package escoltasassets embute os templates do Controle de Escoltas
// (/escoltas). O script fica em web/static/escoltas e vai junto com os
// estáticos do Aslam.
package escoltasassets

import "embed"

//go:embed templates
var FS embed.FS

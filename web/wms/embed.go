// Package wmsassets embute os templates do WMS de Expedição (/wms). O
// script fica em web/static/wms e vai junto com os estáticos do Aslam.
package wmsassets

import "embed"

//go:embed templates
var FS embed.FS

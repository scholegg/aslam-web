// Package webassets embute templates e arquivos estáticos no binário: o
// deploy é um único executável.
package webassets

import "embed"

//go:embed templates static
var FS embed.FS

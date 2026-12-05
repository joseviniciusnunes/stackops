// Package static embute os arquivos estáticos da interface web no binário.
package static

import "embed"

// Files contém todos os arquivos estáticos servidos pela aplicação.
//
//go:embed index.html css js img
var Files embed.FS

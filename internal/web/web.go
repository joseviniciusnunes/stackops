// Package web serve a interface web (SPA leve) da aplicação.
package web

import (
	"io"
	"io/fs"
	"net/http"

	"github.com/joseviniciusnunes/stackops/web/static"
)

// Handler retorna o handler de arquivos estáticos com fallback para index.html (SPA).
func Handler() http.Handler {
	sub, err := fs.Sub(static.Files, ".")
	if err != nil {
		sub = static.Files
	}
	fileServer := http.FileServer(http.FS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		// "/" e rotas desconhecidas servem o index.html diretamente.
		// Não usamos o FileServer para o index porque ele redireciona
		// "/index.html" -> "/", o que causaria loop de redirects (ERR_TOO_MANY_REDIRECTS).
		if path == "/" {
			serveIndex(w, r, sub)
			return
		}
		if _, err := fs.Stat(sub, path[1:]); err != nil {
			serveIndex(w, r, sub)
			return
		}
		fileServer.ServeHTTP(w, r)
	})
}

// serveIndex serve o index.html sem passar pelo redirect de canonicalização do FileServer.
func serveIndex(w http.ResponseWriter, r *http.Request, fsys fs.FS) {
	f, err := fsys.Open("index.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	rs, ok := f.(io.ReadSeeker)
	if !ok {
		http.NotFound(w, r)
		return
	}
	http.ServeContent(w, r, "index.html", st.ModTime(), rs)
}

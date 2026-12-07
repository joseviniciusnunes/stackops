package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIndexSemRedirect(t *testing.T) {
	ts := httptest.NewServer(Handler())
	defer ts.Close()

	// cliente que NÃO segue redirects: se houver qualquer 3xx, o teste falha
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}}

	for _, path := range []string{"/", "/qualquer-rota-spa"} {
		res, err := client.Get(ts.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		body := make([]byte, 64)
		n, _ := res.Body.Read(body)
		res.Body.Close()

		if res.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: esperava 200, obteve %d (redirect causaria loop no navegador)", path, res.StatusCode)
		}
		if !strings.Contains(string(body[:n]), "<!DOCTYPE html>") {
			t.Fatalf("GET %s: esperava index.html, obteve %q", path, body[:n])
		}
	}
}

func TestArquivosEstaticos(t *testing.T) {
	ts := httptest.NewServer(Handler())
	defer ts.Close()

	for _, path := range []string{"/js/main.js", "/js/utils.js", "/css/app.css"} {
		res, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: esperava 200, obteve %d", path, res.StatusCode)
		}
	}
}

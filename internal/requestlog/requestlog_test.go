package requestlog

import (
	"bytes"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/joseviniciusnunes/stackops/internal/auth"
	"github.com/joseviniciusnunes/stackops/internal/store"
)

func TestLogsRequestAndResponseWithSensitiveDataRedacted(t *testing.T) {
	secret := []byte("segredo-de-teste-com-32-caracteres!")
	session, err := auth.IssueJWT(secret, "admin")
	if err != nil {
		t.Fatalf("IssueJWT: %v", err)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "db.yaml"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	hash, err := auth.HashPassword("senha-de-teste")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if err := st.AddUser(store.User{Username: "admin", PasswordHash: hash}); err != nil {
		t.Fatalf("AddUser: %v", err)
	}

	var output bytes.Buffer
	logger := log.New(&output, "", 0)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/items/{id}", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		if body["name"] != "example" {
			t.Errorf("request body não foi encaminhado corretamente: %+v", body)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"token": "response-secret",
			"item":  map[string]string{"name": "example", "content": "response-compose-secret"},
		})
	})

	req := httptest.NewRequest(http.MethodPost, "/api/items/42?token=query-secret&view=full",
		strings.NewReader(`{"name":"example","password":"request-secret","command":"echo command-secret","content":"compose-secret","nested":{"apiKey":"key-secret"}}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer header-secret")
	req.Header.Set("X-Api-Key", "api-key-secret")
	req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: session})
	req.RemoteAddr = "203.0.113.10:4321"
	res := httptest.NewRecorder()
	New(logger, secret, st)(mux).ServeHTTP(res, req)

	if res.Code != http.StatusCreated {
		t.Fatalf("status = %d, esperado %d", res.Code, http.StatusCreated)
	}
	if !strings.Contains(res.Body.String(), "response-secret") {
		t.Fatal("middleware alterou o body da resposta")
	}

	var got logRecord
	if err := json.Unmarshal(output.Bytes(), &got); err != nil {
		t.Fatalf("log não é JSON: %v\n%s", err, output.String())
	}
	if got.Request.Method != http.MethodPost || got.Request.URLPath != "/api/items/{id}" {
		t.Fatalf("request/route inesperados: %+v", got.Request)
	}
	parsedURL, err := url.Parse(got.Request.URL)
	if err != nil {
		t.Fatalf("URL do log inválida: %v", err)
	}
	query := parsedURL.Query()
	if query.Get("token") != "[REDACTED]" || query.Get("view") != "full" {
		t.Fatalf("query não foi redigida corretamente: url=%q query=%v err=%v", got.Request.URL, query, err)
	}
	if got.Request.Headers["host"] != "example.com" {
		t.Fatalf("host não foi registrado: %+v", got.Request.Headers)
	}
	if got.Request.SourceIP != "203.0.113.10" {
		t.Fatalf("IP de origem não foi registrado: %+v", got.Request)
	}
	for _, name := range []string{"authorization", "x-api-key", "cookie"} {
		if got.Request.Headers[name] != "[REDACTED]" {
			t.Errorf("header %s não foi redigido: %q", name, got.Request.Headers[name])
		}
	}

	requestBody, ok := got.Request.Body.(map[string]any)
	if !ok {
		t.Fatalf("request body não foi registrado como JSON: %#v", got.Request.Body)
	}
	if requestBody["password"] != "[REDACTED]" {
		t.Errorf("password do body não foi redigido: %#v", requestBody)
	}
	if requestBody["command"] != "[REDACTED]" || requestBody["content"] != "[REDACTED]" {
		t.Errorf("comando ou conteúdo não foi redigido: %#v", requestBody)
	}
	nested, ok := requestBody["nested"].(map[string]any)
	if !ok || nested["apiKey"] != "[REDACTED]" {
		t.Errorf("apiKey nested não foi redigido: %#v", requestBody["nested"])
	}
	responseBody, ok := got.Response.Body.(map[string]any)
	if !ok || responseBody["token"] != "[REDACTED]" {
		t.Errorf("token da resposta não foi redigido: %#v", got.Response.Body)
	}
	responseItem, ok := responseBody["item"].(map[string]any)
	if !ok || responseItem["content"] != "[REDACTED]" {
		t.Errorf("conteúdo da resposta não foi redigido: %#v", responseBody["item"])
	}
	if got.Response.Status != http.StatusCreated {
		t.Errorf("status registrado = %d", got.Response.Status)
	}
	if got.Custom["username"] != "admin" {
		t.Errorf("username custom não foi registrado: %#v", got.Custom)
	}
	if strings.Contains(output.String(), "header-secret") ||
		strings.Contains(output.String(), "api-key-secret") ||
		strings.Contains(output.String(), "request-secret") ||
		strings.Contains(output.String(), "response-secret") ||
		strings.Contains(output.String(), "query-secret") ||
		strings.Contains(output.String(), "compose-secret") ||
		strings.Contains(output.String(), "command-secret") ||
		strings.Contains(output.String(), "response-compose-secret") {
		t.Fatalf("log contém credencial em claro: %s", output.String())
	}
}

func TestSkipsNonAPIRequests(t *testing.T) {
	var output bytes.Buffer
	logger := log.New(&output, "", 0)
	handler := New(logger, nil, nil)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html></html>"))
	}))

	for _, target := range []string{
		"/",
		"/index.html",
		"/css/app.css",
		"/js/main.js?v=1",
		"/img/logo.svg",
		"/vendor/codemirror/lib/codemirror.min.js",
		"/health-check",
	} {
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, target, nil))
	}
	if output.Len() != 0 {
		t.Fatalf("requisições fora da API não deveriam ser registradas: %s", output.String())
	}

	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/stacks", nil))
	if output.Len() == 0 {
		t.Fatal("requisições de API deveriam continuar sendo registradas")
	}
}

func TestLogsStreamingWithoutBreakingFlush(t *testing.T) {
	var output bytes.Buffer
	logger := log.New(&output, "", 0)
	writer := &flushTrackingWriter{header: make(http.Header)}
	handler := New(logger, nil, nil)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		flusher, ok := w.(http.Flusher)
		if !ok {
			t.Error("middleware deve preservar http.Flusher")
			return
		}
		_, _ = w.Write([]byte("{\"line\":\"first\"}\n"))
		flusher.Flush()
		_, _ = w.Write([]byte("{\"line\":\"second\"}\n"))
		flusher.Flush()
	}))

	handler.ServeHTTP(writer, httptest.NewRequest(http.MethodGet, "/api/deploy", nil))
	if !writer.flushed {
		t.Fatal("flush não chegou ao ResponseWriter original")
	}
	if !strings.Contains(writer.body.String(), "first") || !strings.Contains(writer.body.String(), "second") {
		t.Fatalf("stream foi alterado: %q", writer.body.String())
	}
	var got logRecord
	if err := json.Unmarshal(output.Bytes(), &got); err != nil {
		t.Fatalf("log não é JSON: %v\n%s", err, output.String())
	}
	stream, ok := got.Response.Body.(map[string]any)
	if !ok || stream["stream"] != true {
		t.Fatalf("body de streaming deveria ser resumido: %#v", got.Response.Body)
	}
}

type flushTrackingWriter struct {
	header  http.Header
	body    bytes.Buffer
	status  int
	flushed bool
}

func (w *flushTrackingWriter) Header() http.Header {
	return w.header
}

func (w *flushTrackingWriter) WriteHeader(status int) {
	w.status = status
}

func (w *flushTrackingWriter) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.body.Write(data)
}

func (w *flushTrackingWriter) Flush() {
	w.flushed = true
}

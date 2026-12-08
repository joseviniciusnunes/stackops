// Package requestlog registra requests HTTP em JSON sem interromper streaming.
package requestlog

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/joseviniciusnunes/stackops/internal/auth"
	"github.com/joseviniciusnunes/stackops/internal/ipfilter"
	"github.com/joseviniciusnunes/stackops/internal/store"
)

const maxCapturedBody = 64 * 1024

type requestRecord struct {
	Headers  map[string]string `json:"headers"`
	Method   string            `json:"method"`
	URL      string            `json:"url"`
	URLPath  string            `json:"urlPath"`
	SourceIP string            `json:"sourceIp"`
	Body     any               `json:"body"`
}

type responseRecord struct {
	Status int `json:"status"`
	Body   any `json:"body"`
}

type logRecord struct {
	Request  requestRecord  `json:"request"`
	Response responseRecord `json:"response"`
	Duration float64        `json:"duration"`
	Custom   map[string]any `json:"custom,omitempty"`
}

// New cria middleware que registra cada request como uma linha JSON no logger.
func New(logger *log.Logger, jwtSecret []byte, st *store.Store) func(http.Handler) http.Handler {
	if logger == nil {
		logger = log.Default()
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Somente a API é registrada; a SPA e seus assets são servidos a cada
			// carregamento de página e apenas poluiriam o log.
			if !isAPIRequest(r) {
				next.ServeHTTP(w, r)
				return
			}

			started := time.Now()
			requestBody := &bodyCapture{limit: maxCapturedBody}
			if r.Body != nil && r.Body != http.NoBody {
				r.Body = &captureReadCloser{
					ReadCloser: r.Body,
					reader:     io.TeeReader(r.Body, requestBody),
				}
			}

			responseBody := &bodyCapture{limit: maxCapturedBody}
			recorder := &responseRecorder{ResponseWriter: w, body: responseBody}
			defer func() {
				panicValue := recover()
				if panicValue != nil && !recorder.wroteHeader {
					recorder.status = http.StatusInternalServerError
				}
				writeRecord(logger, jwtSecret, st, r, recorder, requestBody, responseBody, time.Since(started))
				if panicValue != nil {
					panic(panicValue)
				}
			}()

			next.ServeHTTP(recorder, r)
		})
	}
}

func writeRecord(logger *log.Logger, jwtSecret []byte, st *store.Store, r *http.Request, response *responseRecorder, requestBody, responseBody *bodyCapture, duration time.Duration) {
	if !response.wroteHeader {
		response.status = http.StatusOK
	}
	username, authenticated := auth.UsernameFromRequest(jwtSecret, st, r)
	var custom map[string]any
	if authenticated {
		custom = map[string]any{"username": username}
	}

	record := logRecord{
		Request: requestRecord{
			Headers:  requestHeaders(r),
			Method:   r.Method,
			URL:      safeURL(r.URL),
			URLPath:  requestPattern(r),
			SourceIP: sourceIP(r),
			Body:     summarizeBody(requestBody, r.Header.Get("Content-Type")),
		},
		Response: responseRecord{
			Status: response.status,
			Body:   summarizeBody(responseBody, response.Header().Get("Content-Type")),
		},
		Duration: float64(duration.Microseconds()) / 1000,
		Custom:   custom,
	}
	data, err := json.Marshal(record)
	if err != nil {
		logger.Printf("{\"error\":\"serializar log HTTP\",\"detail\":%q}", err.Error())
		return
	}
	logger.Println(string(data))
}

func requestHeaders(r *http.Request) map[string]string {
	headers := make(map[string]string, len(r.Header)+3)
	for key, values := range r.Header {
		name := strings.ToLower(key)
		if sensitiveKey(name) {
			headers[name] = "[REDACTED]"
			continue
		}
		headers[name] = strings.Join(values, ", ")
	}
	if r.Host != "" {
		headers["host"] = r.Host
	}
	if r.ContentLength >= 0 {
		headers["content-length"] = strconv.FormatInt(r.ContentLength, 10)
	}
	if len(r.TransferEncoding) > 0 {
		headers["transfer-encoding"] = strings.Join(r.TransferEncoding, ", ")
	}
	return headers
}

func sourceIP(r *http.Request) string {
	if r == nil {
		return ""
	}
	if addr, ok := ipfilter.ClientIP(r); ok {
		return addr.String()
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	host = strings.Trim(host, "[]")
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return ""
	}
	return addr.Unmap().String()
}

// isAPIRequest indica se a requisição pertence à API REST, servida sob /api/.
// Todo o restante (SPA, assets, health-check do Traefik) fica fora do log.
func isAPIRequest(r *http.Request) bool {
	if r == nil || r.URL == nil {
		return false
	}
	return r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/")
}

func requestPattern(r *http.Request) string {
	if r.Pattern != "" {
		if _, pattern, found := strings.Cut(r.Pattern, " "); found {
			return pattern
		}
		return r.Pattern
	}
	if r.URL == nil {
		return ""
	}
	return r.URL.Path
}

func safeURL(requestURL *url.URL) string {
	if requestURL == nil {
		return ""
	}
	copyURL := *requestURL
	query := copyURL.Query()
	for key := range query {
		if sensitiveKey(key) {
			query.Set(key, "[REDACTED]")
		}
	}
	copyURL.RawQuery = query.Encode()
	return copyURL.RequestURI()
}

func summarizeBody(body *bodyCapture, contentType string) any {
	if body == nil || body.total == 0 {
		return nil
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		mediaType = strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	}
	truncated := body.total > int64(body.data.Len())
	if strings.Contains(mediaType, "event-stream") || strings.Contains(mediaType, "ndjson") || strings.Contains(mediaType, "stream") {
		return map[string]any{
			"omitted":       true,
			"stream":        true,
			"capturedBytes": body.data.Len(),
			"bytes":         body.total,
			"truncated":     truncated,
		}
	}

	var value any
	switch {
	case mediaType == "application/json" || strings.HasSuffix(mediaType, "+json"):
		if err := json.Unmarshal(body.data.Bytes(), &value); err != nil {
			return omittedBody(body, truncated, "JSON inválido ou excede o limite de captura")
		}
		value = redactJSON(value)
	case mediaType == "application/x-www-form-urlencoded":
		values, err := url.ParseQuery(body.data.String())
		if err != nil {
			return omittedBody(body, truncated, "formulário inválido")
		}
		form := make(map[string]any, len(values))
		for key, entries := range values {
			if sensitiveBodyKey(key) {
				form[key] = "[REDACTED]"
			} else if len(entries) == 1 {
				form[key] = entries[0]
			} else {
				form[key] = entries
			}
		}
		value = form
	default:
		return omittedBody(body, truncated, "tipo de conteúdo não estruturado")
	}
	if truncated {
		return map[string]any{
			"body":      value,
			"bytes":     body.total,
			"truncated": true,
		}
	}
	return value
}

func omittedBody(body *bodyCapture, truncated bool, reason string) map[string]any {
	return map[string]any{
		"omitted":   reason,
		"bytes":     body.total,
		"truncated": truncated,
	}
}

func redactJSON(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		redacted := make(map[string]any, len(typed))
		for key, child := range typed {
			if sensitiveBodyKey(key) {
				redacted[key] = "[REDACTED]"
			} else {
				redacted[key] = redactJSON(child)
			}
		}
		return redacted
	case []any:
		redacted := make([]any, len(typed))
		for index, child := range typed {
			redacted[index] = redactJSON(child)
		}
		return redacted
	default:
		return value
	}
}

func sensitiveKey(key string) bool {
	normalized := strings.NewReplacer("-", "", "_", "", ".", "").Replace(strings.ToLower(key))
	for _, part := range []string{"password", "passwd", "secret", "token", "authorization", "cookie", "credential", "apikey", "accesskey", "privatekey", "sessionid", "jwt", "csrf"} {
		if strings.Contains(normalized, part) {
			return true
		}
	}
	return false
}

func sensitiveBodyKey(key string) bool {
	if sensitiveKey(key) {
		return true
	}
	normalized := strings.NewReplacer("-", "", "_", "", ".", "").Replace(strings.ToLower(key))
	for _, part := range []string{"content", "command", "output", "compose", "environment"} {
		if strings.Contains(normalized, part) {
			return true
		}
	}
	return normalized == "env"
}

type bodyCapture struct {
	data  bytes.Buffer
	limit int
	total int64
}

func (c *bodyCapture) Write(data []byte) (int, error) {
	c.total += int64(len(data))
	remaining := c.limit - c.data.Len()
	if remaining > 0 {
		if len(data) > remaining {
			_, _ = c.data.Write(data[:remaining])
		} else {
			_, _ = c.data.Write(data)
		}
	}
	return len(data), nil
}

type captureReadCloser struct {
	io.ReadCloser
	reader io.Reader
}

func (r *captureReadCloser) Read(data []byte) (int, error) {
	return r.reader.Read(data)
}

type responseRecorder struct {
	http.ResponseWriter
	body        *bodyCapture
	status      int
	wroteHeader bool
}

func (w *responseRecorder) WriteHeader(status int) {
	if w.wroteHeader {
		return
	}
	w.status = status
	w.wroteHeader = true
	w.ResponseWriter.WriteHeader(status)
}

func (w *responseRecorder) Write(data []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	written, err := w.ResponseWriter.Write(data)
	if written > 0 {
		_, _ = w.body.Write(data[:written])
	}
	return written, err
}

func (w *responseRecorder) Flush() {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (w *responseRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hijacker, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("HTTP hijacking not supported")
	}
	return hijacker.Hijack()
}

func (w *responseRecorder) Push(target string, options *http.PushOptions) error {
	pusher, ok := w.ResponseWriter.(http.Pusher)
	if !ok {
		return http.ErrNotSupported
	}
	return pusher.Push(target, options)
}

func (w *responseRecorder) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

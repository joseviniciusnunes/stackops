package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/joseviniciusnunes/stackops/internal/auth"
	"github.com/joseviniciusnunes/stackops/internal/cron"
	"github.com/joseviniciusnunes/stackops/internal/stack"
	"github.com/joseviniciusnunes/stackops/internal/store"
)

func newTestServer(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "db.yaml"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	m, err := stack.NewManager(filepath.Join(dir, "stacks"))
	if err != nil {
		t.Fatalf("stack.NewManager: %v", err)
	}
	srv := NewServer(st, m, stack.NewRunner(), newTestScheduler(t), []byte("segredo-de-teste-com-32-caracteres!"))
	srv.SetupToken = "token-inicial-de-teste"
	mux := http.NewServeMux()
	srv.Routes(mux)
	return srv, httptest.NewServer(mux)
}

func TestSetupInicialComToken(t *testing.T) {
	srv, ts := newTestServer(t)
	defer ts.Close()

	status, err := http.Get(ts.URL + "/api/auth/status")
	if err != nil {
		t.Fatalf("GET status: %v", err)
	}
	var statusBody map[string]bool
	if err := json.NewDecoder(status.Body).Decode(&statusBody); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	status.Body.Close()
	if !statusBody["setup_required"] {
		t.Fatal("setup deveria estar pendente")
	}

	res, err := http.Post(ts.URL+"/api/auth/setup/validate", "application/json",
		strings.NewReader(`{"token":"incorreto"}`))
	if err != nil {
		t.Fatalf("POST token inválido: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized || srv.Store.HasUsers() {
		t.Fatalf("token inválido aceito: status=%d, usuários=%v", res.StatusCode, srv.Store.HasUsers())
	}

	res, err = http.Post(ts.URL+"/api/auth/setup/validate", "application/json",
		strings.NewReader(`{"token":"token-inicial-de-teste"}`))
	if err != nil {
		t.Fatalf("POST token válido: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("token válido deveria ser aceito, obteve %d", res.StatusCode)
	}

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar: %v", err)
	}
	client := &http.Client{Jar: jar}
	body := `{"token":"token-inicial-de-teste","password":"senha-segura"}`
	res, err = client.Post(ts.URL+"/api/auth/setup", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("POST setup: %v", err)
	}
	var setupBody map[string]string
	if err := json.NewDecoder(res.Body).Decode(&setupBody); err != nil {
		t.Fatalf("decode setup: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusCreated || setupBody["username"] != "admin" {
		t.Fatalf("setup inesperado: status=%d body=%v", res.StatusCode, setupBody)
	}
	if _, err := auth.Login(srv.Store, "admin", "senha-segura"); err != nil {
		t.Fatalf("senha definida não autentica: %v", err)
	}
	if _, err := auth.Login(srv.Store, "admin", "admin"); err == nil {
		t.Fatal("senha padrão admin/admin não deve autenticar")
	}
	res, err = client.Get(ts.URL + "/api/auth/me")
	if err != nil {
		t.Fatalf("GET sessão após setup: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("cadastro deveria iniciar sessão, obteve %d", res.StatusCode)
	}
	status, err = http.Get(ts.URL + "/api/auth/status")
	if err != nil {
		t.Fatalf("GET status após setup: %v", err)
	}
	if err := json.NewDecoder(status.Body).Decode(&statusBody); err != nil {
		t.Fatalf("decode status após setup: %v", err)
	}
	status.Body.Close()
	if statusBody["setup_required"] {
		t.Fatal("setup não deveria continuar pendente após cadastrar admin")
	}

	res, err = client.Post(ts.URL+"/api/auth/setup", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("POST setup repetido: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("setup repetido deveria ser rejeitado, obteve %d", res.StatusCode)
	}
}

func TestTokenDeUsuarioInexistenteEhRecusado(t *testing.T) {
	srv, ts := newTestServer(t)
	defer ts.Close()

	session, err := auth.IssueJWT(srv.JWTSecret, "removido")
	if err != nil {
		t.Fatalf("IssueJWT: %v", err)
	}
	req, err := http.NewRequest(http.MethodGet, ts.URL+"/api/stacks", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: session})
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET stacks: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("usuário inexistente deveria receber 401, obteve %d", res.StatusCode)
	}

	req, err = http.NewRequest(http.MethodGet, ts.URL+"/api/auth/me", nil)
	if err != nil {
		t.Fatalf("NewRequest /me: %v", err)
	}
	req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: session})
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET me: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("/me deveria rejeitar usuário inexistente, obteve %d", res.StatusCode)
	}
}

// newTestScheduler cria um scheduler com histórico em diretório temporário.
func newTestScheduler(t *testing.T) *cron.Scheduler {
	t.Helper()
	s, err := cron.New(t.TempDir())
	if err != nil {
		t.Fatalf("cron.New: %v", err)
	}
	return s
}

func TestContainerLogsSSESerializaSaidaDoDocker(t *testing.T) {
	binDir := t.TempDir()
	dockerPath := filepath.Join(binDir, "docker")
	script := "#!/bin/sh\n" +
		"printf 'stdout-pending'\n" +
		"sleep 0.1\n" +
		"printf '%s\\n' '-complete'\n" +
		"printf 'stderr-pending' >&2\n" +
		"sleep 0.1\n" +
		"printf '%s\\n' '-complete' >&2\n"
	if err := os.WriteFile(dockerPath, []byte(script), 0o755); err != nil {
		t.Fatalf("criar docker falso: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	srv, ts := newTestServer(t)
	defer ts.Close()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/containers/container-id/logs?follow=1", nil)
	srv.streamContainerLogs(rec, req, "container-id", 40)

	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("status inesperado: %d body=%s", rec.Code, body)
	}
	if !strings.Contains(body, `{"stream":"stdout","chunk":"stdout-pending"}`) {
		t.Errorf("fragmento stdout sem quebra de linha não foi transmitido imediatamente: %s", body)
	}
	if !strings.Contains(body, `{"stream":"stderr","chunk":"stderr-pending"}`) {
		t.Errorf("fragmento stderr sem quebra de linha não foi transmitido imediatamente: %s", body)
	}
	if !strings.Contains(body, `"-complete\n"`) {
		t.Errorf("fragmento final da linha não foi transmitido: %s", body)
	}
}

func TestContainerLogsSSEFalhaDeStartRetornaErroHTTP(t *testing.T) {
	binDir := t.TempDir()
	dockerPath := filepath.Join(binDir, "docker")
	script := "#!/bin/sh\necho 'No such container: abc' >&2\nexit 1\n"
	if err := os.WriteFile(dockerPath, []byte(script), 0o755); err != nil {
		t.Fatalf("criar docker falso: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	srv, ts := newTestServer(t)
	defer ts.Close()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/containers/container-id/logs?follow=1", nil)
	srv.streamContainerLogs(rec, req, "container-id", 40)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("falha ao iniciar o docker logs deveria retornar 400, obteve %d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); strings.Contains(ct, "event-stream") {
		t.Errorf("resposta de erro não deveria ser um stream SSE, Content-Type=%q", ct)
	}
}

// loginAs cria um usuário e retorna um client autenticado com o cookie de sessão.
func loginAs(t *testing.T, srv *Server, ts *httptest.Server, username, password string) *http.Client {
	t.Helper()
	hash, err := auth.HashPassword(password)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if err := srv.Store.AddUser(store.User{Username: username, PasswordHash: hash}); err != nil {
		t.Fatalf("AddUser: %v", err)
	}

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar: %v", err)
	}
	client := &http.Client{Jar: jar}

	body := `{"username":` + jsonString(username) + `,"password":` + jsonString(password) + `}`
	res, err := client.Post(ts.URL+"/api/auth/login", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("login falhou: %d", res.StatusCode)
	}
	return client
}

// composeValido é um compose mínimo que não requer imagens externas para validar.
const composeValido = "services:\n  app:\n    image: nginx:alpine\n"

func TestCreateAndGetStack(t *testing.T) {
	srv, ts := newTestServer(t)
	defer ts.Close()
	client := loginAs(t, srv, ts, "admin", "admin")

	body := `{"name":"app","content":` + jsonString(composeValido) + `}`
	res, err := client.Post(ts.URL+"/api/stacks", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status inesperado: %d", res.StatusCode)
	}

	res2, err := client.Get(ts.URL + "/api/stacks/app")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer res2.Body.Close()
	var got stackResponse
	_ = json.NewDecoder(res2.Body).Decode(&got)
	if got.Name != "app" || got.Content != composeValido {
		t.Fatalf("stack retornada incorreta: %+v", got)
	}
	if got.Path != srv.Manager.StackPath("app") {
		t.Fatalf("caminho da stack incorreto: esperado %q, obteve %q", srv.Manager.StackPath("app"), got.Path)
	}
}

func TestRotasProtegidasExigemSessao(t *testing.T) {
	_, ts := newTestServer(t)
	defer ts.Close()

	// sem login, rotas de stacks devem retornar 401
	res, err := http.Get(ts.URL + "/api/stacks")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("esperava 401 sem sessão, obteve %d", res.StatusCode)
	}
}

func TestHealthCheckPublico(t *testing.T) {
	_, ts := newTestServer(t)
	defer ts.Close()

	// health-check é público e não expõe metadados de build
	res, err := http.Get(ts.URL + "/api/health-check")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("esperava 200, obteve %d", res.StatusCode)
	}
	var got map[string]string
	if err := json.NewDecoder(res.Body).Decode(&got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got["status"] != "ok" {
		t.Fatalf("esperava status ok, obteve %+v", got)
	}
	if _, ok := got["version"]; ok {
		t.Fatalf("health-check não deve expor versão: %+v", got)
	}
}

func TestVersaoRequerSessao(t *testing.T) {
	srv, ts := newTestServer(t)
	defer ts.Close()

	// sem sessão a versão não é exposta
	res, err := http.Get(ts.URL + "/api/version")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("esperava 401 sem sessão, obteve %d", res.StatusCode)
	}

	// autenticado, retorna version/commit
	client := loginAs(t, srv, ts, "admin", "senha-forte")
	res, err = client.Get(ts.URL + "/api/version")
	if err != nil {
		t.Fatalf("GET autenticado: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("esperava 200 autenticado, obteve %d", res.StatusCode)
	}
	var got map[string]string
	if err := json.NewDecoder(res.Body).Decode(&got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if _, ok := got["version"]; !ok {
		t.Fatalf("resposta deve conter version: %+v", got)
	}
	if _, ok := got["commit"]; !ok {
		t.Fatalf("resposta deve conter commit: %+v", got)
	}
}

func TestIPRulesCRUDOrdenadoEValidado(t *testing.T) {
	srv, ts := newTestServer(t)
	defer ts.Close()
	client := loginAs(t, srv, ts, "admin", "senha-forte")

	res, err := client.Get(ts.URL + "/api/ip-rules")
	if err != nil {
		t.Fatalf("GET regras: %v", err)
	}
	var initial []map[string]string
	if err := json.NewDecoder(res.Body).Decode(&initial); err != nil {
		t.Fatalf("decode regras vazias: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK || len(initial) != 0 {
		t.Fatalf("lista inicial incorreta: status=%d regras=%+v", res.StatusCode, initial)
	}

	body := `[
		{"path":"/api/deploy","cidr":"203.0.113.8/32","action":"allow"},
		{"path":"/api/deploy","cidr":"0.0.0.0/0","action":"deny"}
	]`
	req, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/ip-rules", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err = client.Do(req)
	if err != nil {
		t.Fatalf("PUT regras: %v", err)
	}
	var saved []map[string]string
	if err := json.NewDecoder(res.Body).Decode(&saved); err != nil {
		t.Fatalf("decode regras salvas: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK || len(saved) != 2 || saved[0]["action"] != "allow" || saved[1]["action"] != "deny" {
		t.Fatalf("ordem salva incorreta: status=%d regras=%+v", res.StatusCode, saved)
	}

	res, err = client.Get(ts.URL + "/api/ip-rules")
	if err != nil {
		t.Fatalf("GET regras após PUT: %v", err)
	}
	var reloaded []map[string]string
	if err := json.NewDecoder(res.Body).Decode(&reloaded); err != nil {
		t.Fatalf("decode regras após PUT: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK || len(reloaded) != 2 || reloaded[0]["action"] != "allow" {
		t.Fatalf("GET após salvar não retornou regras: status=%d regras=%+v", res.StatusCode, reloaded)
	}
	reopened, err := store.Open(srv.Store.Path())
	if err != nil {
		t.Fatalf("reabrir banco após PUT: %v", err)
	}
	if got := reopened.ListIPRules(); len(got) != 2 || got[0].Action != "allow" || got[1].Action != "deny" {
		t.Fatalf("regras não persistiram no banco após PUT: %+v", got)
	}

	req, _ = http.NewRequest(http.MethodPut, ts.URL+"/api/ip-rules",
		strings.NewReader(`[{"path":"/api/deploy","cidr":"invalido","action":"allow"}]`))
	req.Header.Set("Content-Type", "application/json")
	res, err = client.Do(req)
	if err != nil {
		t.Fatalf("PUT regra inválida: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("regra inválida deveria retornar 400, obteve %d", res.StatusCode)
	}
	if got := srv.Store.ListIPRules(); len(got) != 2 || got[0].Action != "allow" {
		t.Fatalf("regra inválida não deve alterar configuração: %+v", got)
	}
}

func TestLoginInvalido(t *testing.T) {
	srv, ts := newTestServer(t)
	defer ts.Close()

	hash, _ := auth.HashPassword("correta")
	_ = srv.Store.AddUser(store.User{Username: "admin", PasswordHash: hash})

	body := `{"username":"admin","password":"errada"}`
	res, err := http.Post(ts.URL+"/api/auth/login", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("esperava 401, obteve %d", res.StatusCode)
	}
}

func TestCreateStackNomeInvalido(t *testing.T) {
	srv, ts := newTestServer(t)
	defer ts.Close()
	client := loginAs(t, srv, ts, "admin", "admin")

	body := `{"name":"Nome Invalido!","content":"services: {}"}`
	res, err := client.Post(ts.URL+"/api/stacks", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("esperava 400, obteve %d", res.StatusCode)
	}
}

func TestUpdateRequerTokenValido(t *testing.T) {
	srv, ts := newTestServer(t)
	defer ts.Close()

	// cria a stack diretamente no store para não depender do docker
	if _, err := srv.Store.UpsertStack(store.Stack{Name: "app", Content: composeValido}); err != nil {
		t.Fatalf("UpsertStack: %v", err)
	}

	// sem token -> 401
	req, _ := http.NewRequest("POST", ts.URL+"/api/deploy", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST sem token: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("esperava 401 sem token, obteve %d", res.StatusCode)
	}

	// token inválido -> 401
	req, _ = http.NewRequest("POST", ts.URL+"/api/deploy", nil)
	req.Header.Set("x-api-key", "errado")
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST token inválido: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("esperava 401 com token inválido, obteve %d", res.StatusCode)
	}

	// token válido de uma stack que não existe mais -> 404
	raw, _, err := auth.CreateToken(srv.Store, "outra")
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}
	req, _ = http.NewRequest("POST", ts.URL+"/api/deploy", nil)
	req.Header.Set("x-api-key", raw)
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST token de stack inexistente: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("esperava 404 para stack inexistente, obteve %d", res.StatusCode)
	}
}

// TestDeployIdentificaStackPeloToken garante que o token determina a stack,
// sem precisar do nome na URL.
func TestDeployIdentificaStackPeloToken(t *testing.T) {
	srv, ts := newTestServer(t)
	defer ts.Close()

	if _, err := srv.Store.UpsertStack(store.Stack{Name: "app", Content: composeValido}); err != nil {
		t.Fatalf("UpsertStack: %v", err)
	}
	if err := srv.Manager.WriteCompose("app", composeValido); err != nil {
		t.Fatalf("WriteCompose: %v", err)
	}
	raw, _, err := auth.CreateToken(srv.Store, "app")
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}

	req, _ := http.NewRequest("POST", ts.URL+"/api/deploy", nil)
	req.Header.Set("x-api-key", raw)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST deploy: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("esperava 200, obteve %d", res.StatusCode)
	}

	if ct := res.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("Content-Type deveria ser texto puro, obteve %q", ct)
	}
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("ler stream: %v", err)
	}
	if strings.TrimSpace(string(body)) == "" {
		t.Fatal("stream deveria conter o output do terminal")
	}
	if strings.HasPrefix(strings.TrimSpace(string(body)), "{") {
		t.Fatalf("stream deveria conter texto puro, obteve JSON: %s", body)
	}

	// limpeza: derruba os containers criados pelo deploy real
	if err := srv.Manager.DownSync("app"); err != nil {
		t.Fatalf("limpeza (down): %v", err)
	}
}

// TestDeployFalhoRetornaErro garante que uma falha no comando docker não seja
// reportada como sucesso: o status HTTP precisa indicar o erro para que o
// pipeline (curl --fail-with-body) falhe junto.
func TestDeployFalhoRetornaErro(t *testing.T) {
	srv, ts := newTestServer(t)
	defer ts.Close()

	if _, err := srv.Store.UpsertStack(store.Stack{Name: "app", Content: composeValido}); err != nil {
		t.Fatalf("UpsertStack: %v", err)
	}
	if err := srv.Manager.WriteCompose("app", composeValido); err != nil {
		t.Fatalf("WriteCompose: %v", err)
	}
	raw, _, err := auth.CreateToken(srv.Store, "app")
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}

	// docker falso que sempre falha, simulando um pull negado pelo registry
	bin := t.TempDir()
	script := bin + "/docker"
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho 'Error response from daemon: denied' >&2\nexit 18\n"), 0o755); err != nil {
		t.Fatalf("criar docker falso: %v", err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))

	req, _ := http.NewRequest("POST", ts.URL+"/api/deploy", nil)
	req.Header.Set("x-api-key", raw)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST deploy: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusInternalServerError {
		t.Fatalf("falha no comando deveria retornar 500, obteve %d", res.StatusCode)
	}
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("ler corpo: %v", err)
	}
	if !strings.Contains(string(body), "exit code 18") {
		t.Fatalf("corpo deveria conter o erro do comando: %s", body)
	}

	// modo stream: o status é 200 (cabeçalho enviado antes do término), mas o
	// erro precisa aparecer no output
	req, _ = http.NewRequest("POST", ts.URL+"/api/deploy?stream=1", nil)
	req.Header.Set("x-api-key", raw)
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST deploy stream: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("stream deveria retornar 200, obteve %d", res.StatusCode)
	}
	body, err = io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("ler stream: %v", err)
	}
	if !strings.Contains(string(body), "exit code 18") {
		t.Fatalf("stream deveria conter o erro do comando: %s", body)
	}
}

func TestTokensCRUD(t *testing.T) {
	srv, ts := newTestServer(t)
	defer ts.Close()
	client := loginAs(t, srv, ts, "admin", "admin")

	if _, err := srv.Store.UpsertStack(store.Stack{Name: "app", Content: composeValido}); err != nil {
		t.Fatalf("UpsertStack: %v", err)
	}

	// criar token
	res, err := client.Post(ts.URL+"/api/stacks/app/tokens", "application/json", nil)
	if err != nil {
		t.Fatalf("POST token: %v", err)
	}
	var created createTokenResponse
	_ = json.NewDecoder(res.Body).Decode(&created)
	res.Body.Close()
	if res.StatusCode != http.StatusCreated || created.Token == "" || created.ID == "" {
		t.Fatalf("resposta de criação inválida: %d %+v", res.StatusCode, created)
	}

	// listar tokens (não deve expor o valor em texto claro)
	res, err = client.Get(ts.URL + "/api/stacks/app/tokens")
	if err != nil {
		t.Fatalf("GET tokens: %v", err)
	}
	var tokens []tokenResponse
	_ = json.NewDecoder(res.Body).Decode(&tokens)
	res.Body.Close()
	if len(tokens) != 1 || tokens[0].ID != created.ID {
		t.Fatalf("listagem incorreta: %+v", tokens)
	}

	// revogar
	req, _ := http.NewRequest("DELETE", ts.URL+"/api/stacks/app/tokens/"+created.ID, nil)
	res, err = client.Do(req)
	if err != nil {
		t.Fatalf("DELETE token: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("esperava 204, obteve %d", res.StatusCode)
	}
}

func TestRenameStack(t *testing.T) {
	srv, ts := newTestServer(t)
	defer ts.Close()
	client := loginAs(t, srv, ts, "admin", "admin")

	if _, err := srv.Store.UpsertStack(store.Stack{Name: "app", Content: composeValido}); err != nil {
		t.Fatalf("UpsertStack: %v", err)
	}
	if err := srv.Manager.WriteCompose("app", composeValido); err != nil {
		t.Fatalf("WriteCompose: %v", err)
	}
	if _, _, err := auth.CreateToken(srv.Store, "app"); err != nil {
		t.Fatalf("CreateToken: %v", err)
	}

	body := `{"new_name":"app-renomeada"}`
	req, _ := http.NewRequest("POST", ts.URL+"/api/stacks/app/rename", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST rename: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("esperava 200, obteve %d", res.StatusCode)
	}

	// nome antigo não existe mais
	res, _ = client.Get(ts.URL + "/api/stacks/app")
	res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("nome antigo deveria retornar 404, obteve %d", res.StatusCode)
	}

	// novo nome existe e o compose foi movido em disco
	res, _ = client.Get(ts.URL + "/api/stacks/app-renomeada")
	var got stackResponse
	_ = json.NewDecoder(res.Body).Decode(&got)
	res.Body.Close()
	if got.Name != "app-renomeada" || got.Content != composeValido {
		t.Fatalf("stack renomeada incorreta: %+v", got)
	}
	if _, err := os.Stat(srv.Manager.ComposePath("app-renomeada")); err != nil {
		t.Fatal("arquivo compose deveria existir no novo diretório")
	}

	// token migrou para o novo nome
	if got := srv.Store.ListTokens("app-renomeada"); len(got) != 1 {
		t.Fatal("token deveria migrar para o novo nome")
	}
}

func TestRenameStackInvalido(t *testing.T) {
	srv, ts := newTestServer(t)
	defer ts.Close()
	client := loginAs(t, srv, ts, "admin", "admin")

	if _, err := srv.Store.UpsertStack(store.Stack{Name: "app", Content: composeValido}); err != nil {
		t.Fatalf("UpsertStack: %v", err)
	}
	if _, err := srv.Store.UpsertStack(store.Stack{Name: "outra", Content: composeValido}); err != nil {
		t.Fatalf("UpsertStack: %v", err)
	}

	casos := []struct {
		body   string
		status int
	}{
		{`{"new_name":"Nome Inválido!"}`, http.StatusBadRequest},
		{`{"new_name":"app"}`, http.StatusBadRequest}, // mesmo nome
		{`{"new_name":"outra"}`, http.StatusConflict}, // conflito
	}
	for _, c := range casos {
		req, _ := http.NewRequest("POST", ts.URL+"/api/stacks/app/rename", strings.NewReader(c.body))
		req.Header.Set("Content-Type", "application/json")
		res, err := client.Do(req)
		if err != nil {
			t.Fatalf("POST rename %s: %v", c.body, err)
		}
		res.Body.Close()
		if res.StatusCode != c.status {
			t.Errorf("body %s: esperava %d, obteve %d", c.body, c.status, res.StatusCode)
		}
	}
}

func TestStackInativaBloqueiaUp(t *testing.T) {
	srv, ts := newTestServer(t)
	defer ts.Close()
	client := loginAs(t, srv, ts, "admin", "admin")

	if _, err := srv.Store.UpsertStack(store.Stack{Name: "app", Content: composeValido}); err != nil {
		t.Fatalf("UpsertStack: %v", err)
	}
	if err := srv.Manager.WriteCompose("app", composeValido); err != nil {
		t.Fatalf("WriteCompose: %v", err)
	}

	// desativa a stack
	req, _ := http.NewRequest("PUT", ts.URL+"/api/stacks/app/status", strings.NewReader(`{"active":false}`))
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		t.Fatalf("PUT status: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("esperava 200 ao desativar, obteve %d", res.StatusCode)
	}

	// up deve ser bloqueado com 409
	res, err = client.Post(ts.URL+"/api/stacks/app/up", "application/json", nil)
	if err != nil {
		t.Fatalf("POST up: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("up em stack inativa deveria retornar 409, obteve %d", res.StatusCode)
	}
}

func TestInativarStackEmExecucaoBloqueado(t *testing.T) {
	srv, ts := newTestServer(t)
	defer ts.Close()
	client := loginAs(t, srv, ts, "admin", "admin")

	if _, err := srv.Store.UpsertStack(store.Stack{Name: "app", Content: composeValido}); err != nil {
		t.Fatalf("UpsertStack: %v", err)
	}
	if err := srv.Manager.WriteCompose("app", composeValido); err != nil {
		t.Fatalf("WriteCompose: %v", err)
	}

	// sobe a stack de verdade
	res, err := client.Post(ts.URL+"/api/stacks/app/up", "application/json", nil)
	if err != nil {
		t.Fatalf("POST up: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusAccepted {
		t.Fatalf("up deveria ser aceito, obteve %d", res.StatusCode)
	}

	// aguarda o término da operação de up
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		run, ok := srv.Runner.Get("app")
		if ok && !run.Status().Running {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}

	// tenta inativar com a stack rodando: deve ser bloqueado
	req, _ := http.NewRequest("PUT", ts.URL+"/api/stacks/app/status", strings.NewReader(`{"active":false}`))
	req.Header.Set("Content-Type", "application/json")
	res, err = client.Do(req)
	if err != nil {
		t.Fatalf("PUT status: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("inativar stack em execução deveria retornar 409, obteve %d", res.StatusCode)
	}

	// limpeza: para a stack
	res, err = client.Post(ts.URL+"/api/stacks/app/down", "application/json", nil)
	if err != nil {
		t.Fatalf("POST down: %v", err)
	}
	res.Body.Close()
	deadline = time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		run, ok := srv.Runner.Get("app")
		if ok && !run.Status().Running {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func TestUpdateStackInativaApenasPull(t *testing.T) {
	srv, ts := newTestServer(t)
	defer ts.Close()

	if _, err := srv.Store.UpsertStack(store.Stack{Name: "app", Content: composeValido}); err != nil {
		t.Fatalf("UpsertStack: %v", err)
	}
	if err := srv.Manager.WriteCompose("app", composeValido); err != nil {
		t.Fatalf("WriteCompose: %v", err)
	}
	raw, _, err := auth.CreateToken(srv.Store, "app")
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}
	if _, err := srv.Store.SetStackActive("app", false); err != nil {
		t.Fatalf("SetStackActive: %v", err)
	}

	// deploy via token em stack inativa: deve executar apenas pull,
	// transmitindo o output do terminal como texto puro.
	req, _ := http.NewRequest("POST", ts.URL+"/api/deploy", nil)
	req.Header.Set("x-api-key", raw)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST update: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("esperava 200, obteve %d", res.StatusCode)
	}
	if ct := res.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("Content-Type deveria ser texto puro, obteve %q", ct)
	}

	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("ler stream: %v", err)
	}
	output := strings.TrimSpace(string(body))
	if output == "" {
		t.Fatal("stream deveria conter output do terminal")
	}
	if strings.HasPrefix(output, "{") {
		t.Fatalf("stream deveria conter texto puro, obteve JSON: %s", output)
	}
	if !strings.Contains(strings.ToLower(output), "pull") {
		t.Fatalf("deploy de stack inativa deveria exibir o output do pull: %s", output)
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestCronJobTimeoutObrigatorio(t *testing.T) {
	srv, ts := newTestServer(t)
	defer ts.Close()
	client := loginAs(t, srv, ts, "admin", "admin")

	// sem timeout: deve ser rejeitado
	res, err := client.Post(ts.URL+"/api/cron", "application/json",
		strings.NewReader(`{"name":"j","schedule":"@daily","command":"echo","enabled":true}`))
	if err != nil {
		t.Fatalf("POST cron: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("job sem timeout deveria ser rejeitado, obteve %d", res.StatusCode)
	}

	// timeout zero ou negativo: deve ser rejeitado
	for _, body := range []string{
		`{"name":"j","schedule":"@daily","command":"echo","enabled":true,"timeout_seconds":0}`,
		`{"name":"j","schedule":"@daily","command":"echo","enabled":true,"timeout_seconds":-5}`,
	} {
		res, err := client.Post(ts.URL+"/api/cron", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatalf("POST cron: %v", err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusBadRequest {
			t.Fatalf("timeout inválido (%s) deveria ser rejeitado, obteve %d", body, res.StatusCode)
		}
	}

	// timeout válido: cria e devolve o valor persistido
	res, err = client.Post(ts.URL+"/api/cron", "application/json",
		strings.NewReader(`{"name":"j","schedule":"@daily","command":"echo","enabled":true,"timeout_seconds":90}`))
	if err != nil {
		t.Fatalf("POST cron: %v", err)
	}
	var created jobResponse
	_ = json.NewDecoder(res.Body).Decode(&created)
	res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("esperava 201, obteve %d", res.StatusCode)
	}
	if created.TimeoutSeconds != 90 {
		t.Fatalf("timeout deveria ser 90, obteve %d", created.TimeoutSeconds)
	}

	// atualizar para outro timeout
	req, _ := http.NewRequest("PUT", ts.URL+"/api/cron/"+created.ID, strings.NewReader(
		`{"name":"j","schedule":"@daily","command":"echo","enabled":true,"timeout_seconds":120}`))
	req.Header.Set("Content-Type", "application/json")
	res, err = client.Do(req)
	if err != nil {
		t.Fatalf("PUT cron: %v", err)
	}
	var updated jobResponse
	_ = json.NewDecoder(res.Body).Decode(&updated)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || updated.TimeoutSeconds != 120 {
		t.Fatalf("atualização incorreta: %d %+v", res.StatusCode, updated)
	}
}

func TestListAllTokens(t *testing.T) {
	srv, ts := newTestServer(t)
	defer ts.Close()
	client := loginAs(t, srv, ts, "admin", "admin")

	if _, err := srv.Store.UpsertStack(store.Stack{Name: "app", Content: composeValido}); err != nil {
		t.Fatalf("UpsertStack app: %v", err)
	}
	if _, err := srv.Store.UpsertStack(store.Stack{Name: "web", Content: composeValido}); err != nil {
		t.Fatalf("UpsertStack web: %v", err)
	}
	if _, err := srv.Store.UpsertStack(store.Stack{Name: "api", Content: composeValido}); err != nil {
		t.Fatalf("UpsertStack api: %v", err)
	}

	// cria tokens para duas stacks
	_, tk1, err := auth.CreateToken(srv.Store, "app")
	if err != nil {
		t.Fatalf("CreateToken app: %v", err)
	}
	_, tk2, err := auth.CreateToken(srv.Store, "web")
	if err != nil {
		t.Fatalf("CreateToken web: %v", err)
	}

	res, err := client.Get(ts.URL + "/api/tokens")
	if err != nil {
		t.Fatalf("GET /api/tokens: %v", err)
	}
	var tokens []tokenResponse
	if err := json.NewDecoder(res.Body).Decode(&tokens); err != nil {
		t.Fatalf("decode tokens: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("esperava 200, obteve %d", res.StatusCode)
	}
	// deve retornar os 2 tokens, um de cada stack
	if len(tokens) != 2 {
		t.Fatalf("esperava 2 tokens, obteve %d: %+v", len(tokens), tokens)
	}
	// verifica que veio o de app e o de web
	var appOk, webOk bool
	for _, tk := range tokens {
		if tk.ID == tk1.ID {
			appOk = true
		}
		if tk.ID == tk2.ID {
			webOk = true
		}
	}
	if !appOk || !webOk {
		t.Fatalf("tokens inesperados: %+v", tokens)
	}
}

func TestRegistriesCRUDComDockerFalso(t *testing.T) {
	srv, ts := newTestServer(t)
	defer ts.Close()
	client := loginAs(t, srv, ts, "admin", "admin")

	// docker falso: registra os argumentos do login sem acessar a rede
	bin := t.TempDir()
	script := bin + "/docker"
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho \"$@\" >> \"$DOCKER_CALLS\"\necho \"$DOCKER_CONFIG\" >> \"$DOCKER_CONFIGS\"\n"), 0o755); err != nil {
		t.Fatalf("criar docker falso: %v", err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	calls := t.TempDir() + "/calls"
	configs := t.TempDir() + "/configs"
	t.Setenv("DOCKER_CALLS", calls)
	t.Setenv("DOCKER_CONFIGS", configs)
	srv.DockerConfigDir = t.TempDir() + "/docker-config"

	body := `{"host":"ghcr.io","username":"user","password":"segredo"}`
	res, err := client.Post(ts.URL+"/api/registries", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("POST registry: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("cadastro deveria retornar 200, obteve %d", res.StatusCode)
	}

	res, err = client.Get(ts.URL + "/api/registries")
	if err != nil {
		t.Fatalf("GET registries: %v", err)
	}
	var list []registryResponse
	_ = json.NewDecoder(res.Body).Decode(&list)
	res.Body.Close()
	if len(list) != 1 || list[0].Host != "ghcr.io" || list[0].Username != "user" {
		t.Fatalf("registry não listado: %+v", list)
	}

	data, err := os.ReadFile(calls)
	if err != nil {
		t.Fatalf("ler chamadas do docker: %v", err)
	}
	if !strings.Contains(string(data), "login ghcr.io") {
		t.Fatalf("login não foi executado: %q", data)
	}
	if strings.Contains(string(data), "segredo") {
		t.Fatalf("a senha não deve aparecer na linha de comando: %q", data)
	}

	req, _ := http.NewRequest("DELETE", ts.URL+"/api/registries/ghcr.io", nil)
	res, err = client.Do(req)
	if err != nil {
		t.Fatalf("DELETE registry: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("remoção deveria retornar 204, obteve %d", res.StatusCode)
	}
	if got := srv.Store.ListRegistries(); len(got) != 0 {
		t.Fatalf("registry deveria ter sido removido: %+v", got)
	}
}

func TestRegistryRejeitaCredenciaisInvalidas(t *testing.T) {
	srv, ts := newTestServer(t)
	defer ts.Close()
	client := loginAs(t, srv, ts, "admin", "admin")

	casos := []struct {
		nome string
		body string
	}{
		{"host com esquema", `{"host":"https://ghcr.io","username":"u","password":"p"}`},
		{"sem usuário", `{"host":"ghcr.io","username":" ","password":"p"}`},
		{"sem senha", `{"host":"ghcr.io","username":"u","password":""}`},
	}
	for _, c := range casos {
		res, err := client.Post(ts.URL+"/api/registries", "application/json", strings.NewReader(c.body))
		if err != nil {
			t.Fatalf("%s: %v", c.nome, err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: esperava 400, obteve %d", c.nome, res.StatusCode)
		}
	}
	if got := srv.Store.ListRegistries(); len(got) != 0 {
		t.Fatalf("nada deveria ser persistido: %+v", got)
	}
}

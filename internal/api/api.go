// Package api expõe a API REST da aplicação.
package api

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/joseviniciusnunes/stackops/internal/auth"
	"github.com/joseviniciusnunes/stackops/internal/cron"
	"github.com/joseviniciusnunes/stackops/internal/docker"
	"github.com/joseviniciusnunes/stackops/internal/ipfilter"
	"github.com/joseviniciusnunes/stackops/internal/registry"
	"github.com/joseviniciusnunes/stackops/internal/selfupdate"
	"github.com/joseviniciusnunes/stackops/internal/stack"
	"github.com/joseviniciusnunes/stackops/internal/store"
	"github.com/joseviniciusnunes/stackops/internal/version"
)

// Server agrupa as dependências dos handlers.
type Server struct {
	Store      *store.Store
	Manager    *stack.Manager
	Runner     *stack.Runner
	Scheduler  *cron.Scheduler
	JWTSecret  []byte
	SetupToken string
	// DockerConfigDir é o DOCKER_CONFIG usado no login dos registries.
	DockerConfigDir string
	// DataDir é o diretório de dados da aplicação, usado como fallback para
	// medir o uso de disco do host quando o diretório do Docker não é
	// acessível dentro do container.
	DataDir string
	// HostRoot é o ponto de montagem da raiz do host dentro do container
	// (ex.: /host). Quando vazio, o uso de disco é medido no diretório de
	// dados do Docker.
	HostRoot string
}

// NewServer cria o servidor da API.
func NewServer(st *store.Store, m *stack.Manager, rn *stack.Runner, sched *cron.Scheduler, jwtSecret []byte) *Server {
	return &Server{Store: st, Manager: m, Runner: rn, Scheduler: sched, JWTSecret: jwtSecret}
}

// Routes registra os endpoints da API no mux informado.
// Rotas protegidas exigem sessão de login; a rota de update é pública
// e protegida exclusivamente pelo header x-api-key (para uso em CI/CD).
func (s *Server) Routes(mux *http.ServeMux) {
	// públicas
	mux.HandleFunc("GET /api/health-check", s.healthCheck)
	mux.HandleFunc("GET /api/auth/status", s.authStatus)
	mux.HandleFunc("POST /api/auth/login", s.login)
	mux.HandleFunc("POST /api/auth/setup/validate", s.validateSetupToken)
	mux.HandleFunc("POST /api/auth/setup", s.setupAdmin)
	mux.HandleFunc("POST /api/auth/logout", s.logout)
	mux.HandleFunc("GET /api/auth/me", s.me)

	// protegidas por sessão
	protected := http.NewServeMux()
	protected.HandleFunc("GET /api/version", s.version)
	protected.HandleFunc("GET /api/registries", s.listRegistries)
	protected.HandleFunc("POST /api/registries", s.createRegistry)
	protected.HandleFunc("DELETE /api/registries/{host}", s.deleteRegistry)
	protected.HandleFunc("GET /api/ip-rules", s.listIPRules)
	protected.HandleFunc("PUT /api/ip-rules", s.replaceIPRules)
	protected.HandleFunc("GET /api/stacks", s.listStacks)
	protected.HandleFunc("POST /api/stacks", s.createStack)
	protected.HandleFunc("GET /api/stacks/{name}", s.getStack)
	protected.HandleFunc("PUT /api/stacks/{name}", s.updateStack)
	protected.HandleFunc("POST /api/stacks/{name}/rename", s.renameStack)
	protected.HandleFunc("DELETE /api/stacks/{name}", s.deleteStack)
	protected.HandleFunc("POST /api/stacks/{name}/up", s.upStack)
	protected.HandleFunc("POST /api/stacks/{name}/down", s.downStack)
	protected.HandleFunc("POST /api/stacks/{name}/recreate", s.recreateStack)
	protected.HandleFunc("PUT /api/stacks/{name}/status", s.setStackStatus)
	protected.HandleFunc("GET /api/stacks/{name}/logs", s.stackLogs)
	protected.HandleFunc("GET /api/tokens", s.listAllTokens)
	protected.HandleFunc("GET /api/stacks/{name}/tokens", s.listTokens)
	protected.HandleFunc("POST /api/stacks/{name}/tokens", s.createToken)
	protected.HandleFunc("DELETE /api/stacks/{name}/tokens/{id}", s.deleteToken)
	protected.HandleFunc("POST /api/auth/password", s.changePassword)
	protected.HandleFunc("GET /api/containers", s.listContainers)
	protected.HandleFunc("GET /api/containers/{id}/logs", s.containerLogs)
	protected.HandleFunc("POST /api/containers/{id}/restart", s.restartContainer)
	protected.HandleFunc("GET /api/self-update", s.selfUpdateStatus)
	protected.HandleFunc("POST /api/self-update", s.selfUpdate)
	protected.HandleFunc("GET /api/self-update/logs", s.selfUpdateLogs)
	protected.HandleFunc("POST /api/self-update/swap", s.selfUpdateSwap)
	protected.HandleFunc("GET /api/volumes", s.listVolumes)
	protected.HandleFunc("GET /api/disk", s.diskUsage)
	protected.HandleFunc("GET /api/cron", s.listJobs)
	protected.HandleFunc("POST /api/cron", s.createJob)
	protected.HandleFunc("PUT /api/cron/{id}", s.updateJob)
	protected.HandleFunc("DELETE /api/cron/{id}", s.deleteJob)
	protected.HandleFunc("POST /api/cron/{id}/run", s.runJobNow)
	protected.HandleFunc("GET /api/cron/{id}/runs", s.jobRuns)
	mux.Handle("/api/", auth.RequireAuth(s.JWTSecret, s.Store, protected))

	// pública: deploy via x-api-key (sem sessão, sem outro auth).
	// O token identifica a stack, então a rota não recebe o nome.
	mux.HandleFunc("POST /api/deploy", s.deployByToken)
}

// --- helpers ---

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func decodeJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func storeErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "stack not found")
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "record already exists")
	default:
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}

// --- health check ---

func (s *Server) healthCheck(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// --- versão ---

// version expõe os metadados de build apenas para usuários autenticados
// (exibidos na tela de configuração).
func (s *Server) version(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"version": version.Version,
		"commit":  version.Commit,
	})
}

// --- autenticação ---

func (s *Server) authStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"setup_required": !s.Store.HasUsers()})
}

type setupTokenRequest struct {
	Token string `json:"token"`
}

func (s *Server) validSetupToken(token string) bool {
	if s.SetupToken == "" || s.Store.HasUsers() || len(token) != len(s.SetupToken) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(token), []byte(s.SetupToken)) == 1
}

func (s *Server) validateSetupToken(w http.ResponseWriter, r *http.Request) {
	var req setupTokenRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if !s.validSetupToken(req.Token) {
		writeError(w, http.StatusUnauthorized, "invalid token or setup already completed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type setupAdminRequest struct {
	Token    string `json:"token"`
	Password string `json:"password"`
}

func (s *Server) setupAdmin(w http.ResponseWriter, r *http.Request) {
	var req setupAdminRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if !s.validSetupToken(req.Token) {
		writeError(w, http.StatusUnauthorized, "invalid token or setup already completed")
		return
	}
	if len(req.Password) < 4 {
		writeError(w, http.StatusBadRequest, "the password must be at least 4 characters")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	user := store.User{Username: "admin", PasswordHash: hash, CreatedAt: time.Now().UTC()}
	if err := s.Store.AddUser(user); err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeError(w, http.StatusConflict, "initial setup already completed")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	token, err := auth.IssueJWT(s.JWTSecret, user.Username)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(auth.SessionTTL().Seconds()),
	})
	writeJSON(w, http.StatusCreated, map[string]string{"username": user.Username})
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	u, err := auth.Login(s.Store, strings.TrimSpace(req.Username), req.Password)
	if err != nil {
		writeError(w, http.StatusUnauthorized, err.Error())
		return
	}
	token, err := auth.IssueJWT(s.JWTSecret, u.Username)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(auth.SessionTTL().Seconds()),
	})
	writeJSON(w, http.StatusOK, map[string]string{"username": u.Username})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	// JWT é stateless: o logout apenas expira o cookie no cliente
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		MaxAge:   -1,
	})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	username, ok := auth.UsernameFromRequest(s.JWTSecret, s.Store, r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "not authenticated")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"username": username})
}

type passwordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	username, ok := auth.UsernameFromRequest(s.JWTSecret, s.Store, r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "not authenticated")
		return
	}
	var req passwordRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if len(req.NewPassword) < 4 {
		writeError(w, http.StatusBadRequest, "the new password must be at least 4 characters")
		return
	}
	if _, err := auth.Login(s.Store, username, req.CurrentPassword); err != nil {
		writeError(w, http.StatusUnauthorized, "current password is incorrect")
		return
	}
	hash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.Store.UpdateUserPassword(username, hash); err != nil {
		storeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listIPRules(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Store.ListIPRules())
}

func (s *Server) replaceIPRules(w http.ResponseWriter, r *http.Request) {
	var rules []ipfilter.Rule
	if err := decodeJSON(r, &rules); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if len(rules) > 500 {
		writeError(w, http.StatusBadRequest, "the limit is 500 rules")
		return
	}
	for i, rule := range rules {
		if err := ipfilter.Validate(rule); err != nil {
			writeError(w, http.StatusBadRequest, "rule "+strconv.Itoa(i+1)+": "+err.Error())
			return
		}
	}
	if err := s.Store.ReplaceIPRules(rules); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.Store.ListIPRules())
}

// --- stacks ---

type stackRequest struct {
	Name       string `json:"name"`
	Content    string `json:"content"`
	EnvContent string `json:"env_content"`
	Category   string `json:"category"`
	Icon       string `json:"icon"`
}

type stackResponse struct {
	Name       string `json:"name"`
	Content    string `json:"content"`
	EnvContent string `json:"env_content"`
	Category   string `json:"category"`
	Icon       string `json:"icon"`
	Path       string `json:"path"`
	Active     bool   `json:"active"`
	Running    bool   `json:"running"`
	CreatedAt  string `json:"created_at"`
	UpdatedAt  string `json:"updated_at"`
}

func toStackResponse(st store.Stack, path string, running bool) stackResponse {
	return stackResponse{
		Name:       st.Name,
		Content:    st.Content,
		EnvContent: st.EnvContent,
		Category:   st.Category,
		Icon:       st.Icon,
		Path:       path,
		Active:     st.Active,
		Running:    running,
		CreatedAt:  st.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
		UpdatedAt:  st.UpdatedAt.Format("2006-01-02T15:04:05Z07:00"),
	}
}

func (s *Server) listStacks(w http.ResponseWriter, r *http.Request) {
	stacks := s.Store.ListStacks()
	running, err := docker.RunningProjects()
	if err != nil {
		// sem acesso ao daemon, a listagem continua sem o estado de execução
		running = map[string]bool{}
	}
	out := make([]stackResponse, 0, len(stacks))
	for _, st := range stacks {
		out = append(out, toStackResponse(st, s.Manager.StackPath(st.Name), running[st.Name]))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getStack(w http.ResponseWriter, r *http.Request) {
	st, err := s.Store.GetStack(r.PathValue("name"))
	if err != nil {
		storeErr(w, err)
		return
	}
	running, err := s.Manager.IsRunning(st.Name)
	if err != nil {
		running = false
	}
	writeJSON(w, http.StatusOK, toStackResponse(st, s.Manager.StackPath(st.Name), running))
}

// upsert grava o compose em disco, valida e persiste no banco.
func (s *Server) upsert(w http.ResponseWriter, r *http.Request, name string) {
	var req stackRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if name == "" {
		name = strings.TrimSpace(req.Name)
	}
	if err := stack.ValidateName(name); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(req.Content) == "" {
		writeError(w, http.StatusBadRequest, "compose content is required")
		return
	}
	if err := s.Manager.WriteCompose(name, req.Content); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.Manager.WriteEnv(name, req.EnvContent); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.Manager.ValidateCompose(r.Context(), name); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	st, err := s.Store.UpsertStack(store.Stack{Name: name, Content: req.Content, EnvContent: req.EnvContent, Category: strings.TrimSpace(req.Category), Icon: strings.TrimSpace(req.Icon)})
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toStackResponse(st, s.Manager.StackPath(st.Name), false))
}

func (s *Server) createStack(w http.ResponseWriter, r *http.Request) {
	s.upsert(w, r, "")
}

func (s *Server) updateStack(w http.ResponseWriter, r *http.Request) {
	s.upsert(w, r, r.PathValue("name"))
}

type renameRequest struct {
	NewName string `json:"new_name"`
}

func (s *Server) renameStack(w http.ResponseWriter, r *http.Request) {
	oldName := r.PathValue("name")
	var req renameRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	newName := strings.TrimSpace(req.NewName)
	if err := stack.ValidateName(newName); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if newName == oldName {
		writeError(w, http.StatusBadRequest, "the new name is the same as the current one")
		return
	}
	if _, err := s.Store.GetStack(oldName); err != nil {
		storeErr(w, err)
		return
	}
	if run, ok := s.Runner.Get(oldName); ok && run.Status().Running {
		writeError(w, http.StatusConflict, "there is an operation in progress for this stack")
		return
	}
	// a stack deve estar parada: renomear muda o nome do projeto compose,
	// e um `up` posterior criaria containers novos sem remover os antigos
	running, err := s.Manager.IsRunning(oldName)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if running {
		writeError(w, http.StatusConflict, "the stack is running: bring it down before renaming")
		return
	}
	if err := s.Manager.RenameComposeDir(oldName, newName); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	st, err := s.Store.RenameStack(oldName, newName)
	if err != nil {
		// rollback do diretório para manter disco e banco consistentes
		_ = s.Manager.RenameComposeDir(newName, oldName)
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toStackResponse(st, s.Manager.StackPath(st.Name), false))
}

func (s *Server) deleteStack(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if _, err := s.Store.GetStack(name); err != nil {
		storeErr(w, err)
		return
	}
	if run, ok := s.Runner.Get(name); ok && run.Status().Running {
		writeError(w, http.StatusConflict, "there is an operation in progress for this stack")
		return
	}
	// se a stack estiver em execução, para todos os containers antes de excluir
	running, err := s.Manager.IsRunning(name)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if running {
		if err := s.Manager.DownSync(name); err != nil {
			writeError(w, http.StatusInternalServerError, "failed to stop the stack: "+err.Error())
			return
		}
	}
	if err := s.Store.DeleteStack(name); err != nil {
		storeErr(w, err)
		return
	}
	// só remove o diretório após parar a stack e excluir do banco
	_ = s.Manager.RemoveCompose(name)
	w.WriteHeader(http.StatusNoContent)
}

// --- operações ---

type opResponse struct {
	Op      string `json:"op"`
	Running bool   `json:"running"`
}

func (s *Server) startOp(w http.ResponseWriter, r *http.Request, op stack.Operation) {
	name := r.PathValue("name")
	if _, err := s.Store.GetStack(name); err != nil {
		storeErr(w, err)
		return
	}
	run, err := s.Manager.Start(s.Runner, name, op)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	st := run.Status()
	writeJSON(w, http.StatusAccepted, opResponse{Op: string(st.Op), Running: st.Running})
}

func (s *Server) upStack(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	st, err := s.Store.GetStack(name)
	if err != nil {
		storeErr(w, err)
		return
	}
	if !st.Active {
		writeError(w, http.StatusConflict, "the stack is inactive: activate it before starting the containers")
		return
	}
	s.startOp(w, r, stack.OpUp)
}

func (s *Server) downStack(w http.ResponseWriter, r *http.Request) {
	s.startOp(w, r, stack.OpDown)
}

func (s *Server) recreateStack(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	st, err := s.Store.GetStack(name)
	if err != nil {
		storeErr(w, err)
		return
	}
	if !st.Active {
		writeError(w, http.StatusConflict, "the stack is inactive: activate it before recreating the containers")
		return
	}
	s.startOp(w, r, stack.OpRecreate)
}

type statusRequest struct {
	Active bool `json:"active"`
}

func (s *Server) setStackStatus(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var req statusRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if _, err := s.Store.GetStack(name); err != nil {
		storeErr(w, err)
		return
	}
	// só é possível inativar uma stack parada: inativar com containers
	// rodando deixaria a stack em execução sem possibilidade de gerenciá-la
	if !req.Active {
		if run, ok := s.Runner.Get(name); ok && run.Status().Running {
			writeError(w, http.StatusConflict, "there is an operation in progress for this stack")
			return
		}
		running, err := s.Manager.IsRunning(name)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if running {
			writeError(w, http.StatusConflict, "the stack is running: bring it down before deactivating")
			return
		}
	}
	st, err := s.Store.SetStackActive(name, req.Active)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toStackResponse(st, s.Manager.StackPath(st.Name), false))
}

type logsResponse struct {
	Status stack.RunStatus  `json:"status"`
	Logs   []stack.LogEntry `json:"logs"`
	Next   int              `json:"next"`
}

func (s *Server) stackLogs(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	run, ok := s.Runner.Get(name)
	if !ok {
		writeJSON(w, http.StatusOK, logsResponse{Status: stack.RunStatus{ExitCode: -1}, Logs: []stack.LogEntry{}, Next: 0})
		return
	}
	offset := 0
	if v := r.URL.Query().Get("offset"); v != "" {
		_, _ = fmtSscan(v, &offset)
	}
	logs, next := run.Logs(offset)
	writeJSON(w, http.StatusOK, logsResponse{Status: run.Status(), Logs: logs, Next: next})
}

// fmtSscan é um wrapper para permitir mock em testes.
var fmtSscan = func(s string, v *int) (int, error) {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int(c-'0')
	}
	*v = n
	return 1, nil
}

// --- tokens ---

type tokenResponse struct {
	ID         string `json:"id"`
	Stack      string `json:"stack"`
	CreatedAt  string `json:"created_at"`
	LastUsedAt string `json:"last_used_at,omitempty"`
}

func toTokenResponse(tk store.Token) tokenResponse {
	resp := tokenResponse{ID: tk.ID, Stack: tk.Stack, CreatedAt: tk.CreatedAt.Format("2006-01-02T15:04:05Z07:00")}
	if tk.LastUsedAt != nil {
		resp.LastUsedAt = tk.LastUsedAt.Format("2006-01-02T15:04:05Z07:00")
	}
	return resp
}

func (s *Server) listTokens(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if _, err := s.Store.GetStack(name); err != nil {
		storeErr(w, err)
		return
	}
	tokens := s.Store.ListTokens(name)
	out := make([]tokenResponse, 0, len(tokens))
	for _, tk := range tokens {
		out = append(out, toTokenResponse(tk))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) listAllTokens(w http.ResponseWriter, r *http.Request) {
	tokens := s.Store.ListAllTokens()
	out := make([]tokenResponse, 0, len(tokens))
	for _, tk := range tokens {
		out = append(out, toTokenResponse(tk))
	}
	writeJSON(w, http.StatusOK, out)
}

type createTokenResponse struct {
	tokenResponse
	Token string `json:"token"` // exibido uma única vez
}

func (s *Server) createToken(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if _, err := s.Store.GetStack(name); err != nil {
		storeErr(w, err)
		return
	}
	raw, tk, err := auth.CreateToken(s.Store, name)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, createTokenResponse{tokenResponse: toTokenResponse(tk), Token: raw})
}

func (s *Server) deleteToken(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeleteToken(r.PathValue("id")); err != nil {
		storeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- containers ---

func (s *Server) listContainers(w http.ResponseWriter, r *http.Request) {
	containers, err := docker.ListContainers()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, containers)
}

// --- volumes e disco ---

func (s *Server) listVolumes(w http.ResponseWriter, r *http.Request) {
	volumes, err := docker.ListVolumes()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, volumes)
}

func (s *Server) diskUsage(w http.ResponseWriter, r *http.Request) {
	usage, err := docker.HostDiskUsage(s.HostRoot, s.DataDir)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, usage)
}

type logsTextResponse struct {
	Logs string `json:"logs"`
}

func (s *Server) containerLogs(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	tail := 200
	if v := r.URL.Query().Get("tail"); v != "" {
		_, _ = fmtSscan(v, &tail)
	}

	// modo streaming (SSE): envia logs em tempo real até o cliente desconectar
	if r.URL.Query().Get("follow") == "1" {
		s.streamContainerLogs(w, r, id, tail)
		return
	}

	logs, err := docker.Logs(id, tail)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, logsTextResponse{Logs: logs})
}

// streamContainerLogs transmite os logs do container em tempo real via SSE.
// Os headers são enviados assim que o processo `docker logs` inicia (antes da
// primeira linha), para que o navegador abra a conexão sem esperar o backlog.
func (s *Server) streamContainerLogs(w http.ResponseWriter, r *http.Request, id string, tail int) {
	if err := docker.ValidateID(id); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming not supported")
		return
	}

	ctx := r.Context()
	writeEvent := func(event string, payload []byte) error {
		if event != "" {
			if _, err := w.Write([]byte("event: " + event + "\n")); err != nil {
				return err
			}
		}
		if _, err := w.Write([]byte("data: ")); err != nil {
			return err
		}
		if _, err := w.Write(payload); err != nil {
			return err
		}
		if _, err := w.Write([]byte("\n\n")); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	}

	type logChunk struct {
		stream string
		data   string
	}
	chunks := make(chan logChunk, 64)
	started := make(chan struct{})
	followDone := make(chan error, 1)
	go func() {
		err := docker.FollowLogs(ctx, id, tail, func() { close(started) }, func(stream, chunk string) {
			select {
			case chunks <- logChunk{stream: stream, data: chunk}:
			case <-ctx.Done():
			}
		})
		close(chunks)
		followDone <- err
	}()

	// Só envia os headers SSE depois que o docker logs começou a produzir
	// saída: se o comando falhar na largada (container inexistente, daemon
	// fora), o cliente ainda recebe um erro HTTP em vez de um stream vazio
	// com status 200.
	select {
	case <-started:
	case err := <-followDone:
		if err != nil && ctx.Err() == nil {
			writeError(w, http.StatusBadRequest, err.Error())
		}
		return
	case <-ctx.Done():
		return
	}

	// Se o processo já terminou com erro (ex.: container inexistente), devolve
	// erro HTTP em vez de abrir um stream que morre imediatamente. O select
	// anterior pode ter escolhido `started` mesmo com followDone pronto, então
	// aguardamos um instante para o resultado do processo chegar.
	select {
	case err := <-followDone:
		if err != nil && ctx.Err() == nil {
			writeError(w, http.StatusBadRequest, err.Error())
		}
		return
	case <-time.After(100 * time.Millisecond):
	case <-ctx.Done():
		return
	}

	// Drena os chunks já produzidos antes de abrir o stream, para não perder
	// a saída gerada entre o início do processo e o envio dos headers.
	var buffered []logChunk
drain:
	for {
		select {
		case chunk, ok := <-chunks:
			if !ok {
				break drain
			}
			buffered = append(buffered, chunk)
		default:
			break drain
		}
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	for {
		var chunk logChunk
		var ok bool
		if len(buffered) > 0 {
			chunk, ok = buffered[0], true
			buffered = buffered[1:]
		} else {
			select {
			case chunk, ok = <-chunks:
			case <-heartbeat.C:
				if _, err := w.Write([]byte(": keepalive\n\n")); err != nil {
					return
				}
				flusher.Flush()
				continue
			case <-ctx.Done():
				return
			}
		}
		if !ok {
			if err := <-followDone; err != nil && ctx.Err() == nil {
				payload, marshalErr := json.Marshal(map[string]string{"message": err.Error()})
				if marshalErr != nil {
					payload = []byte(`{"message":"falha ao acompanhar logs"}`)
				}
				if err := writeEvent("log-error", payload); err != nil {
					return
				}
			}
			return
		}
		payload, err := json.Marshal(struct {
			Stream string `json:"stream"`
			Chunk  string `json:"chunk"`
		}{Stream: chunk.stream, Chunk: chunk.data})
		if err != nil {
			payload = []byte(`{"message":"falha ao serializar linha de log"}`)
			if writeErr := writeEvent("log-error", payload); writeErr != nil {
				return
			}
			return
		}
		if err := writeEvent("", payload); err != nil {
			return
		}
	}
}

func (s *Server) restartContainer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := docker.Restart(id); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- cron ---

type jobRequest struct {
	Name           string `json:"name"`
	Schedule       string `json:"schedule"`
	Command        string `json:"command"`
	Enabled        bool   `json:"enabled"`
	TimeoutSeconds int    `json:"timeout_seconds"`
}

type jobResponse struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Schedule       string `json:"schedule"`
	Command        string `json:"command"`
	Enabled        bool   `json:"enabled"`
	TimeoutSeconds int    `json:"timeout_seconds"`
	NextRun        string `json:"next_run,omitempty"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
}

func (s *Server) toJobResponse(j store.Job) jobResponse {
	resp := jobResponse{
		ID:             j.ID,
		Name:           j.Name,
		Schedule:       j.Schedule,
		Command:        j.Command,
		Enabled:        j.Enabled,
		TimeoutSeconds: j.TimeoutSeconds,
		CreatedAt:      j.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
		UpdatedAt:      j.UpdatedAt.Format("2006-01-02T15:04:05Z07:00"),
	}
	if next, ok := s.Scheduler.NextRun(j.ID); ok {
		resp.NextRun = next.Format("2006-01-02T15:04:05Z07:00")
	}
	return resp
}

func (s *Server) listJobs(w http.ResponseWriter, r *http.Request) {
	jobs := s.Scheduler.List()
	out := make([]jobResponse, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, s.toJobResponse(j))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) createJob(w http.ResponseWriter, r *http.Request) {
	var req jobRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if err := validateJob(req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	id, err := auth.NewID()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	j, err := s.Store.UpsertJob(store.Job{
		ID: id, Name: req.Name, Schedule: req.Schedule, Command: req.Command,
		Enabled: req.Enabled, TimeoutSeconds: req.TimeoutSeconds,
	})
	if err != nil {
		storeErr(w, err)
		return
	}
	if err := s.Scheduler.Upsert(j); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, s.toJobResponse(j))
}

func (s *Server) updateJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.Store.GetJob(id); err != nil {
		storeErr(w, err)
		return
	}
	var req jobRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if err := validateJob(req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	j, err := s.Store.UpsertJob(store.Job{
		ID: id, Name: req.Name, Schedule: req.Schedule, Command: req.Command,
		Enabled: req.Enabled, TimeoutSeconds: req.TimeoutSeconds,
	})
	if err != nil {
		storeErr(w, err)
		return
	}
	if err := s.Scheduler.Upsert(j); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.toJobResponse(j))
}

func (s *Server) deleteJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.Store.DeleteJob(id); err != nil {
		storeErr(w, err)
		return
	}
	s.Scheduler.Delete(id)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) runJobNow(w http.ResponseWriter, r *http.Request) {
	if err := s.Scheduler.RunNow(r.PathValue("id")); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) jobRuns(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.Store.GetJob(id); err != nil {
		storeErr(w, err)
		return
	}
	runs := s.Scheduler.Runs(id)
	if runs == nil {
		runs = []cron.Run{}
	}
	writeJSON(w, http.StatusOK, runs)
}

func validateJob(req jobRequest) error {
	if strings.TrimSpace(req.Name) == "" {
		return errors.New("name is required")
	}
	if strings.TrimSpace(req.Command) == "" {
		return errors.New("command is required")
	}
	if err := cron.ValidateTimeout(req.TimeoutSeconds); err != nil {
		return err
	}
	return cron.Validate(req.Schedule)
}

// --- self-update ---

// selfUpdateStatus retorna o estado da atualização.
func (s *Server) selfUpdateStatus(w http.ResponseWriter, r *http.Request) {
	run := selfupdate.GetRun()
	var pulling, done bool
	var exit int
	if run != nil {
		_, done, exit, _ = run.Logs()
		pulling = !done
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"pulling":   pulling,
		"swapping":  selfupdate.IsRunning(),
		"done":      done,
		"exit_code": exit,
		"version":   version.Version,
		"commit":    version.Commit,
	})
}

// selfUpdate inicia o pull da imagem em background.
// O frontend abre um modal e faz polling dos logs via GET /api/self-update/logs.
func (s *Server) selfUpdate(w http.ResponseWriter, r *http.Request) {
	run := selfupdate.GetRun()
	done := true
	if run != nil {
		_, done, _, _ = run.Logs()
	}
	if !done || selfupdate.IsRunning() {
		writeError(w, http.StatusConflict, "já existe uma atualização em andamento")
		return
	}

	info, err := selfupdate.Discover()
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	pullRun := selfupdate.StartPull(info)
	if pullRun == nil {
		writeError(w, http.StatusConflict, "já existe um pull em andamento")
		return
	}

	writeJSON(w, http.StatusAccepted, map[string]string{
		"status": "pull started",
		"image":  info.Image,
	})
}

// selfUpdateLogs transmite os logs do pull via SSE.
func (s *Server) selfUpdateLogs(w http.ResponseWriter, r *http.Request) {
	run := selfupdate.GetRun()
	if run == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"logs": []string{},
			"done": true,
		})
		return
	}

	// modo streaming SSE
	if r.URL.Query().Get("follow") == "1" {
		flusher, ok := w.(http.Flusher)
		if !ok {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "streaming not supported"})
			return
		}
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
		flusher.Flush()

		lastCount := 0
		for {
			logs, done, exitCode, _ := run.Logs()
			if len(logs) > lastCount {
				for i := lastCount; i < len(logs); i++ {
					payload, _ := json.Marshal(map[string]string{"line": logs[i]})
					if _, err := w.Write([]byte("data: ")); err != nil { return }
					if _, err := w.Write(payload); err != nil { return }
					if _, err := w.Write([]byte("\n\n")); err != nil { return }
				}
				flusher.Flush()
				lastCount = len(logs)
			}
			if done {
				payload, _ := json.Marshal(map[string]int{"exit": exitCode})
				if _, err := w.Write([]byte("data: ")); err != nil { return }
				if _, err := w.Write(payload); err != nil { return }
				if _, err := w.Write([]byte("\n\n")); err != nil { return }
				flusher.Flush()
				return
			}
			time.Sleep(500 * time.Millisecond)
		}
	}

	// modo polling simples
	logs, done, exit, err := run.Logs()
	writeJSON(w, http.StatusOK, map[string]any{
		"logs":      logs,
		"done":      done,
		"exit_code": exit,
		"error":     err,
	})
}

// selfUpdateSwap cria o container updater para fazer a troca.
// Deve ser chamado apenas após o pull ter sido concluído com sucesso.
func (s *Server) selfUpdateSwap(w http.ResponseWriter, r *http.Request) {
	run := selfupdate.GetRun()
	if run != nil {
		_, done, exit, _ := run.Logs()
		if !done {
			writeError(w, http.StatusConflict, "o pull ainda não foi concluído")
			return
		}
		if exit != 0 {
			writeError(w, http.StatusConflict, "o pull falhou — não é possível fazer a troca")
			return
		}
	}

	info, err := selfupdate.Discover()
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if err := selfupdate.SwapContainer(info); err != nil {
		if errors.Is(err, selfupdate.ErrUpdateInProgress) {
			writeError(w, http.StatusConflict, "já existe uma atualização em andamento")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("erro ao iniciar troca: %v", err))
		return
	}

	writeJSON(w, http.StatusAccepted, map[string]string{"status": "swap started"})
}

// --- update via x-api-key ---

// deployByToken executa o deploy e transmite cada linha do terminal como texto
// simples, para que pipelines exibam o progresso em tempo real. A stack é
// identificada pelo próprio token (x-api-key).
func (s *Server) deployByToken(w http.ResponseWriter, r *http.Request) {
	apiKey := r.Header.Get("x-api-key")
	name, ok := auth.ResolveStack(s.Store, apiKey)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid or missing token")
		return
	}
	// registra o uso do token
	_ = s.Store.TouchToken(auth.HashToken(apiKey))
	st, err := s.Store.GetStack(name)
	if err != nil {
		storeErr(w, err)
		return
	}
	// stack inativa: o deploy atualiza apenas a imagem (pull), sem subir containers
	op := stack.OpUpdate
	if !st.Active {
		op = stack.OpPullOnly
	}
	run, err := s.Manager.Start(s.Runner, name, op)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming not supported")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no") // desabilita buffer em proxies (nginx/traefik)
	w.WriteHeader(http.StatusOK)

	offset := 0
	for {
		logs, next := run.Logs(offset)
		for _, l := range logs {
			if _, err := fmt.Fprintln(w, l.Line); err != nil {
				return
			}
		}
		if len(logs) > 0 {
			flusher.Flush()
		}
		offset = next

		status := run.Status()
		if !status.Running {
			flusher.Flush()
			return
		}
		time.Sleep(300 * time.Millisecond)
	}
}

// --- registries ---

type registryRequest struct {
	Host     string `json:"host"`
	Username string `json:"username"`
	Password string `json:"password"`
}

type registryResponse struct {
	Host      string `json:"host"`
	Username  string `json:"username"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

func toRegistryResponse(r store.Registry) registryResponse {
	return registryResponse{
		Host:      r.Host,
		Username:  r.Username,
		CreatedAt: r.CreatedAt.Format(time.RFC3339),
		UpdatedAt: r.UpdatedAt.Format(time.RFC3339),
	}
}

func (s *Server) listRegistries(w http.ResponseWriter, r *http.Request) {
	regs := s.Store.ListRegistries()
	out := make([]registryResponse, 0, len(regs))
	for _, reg := range regs {
		out = append(out, toRegistryResponse(reg))
	}
	writeJSON(w, http.StatusOK, out)
}

// createRegistry valida as credenciais fazendo o login no docker e só então
// persiste o registro. O segredo fica no config do Docker (DOCKER_CONFIG),
// nunca no banco YAML.
func (s *Server) createRegistry(w http.ResponseWriter, r *http.Request) {
	var req registryRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	host := strings.TrimSpace(req.Host)
	if err := registry.ValidateHost(host); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(req.Username) == "" {
		writeError(w, http.StatusBadRequest, "provide the registry username")
		return
	}
	if req.Password == "" {
		writeError(w, http.StatusBadRequest, "provide the registry password or token")
		return
	}
	if s.DockerConfigDir == "" {
		writeError(w, http.StatusInternalServerError, "docker config not configured")
		return
	}
	if err := registry.Login(s.DockerConfigDir, host, req.Username, req.Password); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	reg, err := s.Store.UpsertRegistry(store.Registry{Host: host, Username: strings.TrimSpace(req.Username)})
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toRegistryResponse(reg))
}

func (s *Server) deleteRegistry(w http.ResponseWriter, r *http.Request) {
	host := r.PathValue("host")
	if err := s.Store.DeleteRegistry(host); err != nil {
		storeErr(w, err)
		return
	}
	// remove a credencial do config do docker, para que o pull deixe de usar
	// um login que não está mais cadastrado
	if s.DockerConfigDir != "" {
		if err := registry.Logout(s.DockerConfigDir, host); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// Package stack gerencia o ciclo de vida das stacks docker compose:
// gravação do arquivo compose, validação e execução dos comandos com streaming de logs.
package stack

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// namePattern restringe nomes de stack a um identificador seguro
// (compatível com nomes de projeto do docker compose e nomes de arquivo).
var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

// ValidateName valida o nome da stack.
func ValidateName(name string) error {
	if !namePattern.MatchString(name) {
		return fmt.Errorf("invalid name: use lowercase letters, numbers, '-' and '_' (e.g.: my-app)")
	}
	return nil
}

// Manager executa operações de stack em um diretório de trabalho.
type Manager struct {
	stacksDir       string
	dockerConfigDir string
}

// NewManager cria o gerenciador garantindo que o diretório de stacks exista.
// O caminho é convertido para absoluto: os comandos docker compose usam
// `cmd.Dir = stacksDir`, e um caminho relativo faria o `-f` (também relativo)
// ser resolvido dentro do próprio diretório, dobrando o caminho.
func NewManager(stacksDir string) (*Manager, error) {
	abs, err := filepath.Abs(stacksDir)
	if err != nil {
		return nil, fmt.Errorf("resolving stacks directory: %w", err)
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return nil, fmt.Errorf("creating stacks directory: %w", err)
	}
	return &Manager{stacksDir: abs}, nil
}

// SetDockerConfig define o diretório de config do Docker CLI (DOCKER_CONFIG)
// usado nos comandos, para que o login em registries persista entre execuções.
func (m *Manager) SetDockerConfig(dir string) {
	m.dockerConfigDir = dir
}

// ComposePath retorna o caminho do arquivo compose de uma stack.
func (m *Manager) ComposePath(name string) string {
	return filepath.Join(m.StackPath(name), "docker-compose.yml")
}

// StackPath retorna o diretório da stack.
func (m *Manager) StackPath(name string) string {
	return filepath.Join(m.stacksDir, name)
}

// WriteCompose grava o conteúdo do compose da stack em disco.
func (m *Manager) WriteCompose(name, content string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	dir := m.StackPath(name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("creating stack directory: %w", err)
	}
	if err := os.WriteFile(m.ComposePath(name), []byte(content), 0o644); err != nil {
		return fmt.Errorf("gravar compose: %w", err)
	}
	return nil
}

// EnvPath retorna o caminho do arquivo stack.env de uma stack.
func (m *Manager) EnvPath(name string) string {
	return filepath.Join(m.StackPath(name), "stack.env")
}

// WriteEnv grava o arquivo stack.env na raiz da stack.
// O arquivo é sempre criado (mesmo vazio) para que o compose que o
// referencia via `env_file: - stack.env` valide sem erro.
func (m *Manager) WriteEnv(name, content string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	dir := m.StackPath(name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("creating stack directory: %w", err)
	}
	if err := os.WriteFile(m.EnvPath(name), []byte(content), 0o600); err != nil {
		return fmt.Errorf("gravar stack.env: %w", err)
	}
	return nil
}

// RenameComposeDir renomeia o diretório da stack em disco.
func (m *Manager) RenameComposeDir(oldName, newName string) error {
	if err := ValidateName(oldName); err != nil {
		return err
	}
	if err := ValidateName(newName); err != nil {
		return err
	}
	oldDir := filepath.Join(m.stacksDir, oldName)
	newDir := filepath.Join(m.stacksDir, newName)
	if _, err := os.Stat(newDir); err == nil {
		return fmt.Errorf("a stack named %q already exists", newName)
	}
	if err := os.Rename(oldDir, newDir); err != nil {
		return fmt.Errorf("renaming stack directory: %w", err)
	}
	return nil
}

// RemoveCompose remove o diretório da stack do disco.
func (m *Manager) RemoveCompose(name string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	return os.RemoveAll(filepath.Join(m.stacksDir, name))
}

// IsRunning verifica se há containers do projeto da stack em execução.
func (m *Manager) IsRunning(name string) (bool, error) {
	if err := ValidateName(name); err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	args := []string{"compose", "-p", name, "ps", "--status", "running", "-q"}
	out, err := exec.CommandContext(ctx, "docker", args...).Output()
	if err != nil {
		return false, fmt.Errorf("verificar containers da stack: %w", err)
	}
	return strings.TrimSpace(string(out)) != "", nil
}

// DownSync executa `docker compose down` de forma síncrona, aguardando a
// parada de todos os containers da stack. Usado antes da exclusão.
func (m *Manager) DownSync(name string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	if _, err := os.Stat(m.ComposePath(name)); err != nil {
		// sem arquivo compose não há o que derrubar
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	args := []string{"compose", "-p", name, "-f", m.ComposePath(name), "down", "--remove-orphans"}
	out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("docker compose down: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// ValidateCompose executa `docker compose config -q` para validar o arquivo.
func (m *Manager) ValidateCompose(ctx context.Context, name string) error {
	args := []string{"compose", "-p", name, "-f", m.ComposePath(name), "config", "-q"}
	cmd := exec.CommandContext(ctx, "docker", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("invalid compose: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// Operation identifica o tipo de operação executada sobre uma stack.
type Operation string

const (
	OpUp     Operation = "up"
	OpDown   Operation = "down"
	OpUpdate Operation = "update"
	// OpPullOnly atualiza apenas as imagens (pull), sem subir containers.
	// Usado em deploys de stacks inativas.
	OpPullOnly Operation = "pull"
	// OpRecreate força a recriação dos containers (down + up).
	OpRecreate Operation = "recreate"
)

// LogEntry é uma linha de log de uma operação.
type LogEntry struct {
	Time   time.Time `json:"time"`
	Stream string    `json:"stream"` // stdout, stderr ou system
	Line   string    `json:"line"`
}

// RunStatus representa o estado de uma operação em execução ou finalizada.
type RunStatus struct {
	Op        Operation  `json:"op"`
	Running   bool       `json:"running"`
	ExitCode  int        `json:"exit_code"`
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	Err       string     `json:"err,omitempty"`
}

// maxLogLines limita o buffer de log em memória por operação.
const maxLogLines = 5000

// Run acompanha a execução de uma operação e seu buffer de logs.
type Run struct {
	mu     sync.RWMutex
	status RunStatus
	logs   []LogEntry
}

// Status retorna uma cópia do estado atual.
func (r *Run) Status() RunStatus {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.status
}

// Logs retorna as linhas de log a partir do índice informado (para polling incremental).
func (r *Run) Logs(offset int) ([]LogEntry, int) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if offset < 0 || offset > len(r.logs) {
		offset = 0
	}
	out := make([]LogEntry, len(r.logs)-offset)
	copy(out, r.logs[offset:])
	return out, len(r.logs)
}

func (r *Run) append(stream, line string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.logs) >= maxLogLines {
		// descarta a metade mais antiga para manter o buffer limitado
		r.logs = append([]LogEntry(nil), r.logs[len(r.logs)/2:]...)
	}
	r.logs = append(r.logs, LogEntry{Time: time.Now(), Stream: stream, Line: line})
}

func (r *Run) finish(code int, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	r.status.Running = false
	r.status.ExitCode = code
	r.status.EndedAt = &now
	if err != nil {
		r.status.Err = err.Error()
	}
}

// Runner gerencia as operações em andamento por stack.
type Runner struct {
	mu   sync.Mutex
	runs map[string]*Run
}

// NewRunner cria um Runner.
func NewRunner() *Runner {
	return &Runner{runs: make(map[string]*Run)}
}

// Get retorna a execução associada à chave (stack), se houver.
func (rn *Runner) Get(key string) (*Run, bool) {
	rn.mu.Lock()
	defer rn.mu.Unlock()
	r, ok := rn.runs[key]
	return r, ok
}

// Start inicia uma operação assíncrona sobre a stack.
// Retorna erro se já houver operação em andamento para a mesma stack.
func (m *Manager) Start(rn *Runner, name string, op Operation) (*Run, error) {
	if err := ValidateName(name); err != nil {
		return nil, err
	}
	rn.mu.Lock()
	if existing, ok := rn.runs[name]; ok && existing.Status().Running {
		rn.mu.Unlock()
		return nil, errors.New("an operation is already in progress for this stack")
	}
	run := &Run{status: RunStatus{Op: op, Running: true, ExitCode: -1, StartedAt: time.Now()}}
	rn.runs[name] = run
	rn.mu.Unlock()

	go m.execute(name, op, run)
	return run, nil
}

// StartSync executa a operação e bloqueia até o término.
// Usado pela rota de deploy, que deve aguardar a conclusão.
func (m *Manager) StartSync(rn *Runner, name string, op Operation) (*Run, error) {
	if err := ValidateName(name); err != nil {
		return nil, err
	}
	rn.mu.Lock()
	if existing, ok := rn.runs[name]; ok && existing.Status().Running {
		rn.mu.Unlock()
		return nil, errors.New("an operation is already in progress for this stack")
	}
	run := &Run{status: RunStatus{Op: op, Running: true, ExitCode: -1, StartedAt: time.Now()}}
	rn.runs[name] = run
	rn.mu.Unlock()

	m.execute(name, op, run)
	return run, nil
}

// composeArgs monta os argumentos do docker compose para cada operação.
func (m *Manager) composeArgs(name string, op Operation) [][]string {
	base := []string{"compose", "-p", name, "-f", m.ComposePath(name)}
	switch op {
	case OpUp:
		return [][]string{append(base, "up", "-d", "--remove-orphans")}
	case OpDown:
		return [][]string{append(base, "down", "--remove-orphans")}
	case OpUpdate:
		return [][]string{
			append(base, "pull"),
			append(base, "up", "-d", "--remove-orphans"),
		}
	case OpPullOnly:
		return [][]string{append(base, "pull")}
	case OpRecreate:
		return [][]string{
			append(base, "down", "--remove-orphans"),
			append(base, "up", "-d", "--force-recreate", "--remove-orphans"),
		}
	default:
		return nil
	}
}

// dockerEnv devolve o ambiente dos comandos com DOCKER_CONFIG apontando para o
// config persistido, para que o login feito aqui valha para os pull seguintes
// e sobreviva a reinícios do container.
func (m *Manager) dockerEnv() []string {
	env := os.Environ()
	if m.dockerConfigDir == "" {
		return env
	}
	cfg := "DOCKER_CONFIG=" + m.dockerConfigDir
	for i, v := range env {
		if strings.HasPrefix(v, "DOCKER_CONFIG=") {
			env[i] = cfg
			return env
		}
	}
	return append(env, cfg)
}

func (m *Manager) execute(name string, op Operation, run *Run) {
	run.append("system", fmt.Sprintf("$ stackops %s %s", op, name))
	for _, args := range m.composeArgs(name, op) {
		run.append("system", "$ docker "+strings.Join(args, " "))
		code, err := m.runCommand(run, args)
		if err != nil || code != 0 {
			if err == nil {
				err = fmt.Errorf("command finished with exit code %d", code)
			}
			run.append("system", "erro: "+err.Error())
			run.finish(code, err)
			return
		}
	}
	run.append("system", "operação concluída com sucesso")
	run.finish(0, nil)
}

func (m *Manager) runCommand(run *Run, args []string) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Dir = m.stacksDir
	cmd.Env = m.dockerEnv()

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return -1, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return -1, err
	}
	if err := cmd.Start(); err != nil {
		return -1, err
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); streamLines(stdout, func(l string) { run.append("stdout", l) }) }()
	go func() { defer wg.Done(); streamLines(stderr, func(l string) { run.append("stderr", l) }) }()
	wg.Wait()

	err = cmd.Wait()
	if err == nil {
		return 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), nil
	}
	return -1, err
}

func streamLines(r io.Reader, fn func(string)) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		fn(scanner.Text())
	}
}

// ComposeTemplate retorna um modelo inicial de compose para novas stacks.
func ComposeTemplate(name string) string {
	var buf bytes.Buffer
	buf.WriteString("services:\n")
	buf.WriteString("  app:\n")
	buf.WriteString("    image: nginx:alpine\n")
	buf.WriteString("    restart: unless-stopped\n")
	buf.WriteString("    env_file:\n")
	buf.WriteString("      - stack.env\n")
	buf.WriteString("    networks:\n")
	buf.WriteString("      - proxy\n")
	buf.WriteString("    labels:\n")
	buf.WriteString("      - traefik.enable=true\n")
	buf.WriteString(fmt.Sprintf("      - traefik.http.routers.%s.rule=Host(`%s.exemplo.com.br`)\n", name, name))
	buf.WriteString(fmt.Sprintf("      - traefik.http.routers.%s.entrypoints=websecure\n", name))
	buf.WriteString(fmt.Sprintf("      - traefik.http.routers.%s.tls=true\n", name))
	buf.WriteString(fmt.Sprintf("      - traefik.http.routers.%s.tls.certresolver=letsencrypt\n", name))
	buf.WriteString(fmt.Sprintf("      - traefik.http.services.%s.loadbalancer.server.port=80\n", name))
	buf.WriteString("    logging:\n")
	buf.WriteString("      driver: json-file\n")
	buf.WriteString("      options:\n")
	buf.WriteString("        max-size: 10m\n")
	buf.WriteString("        max-file: \"3\"\n")
	buf.WriteString("\nnetworks:\n")
	buf.WriteString("  proxy:\n")
	buf.WriteString("    external: true\n")
	buf.WriteString("    name: traefik-proxy\n")
	return buf.String()
}

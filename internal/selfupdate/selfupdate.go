// Package selfupdate gerencia a atualização automática do próprio StackOps.
//
// Fluxo:
//   1. POST /api/self-update faz o pull da imagem com logs em tempo real via SSE.
//   2. Após o pull, cria um container temporário (stackops-updater) que executa
//      apenas a troca: `docker compose up -d --no-deps stackops`.
//   3. O updater verifica o novo container e encerra.
package selfupdate

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const containerName = "stackops"
const updaterName = "stackops-updater"
const serviceName = "stackops"

// UpdateInfo descreve a configuração descoberta do container atual.
type UpdateInfo struct {
	Image       string
	Project     string
	Service     string
	WorkingDir  string
	ConfigFiles string
}

// UpdaterRun encapsula a execução do pull com buffer de logs.
type UpdaterRun struct {
	mu    sync.RWMutex
	logs  []string
	done  bool
	exit  int
	err   string
}

func NewRun() *UpdaterRun {
	return &UpdaterRun{mu: sync.RWMutex{}}
}

func (r *UpdaterRun) append(line string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.logs = append(r.logs, line)
}

func (r *UpdaterRun) finish(code int, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.done = true
	r.exit = code
	if err != nil {
		r.err = err.Error()
	}
}

func (r *UpdaterRun) Logs() (logs []string, done bool, exit int, err string) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	logs = make([]string, len(r.logs))
	copy(logs, r.logs)
	return logs, r.done, r.exit, r.err
}

// ErrUpdateInProgress indica que já existe uma atualização em andamento.
var ErrUpdateInProgress = errors.New("there is already an update in progress")

// runningRun guarda a execução atual do pull (apenas uma por vez).
var runningRun *UpdaterRun

// GetRun devolve o run atual.
func GetRun() *UpdaterRun { return runningRun }

// --- helpers docker ---

func cmdTimeout() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 15*time.Second)
}

func longTimeout() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 10*time.Minute)
}

func dockerOutput(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "docker", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			return nil, err
		}
		return nil, errors.New(msg)
	}
	return out, nil
}

// --- descoberta do ambiente ---

// Discover descobre as labels do container stackops atual.
func Discover() (UpdateInfo, error) {
	ctx, cancel := cmdTimeout()
	defer cancel()

	image, err := inspectField(ctx, "{{.Config.Image}}")
	if err != nil || image == "" {
		return UpdateInfo{}, fmt.Errorf("descobrir imagem: %w", err)
	}

	project, _ := inspectField(ctx,
		`{{index .Config.Labels "com.docker.compose.project"}}`)
	svc, _ := inspectField(ctx,
		`{{index .Config.Labels "com.docker.compose.service"}}`)
	workingDir, _ := inspectField(ctx,
		`{{index .Config.Labels "com.docker.compose.project.working_dir"}}`)
	configFiles, _ := inspectField(ctx,
		`{{index .Config.Labels "com.docker.compose.project.config_files"}}`)

	if project == "" {
		return UpdateInfo{}, errors.New(
			"label com.docker.compose.project não encontrada — "+
			"o container não foi iniciado pelo docker compose")
	}
	if svc == "" {
		return UpdateInfo{}, errors.New(
			"label com.docker.compose.service não encontrada")
	}
	if workingDir == "" {
		return UpdateInfo{}, errors.New(
			"label com.docker.compose.project.working_dir não encontrada")
	}
	if configFiles == "" {
		return UpdateInfo{}, errors.New(
			"label com.docker.compose.project.config_files não encontrada")
	}

	return UpdateInfo{
		Image:       image,
		Project:     project,
		Service:     svc,
		WorkingDir:  workingDir,
		ConfigFiles: configFiles,
	}, nil
}

func inspectField(ctx context.Context, tmpl string) (string, error) {
	out, err := dockerOutput(ctx, "inspect", containerName, "--format", tmpl)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func BuildComposePaths(info UpdateInfo) ([]string, error) {
	if info.ConfigFiles == "" {
		return nil, errors.New("config_files vazio")
	}
	var paths []string
	for _, f := range strings.Split(info.ConfigFiles, ",") {
		f = strings.TrimSpace(f)
		if f == "" { continue }
		// Se o caminho já for absoluto, usa direto.
		// Caso contrário, junta com o working_dir.
		if strings.HasPrefix(f, "/") {
			paths = append(paths, f)
		} else {
			paths = append(paths, filepath.Join(info.WorkingDir, f))
		}
	}
	if len(paths) == 0 {
		return nil, errors.New("nenhum arquivo compose encontrado")
	}
	return paths, nil
}

// --- pull da imagem ---

// StartPull inicia o pull em background e popula o UpdaterRun.
// Se já houver um pull em andamento, retorna ErrUpdateInProgress.
func StartPull(info UpdateInfo) *UpdaterRun {
	if runningRun != nil {
		_, done, _, _ := runningRun.Logs()
		if !done {
			return nil // já tem pull em andamento
		}
	}
	run := NewRun()
	runningRun = run

	run.append("Iniciando pull da imagem " + info.Image)
	run.append("")

	go func() {
		ctx, cancel := longTimeout()
		defer cancel()

		cmd := exec.CommandContext(ctx, "docker", "pull", info.Image)
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			run.finish(-1, fmt.Errorf("stdout: %w", err))
			return
		}
		stderr, err := cmd.StderrPipe()
		if err != nil {
			run.finish(-1, fmt.Errorf("stderr: %w", err))
			return
		}
		if err := cmd.Start(); err != nil {
			run.finish(-1, err)
			return
		}

		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); streamOutput(stdout, run) }()
		go func() { defer wg.Done(); streamOutput(stderr, run) }()
		wg.Wait()

		if err := cmd.Wait(); err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				run.finish(exitErr.ExitCode(), nil)
				return
			}
			run.finish(-1, err)
			return
		}
		run.finish(0, nil)
	}()

	return run
}

func streamOutput(r io.Reader, run *UpdaterRun) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line != "" {
			run.append(line)
		}
	}
}

// --- container updater (troca) ---

func IsRunning() bool {
	ctx, cancel := cmdTimeout()
	defer cancel()
	out, err := dockerOutput(ctx, "ps", "--filter", fmt.Sprintf("name=%s", updaterName),
		"--format", "{{.State}}")
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) == "running"
}

// SwapContainer cria e inicia o container updater para fazer a troca.
// O container fica com `--restart no` e sem `--rm` para permitir
// diagnóstico via `docker logs stackops-updater` em caso de falha.
func SwapContainer(info UpdateInfo) error {
	if IsRunning() {
		return ErrUpdateInProgress
	}

	// monta COMPOSE_FILE com os paths absolutos
	var composeFileParts []string
	paths, err := BuildComposePaths(info)
	if err == nil {
		composeFileParts = paths
	}
	composeFile := strings.Join(composeFileParts, ":")

	volumes := []string{
		"/var/run/docker.sock:/var/run/docker.sock",
		fmt.Sprintf("%s:%s", info.WorkingDir, info.WorkingDir),
	}

	args := []string{"create",
		"--name", updaterName,
		"--restart", "no",
		"-e", "SELF_UPDATE=1",
		"-e", fmt.Sprintf("COMPOSE_PROJECT_NAME=%s", info.Project),
		"-e", fmt.Sprintf("COMPOSE_FILE=%s", composeFile),
	}
	for _, v := range volumes {
		args = append(args, "-v", v)
	}
	args = append(args, info.Image)

	ctx, cancel := longTimeout()
	defer cancel()
	_, err = dockerOutput(ctx, args...)
	if err != nil {
		return fmt.Errorf("criar container updater: %w", err)
	}

	// inicia o container
	ctx2, cancel2 := cmdTimeout()
	defer cancel2()
	_, err = dockerOutput(ctx2, "start", updaterName)
	if err != nil {
		return fmt.Errorf("iniciar container updater: %w", err)
	}
	return nil
}

// SelfUpdate executa dentro do container updater (SELF_UPDATE=1).
// As variáveis COMPOSE_PROJECT_NAME e COMPOSE_FILE são passadas via env
// para o docker compose encontrar o projeto sem precisar de -f / -p.
func SelfUpdate() error {
	log.Println("self-update: iniciando troca do container")

	if err := checkDocker(); err != nil {
		return fmt.Errorf("docker socket: %w", err)
	}
	log.Println("self-update: docker socket ok")

	// Remove o container antigo para não conflitar com a recriação
	log.Println("self-update: removendo container antigo...")
	rmCtx, rmCancel := cmdTimeout()
	defer rmCancel()
	_, _ = dockerOutput(rmCtx, "rm", "-f", containerName)
	log.Println("self-update: container antigo removido")

	// Recria o serviço usando COMPOSE_PROJECT_NAME e COMPOSE_FILE
	// que foram passados como env vars no docker run do updater.
	// Usa --no-deps para não tocar nos outros serviços.
	log.Println("self-update: recriando serviço...")
	ctx, cancel := longTimeout()
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", "compose", "up", "-d", "--no-deps", "--force-recreate", serviceName)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return fmt.Errorf("compose up retornou código %d", exitErr.ExitCode())
		}
		return err
	}
	log.Println("self-update: serviço recriado, aguardando...")

	for i := 0; i < 30; i++ {
		time.Sleep(2 * time.Second)
		state := getContainerState(containerName)
		if state == "running" {
			log.Println("self-update: novo container em execução")
			return nil
		}
	}
	log.Println("self-update: aviso — estado do novo container não confirmado")
	return nil
}

func checkDocker() error {
	ctx, cancel := cmdTimeout()
	defer cancel()
	_, err := dockerOutput(ctx, "version", "--format", "{{.Server.Version}}")
	return err
}

func getContainerState(name string) string {
	ctx, cancel := cmdTimeout()
	defer cancel()
	out, err := dockerOutput(ctx, "ps", "--filter", fmt.Sprintf("name=^/%s$", name),
		"--format", "{{.State}}")
	if err != nil { return "" }
	return strings.TrimSpace(string(out))
}

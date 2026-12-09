// Package selfupdate gerencia a atualização automática do próprio StackOps
// usando um container temporário (stackops-updater) que executa pull e
// recriação do serviço sem depender do container principal.
//
// Fluxo:
//   1. O container principal recebe uma solicitação de atualização via API.
//   2. Descobre suas próprias labels Docker (projeto, serviço, imagem, etc).
//   3. Cria e inicia um container temporário `stackops-updater` com a mesma
//      imagem, que executa `--self-update`.
//   4. O updater executa `docker compose pull` e `docker compose up -d --no-deps`
//      para recriar apenas o serviço StackOps.
//   5. O updater verifica o novo container e encerra.
//   6. A nova instância do StackOps assume o place.
package selfupdate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const containerName = "stackops"
const updaterName = "stackops-updater"
const serviceName = "stackops"

// UpdateInfo descreve a configuração descoberta do container atual.
type UpdateInfo struct {
	Image       string
	Project     string
	// Service é o nome do serviço no docker compose (ex.: "stackops").
	Service     string
	WorkingDir  string
	ConfigFiles string // caminho(s) do compose file, separados por vírgula
}

// ErrUpdateInProgress indica que já existe uma atualização em andamento.
var ErrUpdateInProgress = errors.New("there is already an update in progress")

// --- helpers ---

func dockerCmd(ctx context.Context, args ...string) ([]byte, error) {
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

func cmdTimeout() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 15*time.Second)
}

func longTimeout() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 10*time.Minute)
}

// --- consulta ao container atual ---

// IsRunning verifica se o container updater ainda existe e está em execução.
func IsRunning() bool {
	ctx, cancel := cmdTimeout()
	defer cancel()
	out, err := dockerCmd(ctx, "ps", "--filter", fmt.Sprintf("name=%s", updaterName),
		"--format", "{{.State}}")
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) == "running"
}

// RemoveStopped remove o container updater se ele existir e estiver parado.
// Retorna ErrUpdateInProgress se ele ainda estiver em execução.
func RemoveStopped() error {
	ctx, cancel := cmdTimeout()
	defer cancel()
	out, err := dockerCmd(ctx, "ps", "-a", "--filter", fmt.Sprintf("name=%s", updaterName),
		"--format", "{{.State}}")
	if err != nil {
		return nil
	}
	state := strings.TrimSpace(string(out))
	if state == "" {
		return nil
	}
	if state == "running" {
		return ErrUpdateInProgress
	}
	_, _ = dockerCmd(ctx, "rm", "-f", updaterName)
	return nil
}

// Discover descobre as labels e configuração do container stackops atual
// usando docker inspect.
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
	if image == "" {
		return UpdateInfo{}, errors.New("imagem do container não encontrada")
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
	out, err := dockerCmd(ctx, "inspect", containerName, "--format", tmpl)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// --- container updater ---

// CreateUpdater cria e inicia o container updater.
// Retorna erro se já houver um updater em execução.
func CreateUpdater(info UpdateInfo) error {
	if err := RemoveStopped(); err != nil {
		return err
	}

	volumes := []string{
		"/var/run/docker.sock:/var/run/docker.sock",
		fmt.Sprintf("%s:%s", info.WorkingDir, info.WorkingDir),
	}

	args := []string{"create",
		"--name", updaterName,
		"--restart", "no",
	}
	for _, v := range volumes {
		args = append(args, "-v", v)
	}
	args = append(args, info.Image, "/app/stackops", "--self-update")

	ctx, cancel := longTimeout()
	defer cancel()
	_, err := dockerCmd(ctx, args...)
	if err != nil {
		return fmt.Errorf("criar container updater: %w", err)
	}

	ctx2, cancel2 := cmdTimeout()
	defer cancel2()
	_, err = dockerCmd(ctx2, "start", updaterName)
	if err != nil {
		return fmt.Errorf("iniciar container updater: %w", err)
	}

	return nil
}

// --- execução do updater ---

// SelfUpdate executa a atualização dentro do container updater.
// Chamado com o argumento --self-update.
func SelfUpdate() error {
	log.Println("self-update: iniciando atualização")

	// 1) valida acesso ao docker socket
	if err := checkDocker(); err != nil {
		return fmt.Errorf("docker socket: %w", err)
	}
	log.Println("self-update: docker socket ok")

	// 2) descobre a configuração do container original
	info, err := Discover()
	if err != nil {
		return fmt.Errorf("descobrir configuração: %w", err)
	}
	log.Printf("self-update: project=%s service=%s image=%s",
		info.Project, info.Service, info.Image)
	log.Printf("self-update: working_dir=%s config_files=%s",
		info.WorkingDir, info.ConfigFiles)

	// 3) monta os caminhos absolutos do(s) compose file(s)
	var composePaths []string
	for _, f := range strings.Split(info.ConfigFiles, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		composePaths = append(composePaths, filepath.Join(info.WorkingDir, f))
	}
	if len(composePaths) == 0 {
		return errors.New("nenhum arquivo compose encontrado")
	}

	// 4) pull da imagem
	log.Println("self-update: pull da imagem...")
	if err := runCompose(composePaths, info.Project, "pull", info.Service); err != nil {
		return fmt.Errorf("pull: %w", err)
	}
	log.Println("self-update: pull concluído")

	// 5) recria apenas o serviço stackops (sem afetar os demais serviços)
	log.Println("self-update: recriando serviço...")
	if err := runCompose(composePaths, info.Project,
		"up", "-d", "--no-deps", "--force-recreate", info.Service); err != nil {
		return fmt.Errorf("up: %w", err)
	}
	log.Println("self-update: serviço recriado")

	// 6) aguarda o novo container iniciar
	log.Println("self-update: aguardando novo container...")
	for i := 0; i < 30; i++ {
		time.Sleep(2 * time.Second)
		state := getContainerState(containerName)
		if state == "running" {
			log.Println("self-update: novo container em execução — atualização concluída")
			return nil
		}
	}
	log.Println("self-update: aviso — não foi possível confirmar o estado do novo container")
	return nil
}

func checkDocker() error {
	ctx, cancel := cmdTimeout()
	defer cancel()
	_, err := dockerCmd(ctx, "version", "--format", "{{.Server.Version}}")
	return err
}

func getContainerState(name string) string {
	ctx, cancel := cmdTimeout()
	defer cancel()
	out, err := dockerCmd(ctx, "ps", "--filter", fmt.Sprintf("name=^/%s$", name),
		"--format", "{{.State}}")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// runCompose executa um comando docker compose com pipes conectados ao terminal
// para que o usuário veja o progresso em tempo real.
func runCompose(composePaths []string, project string, args ...string) error {
	cmdArgs := []string{"compose"}
	for _, p := range composePaths {
		cmdArgs = append(cmdArgs, "-f", p)
	}
	if project != "" {
		cmdArgs = append(cmdArgs, "-p", project)
	}
	cmdArgs = append(cmdArgs, args...)

	cmdStr := "docker " + strings.Join(cmdArgs, " ")
	log.Println("self-update: " + cmdStr)

	ctx, cancel := longTimeout()
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", cmdArgs...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return fmt.Errorf("comando retornou código %d", exitErr.ExitCode())
		}
		return err
	}
	return nil
}

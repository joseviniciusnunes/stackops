// Package docker consulta informações do daemon Docker local
// (containers, stats e logs) via docker CLI.
package docker

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Container representa um container Docker com seu estado e consumo atual.
type Container struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Image    string  `json:"image"`
	State    string  `json:"state"`  // running, exited, paused, ...
	Status   string  `json:"status"` // texto legível, ex.: "Up 2 hours"
	Project  string  `json:"project"`
	CPUPerc  float64 `json:"cpu_perc"`
	MemUsed  float64 `json:"mem_used"`  // bytes
	MemLimit float64 `json:"mem_limit"` // bytes
	MemPerc  float64 `json:"mem_perc"`
}

// idPattern valida IDs/nomes de container para evitar injeção de argumentos.
var idPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)

// ValidateID valida o identificador do container.
func ValidateID(id string) error {
	if !idPattern.MatchString(id) {
		return fmt.Errorf("invalid container identifier")
	}
	return nil
}

func dockerTimeout() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 15*time.Second)
}

// newCommand permite substituir a criação do comando nos testes.
var newCommand = exec.CommandContext

// output executa o comando docker capturando stdout e stderr. Sem capturar o
// stderr, uma falha de permissão no socket chegaria apenas como "exit status 1",
// escondendo a mensagem real do daemon e dificultando o diagnóstico.
func output(ctx context.Context, args ...string) ([]byte, error) {
	cmd := newCommand(ctx, "docker", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			return nil, err
		}
		if strings.Contains(msg, "permission denied") {
			msg += "\n(the process has no access to the docker socket: in the container, make sure " +
				"/var/run/docker.sock is mounted; running directly on the host, add your user to the " +
				"docker group with `sudo usermod -aG docker $USER` and log in again)"
		}
		return nil, errors.New(msg)
	}
	return out, nil
}

// Ping verifica se o daemon Docker está acessível.
func Ping() error {
	ctx, cancel := dockerTimeout()
	defer cancel()
	if _, err := output(ctx, "version", "--format", "{{.Server.Version}}"); err != nil {
		return fmt.Errorf("sem acesso ao daemon docker: %w", err)
	}
	return nil
}

// psJSON é o formato de `docker ps --format json`.
type psJSON struct {
	ID      string `json:"ID"`
	Names   string `json:"Names"`
	Image   string `json:"Image"`
	State   string `json:"State"`
	Status  string `json:"Status"`
	Project string `json:"Project"`
}

// statsJSON é o formato de `docker stats --no-stream --format json`.
type statsJSON struct {
	Name     string `json:"Name"`
	CPUPerc  string `json:"CPUPerc"`
	MemUsage string `json:"MemUsage"` // "12.5MiB / 1.9GiB"
	MemPerc  string `json:"MemPerc"`
}

// ListContainers retorna todos os containers (inclusive parados) com stats dos em execução.
func ListContainers() ([]Container, error) {
	ctx, cancel := dockerTimeout()
	defer cancel()

	out, err := output(ctx, "ps", "-a", "--format", "json")
	if err != nil {
		return nil, fmt.Errorf("docker ps: %w", err)
	}

	containers := make([]Container, 0)
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var p psJSON
		if err := json.Unmarshal([]byte(line), &p); err != nil {
			continue
		}
		containers = append(containers, Container{
			ID:      p.ID,
			Name:    p.Names,
			Image:   p.Image,
			State:   p.State,
			Status:  p.Status,
			Project: p.Project,
		})
	}

	mergeStats(containers)
	return containers, nil
}

// RunningProjects retorna o conjunto de projetos compose que possuem ao menos
// um container em execução. Usa a label `com.docker.compose.project`, que o
// docker compose aplica a todos os containers que ele gerencia.
func RunningProjects() (map[string]bool, error) {
	ctx, cancel := dockerTimeout()
	defer cancel()

	out, err := output(ctx, "ps", "--filter", "status=running", "--format", "{{.Label \"com.docker.compose.project\"}}")
	if err != nil {
		return nil, fmt.Errorf("docker ps: %w", err)
	}

	projects := make(map[string]bool)
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	for sc.Scan() {
		name := strings.TrimSpace(sc.Text())
		if name != "" {
			projects[name] = true
		}
	}
	return projects, nil
}

// mergeStats preenche CPU/memória dos containers em execução.
// Falhas de stats não impedem a listagem.
func mergeStats(containers []Container) {
	hasRunning := false
	for _, c := range containers {
		if c.State == "running" {
			hasRunning = true
			break
		}
	}
	if !hasRunning {
		return
	}

	ctx, cancel := dockerTimeout()
	defer cancel()
	out, err := output(ctx, "stats", "--no-stream", "--format", "json")
	if err != nil {
		return
	}

	byName := make(map[string]statsJSON)
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var s statsJSON
		if err := json.Unmarshal([]byte(line), &s); err != nil {
			continue
		}
		byName[s.Name] = s
	}

	for i := range containers {
		s, ok := byName[containers[i].Name]
		if !ok {
			continue
		}
		containers[i].CPUPerc = parsePerc(s.CPUPerc)
		containers[i].MemPerc = parsePerc(s.MemPerc)
		containers[i].MemUsed, containers[i].MemLimit = parseMemUsage(s.MemUsage)
	}
}

// parsePerc converte "12.34%" em 12.34.
func parsePerc(s string) float64 {
	s = strings.TrimSuffix(strings.TrimSpace(s), "%")
	var v float64
	_, _ = fmt.Sscanf(s, "%g", &v)
	return v
}

// parseMemUsage converte "12.5MiB / 1.944GiB" em bytes usados e limite.
func parseMemUsage(s string) (used, limit float64) {
	parts := strings.Split(s, "/")
	if len(parts) != 2 {
		return 0, 0
	}
	return parseBytes(strings.TrimSpace(parts[0])), parseBytes(strings.TrimSpace(parts[1]))
}

// parseBytes converte valores como "12.5MiB", "1.944GiB", "900kB" em bytes.
func parseBytes(s string) float64 {
	units := []struct {
		suffix string
		mult   float64
	}{
		{"TiB", 1 << 40}, {"GiB", 1 << 30}, {"MiB", 1 << 20}, {"KiB", 1 << 10},
		{"TB", 1e12}, {"GB", 1e9}, {"MB", 1e6}, {"kB", 1e3}, {"B", 1},
	}
	for _, u := range units {
		if strings.HasSuffix(s, u.suffix) {
			num := strings.TrimSuffix(s, u.suffix)
			var v float64
			if _, err := fmt.Sscanf(num, "%g", &v); err == nil {
				return v * u.mult
			}
			return 0
		}
	}
	return 0
}

// Logs retorna as últimas `tail` linhas de log do container.
func Logs(id string, tail int) (string, error) {
	if err := ValidateID(id); err != nil {
		return "", err
	}
	if tail <= 0 || tail > 5000 {
		tail = 200
	}
	ctx, cancel := dockerTimeout()
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", "logs", "--tail", fmt.Sprintf("%d", tail), "--timestamps", id)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("docker logs: %s", strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

// FollowLogs transmite as últimas `tail` linhas e continua enviando novos
// fragmentos em tempo real (docker logs -f) até o contexto ser cancelado.
// O callback started é chamado na primeira saída do processo (ou quando ele
// termina sem saída), permitindo que o chamador libere a conexão sem esperar
// o backlog inteiro e ainda detecte falhas de inicialização.
func FollowLogs(ctx context.Context, id string, tail int, started func(), fn func(stream, chunk string)) error {
	if err := ValidateID(id); err != nil {
		return err
	}
	if tail <= 0 || tail > 5000 {
		tail = 200
	}
	cmd := newCommand(ctx, "docker", "logs", "--follow", "--tail", fmt.Sprintf("%d", tail), "--timestamps", id)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("docker logs: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return fmt.Errorf("docker logs: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("docker logs: %w", err)
	}

	var startedOnce sync.Once
	notifyStarted := func() {
		if started != nil {
			startedOnce.Do(started)
		}
	}
	wrapFn := func(stream, chunk string) {
		notifyStarted()
		fn(stream, chunk)
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); scanChunks(stdout, "stdout", wrapFn) }()
	go func() { defer wg.Done(); scanChunks(stderr, "stderr", wrapFn) }()
	wg.Wait()
	notifyStarted()

	if err := cmd.Wait(); err != nil && ctx.Err() == nil {
		return fmt.Errorf("docker logs: %w", err)
	}
	return nil
}

func scanChunks(r io.Reader, stream string, fn func(stream, chunk string)) {
	buf := make([]byte, 32*1024)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			fn(stream, string(buf[:n]))
		}
		if err != nil {
			return
		}
	}
}

// Restart reinicia o container.
func Restart(id string) error {
	if err := ValidateID(id); err != nil {
		return err
	}
	ctx, cancel := dockerTimeout()
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", "restart", id).CombinedOutput()
	if err != nil {
		return fmt.Errorf("docker restart: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// Volume representa um volume Docker com seu tamanho em disco.
type Volume struct {
	Name       string `json:"name"`
	Driver     string `json:"driver"`
	Mountpoint string `json:"mountpoint"`
	Size       int64  `json:"size"` // bytes
	InUse      bool   `json:"in_use"`
	Project    string `json:"project"` // projeto do compose, quando houver
}

// dfVolumeJSON é o formato de cada item de `docker system df -v --format json`.
type dfVolumeJSON struct {
	Name       string `json:"Name"`
	Driver     string `json:"Driver"`
	Mountpoint string `json:"Mountpoint"`
	Size       string `json:"Size"`
	Links      string `json:"Links"`
	Labels     string `json:"Labels"`
}

type dfVolumesJSON struct {
	Volumes []dfVolumeJSON `json:"Volumes"`
}

// ListVolumes retorna os volumes Docker com tamanho e uso.
func ListVolumes() ([]Volume, error) {
	ctx, cancel := dockerTimeout()
	defer cancel()
	out, err := output(ctx, "system", "df", "-v", "--format", "json")
	if err != nil {
		return nil, fmt.Errorf("docker system df: %w", err)
	}

	var parsed dfVolumesJSON
	if err := json.Unmarshal(out, &parsed); err != nil {
		return nil, fmt.Errorf("docker system df: %w", err)
	}

	volumes := make([]Volume, 0, len(parsed.Volumes))
	for _, v := range parsed.Volumes {
		links, _ := strconv.Atoi(strings.TrimSpace(v.Links))
		volumes = append(volumes, Volume{
			Name:       v.Name,
			Driver:     v.Driver,
			Mountpoint: v.Mountpoint,
			Size:       int64(parseBytes(strings.TrimSpace(v.Size))),
			InUse:      links > 0,
			Project:    composeProject(v.Labels),
		})
	}
	sort.Slice(volumes, func(i, j int) bool {
		if volumes[i].Size != volumes[j].Size {
			return volumes[i].Size > volumes[j].Size
		}
		return volumes[i].Name < volumes[j].Name
	})
	return volumes, nil
}

// composeProject extrai o projeto do compose das labels do volume.
func composeProject(labels string) string {
	for _, part := range strings.Split(labels, ",") {
		key, value, found := strings.Cut(part, "=")
		if found && strings.TrimSpace(key) == "com.docker.compose.project" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

// DiskUsage descreve o uso de disco do host onde o Docker armazena os dados.
type DiskUsage struct {
	Total       int64   `json:"total"`        // bytes
	Used        int64   `json:"used"`         // bytes
	Free        int64   `json:"free"`         // bytes
	UsedPercent float64 `json:"used_percent"` // 0-100
	Path        string  `json:"path"`
}

// HostDiskUsage retorna o uso de disco do filesystem raiz do host.
//
// hostRoot é o ponto de montagem da raiz do host dentro do container (ex.:
// /host). Quando vazio (execução local, fora de container), mede o filesystem
// que contém o diretório de dados do Docker.
func HostDiskUsage(hostRoot, fallback string) (DiskUsage, error) {
	path := hostRoot
	if path == "" {
		path = dockerRootDir(fallback)
	}
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return DiskUsage{}, fmt.Errorf("statfs %s: %w", path, err)
	}
	blockSize := uint64(stat.Bsize)
	total := stat.Blocks * blockSize
	free := stat.Bavail * blockSize
	used := total - stat.Bfree*blockSize
	usage := DiskUsage{Total: int64(total), Used: int64(used), Free: int64(free), Path: path}
	if total > 0 {
		usage.UsedPercent = float64(used) / float64(total) * 100
	}
	return usage, nil
}

// dockerRootDir descobre o diretório de dados do Docker; em caso de falha,
// usa o fallback informado (ou /var/lib/docker, o padrão da maioria das
// instalações).
func dockerRootDir(fallback string) string {
	if fallback == "" {
		fallback = "/var/lib/docker"
	}
	ctx, cancel := dockerTimeout()
	defer cancel()
	out, err := output(ctx, "info", "--format", "{{.DockerRootDir}}")
	if err != nil {
		return fallback
	}
	dir := strings.TrimSpace(string(out))
	if dir == "" {
		return fallback
	}
	return dir
}

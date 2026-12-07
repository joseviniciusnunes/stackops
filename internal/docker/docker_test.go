package docker

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeCommand substitui newCommand para simular a saída do docker CLI.
func fakeCommand(t *testing.T, stdout, stderr string, exitCode int) {
	t.Helper()
	orig := newCommand
	t.Cleanup(func() { newCommand = orig })
	newCommand = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, "sh", "-c", `printf '%s' "$OUT"; printf '%s' "$ERR" >&2; exit "$CODE"`)
		cmd.Env = append(cmd.Environ(),
			"OUT="+stdout, "ERR="+stderr, "CODE="+strconv.Itoa(exitCode))
		return cmd
	}
}

func TestOutputIncluiStderr(t *testing.T) {
	fakeCommand(t, "", "permission denied while trying to connect to the Docker daemon socket", 1)

	_, err := output(context.Background(), "ps")
	if err == nil {
		t.Fatal("esperava erro")
	}
	if !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("erro deveria conter o stderr do docker, veio: %v", err)
	}
	if !strings.Contains(err.Error(), "docker.sock is mounted") {
		t.Errorf("erro de permissão deveria orientar sobre o socket montado, veio: %v", err)
	}
}

func TestOutputErroSemDicaDePermissao(t *testing.T) {
	fakeCommand(t, "", "Cannot connect to the Docker daemon at unix:///var/run/docker.sock", 1)

	_, err := output(context.Background(), "ps")
	if err == nil {
		t.Fatal("esperava erro")
	}
	if strings.Contains(err.Error(), "docker.sock is mounted") {
		t.Errorf("erro que não é de permissão não deveria sugerir ajuste de socket, veio: %v", err)
	}
}

func TestOutputSucesso(t *testing.T) {
	fakeCommand(t, "linha de saida", "", 0)

	out, err := output(context.Background(), "ps")
	if err != nil {
		t.Fatalf("não esperava erro: %v", err)
	}
	if string(out) != "linha de saida" {
		t.Errorf("saída inesperada: %q", out)
	}
}

func TestFollowLogsChamaStartedETransmiteChunks(t *testing.T) {
	fakeCommand(t, "linha-um\nlinha-dois\n", "erro-um\n", 0)

	startedCalled := false
	var mu sync.Mutex
	var chunks []string
	err := FollowLogs(context.Background(), "container-id", 50,
		func() { startedCalled = true },
		func(stream, chunk string) {
			mu.Lock()
			chunks = append(chunks, stream+":"+chunk)
			mu.Unlock()
		})
	if err != nil {
		t.Fatalf("FollowLogs: %v", err)
	}
	if !startedCalled {
		t.Error("callback started não foi chamado")
	}
	mu.Lock()
	joined := strings.Join(chunks, "")
	mu.Unlock()
	if !strings.Contains(joined, "stdout:linha-um\nlinha-dois\n") {
		t.Errorf("chunks de stdout ausentes: %q", joined)
	}
	if !strings.Contains(joined, "stderr:erro-um\n") {
		t.Errorf("chunks de stderr ausentes: %q", joined)
	}
}

func TestFollowLogsErroDeStartNaoChamaStarted(t *testing.T) {
	orig := newCommand
	t.Cleanup(func() { newCommand = orig })
	newCommand = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, "/caminho/que/nao/existe")
	}

	startedCalled := false
	err := FollowLogs(context.Background(), "container-id", 50,
		func() { startedCalled = true },
		func(stream, chunk string) {})
	if err == nil {
		t.Fatal("esperava erro de start")
	}
	if startedCalled {
		t.Error("started não deveria ser chamado quando o processo não inicia")
	}
}

func TestFollowLogsSemSaidaChamaStartedAoTerminar(t *testing.T) {
	fakeCommand(t, "", "", 0)

	startedCalled := false
	err := FollowLogs(context.Background(), "container-id", 50,
		func() { startedCalled = true },
		func(stream, chunk string) {})
	if err != nil {
		t.Fatalf("FollowLogs: %v", err)
	}
	if !startedCalled {
		t.Error("started deveria ser chamado mesmo sem saída do processo")
	}
}

func TestValidateID(t *testing.T) {
	validos := []string{"abc123", "meu-container", "app_web_1", "a1b2c3d4e5f6"}
	for _, id := range validos {
		if err := ValidateID(id); err != nil {
			t.Errorf("id %q deveria ser válido: %v", id, err)
		}
	}

	invalidos := []string{"", "container;rm -rf /", "id$(whoami)", "nome com espaco", "-leading"}
	for _, id := range invalidos {
		if err := ValidateID(id); err == nil {
			t.Errorf("id %q deveria ser inválido", id)
		}
	}
}

func TestParsePerc(t *testing.T) {
	casos := map[string]float64{
		"0.00%":  0,
		"12.34%": 12.34,
		"100%":   100,
		"":       0,
	}
	for in, want := range casos {
		if got := parsePerc(in); got != want {
			t.Errorf("parsePerc(%q) = %v, esperava %v", in, got, want)
		}
	}
}

func TestParseBytes(t *testing.T) {
	casos := map[string]float64{
		"0B":       0,
		"512B":     512,
		"1KiB":     1024,
		"12.5MiB":  12.5 * (1 << 20),
		"1.944GiB": 1.944 * (1 << 30),
		"900kB":    900 * 1e3,
		"2GB":      2 * 1e9,
	}
	for in, want := range casos {
		if got := parseBytes(in); got != want {
			t.Errorf("parseBytes(%q) = %v, esperava %v", in, got, want)
		}
	}
}

func TestParseMemUsage(t *testing.T) {
	used, limit := parseMemUsage("12.5MiB / 1.944GiB")
	if used != 12.5*(1<<20) {
		t.Errorf("used incorreto: %v", used)
	}
	if limit != 1.944*(1<<30) {
		t.Errorf("limit incorreto: %v", limit)
	}

	used, limit = parseMemUsage("formato inválido")
	if used != 0 || limit != 0 {
		t.Error("formato inválido deveria retornar zeros")
	}
}

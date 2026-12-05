package stack

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateName(t *testing.T) {
	validos := []string{"app", "minha-app", "app_1", "a1", "app-2_teste"}
	for _, n := range validos {
		if err := ValidateName(n); err != nil {
			t.Errorf("nome %q deveria ser válido: %v", n, err)
		}
	}

	invalidos := []string{"", "App", "APP", "-app", "app!", "../etc", "a b", "app/x"}
	for _, n := range invalidos {
		if err := ValidateName(n); err == nil {
			t.Errorf("nome %q deveria ser inválido", n)
		}
	}
}

func TestWriteCompose(t *testing.T) {
	dir := t.TempDir()
	m, err := NewManager(filepath.Join(dir, "stacks"))
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	content := "services:\n  app:\n    image: nginx\n"
	if err := m.WriteCompose("app", content); err != nil {
		t.Fatalf("WriteCompose: %v", err)
	}

	data, err := os.ReadFile(m.ComposePath("app"))
	if err != nil {
		t.Fatalf("ler compose: %v", err)
	}
	if string(data) != content {
		t.Fatalf("conteúdo gravado difere: %q", data)
	}

	if err := m.WriteCompose("../escape", content); err == nil {
		t.Fatal("nome com path traversal deve ser rejeitado")
	}
}

func TestWriteEnv(t *testing.T) {
	dir := t.TempDir()
	m, _ := NewManager(filepath.Join(dir, "stacks"))

	content := "MINHA_VAR=valor\nSEGREDO=abc123\n"
	if err := m.WriteEnv("app", content); err != nil {
		t.Fatalf("WriteEnv: %v", err)
	}
	data, err := os.ReadFile(m.EnvPath("app"))
	if err != nil {
		t.Fatalf("ler stack.env: %v", err)
	}
	if string(data) != content {
		t.Fatalf("conteúdo gravado difere: %q", data)
	}
	// permissão restrita (pode conter segredos)
	info, _ := os.Stat(m.EnvPath("app"))
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("stack.env deveria ter permissão 0600, obteve %o", info.Mode().Perm())
	}

	// conteúdo vazio mantém o arquivo (vazio), para o compose validar
	if err := m.WriteEnv("app", ""); err != nil {
		t.Fatalf("WriteEnv vazio: %v", err)
	}
	data, err = os.ReadFile(m.EnvPath("app"))
	if err != nil {
		t.Fatalf("stack.env deveria existir mesmo vazio: %v", err)
	}
	if len(data) != 0 {
		t.Fatalf("stack.env deveria estar vazio, obteve %q", data)
	}

	if err := m.WriteEnv("../escape", content); err == nil {
		t.Fatal("nome com path traversal deve ser rejeitado")
	}
}

func TestRemoveCompose(t *testing.T) {
	dir := t.TempDir()
	m, _ := NewManager(filepath.Join(dir, "stacks"))
	_ = m.WriteCompose("app", "services: {}")

	if err := m.RemoveCompose("app"); err != nil {
		t.Fatalf("RemoveCompose: %v", err)
	}
	if _, err := os.Stat(m.ComposePath("app")); !os.IsNotExist(err) {
		t.Fatal("arquivo compose deveria ter sido removido")
	}
}

func TestRunLogsBufferLimitado(t *testing.T) {
	run := &Run{}
	for i := 0; i < maxLogLines+100; i++ {
		run.append("stdout", "linha")
	}
	logs, total := run.Logs(0)
	if total > maxLogLines {
		t.Fatalf("buffer de logs deve ser limitado a %d, obteve %d", maxLogLines, total)
	}
	if len(logs) != total {
		t.Fatal("Logs(0) deve retornar todo o buffer")
	}

	// offset incremental
	parcial, next := run.Logs(total - 10)
	if len(parcial) != 10 || next != total {
		t.Fatalf("offset incremental incorreto: len=%d next=%d total=%d", len(parcial), next, total)
	}
}

func TestComposeArgs(t *testing.T) {
	m := &Manager{stacksDir: "/tmp/stacks"}
	up := m.composeArgs("app", OpUp)
	if len(up) != 1 || up[0][len(up[0])-2] != "-d" {
		t.Fatalf("args de up inesperados: %v", up)
	}
	update := m.composeArgs("app", OpUpdate)
	if len(update) != 2 {
		t.Fatalf("update deve executar pull + up: %v", update)
	}
	pullArgs := strings.Join(update[0], " ")
	if !strings.HasSuffix(pullArgs, " pull") {
		t.Fatalf("primeiro comando do update deve ser pull: %v", update[0])
	}
	// erros de pull não devem ser ignorados
	if strings.Contains(pullArgs, "--ignore-pull-failures") {
		t.Fatalf("pull não deve ignorar falhas: %v", update[0])
	}

	recreate := m.composeArgs("app", OpRecreate)
	if len(recreate) != 2 {
		t.Fatalf("recreate deve executar down + up: %v", recreate)
	}
	if !strings.Contains(strings.Join(recreate[0], " "), " down ") {
		t.Fatalf("primeiro comando do recreate deve ser down: %v", recreate[0])
	}
	upArgs := strings.Join(recreate[1], " ")
	if !strings.Contains(upArgs, "--force-recreate") {
		t.Fatalf("up do recreate deve conter --force-recreate: %v", recreate[1])
	}
}

func TestDockerEnvUsaConfigDaAplicacao(t *testing.T) {
	m := &Manager{stacksDir: t.TempDir(), dockerConfigDir: "/data/docker-config"}
	t.Setenv("DOCKER_CONFIG", "/root/.docker")

	env := m.dockerEnv()
	var got []string
	for _, v := range env {
		if strings.HasPrefix(v, "DOCKER_CONFIG=") {
			got = append(got, v)
		}
	}
	if len(got) != 1 || got[0] != "DOCKER_CONFIG=/data/docker-config" {
		t.Fatalf("DOCKER_CONFIG = %v, esperado uma ocorrência com o config da aplicação", got)
	}
}

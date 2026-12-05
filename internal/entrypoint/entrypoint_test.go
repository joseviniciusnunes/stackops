package entrypoint

import (
	"os"
	"os/user"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// fakeExec captura os argumentos do exec e impede a substituição do processo.
func fakeExec(t *testing.T) *struct {
	binary string
	args   []string
	cred   *syscall.Credential
	env    []string
} {
	t.Helper()
	got := &struct {
		binary string
		args   []string
		cred   *syscall.Credential
		env    []string
	}{}
	orig := execProcess
	t.Cleanup(func() { execProcess = orig })
	execProcess = func(argv0 string, argv []string, envv []string) error {
		got.binary = argv0
		got.args = argv
		got.env = envv
		return nil
	}
	return got
}

func TestGroupIDsIncluiPrimario(t *testing.T) {
	u, err := user.Current()
	if err != nil {
		t.Skipf("sem usuário atual: %v", err)
	}
	primary, err := strconv.Atoi(u.Gid)
	if err != nil {
		t.Fatalf("gid inválido: %v", err)
	}

	groups, err := groupIDs(u.Username, primary)
	if err != nil {
		t.Fatalf("groupIDs: %v", err)
	}
	found := false
	for _, g := range groups {
		if int(g) == primary {
			found = true
		}
	}

	if !found {
		t.Errorf("grupo primário %d ausente em %v", primary, groups)
	}
}

func TestRunSemRootExecutaBinario(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("teste pressupõe execução sem privilégios de root")
	}
	got := fakeExec(t)

	cfg := Default()
	cfg.Binary = "/bin/true"
	cfg.Args = []string{"--flag"}
	if err := Run(cfg); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got.binary != "/bin/true" {
		t.Errorf("binário executado = %q, esperado /bin/true", got.binary)
	}
	if len(got.args) != 2 || got.args[1] != "--flag" {
		t.Errorf("argv = %v, esperado [/bin/true --flag]", got.args)
	}
}

func TestExecBinaryUsesTargetHome(t *testing.T) {
	t.Setenv("HOME", "/root")
	got := fakeExec(t)

	if err := execBinary("/bin/true", nil, nil, "/home/stackops"); err != nil {
		t.Fatalf("execBinary: %v", err)
	}

	var homes []string
	for _, variable := range got.env {
		if strings.HasPrefix(variable, "HOME=") {
			homes = append(homes, strings.TrimPrefix(variable, "HOME="))
		}
	}
	if len(homes) != 1 || homes[0] != "/home/stackops" {
		t.Fatalf("HOME no ambiente = %v, esperado apenas /home/stackops", homes)
	}
}

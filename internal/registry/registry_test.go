package registry

import (
	"os"
	"strings"
	"testing"
)

func TestRegistryForImage(t *testing.T) {
	cases := []struct {
		image string
		want  string
	}{
		{"ghcr.io/allpasso/web-perito:latest", "ghcr.io"},
		{"ghcr.io/allpasso/web-perito", "ghcr.io"},
		{"registry.local:5000/app", "registry.local:5000"},
		{"localhost/app", "localhost"},
		{"nginx:alpine", DockerHubHost},
		{"allpasso/web-perito:latest", DockerHubHost},
		{"nginx", DockerHubHost},
		{"ghcr.io/allpasso/app@sha256:abc", "ghcr.io"},
		{"", ""},
	}
	for _, c := range cases {
		if got := RegistryForImage(c.image); got != c.want {
			t.Errorf("RegistryForImage(%q) = %q, esperado %q", c.image, got, c.want)
		}
	}
}

func TestValidateHost(t *testing.T) {
	valid := []string{"ghcr.io", "registry.gitlab.com", "registry.local:5000", "localhost:5000"}
	for _, h := range valid {
		if err := ValidateHost(h); err != nil {
			t.Errorf("ValidateHost(%q) deveria ser válido: %v", h, err)
		}
	}
	invalid := []string{"", " ", "https://ghcr.io", "ghcr io", "ghcr.io/extra", "-ghcr.io"}
	for _, h := range invalid {
		if err := ValidateHost(h); err == nil {
			t.Errorf("ValidateHost(%q) deveria ser inválido", h)
		}
	}
}

func TestLoginRejeitaHostInvalido(t *testing.T) {
	// o host é validado antes de qualquer execução do docker
	if err := Login(t.TempDir(), "https://ghcr.io", "user", "pass"); err == nil {
		t.Fatal("host inválido deveria ser rejeitado")
	}
}

func TestLoginEscreveConfigNoDiretorioDaAplicacao(t *testing.T) {
	// um docker falso captura o ambiente e o stdin usados no login
	bin := t.TempDir()
	fake := `#!/bin/sh
cat > "$OUT_STDIN"
echo "$DOCKER_CONFIG" > "$OUT_CONFIG"
`
	script := bin + "/docker"
	if err := os.WriteFile(script, []byte(fake), 0o755); err != nil {
		t.Fatalf("criar docker falso: %v", err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))

	outDir := t.TempDir()
	t.Setenv("OUT_STDIN", outDir+"/stdin")
	t.Setenv("OUT_CONFIG", outDir+"/config")

	configDir := outDir + "/docker-config"
	if err := Login(configDir, "ghcr.io", "user", "senha-secreta"); err != nil {
		t.Fatalf("Login: %v", err)
	}

	data, err := os.ReadFile(outDir + "/config")
	if err != nil {
		t.Fatalf("ler config capturado: %v", err)
	}
	if got := strings.TrimSpace(string(data)); got != configDir {
		t.Fatalf("DOCKER_CONFIG = %q, esperado %q", got, configDir)
	}
	stdin, err := os.ReadFile(outDir + "/stdin")
	if err != nil {
		t.Fatalf("ler stdin capturado: %v", err)
	}
	if string(stdin) != "senha-secreta" {
		t.Fatalf("senha não foi enviada por stdin: %q", stdin)
	}
}

func TestLogoutRemoveCredenciais(t *testing.T) {
	bin := t.TempDir()
	fake := "#!/bin/sh\necho \"$@\" > \"$OUT_LOGOUT\"\necho \"$DOCKER_CONFIG\" >> \"$OUT_LOGOUT\"\n"
	if err := os.WriteFile(bin+"/docker", []byte(fake), 0o755); err != nil {
		t.Fatalf("criar docker falso: %v", err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	out := t.TempDir() + "/logout"
	t.Setenv("OUT_LOGOUT", out)

	configDir := t.TempDir() + "/docker-config"
	if err := Logout(configDir, "ghcr.io"); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("ler chamada: %v", err)
	}
	got := string(data)
	if !strings.Contains(got, "logout ghcr.io") || !strings.Contains(got, configDir) {
		t.Fatalf("logout inesperado: %q", got)
	}
}

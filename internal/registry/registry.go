// Package registry gerencia credenciais de registries de container usadas nos
// pulls das stacks.
//
// As credenciais são gravadas em um diretório de config do Docker CLI próprio da
// aplicação (DOCKER_CONFIG). O docker compose é executado dentro do container do
// StackOps, então o ~/.docker/config.json do host não é visível para ele: um
// `docker login` no host não autentica os pulls disparados pela aplicação.
package registry

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// hostPattern valida o endereço do registry (registry[:porta]).
var hostPattern = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9._-]*[a-zA-Z0-9])?(:[0-9]{1,5})?$`)

// DockerHubHost é o registry implícito quando a imagem não tem host.
const DockerHubHost = "docker.io"

// ConfigDirEnv é a variável usada para apontar o config do Docker CLI.
const ConfigDirEnv = "DOCKER_CONFIG"

// Login executa `docker login` usando um diretório de config dedicado.
// A senha é passada por stdin para não aparecer na linha de comando nem em logs.
func Login(configDir, host, username, password string) error {
	if err := ValidateHost(host); err != nil {
		return err
	}
	if strings.TrimSpace(username) == "" {
		return errors.New("informe o usuário do registry")
	}
	dir, err := ensureConfigDir(configDir)
	if err != nil {
		return err
	}

	cmd := exec.Command("docker", "login", host, "--username", username, "--password-stdin")
	cmd.Env = append(os.Environ(), ConfigDirEnv+"="+dir)
	cmd.Stdin = strings.NewReader(password)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("docker login em %s: %s", host, strings.TrimSpace(string(out)))
	}
	return nil
}

// RegistryForImage devolve o host do registry de uma referência de imagem.
// Referências sem host (ex.: nginx:alpine, meu-user/app) usam o Docker Hub.
func RegistryForImage(image string) string {
	ref := strings.TrimSpace(image)
	if ref == "" {
		return ""
	}
	// imagens por digest (repo@sha256:...) não influenciam no host
	if i := strings.IndexByte(ref, '@'); i >= 0 {
		ref = ref[:i]
	}
	slash := strings.IndexByte(ref, '/')
	if slash < 0 {
		return DockerHubHost
	}
	first := ref[:slash]
	// o primeiro segmento só é host quando contém '.' ou ':' ou é "localhost"
	if strings.ContainsAny(first, ".:") || first == "localhost" {
		return first
	}
	return DockerHubHost
}

// ValidateHost valida o endereço do registry (ex.: ghcr.io, registry.local:5000).
func ValidateHost(host string) error {
	host = strings.TrimSpace(host)
	if host == "" {
		return errors.New("informe o registry (ex.: ghcr.io)")
	}
	if !hostPattern.MatchString(host) {
		return fmt.Errorf("registry inválido: %q", host)
	}
	return nil
}

// ensureConfigDir garante que o diretório de config do Docker exista e devolve
// o caminho absoluto, necessário porque os comandos rodam com diretório de
// trabalho variável.
func ensureConfigDir(configDir string) (string, error) {
	if strings.TrimSpace(configDir) == "" {
		return "", errors.New("diretório de config do docker não configurado")
	}
	abs, err := filepath.Abs(configDir)
	if err != nil {
		return "", fmt.Errorf("resolver config do docker: %w", err)
	}
	// o config do docker guarda credenciais: permissão restrita ao dono
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return "", fmt.Errorf("criar config do docker: %w", err)
	}
	return abs, nil
}

// Logout remove as credenciais de um host do config do Docker CLI.
func Logout(configDir, host string) error {
	if err := ValidateHost(host); err != nil {
		return err
	}
	dir, err := ensureConfigDir(configDir)
	if err != nil {
		return err
	}
	cmd := exec.Command("docker", "logout", host)
	cmd.Env = append(os.Environ(), ConfigDirEnv+"="+dir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("docker logout em %s: %s", host, strings.TrimSpace(string(out)))
	}
	return nil
}

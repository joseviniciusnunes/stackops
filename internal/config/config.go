// Package config carrega a configuração da aplicação a partir de variáveis de ambiente.
package config

import (
	"os"
	"path/filepath"
)

// Config centraliza todas as configurações da aplicação.
type Config struct {
	// Addr é o endereço de escuta do servidor HTTP.
	Addr string
	// DataDir é o diretório raiz de dados (banco yaml e stacks).
	DataDir string
	// StacksDir é o diretório onde os arquivos docker-compose das stacks são gravados.
	StacksDir string
	// DBFile é o caminho do banco de dados em YAML.
	DBFile string
	// RunsDir é o diretório do histórico de execuções dos jobs de cron.
	RunsDir string
	// DockerConfigDir é o DOCKER_CONFIG usado pelas stacks. Fica no volume de
	// dados para que o login em registries privados persista.
	DockerConfigDir string
	// HostRoot é o ponto de montagem da raiz do host dentro do container
	// (ex.: /host). Usado para medir o uso de disco do host inteiro.
	HostRoot string
	// Domain é o domínio público da aplicação (usado nas labels do Traefik).
	Domain string
	// TraefikNetwork é a rede docker compartilhada com o Traefik.
	TraefikNetwork string
	// CertResolver é o nome do certificate resolver configurado no Traefik.
	CertResolver string
	// JWTSecret é o segredo de assinatura dos tokens de sessão (obrigatório).
	JWTSecret string
	// TrustedProxies lista os IPs/CIDRs autorizados a informar X-Forwarded-For.
	TrustedProxies string
}

// Load lê a configuração do ambiente aplicando valores padrão.
func Load() Config {
	dataDir := getEnv("DATA_DIR", "./data")
	return Config{
		Addr:            getEnv("ADDR", ":8080"),
		DataDir:         dataDir,
		StacksDir:       getEnv("STACKS_DIR", filepath.Join(dataDir, "stacks")),
		DBFile:          getEnv("DB_FILE", filepath.Join(dataDir, "db.yaml")),
		RunsDir:         getEnv("RUNS_DIR", filepath.Join(dataDir, "runs")),
		DockerConfigDir: getEnv("DOCKER_CONFIG", filepath.Join(dataDir, "docker-config")),
		HostRoot:        getEnv("HOST_ROOT", ""),
		Domain:          getEnv("DOMAIN", "localhost"),
		TraefikNetwork:  getEnv("TRAEFIK_NETWORK", "traefik-proxy"),
		CertResolver:    getEnv("TRAEFIK_CERT_RESOLVER", "letsencrypt"),
		JWTSecret:       os.Getenv("JWT_SECRET"),
		TrustedProxies:  os.Getenv("TRUSTED_PROXIES"),
	}
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

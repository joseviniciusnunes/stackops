// StackOps - gerenciador de stacks docker compose com deploy via Traefik.
// Aplicação all-in-one: API REST + interface web embutida no mesmo binário.
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/joseviniciusnunes/stackops/internal/api"
	"github.com/joseviniciusnunes/stackops/internal/auth"
	"github.com/joseviniciusnunes/stackops/internal/config"
	"github.com/joseviniciusnunes/stackops/internal/cron"
	"github.com/joseviniciusnunes/stackops/internal/docker"
	"github.com/joseviniciusnunes/stackops/internal/entrypoint"
	"github.com/joseviniciusnunes/stackops/internal/ipfilter"
	"github.com/joseviniciusnunes/stackops/internal/requestlog"
	"github.com/joseviniciusnunes/stackops/internal/selfupdate"
	"github.com/joseviniciusnunes/stackops/internal/stack"
	"github.com/joseviniciusnunes/stackops/internal/store"
	"github.com/joseviniciusnunes/stackops/internal/version"
	"github.com/joseviniciusnunes/stackops/internal/web"
)

func main() {
	// Modo entrypoint: prepara UID/GID (dono de /data e grupo do socket do
	// docker) e reexecuta o binário como o usuário da aplicação.
	if len(os.Args) > 1 && os.Args[1] == "entrypoint" {
		if err := entrypoint.Run(entrypoint.Default()); err != nil {
			log.Fatalf("entrypoint: %v", err)
		}
		return
	}

	// Modo self-update: executado pelo container temporário stackops-updater
	// (identificado pela variável SELF_UPDATE=1). Não inicializa
	// dependências — apenas executa a troca do container e encerra.
	if os.Getenv("SELF_UPDATE") == "1" {
		if err := selfupdate.SelfUpdate(); err != nil {
			log.Fatalf("self-update: %v", err)
		}
		return
	}

	cfg := config.Load()

	// erro de permissão aqui quase sempre é UID/GID do container diferente do
	// dono da pasta ./data no host
	if err := checkWritable(cfg.DataDir); err != nil {
		log.Fatalf("sem permissão de escrita em %s: %v\n"+
			"ajuste PUID/PGID no .env para o dono da pasta (stat -c '%%u:%%g' ./data)", cfg.DataDir, err)
	}

	st, err := store.Open(cfg.DBFile)
	if err != nil {
		log.Fatalf("erro ao abrir banco de dados: %v", err)
	}

	manager, err := stack.NewManager(cfg.StacksDir)
	if err != nil {
		log.Fatalf("erro ao inicializar gerenciador de stacks: %v", err)
	}
	// login em registries privados é gravado no volume de dados, para
	// sobreviver a reinícios do container
	manager.SetDockerConfig(cfg.DockerConfigDir)

	var setupToken string
	if !st.HasUsers() {
		setupToken, err = auth.GenerateToken()
		if err != nil {
			log.Fatalf("erro ao gerar token de configuração inicial: %v", err)
		}
		log.Printf("Token de configuração inicial (cole na tela de acesso): %s", setupToken)
	}

	jwtSecret, err := auth.ParseSecret(cfg.JWTSecret)
	if err != nil {
		log.Fatalf("segredo JWT inválido: %v", err)
	}

	runner := stack.NewRunner()

	// avisa (sem abortar) quando o socket do docker não está acessível
	if err := docker.Ping(); err != nil {
		log.Printf("AVISO: %v", err)
		log.Printf("no container, confirme que /var/run/docker.sock está montado (o entrypoint ajusta o grupo automaticamente)")
	}

	scheduler, err := cron.New(cfg.RunsDir)
	if err != nil {
		log.Fatalf("erro ao inicializar histórico de execuções: %v", err)
	}
	if err := scheduler.Load(st.ListJobs()); err != nil {
		log.Fatalf("erro ao carregar jobs de cron: %v", err)
	}
	scheduler.Start()
	defer scheduler.Stop()

	apiServer := api.NewServer(st, manager, runner, scheduler, jwtSecret)
	apiServer.DockerConfigDir = cfg.DockerConfigDir
	apiServer.DataDir = cfg.DataDir
	apiServer.HostRoot = cfg.HostRoot
	apiServer.SetupToken = setupToken

	mux := http.NewServeMux()
	apiServer.Routes(mux)
	// sem restrição de método para não conflitar com o padrão "/api/" do mux
	mux.Handle("/", web.Handler())

	ipFilter, err := ipfilter.New(st.ListIPRules, cfg.TrustedProxies)
	if err != nil {
		log.Fatalf("configuração de proxies confiáveis inválida: %v", err)
	}
	requestLogger := log.New(os.Stdout, "", 0)

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           requestlog.New(requestLogger, jwtSecret, st)(ipFilter(mux)),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("stackops %s ouvindo em %s (domínio: %s)", version.Version, cfg.Addr, cfg.Domain)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("erro no servidor http: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("erro ao encerrar servidor: %v", err)
	}
	log.Println("stackops encerrado")
}

// checkWritable confirma que o processo consegue criar arquivos no diretório.
func checkWritable(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".write-check-*")
	if err != nil {
		return err
	}
	name := f.Name()
	f.Close()
	return os.Remove(name)
}

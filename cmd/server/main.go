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
	"github.com/joseviniciusnunes/stackops/internal/stack"
	"github.com/joseviniciusnunes/stackops/internal/store"
	"github.com/joseviniciusnunes/stackops/internal/web"
)

func main() {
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

	if err := auth.EnsureDefaultUser(st); err != nil {
		log.Fatalf("erro ao criar usuário padrão: %v", err)
	}

	jwtSecret, err := auth.ParseSecret(cfg.JWTSecret)
	if err != nil {
		log.Fatalf("segredo JWT inválido: %v", err)
	}

	runner := stack.NewRunner()

	// avisa (sem abortar) quando o socket do docker não está acessível:
	// normalmente DOCKER_GID divergente do grupo docker do host
	if err := docker.Ping(); err != nil {
		log.Printf("AVISO: %v", err)
		log.Printf("verifique se DOCKER_GID bate com o grupo do socket (stat -c '%%g' /var/run/docker.sock)")
	}

	scheduler := cron.New()
	if err := scheduler.Load(st.ListJobs()); err != nil {
		log.Fatalf("erro ao carregar jobs de cron: %v", err)
	}
	scheduler.Start()
	defer scheduler.Stop()

	apiServer := api.NewServer(st, manager, runner, scheduler, jwtSecret)

	mux := http.NewServeMux()
	apiServer.Routes(mux)
	// sem restrição de método para não conflitar com o padrão "/api/" do mux
	mux.Handle("/", web.Handler())

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("stackops ouvindo em %s (domínio: %s)", cfg.Addr, cfg.Domain)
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

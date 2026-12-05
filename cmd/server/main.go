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
	"github.com/joseviniciusnunes/stackops/internal/stack"
	"github.com/joseviniciusnunes/stackops/internal/store"
	"github.com/joseviniciusnunes/stackops/internal/web"
)

func main() {
	cfg := config.Load()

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
	apiServer := api.NewServer(st, manager, runner, jwtSecret)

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

// Command server inicia o serviço account-api: API de conta corrente simulada.
//
// Toda rota de conta exige um token reduzido emitido pelo servidor de
// autorização, validado localmente e por introspecção.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Waelson/securebank-agent-lab/services/account-api/internal/api"
	"github.com/Waelson/securebank-agent-lab/services/account-api/internal/audit"
	"github.com/Waelson/securebank-agent-lab/services/account-api/internal/bank"
)

const serviceName = "account-api"

func main() {
	healthcheck := flag.Bool("healthcheck", false, "consulta /healthz local e sai com 0 se estiver saudável")
	flag.Parse()

	port := getenv("PORT", "8081")
	if *healthcheck {
		os.Exit(runHealthcheck(port))
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", serviceName)
	slog.SetDefault(logger)

	verifier := &api.RemoteVerifier{
		AuthURL:      getenv("AUTH_SERVER_URL", "http://auth-server:8082"),
		Issuer:       getenv("AUTH_ISSUER", "http://auth-server:8082"),
		Audience:     "account-api",
		ClientID:     "account-api",
		ClientSecret: getenv("ACCOUNT_API_CLIENT_SECRET", "account-api-secret"),
		HTTP:         &http.Client{Timeout: 3 * time.Second},
		Now:          time.Now,
	}

	mux := http.NewServeMux()
	api.New(bank.New(time.Now), verifier, audit.New(os.Getenv("AUDIT_URL"), serviceName)).Routes(mux)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok", "service": serviceName})
	})

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		logger.Info("servidor iniciado", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("falha no servidor", "err", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
	logger.Info("servidor encerrado")
}

func runHealthcheck(port string) int {
	client := http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil {
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

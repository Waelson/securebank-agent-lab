// Command server inicia o serviço auth-server: servidor de autorização (consentimento, token exchange, revogação).
//
// Gera um par de chaves RSA a cada inicialização (os tokens antigos deixam
// de valer quando o serviço reinicia, o que é aceitável no laboratório).
package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/Waelson/securebank-agent-lab/services/auth-server/internal/audit"
	"github.com/Waelson/securebank-agent-lab/services/auth-server/internal/server"
	"github.com/Waelson/securebank-agent-lab/services/auth-server/internal/store"
)

const serviceName = "auth-server"

func main() {
	healthcheck := flag.Bool("healthcheck", false, "consulta /healthz local e sai com 0 se estiver saudável")
	flag.Parse()

	port := getenv("PORT", "8082")
	if *healthcheck {
		os.Exit(runHealthcheck(port))
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", serviceName)
	slog.SetDefault(logger)

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		logger.Error("falha ao gerar chave", "err", err)
		os.Exit(1)
	}
	ttl, err := strconv.Atoi(getenv("TOKEN_TTL_SECONDS", "60"))
	if err != nil || ttl <= 0 {
		logger.Error("TOKEN_TTL_SECONDS inválido")
		os.Exit(1)
	}
	demoPassword := os.Getenv("DEMO_USER_PASSWORD")
	if demoPassword == "" {
		logger.Error("defina DEMO_USER_PASSWORD (senha dos usuários de demonstração) no .env")
		os.Exit(1)
	}
	st := store.New(store.Secrets{
		DemoPassword: demoPassword,
		Agent:        getenv("AGENT_CLIENT_SECRET", "agent-secret"),
		Gateway:      getenv("GATEWAY_CLIENT_SECRET", "gateway-secret"),
		AccountAPI:   getenv("ACCOUNT_API_CLIENT_SECRET", "account-api-secret"),
	})
	srvAuth := server.New(server.Config{
		Issuer:      getenv("ISSUER", "http://auth-server:8082"),
		DelegateTTL: time.Duration(ttl) * time.Second,
		SessionTTL:  30 * time.Minute,
	}, st, key, "sb-"+strconv.FormatInt(time.Now().Unix(), 36), audit.New(os.Getenv("AUDIT_URL"), serviceName))

	mux := http.NewServeMux()
	srvAuth.Routes(mux)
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

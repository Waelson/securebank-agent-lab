// Command server inicia o serviço tool-gateway: gateway de ferramentas (escopo, política, limites, confirmação, mascaramento).
//
// Pipeline de cada ferramenta: autenticação, escopo, limite, confirmação
// humana, token exchange, chamada à API, mascaramento e auditoria.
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
	"strconv"
	"syscall"
	"time"

	"github.com/Waelson/securebank-agent-lab/services/tool-gateway/internal/audit"
	"github.com/Waelson/securebank-agent-lab/services/tool-gateway/internal/authn"
	"github.com/Waelson/securebank-agent-lab/services/tool-gateway/internal/gateway"
)

const serviceName = "tool-gateway"

func main() {
	healthcheck := flag.Bool("healthcheck", false, "consulta /healthz local e sai com 0 se estiver saudável")
	flag.Parse()

	port := getenv("PORT", "8083")
	if *healthcheck {
		os.Exit(runHealthcheck(port))
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", serviceName)
	slog.SetDefault(logger)

	limit, err := strconv.ParseInt(getenv("TRANSFER_LIMIT_BRL", "1000"), 10, 64)
	if err != nil || limit <= 0 {
		logger.Error("TRANSFER_LIMIT_BRL inválido")
		os.Exit(1)
	}
	authURL := getenv("AUTH_SERVER_URL", "http://auth-server:8082")
	secret := getenv("GATEWAY_CLIENT_SECRET", "gateway-secret")
	httpClient := &http.Client{Timeout: 5 * time.Second}
	verifier := &authn.Verifier{
		AuthURL: authURL, Issuer: getenv("AUTH_ISSUER", "http://auth-server:8082"),
		ClientID: "tool-gateway", ClientSecret: secret, HTTP: httpClient, Now: time.Now,
	}
	gw := gateway.New(gateway.Config{
		AuthURL: authURL, AccountURL: getenv("ACCOUNT_API_URL", "http://account-api:8081"),
		ClientID: "tool-gateway", ClientSecret: secret,
		TransferLimitCents: limit * 100, ApprovalTTL: 5 * time.Minute,
	}, verifier, httpClient, audit.New(os.Getenv("AUDIT_URL"), serviceName))

	mux := http.NewServeMux()
	gw.Routes(mux)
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

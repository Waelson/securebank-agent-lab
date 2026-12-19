// Command server inicia o serviço mcp-server: servidor MCP (tools/list e tools/call).
//
// Expõe o endpoint MCP em POST /mcp e repassa as ferramentas ao gateway.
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
	"strings"
	"syscall"
	"time"

	"github.com/Waelson/securebank-agent-lab/services/mcp-server/internal/audit"
	"github.com/Waelson/securebank-agent-lab/services/mcp-server/internal/authn"
	"github.com/Waelson/securebank-agent-lab/services/mcp-server/internal/mcp"
)

const serviceName = "mcp-server"

func main() {
	healthcheck := flag.Bool("healthcheck", false, "consulta /healthz local e sai com 0 se estiver saudável")
	flag.Parse()

	port := getenv("PORT", "8084")
	if *healthcheck {
		os.Exit(runHealthcheck(port))
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", serviceName)
	slog.SetDefault(logger)

	httpClient := &http.Client{Timeout: 10 * time.Second}
	var origins []string
	for _, o := range strings.Split(os.Getenv("ALLOWED_ORIGINS"), ",") {
		if o = strings.TrimSpace(o); o != "" {
			origins = append(origins, o)
		}
	}
	server := &mcp.Server{
		GatewayURL: getenv("GATEWAY_URL", "http://tool-gateway:8083"),
		Verifier: &authn.Verifier{
			AuthURL: getenv("AUTH_SERVER_URL", "http://auth-server:8082"),
			Issuer:  getenv("AUTH_ISSUER", "http://auth-server:8082"),
			HTTP:    httpClient, Now: time.Now,
		},
		HTTP:           httpClient,
		Audit:          audit.New(os.Getenv("AUDIT_URL"), serviceName),
		AllowedOrigins: origins,
	}

	mux := http.NewServeMux()
	server.Routes(mux)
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

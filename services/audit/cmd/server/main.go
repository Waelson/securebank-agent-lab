// Command server inicia o serviço audit: auditoria e barramento de eventos para o painel ao vivo.
//
// Recebe eventos de todos os serviços em POST /events, consulta em
// GET /events e transmite ao vivo em GET /events/stream (SSE).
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

	"github.com/Waelson/securebank-agent-lab/services/audit/internal/store"
)

const serviceName = "audit"

func main() {
	healthcheck := flag.Bool("healthcheck", false, "consulta /healthz local e sai com 0 se estiver saudável")
	flag.Parse()

	port := getenv("PORT", "8085")
	if *healthcheck {
		os.Exit(runHealthcheck(port))
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", serviceName)
	slog.SetDefault(logger)

	st, err := store.New(os.Getenv("AUDIT_LOG_PATH"), 5000)
	if err != nil {
		logger.Error("não foi possível abrir o log de auditoria", "err", err)
		os.Exit(1)
	}

	mux := http.NewServeMux()
	routes(mux, st)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok", "service": serviceName})
	})

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		// Sem WriteTimeout: o stream SSE fica aberto.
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

func routes(mux *http.ServeMux, st *store.Store) {
	mux.HandleFunc("POST /events", func(w http.ResponseWriter, r *http.Request) {
		var e store.Event
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&e); err != nil {
			http.Error(w, "JSON inválido", http.StatusBadRequest)
			return
		}
		if err := e.Validate(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		e.ID = 0
		saved := st.Add(e)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]int64{"id": saved.ID})
	})

	mux.HandleFunc("GET /events", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		after, _ := strconv.ParseInt(q.Get("after"), 10, 64)
		limit, _ := strconv.Atoi(q.Get("limit"))
		if limit <= 0 || limit > 1000 {
			limit = 200
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"events": st.Query(q.Get("trace_id"), after, limit)})
	})

	mux.HandleFunc("GET /events/stream", func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "stream não suportado", http.StatusInternalServerError)
			return
		}
		trace := r.URL.Query().Get("trace_id")
		// Retoma de onde o navegador parou (Last-Event-ID) ou repete os
		// últimos eventos pedidos em replay.
		after, _ := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64)
		replay, _ := strconv.Atoi(r.URL.Query().Get("replay"))
		if replay < 0 || replay > 500 {
			replay = 0
		}

		ch, cancel := st.Subscribe()
		defer cancel()

		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Accel-Buffering", "no")
		send := func(e store.Event) {
			b, _ := json.Marshal(e)
			_, _ = w.Write([]byte("id: " + strconv.FormatInt(e.ID, 10) + "\nevent: audit\ndata: " + string(b) + "\n\n"))
		}
		var last int64
		if after > 0 || replay > 0 {
			limit := 0
			if after == 0 {
				limit = replay
			}
			for _, e := range st.Query(trace, after, limit) {
				send(e)
				last = e.ID
			}
		}
		_, _ = w.Write([]byte(": conectado\n\n"))
		flusher.Flush()

		ping := time.NewTicker(15 * time.Second)
		defer ping.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-ping.C:
				_, _ = w.Write([]byte(": ping\n\n"))
				flusher.Flush()
			case e := <-ch:
				if e.ID <= last || (trace != "" && e.TraceID != trace) {
					continue
				}
				send(e)
				flusher.Flush()
			}
		}
	})
}

// Package audit publica eventos no serviço de auditoria.
//
// O envio é assíncrono e tolerante a falhas: auditoria fora do ar não
// derruba a operação, mas o evento também vai para o log local.
package audit

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"
)

// TraceHeader é o cabeçalho que correlaciona os eventos de uma conversa.
const TraceHeader = "X-Trace-Id"

// Event é um evento de auditoria.
type Event struct {
	TS       time.Time      `json:"ts"`
	TraceID  string         `json:"trace_id"`
	Source   string         `json:"source"`
	Target   string         `json:"target,omitempty"`
	Type     string         `json:"type"`
	Decision string         `json:"decision,omitempty"`
	Detail   map[string]any `json:"detail,omitempty"`
}

// Emitter envia eventos para AUDIT_URL/events.
type Emitter struct {
	URL    string
	Source string
	Client *http.Client
}

// New cria um Emitter; url vazia só registra no log.
func New(url, source string) *Emitter {
	return &Emitter{URL: url, Source: source, Client: &http.Client{Timeout: 2 * time.Second}}
}

// Emit registra o evento no log e o envia em segundo plano.
func (e *Emitter) Emit(ev Event) {
	if e == nil {
		return
	}
	ev.Source = e.Source
	if ev.TS.IsZero() {
		ev.TS = time.Now().UTC()
	}
	slog.Info("audit", "type", ev.Type, "decision", ev.Decision, "trace_id", ev.TraceID, "target", ev.Target, "detail", ev.Detail)
	if e.URL == "" {
		return
	}
	body, err := json.Marshal(ev)
	if err != nil {
		return
	}
	go func() {
		resp, err := e.Client.Post(e.URL+"/events", "application/json", bytes.NewReader(body))
		if err != nil {
			return
		}
		resp.Body.Close()
	}()
}

// TraceID devolve o trace da requisição ou cria um novo, e o ecoa na resposta.
func TraceID(w http.ResponseWriter, r *http.Request) string {
	id := r.Header.Get(TraceHeader)
	if id == "" {
		b := make([]byte, 8)
		_, _ = rand.Read(b)
		id = hex.EncodeToString(b)
	}
	w.Header().Set(TraceHeader, id)
	return id
}

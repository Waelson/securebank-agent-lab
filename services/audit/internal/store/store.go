// Package store guarda os eventos de auditoria: em memória (os mais
// recentes), em um arquivo JSONL (todos) e entrega cada novo evento aos
// assinantes do stream.
package store

import (
	"encoding/json"
	"errors"
	"os"
	"sync"
	"time"
)

// Event é um evento de auditoria. Detail é livre, mas nunca deve conter
// tokens: os serviços enviam só claims e decisões.
type Event struct {
	ID       int64          `json:"id"`
	TS       time.Time      `json:"ts"`
	TraceID  string         `json:"trace_id"`
	Source   string         `json:"source"`
	Target   string         `json:"target,omitempty"`
	Type     string         `json:"type"`
	Decision string         `json:"decision,omitempty"`
	Detail   map[string]any `json:"detail,omitempty"`
}

// Validate confere os campos obrigatórios.
func (e *Event) Validate() error {
	if e.Source == "" || e.Type == "" {
		return errors.New("source e type são obrigatórios")
	}
	if len(e.Source) > 40 || len(e.Type) > 60 || len(e.Target) > 40 || len(e.TraceID) > 80 {
		return errors.New("campo longo demais")
	}
	switch e.Decision {
	case "", "allowed", "denied", "pending":
	default:
		return errors.New("decision deve ser allowed, denied ou pending")
	}
	return nil
}

// Store é seguro para uso concorrente.
type Store struct {
	mu   sync.Mutex
	ring []Event
	max  int
	seq  int64
	file *os.File
	subs map[chan Event]struct{}
	now  func() time.Time
}

// New cria o store. path vazio desliga o arquivo.
func New(path string, max int) (*Store, error) {
	s := &Store{max: max, subs: map[chan Event]struct{}{}, now: time.Now}
	if path != "" {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
		if err != nil {
			return nil, err
		}
		s.file = f
	}
	return s, nil
}

// Add grava o evento e o entrega aos assinantes.
func (s *Store) Add(e Event) Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	e.ID = s.seq
	if e.TS.IsZero() {
		e.TS = s.now().UTC()
	}
	s.ring = append(s.ring, e)
	if len(s.ring) > s.max {
		s.ring = s.ring[len(s.ring)-s.max:]
	}
	if s.file != nil {
		if b, err := json.Marshal(e); err == nil {
			_, _ = s.file.Write(append(b, '\n'))
		}
	}
	for ch := range s.subs {
		select {
		case ch <- e:
		default: // assinante lento perde o evento, mas não trava os demais
		}
	}
	return e
}

// Query devolve eventos com id maior que after, filtrando por trace.
func (s *Store) Query(traceID string, after int64, limit int) []Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Event{}
	for _, e := range s.ring {
		if e.ID <= after || (traceID != "" && e.TraceID != traceID) {
			continue
		}
		out = append(out, e)
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}

// Subscribe devolve um canal com os novos eventos e a função que cancela.
func (s *Store) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, 256)
	s.mu.Lock()
	s.subs[ch] = struct{}{}
	s.mu.Unlock()
	return ch, func() {
		s.mu.Lock()
		delete(s.subs, ch)
		s.mu.Unlock()
	}
}

package gateway

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
	"time"
)

// Estados de uma confirmação.
const (
	StatusPending  = "pending"
	StatusApproved = "approved"
	StatusRejected = "rejected"
	StatusUsed     = "used"
	StatusExpired  = "expired"
)

// Approval é uma operação de escrita aguardando o usuário.
type Approval struct {
	ID        string         `json:"approval_id"`
	Sub       string         `json:"sub"`
	Actor     string         `json:"act"`
	Tool      string         `json:"tool"`
	Arguments map[string]any `json:"arguments"`
	Summary   string         `json:"summary"`
	Status    string         `json:"status"`
	CreatedAt time.Time      `json:"created_at"`
	ExpiresAt time.Time      `json:"expires_at"`

	argsHash string
}

var (
	errApprovalNotFound = errors.New("confirmação não encontrada")
	errApprovalMismatch = errors.New("a confirmação não corresponde a esta operação")
)

type approvals struct {
	mu  sync.Mutex
	m   map[string]*Approval
	ttl time.Duration
	now func() time.Time
}

func newApprovals(ttl time.Duration, now func() time.Time) *approvals {
	return &approvals{m: map[string]*Approval{}, ttl: ttl, now: now}
}

func hashArgs(tool string, args map[string]any) string {
	b, _ := json.Marshal(args) // json ordena as chaves de mapas
	sum := sha256.Sum256(append([]byte(tool+"|"), b...))
	return hex.EncodeToString(sum[:])
}

func (a *approvals) create(sub, actor, tool string, args map[string]any, summary string) Approval {
	a.mu.Lock()
	defer a.mu.Unlock()
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	now := a.now()
	ap := &Approval{
		ID: "apr_" + hex.EncodeToString(b), Sub: sub, Actor: actor, Tool: tool, Arguments: args,
		Summary: summary, Status: StatusPending, CreatedAt: now, ExpiresAt: now.Add(a.ttl),
		argsHash: hashArgs(tool, args),
	}
	a.m[ap.ID] = ap
	return *ap
}

func (a *approvals) refresh(ap *Approval) {
	if (ap.Status == StatusPending || ap.Status == StatusApproved) && a.now().After(ap.ExpiresAt) {
		ap.Status = StatusExpired
	}
}

func (a *approvals) get(id, sub string) (Approval, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	ap, ok := a.m[id]
	if !ok || ap.Sub != sub {
		return Approval{}, errApprovalNotFound
	}
	a.refresh(ap)
	return *ap, nil
}

func (a *approvals) pending(sub string) []Approval {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []Approval{}
	for _, ap := range a.m {
		a.refresh(ap)
		if ap.Sub == sub && ap.Status == StatusPending {
			out = append(out, *ap)
		}
	}
	return out
}

// decide registra a resposta do usuário a uma confirmação pendente.
func (a *approvals) decide(id, sub string, approve bool) (Approval, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	ap, ok := a.m[id]
	if !ok || ap.Sub != sub {
		return Approval{}, errApprovalNotFound
	}
	a.refresh(ap)
	if ap.Status != StatusPending {
		return *ap, errors.New("confirmação não está pendente: " + ap.Status)
	}
	if approve {
		ap.Status = StatusApproved
	} else {
		ap.Status = StatusRejected
	}
	return *ap, nil
}

// consume gasta uma confirmação aprovada. Ela vale para uma única
// execução, com exatamente os mesmos argumentos.
func (a *approvals) consume(id, sub, tool string, args map[string]any) (Approval, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	ap, ok := a.m[id]
	if !ok || ap.Sub != sub {
		return Approval{}, errApprovalNotFound
	}
	a.refresh(ap)
	if ap.Tool != tool || ap.argsHash != hashArgs(tool, args) {
		return *ap, errApprovalMismatch
	}
	if ap.Status != StatusApproved {
		return *ap, nil
	}
	ap.Status = StatusUsed
	cp := *ap
	cp.Status = StatusApproved // o chamador vê que estava aprovada
	return cp, nil
}

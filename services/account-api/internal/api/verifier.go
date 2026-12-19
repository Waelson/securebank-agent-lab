package api

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Waelson/securebank-agent-lab/services/account-api/internal/audit"
	"github.com/Waelson/securebank-agent-lab/services/account-api/internal/jwt"
)

// Verifier valida um token de acesso e devolve as claims.
type Verifier interface {
	Verify(ctx context.Context, token, traceID string) (jwt.Claims, error)
}

// RemoteVerifier valida localmente (assinatura via JWKS, emissor,
// audiência, expiração) e depois pergunta ao servidor de autorização se
// o token continua ativo, para enxergar revogações.
type RemoteVerifier struct {
	AuthURL      string // ex.: http://auth-server:8082
	Issuer       string
	Audience     string
	ClientID     string
	ClientSecret string
	HTTP         *http.Client
	Now          func() time.Time

	mu        sync.Mutex
	keys      map[string]*rsa.PublicKey
	lastFetch time.Time
}

// Verify implementa Verifier.
func (v *RemoteVerifier) Verify(ctx context.Context, token, traceID string) (jwt.Claims, error) {
	c, err := jwt.Verify(token, func(kid string) (*rsa.PublicKey, error) { return v.key(ctx, kid) }, v.Now())
	if err != nil {
		return nil, err
	}
	if c.String("iss") != v.Issuer {
		return nil, fmt.Errorf("%w: emissor %q", jwt.ErrInvalid, c.String("iss"))
	}
	if !c.HasAudience(v.Audience) {
		return nil, fmt.Errorf("%w: token não é destinado a %s", jwt.ErrInvalid, v.Audience)
	}
	active, err := v.introspect(ctx, token, traceID)
	if err != nil {
		return nil, fmt.Errorf("introspecção falhou: %w", err)
	}
	if !active {
		return nil, ErrInactive
	}
	return c, nil
}

// ErrInactive indica token revogado ou com consentimento revogado.
var ErrInactive = errors.New("token inativo (revogado)")

func (v *RemoteVerifier) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if k, ok := v.keys[kid]; ok {
		return k, nil
	}
	// kid novo (por exemplo, o servidor de autorização reiniciou): busca
	// o JWKS de novo, no máximo uma vez a cada 5 segundos.
	if time.Since(v.lastFetch) < 5*time.Second && v.keys != nil {
		return nil, errors.New("kid desconhecido")
	}
	v.lastFetch = time.Now()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, v.AuthURL+"/.well-known/jwks.json", nil)
	resp, err := v.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var set struct {
		Keys []jwt.JWK `json:"keys"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&set); err != nil {
		return nil, err
	}
	v.keys = map[string]*rsa.PublicKey{}
	for _, k := range set.Keys {
		if pub, err := jwt.ParseJWK(k); err == nil {
			v.keys[k.Kid] = pub
		}
	}
	if k, ok := v.keys[kid]; ok {
		return k, nil
	}
	return nil, errors.New("kid desconhecido")
}

func (v *RemoteVerifier) introspect(ctx context.Context, token, traceID string) (bool, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, v.AuthURL+"/introspect", strings.NewReader(url.Values{"token": {token}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set(audit.TraceHeader, traceID)
	req.SetBasicAuth(v.ClientID, v.ClientSecret)
	resp, err := v.HTTP.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("status %d", resp.StatusCode)
	}
	var out struct {
		Active bool `json:"active"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return false, err
	}
	return out.Active, nil
}

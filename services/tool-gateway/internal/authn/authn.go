// Package authn valida tokens emitidos pelo servidor de autorização:
// assinatura via JWKS, emissor, audiência, tipo e, opcionalmente,
// revogação por introspecção.
package authn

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

	"github.com/Waelson/securebank-agent-lab/services/tool-gateway/internal/audit"
	"github.com/Waelson/securebank-agent-lab/services/tool-gateway/internal/jwt"
)

// ErrInactive indica token revogado.
var ErrInactive = errors.New("token inativo (revogado)")

// Verifier fala com o servidor de autorização.
type Verifier struct {
	AuthURL      string
	Issuer       string
	ClientID     string // cliente confidencial usado na introspecção
	ClientSecret string
	HTTP         *http.Client
	Now          func() time.Time

	mu        sync.Mutex
	keys      map[string]*rsa.PublicKey
	lastFetch time.Time
}

// Expect descreve o que o token precisa ter.
type Expect struct {
	Audience   string
	TokenUse   string
	Introspect bool
}

// Verify valida o token conforme Expect.
func (v *Verifier) Verify(ctx context.Context, token, traceID string, e Expect) (jwt.Claims, error) {
	if token == "" {
		return nil, fmt.Errorf("%w: token ausente", jwt.ErrInvalid)
	}
	c, err := jwt.Verify(token, func(kid string) (*rsa.PublicKey, error) { return v.key(ctx, kid) }, v.Now())
	if err != nil {
		return nil, err
	}
	if c.String("iss") != v.Issuer {
		return nil, fmt.Errorf("%w: emissor %q", jwt.ErrInvalid, c.String("iss"))
	}
	if e.Audience != "" && !c.HasAudience(e.Audience) {
		return nil, fmt.Errorf("%w: audiência incorreta", jwt.ErrInvalid)
	}
	if e.TokenUse != "" && c.String("token_use") != e.TokenUse {
		return nil, fmt.Errorf("%w: esperava token %s", jwt.ErrInvalid, e.TokenUse)
	}
	if e.Introspect {
		active, err := v.post(ctx, "/introspect", token, traceID)
		if err != nil {
			return nil, fmt.Errorf("introspecção falhou: %w", err)
		}
		if !active {
			return nil, ErrInactive
		}
	}
	return c, nil
}

// Revoke gasta um token no servidor de autorização (RFC 7009).
func (v *Verifier) Revoke(ctx context.Context, token, traceID string) error {
	_, err := v.post(ctx, "/revoke", token, traceID)
	return err
}

func (v *Verifier) post(ctx context.Context, path, token, traceID string) (bool, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, v.AuthURL+path, strings.NewReader(url.Values{"token": {token}}.Encode()))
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
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return out.Active, nil
}

func (v *Verifier) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if k, ok := v.keys[kid]; ok {
		return k, nil
	}
	if v.keys != nil && time.Since(v.lastFetch) < 5*time.Second {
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

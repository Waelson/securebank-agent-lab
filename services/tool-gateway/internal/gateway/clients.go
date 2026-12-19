package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Waelson/securebank-agent-lab/services/tool-gateway/internal/audit"
)

const (
	grantTokenExchange = "urn:ietf:params:oauth:grant-type:token-exchange"
	tokenTypeAccess    = "urn:ietf:params:oauth:token-type:access_token"
)

// exchangeResult é a resposta do token exchange.
type exchangeResult struct {
	Token     string
	ExpiresIn int
	// Em caso de recusa:
	Status        int
	Error         string
	Description   string
	MissingScopes []string
}

// exchanger faz o token exchange no servidor de autorização.
type exchanger struct {
	authURL, clientID, clientSecret string
	http                            *http.Client
}

func (e *exchanger) exchange(ctx context.Context, subject, actor, scope, audience, trace string) (exchangeResult, error) {
	form := url.Values{
		"grant_type":         {grantTokenExchange},
		"subject_token":      {subject},
		"subject_token_type": {tokenTypeAccess},
		"actor_token":        {actor},
		"actor_token_type":   {tokenTypeAccess},
		"scope":              {scope},
		"audience":           {audience},
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, e.authURL+"/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set(audit.TraceHeader, trace)
	req.SetBasicAuth(e.clientID, e.clientSecret)
	resp, err := e.http.Do(req)
	if err != nil {
		return exchangeResult{}, err
	}
	defer resp.Body.Close()
	var out struct {
		AccessToken   string   `json:"access_token"`
		ExpiresIn     int      `json:"expires_in"`
		Error         string   `json:"error"`
		Description   string   `json:"error_description"`
		MissingScopes []string `json:"missing_scopes"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return exchangeResult{}, fmt.Errorf("resposta inválida do servidor de autorização: %w", err)
	}
	return exchangeResult{
		Token: out.AccessToken, ExpiresIn: out.ExpiresIn, Status: resp.StatusCode,
		Error: out.Error, Description: out.Description, MissingScopes: out.MissingScopes,
	}, nil
}

// consentScopes lê o consentimento vigente do usuário para o agente.
func (e *exchanger) consentScopes(ctx context.Context, userToken, actor, trace string) ([]string, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, e.authURL+"/consent?client_id="+url.QueryEscape(actor), nil)
	req.Header.Set("Authorization", "Bearer "+userToken)
	req.Header.Set(audit.TraceHeader, trace)
	resp, err := e.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("consentimento: status %d", resp.StatusCode)
	}
	var out struct {
		Scopes []string `json:"scopes"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out.Scopes, nil
}

// accountClient chama a API de conta corrente.
type accountClient struct {
	baseURL string
	http    *http.Client
}

func (a *accountClient) do(ctx context.Context, call apiCall, token, trace string) (int, map[string]any, error) {
	var body *bytes.Reader
	if call.Body != nil {
		b, _ := json.Marshal(call.Body)
		body = bytes.NewReader(b)
	} else {
		body = bytes.NewReader(nil)
	}
	req, _ := http.NewRequestWithContext(ctx, call.Method, a.baseURL+call.Path, body)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(audit.TraceHeader, trace)
	resp, err := a.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out, nil
}

// cachedToken é um token reduzido de leitura guardado até expirar.
type cachedToken struct {
	token string
	exp   time.Time
}

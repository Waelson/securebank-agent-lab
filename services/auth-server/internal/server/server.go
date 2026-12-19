// Package server implementa as rotas HTTP do servidor de autorização.
package server

import (
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Waelson/securebank-agent-lab/services/auth-server/internal/audit"
	"github.com/Waelson/securebank-agent-lab/services/auth-server/internal/jwt"
	"github.com/Waelson/securebank-agent-lab/services/auth-server/internal/store"
)

// Valores fixos do protocolo (RFC 8693).
const (
	GrantTokenExchange = "urn:ietf:params:oauth:grant-type:token-exchange"
	TokenTypeAccess    = "urn:ietf:params:oauth:token-type:access_token"

	// AudienceSecureBank é a audiência dos tokens de usuário e de ator,
	// aceitos só pelo próprio servidor de autorização e pelo gateway.
	AudienceSecureBank = "securebank"
	// AudienceAccountAPI é a audiência padrão do token reduzido.
	AudienceAccountAPI = "account-api"

	// Tipos de token, na claim token_use.
	UseUser      = "user"
	UseActor     = "actor"
	UseDelegated = "delegated"
	UseStepUp    = "step_up"

	// StepUpHeader leva o token de reautenticação nas ações que ampliam
	// poder (consentimento e aprovação de escrita).
	StepUpHeader = "X-Step-Up-Token"
	// StepUpTTL é a validade do token de reautenticação.
	StepUpTTL = 2 * time.Minute
)

// Config reúne os parâmetros do servidor.
type Config struct {
	Issuer      string
	DelegateTTL time.Duration // validade do token reduzido
	SessionTTL  time.Duration // validade dos tokens de usuário e de ator
}

// Server é o servidor de autorização.
type Server struct {
	cfg   Config
	st    *store.Store
	key   *rsa.PrivateKey
	kid   string
	audit *audit.Emitter
	now   func() time.Time
}

// New cria o servidor.
func New(cfg Config, st *store.Store, key *rsa.PrivateKey, kid string, em *audit.Emitter) *Server {
	return &Server{cfg: cfg, st: st, key: key, kid: kid, audit: em, now: time.Now}
}

// SetClock troca o relógio (usado nos testes de expiração).
func (s *Server) SetClock(now func() time.Time) { s.now = now }

// Routes registra as rotas.
func (s *Server) Routes(mux *http.ServeMux) {
	mux.HandleFunc("POST /token", s.handleToken)
	mux.HandleFunc("POST /consent", s.handleGrantConsent)
	mux.HandleFunc("GET /consent", s.handleGetConsent)
	mux.HandleFunc("DELETE /consent", s.handleRevokeConsent)
	mux.HandleFunc("POST /revoke", s.handleRevokeToken)
	mux.HandleFunc("POST /introspect", s.handleIntrospect)
	mux.HandleFunc("GET /.well-known/jwks.json", s.handleJWKS)
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", s.handleMetadata)
}

// ---------- /token ----------

func (s *Server) handleToken(w http.ResponseWriter, r *http.Request) {
	trace := audit.TraceID(w, r)
	if err := r.ParseForm(); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_request", "corpo inválido", nil)
		return
	}
	switch gt := r.PostForm.Get("grant_type"); gt {
	case "password":
		s.passwordGrant(w, r, trace)
	case "client_credentials":
		s.clientCredentialsGrant(w, r, trace)
	case GrantTokenExchange:
		s.tokenExchange(w, r, trace)
	default:
		oauthError(w, http.StatusBadRequest, "unsupported_grant_type", "grant_type não suportado: "+gt, nil)
	}
}

// passwordGrant faz o login do usuário na UI. O grant password está
// descontinuado no OAuth 2.1; aqui ele só simplifica o laboratório.
func (s *Server) passwordGrant(w http.ResponseWriter, r *http.Request, trace string) {
	f := r.PostForm
	if f.Get("client_id") != "securebank-ui" {
		oauthError(w, http.StatusUnauthorized, "invalid_client", "login só pela UI", nil)
		return
	}
	u, ok := s.st.Authenticate(f.Get("username"), f.Get("password"))
	if !ok {
		s.audit.Emit(audit.Event{TraceID: trace, Type: "login", Decision: "denied", Detail: map[string]any{"user": f.Get("username")}})
		oauthError(w, http.StatusBadRequest, "invalid_grant", "usuário ou senha inválidos", nil)
		return
	}
	if f.Get("purpose") == "step_up" {
		s.stepUpGrant(w, u, f.Get("approval_id"), trace)
		return
	}
	scopes := u.Entitlements
	if req := strings.Fields(f.Get("scope")); len(req) > 0 {
		scopes = intersect(req, u.Entitlements)
	}
	now := s.now()
	tok, exp, err := s.issue(jwt.Claims{
		"sub": u.ID, "name": u.Name, "aud": []string{AudienceSecureBank},
		"scope": strings.Join(scopes, " "), "client_id": "securebank-ui", "token_use": UseUser,
	}, now, s.cfg.SessionTTL)
	if err != nil {
		oauthError(w, http.StatusInternalServerError, "server_error", err.Error(), nil)
		return
	}
	s.audit.Emit(audit.Event{TraceID: trace, Type: "login", Decision: "allowed", Detail: map[string]any{"sub": u.ID, "scope": strings.Join(scopes, " ")}})
	writeToken(w, tok, exp.Sub(now), scopes, "")
}

// stepUpGrant emite um token curto, de uso único, que prova que o próprio
// usuário acabou de digitar a senha. O agente carrega o token do usuário
// para fazer o exchange, mas não conhece a senha; por isso toda ação que
// amplia o poder do agente exige este token.
func (s *Server) stepUpGrant(w http.ResponseWriter, u store.User, approvalID, trace string) {
	now := s.now()
	c := jwt.Claims{
		"sub": u.ID, "aud": []string{AudienceSecureBank}, "client_id": "securebank-ui",
		"token_use": UseStepUp, "amr": []string{"pwd"}, "auth_time": now.Unix(),
	}
	if approvalID != "" {
		c["approval_id"] = approvalID
	}
	tok, exp, err := s.issue(c, now, StepUpTTL)
	if err != nil {
		oauthError(w, http.StatusInternalServerError, "server_error", err.Error(), nil)
		return
	}
	s.audit.Emit(audit.Event{TraceID: trace, Type: "step_up", Decision: "allowed", Detail: map[string]any{"sub": u.ID, "approval_id": approvalID}})
	writeToken(w, tok, exp.Sub(now), nil, "")
}

// consumeStepUp valida o token de reautenticação do cabeçalho e o gasta.
func (s *Server) consumeStepUp(r *http.Request, sub string) error {
	tok := r.Header.Get(StepUpHeader)
	if tok == "" {
		return errors.New("reautenticação necessária: envie " + StepUpHeader)
	}
	c, err := s.verify(tok, s.now())
	if err != nil {
		return fmt.Errorf("token de reautenticação inválido: %w", err)
	}
	if c.String("token_use") != UseStepUp || c.String("sub") != sub {
		return errors.New("token de reautenticação não pertence ao usuário")
	}
	s.st.RevokeJTI(c.String("jti"), s.now())
	return nil
}

// clientCredentialsGrant emite o actor token que identifica o agente.
func (s *Server) clientCredentialsGrant(w http.ResponseWriter, r *http.Request, trace string) {
	c, ok := s.clientAuth(r)
	if !ok || c.Kind != store.KindAgent {
		oauthError(w, http.StatusUnauthorized, "invalid_client", "cliente inválido", nil)
		return
	}
	now := s.now()
	tok, exp, err := s.issue(jwt.Claims{
		"sub": c.ID, "aud": []string{AudienceSecureBank}, "client_id": c.ID, "token_use": UseActor,
	}, now, s.cfg.SessionTTL)
	if err != nil {
		oauthError(w, http.StatusInternalServerError, "server_error", err.Error(), nil)
		return
	}
	s.audit.Emit(audit.Event{TraceID: trace, Type: "actor_token", Decision: "allowed", Detail: map[string]any{"client_id": c.ID}})
	writeToken(w, tok, exp.Sub(now), nil, "")
}

// tokenExchange implementa a RFC 8693: troca o token do usuário (subject)
// mais o token do agente (actor) por um token reduzido, com só o escopo
// pedido, sub = usuário, act.sub = agente e validade curta.
func (s *Server) tokenExchange(w http.ResponseWriter, r *http.Request, trace string) {
	ev := audit.Event{TraceID: trace, Type: "token_exchange", Target: "auth-server"}
	deny := func(status int, code, desc string, extra map[string]any) {
		ev.Decision = "denied"
		ev.Detail = merge(map[string]any{"reason": code, "description": desc}, extra)
		s.audit.Emit(ev)
		oauthError(w, status, code, desc, extra)
	}

	c, ok := s.clientAuth(r)
	if !ok || c.Kind != store.KindGateway {
		deny(http.StatusUnauthorized, "invalid_client", "só o gateway pode fazer token exchange", nil)
		return
	}
	f := r.PostForm
	if f.Get("subject_token_type") != TokenTypeAccess || f.Get("actor_token_type") != TokenTypeAccess {
		deny(http.StatusBadRequest, "invalid_request", "subject_token_type e actor_token_type devem ser "+TokenTypeAccess, nil)
		return
	}
	now := s.now()
	subj, err := s.verify(f.Get("subject_token"), now)
	if err != nil {
		deny(http.StatusBadRequest, "invalid_grant", "subject_token: "+err.Error(), nil)
		return
	}
	if subj.String("token_use") != UseUser || !subj.HasAudience(AudienceSecureBank) {
		deny(http.StatusBadRequest, "invalid_grant", "subject_token não é um token de usuário", nil)
		return
	}
	actor, err := s.verify(f.Get("actor_token"), now)
	if err != nil {
		deny(http.StatusBadRequest, "invalid_grant", "actor_token: "+err.Error(), nil)
		return
	}
	if actor.String("token_use") != UseActor {
		deny(http.StatusBadRequest, "invalid_grant", "actor_token não é um token de agente", nil)
		return
	}
	user, agent := subj.String("sub"), actor.String("sub")
	ev.Detail = map[string]any{"sub": user, "act": agent}

	requested := strings.Fields(f.Get("scope"))
	if len(requested) == 0 {
		deny(http.StatusBadRequest, "invalid_scope", "informe o escopo da ferramenta", nil)
		return
	}
	// O usuário não delega o que não tem.
	if missing := minus(requested, subj.Scopes()); len(missing) > 0 {
		deny(http.StatusBadRequest, "invalid_scope", "o usuário não possui estes escopos", map[string]any{"missing_scopes": missing})
		return
	}
	// E o agente só recebe o que o usuário consentiu.
	consent, ok := s.st.ActiveConsent(user, agent)
	if !ok {
		deny(http.StatusForbidden, "consent_required", "não há consentimento ativo do usuário para o agente", map[string]any{"missing_scopes": requested})
		return
	}
	if missing := minus(requested, consent.Scopes); len(missing) > 0 {
		deny(http.StatusForbidden, "consent_required", "escopo fora do consentimento", map[string]any{"missing_scopes": missing})
		return
	}

	audience := f.Get("audience")
	if audience == "" {
		audience = AudienceAccountAPI
	}
	// O token reduzido nunca vive mais que o token do usuário.
	ttl := s.cfg.DelegateTTL
	if left := subj.Expiry().Sub(now); left < ttl {
		ttl = left
	}
	tok, exp, err := s.issue(jwt.Claims{
		"sub": user, "act": map[string]any{"sub": agent}, "aud": []string{audience},
		"scope": strings.Join(requested, " "), "client_id": c.ID, "cid": consent.ID, "token_use": UseDelegated,
	}, now, ttl)
	if err != nil {
		deny(http.StatusInternalServerError, "server_error", err.Error(), nil)
		return
	}
	ev.Decision = "allowed"
	ev.Detail = map[string]any{"sub": user, "act": agent, "scope": strings.Join(requested, " "), "aud": audience, "expires_in": int(exp.Sub(now).Seconds()), "consent_id": consent.ID}
	s.audit.Emit(ev)
	writeToken(w, tok, exp.Sub(now), requested, TokenTypeAccess)
}

// ---------- consentimento ----------

type consentRequest struct {
	ClientID string   `json:"client_id"`
	Scopes   []string `json:"scopes"`
}

// handleGrantConsent registra o consentimento ou soma escopos a ele
// (aprovação just-in-time). Exige o token do usuário e um token de
// reautenticação (step-up), que o agente não consegue obter.
func (s *Server) handleGrantConsent(w http.ResponseWriter, r *http.Request) {
	trace := audit.TraceID(w, r)
	user, ok := s.userFromBearer(w, r)
	if !ok {
		return
	}
	var req consentRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ClientID == "" || len(req.Scopes) == 0 {
		oauthError(w, http.StatusBadRequest, "invalid_request", "informe client_id e scopes", nil)
		return
	}
	if c, ok := s.st.Client(req.ClientID); !ok || c.Kind != store.KindAgent {
		oauthError(w, http.StatusBadRequest, "invalid_request", "client_id não é um agente", nil)
		return
	}
	if missing := minus(req.Scopes, user.Scopes()); len(missing) > 0 {
		oauthError(w, http.StatusForbidden, "insufficient_scope", "o usuário não possui estes escopos", map[string]any{"missing_scopes": missing})
		return
	}
	if err := s.consumeStepUp(r, user.String("sub")); err != nil {
		s.audit.Emit(audit.Event{TraceID: trace, Type: "consent_granted", Decision: "denied", Detail: map[string]any{"sub": user.String("sub"), "reason": err.Error()}})
		oauthError(w, http.StatusUnauthorized, "step_up_required", err.Error(), nil)
		return
	}
	c := s.st.GrantConsent(user.String("sub"), req.ClientID, req.Scopes, s.now())
	s.audit.Emit(audit.Event{TraceID: trace, Type: "consent_granted", Decision: "allowed", Detail: map[string]any{"sub": c.UserID, "client_id": c.ClientID, "added": req.Scopes, "scopes": c.Scopes, "consent_id": c.ID}})
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) handleGetConsent(w http.ResponseWriter, r *http.Request) {
	audit.TraceID(w, r)
	user, ok := s.userFromBearer(w, r)
	if !ok {
		return
	}
	c, ok := s.st.ActiveConsent(user.String("sub"), r.URL.Query().Get("client_id"))
	if !ok {
		oauthError(w, http.StatusNotFound, "not_found", "sem consentimento ativo", nil)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

// handleRevokeConsent revoga o consentimento e, com ele, todo token
// reduzido já emitido a partir dele.
func (s *Server) handleRevokeConsent(w http.ResponseWriter, r *http.Request) {
	trace := audit.TraceID(w, r)
	user, ok := s.userFromBearer(w, r)
	if !ok {
		return
	}
	c, ok := s.st.RevokeConsent(user.String("sub"), r.URL.Query().Get("client_id"), s.now())
	if !ok {
		oauthError(w, http.StatusNotFound, "not_found", "sem consentimento ativo", nil)
		return
	}
	s.audit.Emit(audit.Event{TraceID: trace, Type: "consent_revoked", Decision: "allowed", Detail: map[string]any{"sub": c.UserID, "client_id": c.ClientID, "consent_id": c.ID}})
	writeJSON(w, http.StatusOK, c)
}

// ---------- revogação e introspecção ----------

// handleRevokeToken revoga um token pelo jti (RFC 7009). Responde 200
// mesmo para token desconhecido, como manda a RFC.
func (s *Server) handleRevokeToken(w http.ResponseWriter, r *http.Request) {
	trace := audit.TraceID(w, r)
	_ = r.ParseForm()
	c, err := jwt.Verify(r.PostForm.Get("token"), s.keyFor, s.now())
	if c != nil && (err == nil || errors.Is(err, jwt.ErrExpired)) {
		s.st.RevokeJTI(c.String("jti"), s.now())
		s.audit.Emit(audit.Event{TraceID: trace, Type: "token_revoked", Decision: "allowed", Detail: map[string]any{"jti": c.String("jti"), "sub": c.String("sub")}})
	}
	w.WriteHeader(http.StatusOK)
}

// handleIntrospect diz se um token está ativo (RFC 7662). Exige um
// cliente confidencial, para que não vire um oráculo público.
func (s *Server) handleIntrospect(w http.ResponseWriter, r *http.Request) {
	trace := audit.TraceID(w, r)
	_ = r.ParseForm()
	caller, ok := s.clientAuth(r)
	if !ok || (caller.Kind != store.KindResource && caller.Kind != store.KindGateway) {
		oauthError(w, http.StatusUnauthorized, "invalid_client", "cliente inválido", nil)
		return
	}
	c, err := s.verify(r.PostForm.Get("token"), s.now())
	if err != nil {
		s.audit.Emit(audit.Event{TraceID: trace, Type: "introspect", Decision: "denied", Detail: map[string]any{"reason": err.Error(), "caller": caller.ID}})
		writeJSON(w, http.StatusOK, map[string]any{"active": false})
		return
	}
	resp := map[string]any{
		"active": true, "sub": c.String("sub"), "scope": c.String("scope"), "client_id": c.String("client_id"),
		"aud": c.Audience(), "exp": c["exp"], "iat": c["iat"], "iss": c.String("iss"), "jti": c.String("jti"),
		"token_use": c.String("token_use"),
	}
	if act := c.ActorSub(); act != "" {
		resp["act"] = map[string]any{"sub": act}
	}
	writeJSON(w, http.StatusOK, resp)
}

// ---------- descoberta ----------

func (s *Server) handleJWKS(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"keys": []jwt.JWK{jwt.PublicJWK(&s.key.PublicKey, s.kid)}})
}

func (s *Server) handleMetadata(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                 s.cfg.Issuer,
		"token_endpoint":         s.cfg.Issuer + "/token",
		"revocation_endpoint":    s.cfg.Issuer + "/revoke",
		"introspection_endpoint": s.cfg.Issuer + "/introspect",
		"jwks_uri":               s.cfg.Issuer + "/.well-known/jwks.json",
		"grant_types_supported":  []string{"password", "client_credentials", GrantTokenExchange},
		"scopes_supported":       []string{"saldo:read", "extrato:read", "transferencia:write", "cartao:read"},
	})
}

// ---------- utilitários ----------

func (s *Server) issue(c jwt.Claims, now time.Time, ttl time.Duration) (string, time.Time, error) {
	exp := now.Add(ttl)
	c["iss"] = s.cfg.Issuer
	c["iat"] = now.Unix()
	c["exp"] = exp.Unix()
	c["jti"] = store.NewJTI()
	tok, err := jwt.Sign(c, s.key, s.kid)
	return tok, exp, err
}

func (s *Server) keyFor(kid string) (*rsa.PublicKey, error) {
	if kid != s.kid {
		return nil, errors.New("kid desconhecido")
	}
	return &s.key.PublicKey, nil
}

// verify confere assinatura, emissor, expiração e revogação.
func (s *Server) verify(tok string, now time.Time) (jwt.Claims, error) {
	c, err := jwt.Verify(tok, s.keyFor, now)
	if err != nil {
		return nil, err
	}
	if c.String("iss") != s.cfg.Issuer {
		return nil, errors.New("emissor desconhecido")
	}
	if s.st.JTIRevoked(c.String("jti")) {
		return nil, errors.New("token revogado")
	}
	if cid := c.String("cid"); cid != "" && !s.st.ConsentActive(cid) {
		return nil, errors.New("consentimento revogado")
	}
	return c, nil
}

func (s *Server) userFromBearer(w http.ResponseWriter, r *http.Request) (jwt.Claims, bool) {
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		w.Header().Set("WWW-Authenticate", `Bearer realm="securebank"`)
		oauthError(w, http.StatusUnauthorized, "invalid_token", "token ausente", nil)
		return nil, false
	}
	c, err := s.verify(tok, s.now())
	if err != nil || c.String("token_use") != UseUser {
		w.Header().Set("WWW-Authenticate", `Bearer realm="securebank", error="invalid_token"`)
		oauthError(w, http.StatusUnauthorized, "invalid_token", "token de usuário inválido", nil)
		return nil, false
	}
	return c, true
}

// clientAuth aceita client_secret_basic ou client_secret_post.
func (s *Server) clientAuth(r *http.Request) (store.Client, bool) {
	id, secret, ok := r.BasicAuth()
	if !ok {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	return s.st.AuthenticateClient(id, secret)
}

func writeToken(w http.ResponseWriter, tok string, ttl time.Duration, scopes []string, issuedType string) {
	w.Header().Set("Cache-Control", "no-store")
	resp := map[string]any{"access_token": tok, "token_type": "Bearer", "expires_in": int(ttl.Seconds())}
	if len(scopes) > 0 {
		resp["scope"] = strings.Join(scopes, " ")
	}
	if issuedType != "" {
		resp["issued_token_type"] = issuedType
	}
	writeJSON(w, http.StatusOK, resp)
}

func oauthError(w http.ResponseWriter, status int, code, desc string, extra map[string]any) {
	writeJSON(w, status, merge(map[string]any{"error": code, "error_description": desc}, extra))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func merge(a, b map[string]any) map[string]any {
	for k, v := range b {
		a[k] = v
	}
	return a
}

func intersect(a, b []string) []string {
	out := []string{}
	for _, x := range a {
		if slices.Contains(b, x) {
			out = append(out, x)
		}
	}
	return out
}

// minus devolve os itens de a que não estão em b.
func minus(a, b []string) []string {
	var out []string
	for _, x := range a {
		if !slices.Contains(b, x) {
			out = append(out, x)
		}
	}
	return out
}

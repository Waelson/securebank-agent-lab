package server

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Waelson/securebank-agent-lab/services/auth-server/internal/jwt"
	"github.com/Waelson/securebank-agent-lab/services/auth-server/internal/store"
)

type fixture struct {
	t         *testing.T
	srv       *Server
	h         http.Handler
	now       time.Time
	pass      string
	stepUpTok string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, now: time.Unix(1_800_000_000, 0), pass: store.NewJTI()}
	st := store.New(store.Secrets{Agent: "a", Gateway: "g", AccountAPI: "r", DemoPassword: f.pass})
	f.srv = New(Config{Issuer: "http://auth", DelegateTTL: 60 * time.Second, SessionTTL: 30 * time.Minute}, st, key, "k1", nil)
	f.srv.SetClock(func() time.Time { return f.now })
	mux := http.NewServeMux()
	f.srv.Routes(mux)
	f.h = mux
	return f
}

func (f *fixture) do(method, path string, form url.Values, json_ string, bearer string, basic [2]string) (int, map[string]any) {
	f.t.Helper()
	var body *strings.Reader
	ct := ""
	switch {
	case form != nil:
		body, ct = strings.NewReader(form.Encode()), "application/x-www-form-urlencoded"
	case json_ != "":
		body, ct = strings.NewReader(json_), "application/json"
	default:
		body = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, body)
	if ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	if f.stepUpTok != "" {
		req.Header.Set(StepUpHeader, f.stepUpTok)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if basic[0] != "" {
		req.SetBasicAuth(basic[0], basic[1])
	}
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

var (
	noAuth  = [2]string{}
	gateway = [2]string{"tool-gateway", "g"}
	agent   = [2]string{"securebank-agent", "a"}
	api     = [2]string{"account-api", "r"}
)

func (f *fixture) login(user string) string {
	code, out := f.do("POST", "/token", url.Values{"grant_type": {"password"}, "client_id": {"securebank-ui"}, "username": {user}, "password": {f.pass}}, "", "", noAuth)
	if code != 200 {
		f.t.Fatalf("login %s: %d %v", user, code, out)
	}
	return out["access_token"].(string)
}

func (f *fixture) actor() string {
	code, out := f.do("POST", "/token", url.Values{"grant_type": {"client_credentials"}}, "", "", agent)
	if code != 200 {
		f.t.Fatalf("actor: %d %v", code, out)
	}
	return out["access_token"].(string)
}

func (f *fixture) stepUp(user string) string {
	code, out := f.do("POST", "/token", url.Values{"grant_type": {"password"}, "client_id": {"securebank-ui"}, "username": {user}, "password": {f.pass}, "purpose": {"step_up"}}, "", "", noAuth)
	if code != 200 {
		f.t.Fatalf("step-up %s: %d %v", user, code, out)
	}
	return out["access_token"].(string)
}

// consent faz o consentimento com step-up, como a UI faz.
func (f *fixture) consent(userTok string, scopes ...string) (int, map[string]any) {
	return f.consentWith(userTok, f.stepUp(f.claims(userTok).String("sub")), scopes...)
}

func (f *fixture) consentWith(userTok, stepUp string, scopes ...string) (int, map[string]any) {
	b, _ := json.Marshal(map[string]any{"client_id": "securebank-agent", "scopes": scopes})
	f.stepUpTok = stepUp
	defer func() { f.stepUpTok = "" }()
	return f.do("POST", "/consent", nil, string(b), userTok, noAuth)
}

func (f *fixture) exchange(userTok, actorTok, scope string, client [2]string) (int, map[string]any) {
	return f.do("POST", "/token", url.Values{
		"grant_type":         {GrantTokenExchange},
		"subject_token":      {userTok},
		"subject_token_type": {TokenTypeAccess},
		"actor_token":        {actorTok},
		"actor_token_type":   {TokenTypeAccess},
		"scope":              {scope},
	}, "", "", client)
}

func (f *fixture) claims(tok string) jwt.Claims {
	c, err := jwt.Verify(tok, f.srv.keyFor, f.now)
	if err != nil {
		f.t.Fatal(err)
	}
	return c
}

func TestTokenExchangeReduzEscopo(t *testing.T) {
	f := newFixture(t)
	user, actor := f.login("ana"), f.actor()
	if code, out := f.consent(user, "saldo:read", "extrato:read"); code != 200 {
		t.Fatalf("consent: %d %v", code, out)
	}
	code, out := f.exchange(user, actor, "saldo:read", gateway)
	if code != 200 {
		t.Fatalf("exchange: %d %v", code, out)
	}
	if out["issued_token_type"] != TokenTypeAccess || out["expires_in"].(float64) != 60 {
		t.Errorf("resposta inesperada: %v", out)
	}
	c := f.claims(out["access_token"].(string))
	if c.String("sub") != "ana" || c.ActorSub() != "securebank-agent" || c.String("scope") != "saldo:read" || !c.HasAudience("account-api") || c.String("token_use") != UseDelegated {
		t.Errorf("claims inesperadas: %v", c)
	}
}

func TestTokenExchangeNegaForaDoConsentimento(t *testing.T) {
	f := newFixture(t)
	user, actor := f.login("ana"), f.actor()
	f.consent(user, "saldo:read")

	code, out := f.exchange(user, actor, "extrato:read", gateway)
	if code != 403 || out["error"] != "consent_required" {
		t.Fatalf("esperava 403 consent_required, veio %d %v", code, out)
	}
	if m := out["missing_scopes"].([]any); len(m) != 1 || m[0] != "extrato:read" {
		t.Errorf("missing_scopes: %v", m)
	}

	// Aprovação just-in-time: soma o escopo ao mesmo consentimento.
	_, c1 := f.consent(user, "extrato:read")
	if code, out := f.exchange(user, actor, "extrato:read", gateway); code != 200 {
		t.Fatalf("depois do JIT: %d %v", code, out)
	}
	if scopes := c1["scopes"].([]any); len(scopes) != 2 {
		t.Errorf("consentimento deveria ter 2 escopos: %v", scopes)
	}
}

func TestTokenExchangeRegras(t *testing.T) {
	f := newFixture(t)
	ana, bruno, actor := f.login("ana"), f.login("bruno"), f.actor()
	f.consent(ana, "saldo:read")

	if code, out := f.exchange(ana, actor, "saldo:read", agent); code != 401 {
		t.Errorf("agente não pode fazer exchange: %d %v", code, out)
	}
	if code, out := f.exchange(ana, ana, "saldo:read", gateway); code != 400 {
		t.Errorf("actor_token precisa ser do agente: %d %v", code, out)
	}
	if code, out := f.exchange(actor, actor, "saldo:read", gateway); code != 400 {
		t.Errorf("subject_token precisa ser de usuário: %d %v", code, out)
	}
	if code, out := f.consent(bruno, "transferencia:write"); code != 403 {
		t.Errorf("bruno não tem transferencia:write para consentir: %d %v", code, out)
	}
	if code, out := f.exchange(bruno, actor, "transferencia:write", gateway); code != 400 || out["error"] != "invalid_scope" {
		t.Errorf("usuário não delega o que não tem: %d %v", code, out)
	}
}

func TestExpiracaoERevogacao(t *testing.T) {
	f := newFixture(t)
	user, actor := f.login("ana"), f.actor()
	f.consent(user, "saldo:read")
	_, out := f.exchange(user, actor, "saldo:read", gateway)
	delegated := out["access_token"].(string)

	introspect := func() bool {
		_, o := f.do("POST", "/introspect", url.Values{"token": {delegated}}, "", "", api)
		return o["active"] == true
	}
	if !introspect() {
		t.Fatal("token recém-emitido deveria estar ativo")
	}
	if code, _ := f.do("POST", "/introspect", url.Values{"token": {delegated}}, "", "", noAuth); code != 401 {
		t.Error("introspecção sem cliente deveria ser 401")
	}

	f.now = f.now.Add(61 * time.Second)
	if introspect() {
		t.Error("token deveria ter expirado")
	}
	f.now = f.now.Add(-61 * time.Second)

	if code, o := f.do("DELETE", "/consent?client_id=securebank-agent", nil, "", user, noAuth); code != 200 {
		t.Fatalf("revogar: %d %v", code, o)
	}
	if introspect() {
		t.Error("token derivado de consentimento revogado deveria estar inativo")
	}
	if code, o := f.exchange(user, actor, "saldo:read", gateway); code != 403 {
		t.Errorf("exchange após revogação: %d %v", code, o)
	}
	_, novo := f.consent(user, "saldo:read")
	if introspect() {
		t.Error("um novo consentimento não reativa tokens antigos")
	}
	if novo["consent_id"] == "" {
		t.Error("novo consentimento sem id")
	}
}

func TestRevogarTokenPeloJTI(t *testing.T) {
	f := newFixture(t)
	user := f.login("ana")
	if code, _ := f.do("POST", "/revoke", url.Values{"token": {user}}, "", "", noAuth); code != 200 {
		t.Fatal("revoke deveria responder 200")
	}
	if code, _ := f.consent(user, "saldo:read"); code != 401 {
		t.Errorf("token revogado não deveria autenticar: %d", code)
	}
}

func TestLoginInvalido(t *testing.T) {
	f := newFixture(t)
	code, out := f.do("POST", "/token", url.Values{"grant_type": {"password"}, "client_id": {"securebank-ui"}, "username": {"ana"}, "password": {f.pass + "x"}}, "", "", noAuth)
	if code != 400 || out["error"] != "invalid_grant" {
		t.Errorf("%d %v", code, out)
	}
}

func TestConsentimentoExigeStepUp(t *testing.T) {
	f := newFixture(t)
	ana, bruno := f.login("ana"), f.login("bruno")

	// O agente tem o token do usuário, mas sem a senha não consegue step-up.
	if code, out := f.consentWith(ana, "", "saldo:read"); code != 401 || out["error"] != "step_up_required" {
		t.Errorf("sem step-up: %d %v", code, out)
	}
	if code, _ := f.consentWith(ana, ana, "saldo:read"); code != 401 {
		t.Error("token de usuário não serve como step-up")
	}
	if code, _ := f.consentWith(ana, f.stepUp("bruno"), "saldo:read"); code != 401 {
		t.Error("step-up de outro usuário não serve")
	}
	_ = bruno

	su := f.stepUp("ana")
	if code, out := f.consentWith(ana, su, "saldo:read"); code != 200 {
		t.Fatalf("com step-up: %d %v", code, out)
	}
	if code, _ := f.consentWith(ana, su, "extrato:read"); code != 401 {
		t.Error("step-up é de uso único")
	}
	if code, _ := f.exchange(su, f.actor(), "saldo:read", gateway); code != 400 {
		t.Error("step-up não serve como subject_token")
	}
}

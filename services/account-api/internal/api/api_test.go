package api

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Waelson/securebank-agent-lab/services/account-api/internal/bank"
	"github.com/Waelson/securebank-agent-lab/services/account-api/internal/jwt"
)

// fakeAuth simula o servidor de autorização: JWKS e introspecção.
type fakeAuth struct {
	key     *rsa.PrivateKey
	revoked map[string]bool
	seq     int
}

func (f *fakeAuth) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/.well-known/jwks.json":
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []jwt.JWK{jwt.PublicJWK(&f.key.PublicKey, "k1")}})
	case "/introspect":
		if id, secret, _ := r.BasicAuth(); id != "account-api" || secret != "s" {
			w.WriteHeader(401)
			return
		}
		_ = r.ParseForm()
		_ = json.NewEncoder(w).Encode(map[string]any{"active": !f.revoked[r.PostForm.Get("token")]})
	default:
		w.WriteHeader(404)
	}
}

func setup(t *testing.T) (*fakeAuth, http.Handler) {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	fa := &fakeAuth{key: k, revoked: map[string]bool{}}
	auth := httptest.NewServer(fa)
	t.Cleanup(auth.Close)
	v := &RemoteVerifier{AuthURL: auth.URL, Issuer: "http://auth", Audience: "account-api", ClientID: "account-api", ClientSecret: "s", HTTP: auth.Client(), Now: time.Now}
	mux := http.NewServeMux()
	New(bank.New(time.Now), v, nil).Routes(mux)
	return fa, mux
}

func (f *fakeAuth) token(t *testing.T, sub, scope string, aud string, ttl time.Duration) string {
	t.Helper()
	f.seq++
	tok, err := jwt.Sign(jwt.Claims{"jti": f.seq, "iss": "http://auth", "sub": sub, "aud": []string{aud}, "scope": scope, "act": map[string]any{"sub": "securebank-agent"}, "exp": time.Now().Add(ttl).Unix()}, f.key, "k1")
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func call(h http.Handler, method, path, tok, body string) (int, map[string]any) {
	req := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(context.Background())
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestSaldoComTokenReduzido(t *testing.T) {
	fa, h := setup(t)
	code, out := call(h, "GET", "/accounts/ana/balance", fa.token(t, "ana", "saldo:read", "account-api", time.Minute), "")
	if code != 200 || out["saldo"] != "5230.75" {
		t.Fatalf("%d %v", code, out)
	}
}

func TestValidacoes(t *testing.T) {
	fa, h := setup(t)
	revoked := fa.token(t, "ana", "saldo:read", "account-api", time.Minute)
	fa.revoked[revoked] = true

	cases := []struct {
		name, path, tok string
		want            int
		err             string
	}{
		{"sem token", "/accounts/ana/balance", "", 401, "invalid_token"},
		{"escopo errado", "/accounts/ana/statement", fa.token(t, "ana", "saldo:read", "account-api", time.Minute), 403, "insufficient_scope"},
		{"conta de outro", "/accounts/bruno/balance", fa.token(t, "ana", "saldo:read", "account-api", time.Minute), 403, "insufficient_scope"},
		{"audiência errada", "/accounts/ana/balance", fa.token(t, "ana", "saldo:read", "securebank", time.Minute), 401, "invalid_token"},
		{"expirado", "/accounts/ana/balance", fa.token(t, "ana", "saldo:read", "account-api", -time.Second), 401, "invalid_token"},
		{"revogado", "/accounts/ana/balance", revoked, 401, "invalid_token"},
	}
	for _, c := range cases {
		code, out := call(h, "GET", c.path, c.tok, "")
		if code != c.want || out["error"] != c.err {
			t.Errorf("%s: esperava %d %s, veio %d %v", c.name, c.want, c.err, code, out)
		}
	}
}

func TestExtratoETransferencia(t *testing.T) {
	fa, h := setup(t)
	code, out := call(h, "GET", "/accounts/ana/statement?limit=3", fa.token(t, "ana", "extrato:read", "account-api", time.Minute), "")
	if code != 200 || len(out["lancamentos"].([]any)) != 3 || out["cpf"] == "" {
		t.Fatalf("extrato: %d %v", code, out)
	}
	tok := fa.token(t, "ana", "transferencia:write", "account-api", time.Minute)
	code, out = call(h, "POST", "/accounts/ana/transfers", tok, `{"valor":"200.00","conta_destino":"9999-9"}`)
	if code != 201 || out["saldo"] != "5030.75" {
		t.Fatalf("transferência: %d %v", code, out)
	}
	if code, out = call(h, "POST", "/accounts/ana/transfers", tok, `{"valor":"999999","conta_destino":"9999-9"}`); code != 422 {
		t.Errorf("saldo insuficiente: %d %v", code, out)
	}
}

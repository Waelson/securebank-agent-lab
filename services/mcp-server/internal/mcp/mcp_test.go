package mcp

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Waelson/securebank-agent-lab/services/mcp-server/internal/authn"
	"github.com/Waelson/securebank-agent-lab/services/mcp-server/internal/jwt"
)

type env struct {
	h          http.Handler
	user, act  string
	gotApprove string
}

func setup(t *testing.T) *env {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{}
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []jwt.JWK{jwt.PublicJWK(&k.PublicKey, "k1")}})
	}))
	t.Cleanup(auth.Close)
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(ActorHeader) == "" || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			t.Error("o MCP deve repassar os dois tokens")
		}
		switch {
		case r.URL.Path == "/tools":
			_ = json.NewEncoder(w).Encode(map[string]any{"tools": []map[string]any{{"name": "consultar_saldo", "scope": "saldo:read", "inputSchema": map[string]any{"type": "object"}}, {"name": "realizar_transferencia", "scope": "transferencia:write", "write": true}}})
		case r.URL.Path == "/tools/consultar_saldo/invoke":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "result": map[string]any{"saldo": "10.00"}})
		case r.URL.Path == "/tools/realizar_transferencia/invoke":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			e.gotApprove, _ = body["approval_id"].(string)
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "confirmation_required", "approval_id": "apr_1", "message": "aguardando"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(gw.Close)
	sign := func(c jwt.Claims) string {
		c["iss"], c["aud"], c["exp"] = "http://auth", []string{"securebank"}, time.Now().Add(time.Minute).Unix()
		s, _ := jwt.Sign(c, k, "k1")
		return s
	}
	e.user = sign(jwt.Claims{"sub": "ana", "token_use": "user"})
	e.act = sign(jwt.Claims{"sub": "securebank-agent", "token_use": "actor"})
	s := &Server{GatewayURL: gw.URL, HTTP: gw.Client(), Verifier: &authn.Verifier{AuthURL: auth.URL, Issuer: "http://auth", HTTP: auth.Client(), Now: time.Now}}
	mux := http.NewServeMux()
	s.Routes(mux)
	e.h = mux
	return e
}

func (e *env) rpc(t *testing.T, body string, user, act, origin string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest("POST", "/mcp", strings.NewReader(body))
	if user != "" {
		req.Header.Set("Authorization", "Bearer "+user)
	}
	if act != "" {
		req.Header.Set(ActorHeader, act)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestEntrada(t *testing.T) {
	e := setup(t)
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	if code, _ := e.rpc(t, list, "", "", ""); code != 401 {
		t.Errorf("sem token: %d", code)
	}
	if code, _ := e.rpc(t, list, e.act, e.act, ""); code != 401 {
		t.Errorf("token de ator como usuário: %d", code)
	}
	if code, _ := e.rpc(t, list, e.user, "", ""); code != 401 {
		t.Errorf("sem actor token: %d", code)
	}
	if code, _ := e.rpc(t, list, e.user, e.act, "http://evil.example"); code != 403 {
		t.Errorf("origem estranha: %d", code)
	}
	if code, _ := e.rpc(t, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, e.user, e.act, ""); code != 202 {
		t.Errorf("notificação: %d", code)
	}
}

func TestFerramentas(t *testing.T) {
	e := setup(t)
	_, out := e.rpc(t, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`, e.user, e.act, "")
	if out["result"].(map[string]any)["protocolVersion"] != "2025-03-26" {
		t.Errorf("negociação de versão: %v", out)
	}
	_, out = e.rpc(t, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, e.user, e.act, "")
	tools := out["result"].(map[string]any)["tools"].([]any)
	tr := tools[1].(map[string]any)["annotations"].(map[string]any)
	if len(tools) != 2 || tr["destructiveHint"] != true || tr["readOnlyHint"] != false {
		t.Errorf("tools/list: %v", tools)
	}
	_, out = e.rpc(t, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"consultar_saldo","arguments":{}}}`, e.user, e.act, "")
	if res := out["result"].(map[string]any); res["isError"] != false {
		t.Errorf("tools/call ok: %v", res)
	}
	_, out = e.rpc(t, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"realizar_transferencia","arguments":{},"_meta":{"securebank/approval_id":"apr_1"}}}`, e.user, e.act, "")
	res := out["result"].(map[string]any)
	if res["isError"] != true || res["structuredContent"].(map[string]any)["status"] != "confirmation_required" || e.gotApprove != "apr_1" {
		t.Errorf("confirmação: %v (approval repassado: %q)", res, e.gotApprove)
	}
	_, out = e.rpc(t, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"nao_existe"}}`, e.user, e.act, "")
	if out["error"].(map[string]any)["code"].(float64) != -32602 {
		t.Errorf("ferramenta desconhecida: %v", out)
	}
	_, out = e.rpc(t, `{"jsonrpc":"2.0","id":6,"method":"resources/list"}`, e.user, e.act, "")
	if out["error"].(map[string]any)["code"].(float64) != -32601 {
		t.Errorf("método desconhecido: %v", out)
	}
}

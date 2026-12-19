// Package api implementa as rotas HTTP da API de conta corrente.
package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Waelson/securebank-agent-lab/services/account-api/internal/audit"
	"github.com/Waelson/securebank-agent-lab/services/account-api/internal/bank"
	"github.com/Waelson/securebank-agent-lab/services/account-api/internal/jwt"
)

// Escopos exigidos por rota.
const (
	ScopeBalance   = "saldo:read"
	ScopeStatement = "extrato:read"
	ScopeTransfer  = "transferencia:write"
)

// API é a API de conta corrente.
type API struct {
	bank     *bank.Bank
	verifier Verifier
	audit    *audit.Emitter
}

// New cria a API.
func New(b *bank.Bank, v Verifier, em *audit.Emitter) *API {
	return &API{bank: b, verifier: v, audit: em}
}

// Routes registra as rotas.
func (a *API) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /accounts/{id}/balance", a.protect(ScopeBalance, a.balance))
	mux.HandleFunc("GET /accounts/{id}/statement", a.protect(ScopeStatement, a.statement))
	mux.HandleFunc("POST /accounts/{id}/transfers", a.protect(ScopeTransfer, a.transfer))
}

type handler func(w http.ResponseWriter, r *http.Request, c jwt.Claims, trace string)

// protect valida o token de novo, mesmo vindo do gateway: assinatura,
// emissor, audiência, expiração, revogação, escopo e dono da conta.
func (a *API) protect(scope string, next handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		trace := audit.TraceID(w, r)
		ev := audit.Event{TraceID: trace, Type: "api_request", Detail: map[string]any{"method": r.Method, "path": r.URL.Path, "required_scope": scope}}
		deny := func(status int, code, desc string) {
			ev.Decision = "denied"
			ev.Detail["reason"] = code
			ev.Detail["description"] = desc
			a.audit.Emit(ev)
			hdr := `Bearer realm="account-api", error="` + code + `"`
			if code == "insufficient_scope" {
				hdr += `, scope="` + scope + `"`
			}
			w.Header().Set("WWW-Authenticate", hdr)
			writeJSON(w, status, map[string]string{"error": code, "error_description": desc})
		}

		tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || tok == "" {
			deny(http.StatusUnauthorized, "invalid_token", "token ausente")
			return
		}
		c, err := a.verifier.Verify(r.Context(), tok, trace)
		switch {
		case errors.Is(err, jwt.ErrExpired):
			deny(http.StatusUnauthorized, "invalid_token", "token expirado")
			return
		case errors.Is(err, ErrInactive):
			deny(http.StatusUnauthorized, "invalid_token", "token revogado")
			return
		case err != nil:
			deny(http.StatusUnauthorized, "invalid_token", err.Error())
			return
		}
		ev.Detail["sub"] = c.String("sub")
		ev.Detail["act"] = c.ActorSub()
		ev.Detail["scope"] = c.String("scope")
		if !c.HasScope(scope) {
			deny(http.StatusForbidden, "insufficient_scope", "o token não tem o escopo "+scope)
			return
		}
		// Um token só dá acesso à conta do próprio usuário.
		if c.String("sub") != r.PathValue("id") {
			deny(http.StatusForbidden, "insufficient_scope", "o token não pertence ao titular da conta")
			return
		}
		ev.Decision = "allowed"
		a.audit.Emit(ev)
		next(w, r, c, trace)
	}
}

type accountRef struct {
	Agencia string `json:"agencia"`
	Numero  string `json:"numero"`
}

type txView struct {
	ID          string `json:"id"`
	Data        string `json:"data"`
	Descricao   string `json:"descricao"`
	Valor       string `json:"valor"`
	Contraparte string `json:"contraparte"`
}

func view(t bank.Transaction) txView {
	return txView{ID: t.ID, Data: t.Date.Format(time.RFC3339), Descricao: t.Description, Valor: bank.FormatBRL(t.Amount), Contraparte: t.Counterpart}
}

func (a *API) balance(w http.ResponseWriter, r *http.Request, _ jwt.Claims, _ string) {
	acc, err := a.bank.Get(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found", "error_description": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"conta":   accountRef{acc.Branch, acc.Number},
		"titular": acc.Holder,
		"saldo":   bank.FormatBRL(acc.Balance),
		"moeda":   "BRL",
	})
}

func (a *API) statement(w http.ResponseWriter, r *http.Request, _ jwt.Claims, _ string) {
	acc, err := a.bank.Get(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found", "error_description": err.Error()})
		return
	}
	limit := 10
	if l, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && l > 0 && l <= 50 {
		limit = l
	}
	txs := acc.Txs
	if len(txs) > limit {
		txs = txs[len(txs)-limit:]
	}
	out := make([]txView, 0, len(txs))
	for i := len(txs) - 1; i >= 0; i-- { // mais recente primeiro
		out = append(out, view(txs[i]))
	}
	// A API devolve CPF e conta completos, como um sistema real faria;
	// quem mascara antes de chegar ao modelo é o gateway.
	writeJSON(w, http.StatusOK, map[string]any{
		"conta":       accountRef{acc.Branch, acc.Number},
		"titular":     acc.Holder,
		"cpf":         acc.CPF,
		"saldo":       bank.FormatBRL(acc.Balance),
		"lancamentos": out,
	})
}

type transferRequest struct {
	Valor        string `json:"valor"`
	ContaDestino string `json:"conta_destino"`
	Descricao    string `json:"descricao"`
}

func (a *API) transfer(w http.ResponseWriter, r *http.Request, c jwt.Claims, trace string) {
	var req transferRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request", "error_description": "JSON inválido"})
		return
	}
	cents, err := bank.ParseBRL(req.Valor)
	if err != nil || cents == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request", "error_description": "valor inválido"})
		return
	}
	tx, bal, err := a.bank.Transfer(r.PathValue("id"), req.ContaDestino, cents, req.Descricao)
	ev := audit.Event{TraceID: trace, Type: "transfer", Detail: map[string]any{"sub": c.String("sub"), "act": c.ActorSub(), "valor": bank.FormatBRL(cents), "conta_destino": req.ContaDestino}}
	if err != nil {
		status := http.StatusUnprocessableEntity
		if errors.Is(err, bank.ErrNotFound) {
			status = http.StatusNotFound
		}
		ev.Decision = "denied"
		ev.Detail["reason"] = err.Error()
		a.audit.Emit(ev)
		writeJSON(w, status, map[string]string{"error": "transfer_failed", "error_description": err.Error()})
		return
	}
	ev.Decision = "allowed"
	ev.Detail["transacao"] = tx.ID
	a.audit.Emit(ev)
	writeJSON(w, http.StatusCreated, map[string]any{"transacao": view(tx), "saldo": bank.FormatBRL(bal)})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

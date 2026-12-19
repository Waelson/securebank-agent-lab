// Package store guarda em memória usuários, clientes, consentimentos e
// tokens revogados do servidor de autorização. Os dados são fictícios.
package store

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"slices"
	"sort"
	"sync"
	"time"
)

// Tipos de cliente OAuth do laboratório.
const (
	KindPublic   = "public"   // UI: sem segredo, só faz login do usuário
	KindAgent    = "agent"    // agente: client_credentials para o actor token
	KindGateway  = "gateway"  // gateway: único autorizado a fazer token exchange
	KindResource = "resource" // API de conta: introspecção
)

// User é um correntista fictício.
type User struct {
	ID           string
	Name         string
	PasswordHash [32]byte // SHA-256; a senha em texto nunca fica no código
	Entitlements []string // escopos que o usuário pode conceder
}

// Client é um cliente OAuth.
type Client struct {
	ID     string
	Secret string
	Kind   string
}

// Consent é o que o usuário permitiu ao agente.
type Consent struct {
	ID        string    `json:"consent_id"`
	UserID    string    `json:"user_id"`
	ClientID  string    `json:"client_id"`
	Scopes    []string  `json:"scopes"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Revoked   bool      `json:"revoked"`
}

// Store é seguro para uso concorrente.
type Store struct {
	mu         sync.RWMutex
	users      map[string]User
	clients    map[string]Client
	active     map[string]*Consent // chave usuário|cliente, só o consentimento vigente
	byID       map[string]*Consent
	revokedJTI map[string]time.Time
}

// Secrets são os segredos dos clientes confidenciais e a senha dos
// usuários de demonstração, todos vindos de variáveis de ambiente.
type Secrets struct {
	Agent, Gateway, AccountAPI string
	DemoPassword               string
}

// New cria o store com os dados fictícios do laboratório.
func New(s Secrets) *Store {
	pw := sha256.Sum256([]byte(s.DemoPassword))
	all := []string{"saldo:read", "extrato:read", "transferencia:write", "cartao:read"}
	st := &Store{
		users: map[string]User{
			"ana":   {ID: "ana", Name: "Ana Souza", PasswordHash: pw, Entitlements: all},
			"bruno": {ID: "bruno", Name: "Bruno Lima", PasswordHash: pw, Entitlements: []string{"saldo:read", "extrato:read"}},
		},
		clients: map[string]Client{
			"securebank-ui":    {ID: "securebank-ui", Kind: KindPublic},
			"securebank-agent": {ID: "securebank-agent", Secret: s.Agent, Kind: KindAgent},
			"tool-gateway":     {ID: "tool-gateway", Secret: s.Gateway, Kind: KindGateway},
			"account-api":      {ID: "account-api", Secret: s.AccountAPI, Kind: KindResource},
		},
		active:     map[string]*Consent{},
		byID:       map[string]*Consent{},
		revokedJTI: map[string]time.Time{},
	}
	return st
}

// Authenticate confere usuário e senha.
func (s *Store) Authenticate(username, password string) (User, bool) {
	u, ok := s.users[username]
	h := sha256.Sum256([]byte(password))
	if !ok || password == "" || subtle.ConstantTimeCompare(u.PasswordHash[:], h[:]) != 1 {
		return User{}, false
	}
	return u, true
}

// User devolve um usuário pelo id.
func (s *Store) User(id string) (User, bool) {
	u, ok := s.users[id]
	return u, ok
}

// AuthenticateClient confere client_id e client_secret de um cliente confidencial.
func (s *Store) AuthenticateClient(id, secret string) (Client, bool) {
	c, ok := s.clients[id]
	if !ok || c.Kind == KindPublic || subtle.ConstantTimeCompare([]byte(c.Secret), []byte(secret)) != 1 {
		return Client{}, false
	}
	return c, true
}

// Client devolve um cliente pelo id.
func (s *Store) Client(id string) (Client, bool) {
	c, ok := s.clients[id]
	return c, ok
}

// GrantConsent soma escopos ao consentimento vigente, ou cria um novo.
// É usado no consentimento inicial e na aprovação just-in-time.
func (s *Store) GrantConsent(userID, clientID string, scopes []string, now time.Time) *Consent {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := userID + "|" + clientID
	c, ok := s.active[key]
	if !ok {
		c = &Consent{ID: "cns_" + randomID(), UserID: userID, ClientID: clientID, CreatedAt: now}
		s.active[key] = c
		s.byID[c.ID] = c
	}
	for _, sc := range scopes {
		if !slices.Contains(c.Scopes, sc) {
			c.Scopes = append(c.Scopes, sc)
		}
	}
	sort.Strings(c.Scopes)
	c.UpdatedAt = now
	cp := *c
	return &cp
}

// ActiveConsent devolve o consentimento vigente, se houver.
func (s *Store) ActiveConsent(userID, clientID string) (*Consent, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c, ok := s.active[userID+"|"+clientID]
	if !ok {
		return nil, false
	}
	cp := *c
	return &cp, true
}

// RevokeConsent revoga o consentimento vigente. Todo token derivado dele
// (claim cid) deixa de ser aceito, e um novo consentimento recebe outro id.
func (s *Store) RevokeConsent(userID, clientID string, now time.Time) (*Consent, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := userID + "|" + clientID
	c, ok := s.active[key]
	if !ok {
		return nil, false
	}
	c.Revoked = true
	c.UpdatedAt = now
	delete(s.active, key)
	cp := *c
	return &cp, true
}

// ConsentActive diz se o consentimento com o id existe e não foi revogado.
func (s *Store) ConsentActive(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c, ok := s.byID[id]
	return ok && !c.Revoked
}

// RevokeJTI revoga um token específico.
func (s *Store) RevokeJTI(jti string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revokedJTI[jti] = now
}

// JTIRevoked diz se o token foi revogado.
func (s *Store) JTIRevoked(jti string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.revokedJTI[jti]
	return ok
}

func randomID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// NewJTI cria um identificador único de token.
func NewJTI() string { return randomID() }

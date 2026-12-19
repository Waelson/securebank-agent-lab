// Package jwt implementa o mínimo de JWT (RFC 7519) assinado com RS256.
//
// A implementação é deliberadamente pequena e usa só a biblioteca padrão,
// para que o laboratório mostre exatamente o que é assinado e verificado.
package jwt

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
)

var (
	// ErrInvalid indica token malformado ou com assinatura inválida.
	ErrInvalid = errors.New("token inválido")
	// ErrExpired indica token com exp no passado.
	ErrExpired = errors.New("token expirado")
)

var b64 = base64.RawURLEncoding

// Claims guarda as claims de um token.
type Claims map[string]any

type header struct {
	Alg string `json:"alg"`
	Typ string `json:"typ"`
	Kid string `json:"kid"`
}

// Sign assina as claims com RS256.
func Sign(c Claims, key *rsa.PrivateKey, kid string) (string, error) {
	hb, err := json.Marshal(header{Alg: "RS256", Typ: "JWT", Kid: kid})
	if err != nil {
		return "", err
	}
	cb, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	signing := b64.EncodeToString(hb) + "." + b64.EncodeToString(cb)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signing + "." + b64.EncodeToString(sig), nil
}

// KeyFunc devolve a chave pública para o kid do cabeçalho.
type KeyFunc func(kid string) (*rsa.PublicKey, error)

// Verify confere formato, algoritmo, assinatura e expiração.
func Verify(token string, keyFor KeyFunc, now time.Time) (Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, ErrInvalid
	}
	hb, err := b64.DecodeString(parts[0])
	if err != nil {
		return nil, ErrInvalid
	}
	var h header
	if err := json.Unmarshal(hb, &h); err != nil {
		return nil, ErrInvalid
	}
	// Só RS256: recusa "none" e qualquer troca de algoritmo.
	if h.Alg != "RS256" {
		return nil, fmt.Errorf("%w: algoritmo %q não aceito", ErrInvalid, h.Alg)
	}
	pub, err := keyFor(h.Kid)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	sig, err := b64.DecodeString(parts[2])
	if err != nil {
		return nil, ErrInvalid
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], sig); err != nil {
		return nil, fmt.Errorf("%w: assinatura não confere", ErrInvalid)
	}
	cb, err := b64.DecodeString(parts[1])
	if err != nil {
		return nil, ErrInvalid
	}
	var c Claims
	if err := json.Unmarshal(cb, &c); err != nil {
		return nil, ErrInvalid
	}
	exp, ok := c["exp"].(float64)
	if !ok {
		return nil, fmt.Errorf("%w: sem exp", ErrInvalid)
	}
	if now.Unix() >= int64(exp) {
		return c, ErrExpired
	}
	return c, nil
}

// String devolve uma claim de texto.
func (c Claims) String(k string) string {
	s, _ := c[k].(string)
	return s
}

// Scopes devolve a claim scope separada por espaços.
func (c Claims) Scopes() []string {
	return strings.Fields(c.String("scope"))
}

// HasScope diz se o token tem o escopo.
func (c Claims) HasScope(s string) bool {
	for _, v := range c.Scopes() {
		if v == s {
			return true
		}
	}
	return false
}

// Audience devolve aud como lista, aceitando texto ou lista.
func (c Claims) Audience() []string {
	switch v := c["aud"].(type) {
	case string:
		return []string{v}
	case []any:
		out := make([]string, 0, len(v))
		for _, x := range v {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// HasAudience diz se aud contém o valor.
func (c Claims) HasAudience(a string) bool {
	for _, v := range c.Audience() {
		if v == a {
			return true
		}
	}
	return false
}

// Expiry devolve exp como time.Time.
func (c Claims) Expiry() time.Time {
	exp, _ := c["exp"].(float64)
	return time.Unix(int64(exp), 0)
}

// ActorSub devolve act.sub (RFC 8693, seção 4.1), ou vazio.
func (c Claims) ActorSub() string {
	act, _ := c["act"].(map[string]any)
	s, _ := act["sub"].(string)
	return s
}

// JWK é uma chave pública RSA no formato JSON Web Key (RFC 7517).
type JWK struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	Alg string `json:"alg"`
	N   string `json:"n"`
	E   string `json:"e"`
}

// PublicJWK converte a chave pública para JWK.
func PublicJWK(pub *rsa.PublicKey, kid string) JWK {
	return JWK{
		Kty: "RSA", Kid: kid, Use: "sig", Alg: "RS256",
		N: b64.EncodeToString(pub.N.Bytes()),
		E: b64.EncodeToString(big.NewInt(int64(pub.E)).Bytes()),
	}
}

// ParseJWK converte uma JWK de volta para chave pública.
func ParseJWK(k JWK) (*rsa.PublicKey, error) {
	if k.Kty != "RSA" {
		return nil, fmt.Errorf("kty %q não suportado", k.Kty)
	}
	nb, err := b64.DecodeString(k.N)
	if err != nil {
		return nil, err
	}
	eb, err := b64.DecodeString(k.E)
	if err != nil {
		return nil, err
	}
	return &rsa.PublicKey{N: new(big.Int).SetBytes(nb), E: int(new(big.Int).SetBytes(eb).Int64())}, nil
}

// DecodeSegment decodifica um trecho base64url do token.
func DecodeSegment(s string) ([]byte, error) { return b64.DecodeString(s) }

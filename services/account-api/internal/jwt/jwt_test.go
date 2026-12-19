package jwt

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
)

func key(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestSignVerify(t *testing.T) {
	k := key(t)
	now := time.Now()
	tok, err := Sign(Claims{"sub": "ana", "scope": "saldo:read extrato:read", "aud": []string{"account-api"}, "exp": now.Add(time.Minute).Unix(), "act": map[string]any{"sub": "agent"}}, k, "k1")
	if err != nil {
		t.Fatal(err)
	}
	c, err := Verify(tok, func(string) (*rsa.PublicKey, error) { return &k.PublicKey, nil }, now)
	if err != nil {
		t.Fatal(err)
	}
	if c.String("sub") != "ana" || !c.HasScope("extrato:read") || c.HasScope("transferencia:write") || !c.HasAudience("account-api") || c.ActorSub() != "agent" {
		t.Fatalf("claims inesperadas: %v", c)
	}
}

func TestVerifyRejeita(t *testing.T) {
	k, outra := key(t), key(t)
	now := time.Now()
	kf := func(string) (*rsa.PublicKey, error) { return &k.PublicKey, nil }

	exp, _ := Sign(Claims{"exp": now.Add(-time.Second).Unix()}, k, "k1")
	if _, err := Verify(exp, kf, now); !errors.Is(err, ErrExpired) {
		t.Errorf("expirado: esperava ErrExpired, veio %v", err)
	}

	alheio, _ := Sign(Claims{"exp": now.Add(time.Minute).Unix()}, outra, "k1")
	if _, err := Verify(alheio, kf, now); !errors.Is(err, ErrInvalid) {
		t.Errorf("assinatura de outra chave: esperava ErrInvalid, veio %v", err)
	}

	ok, _ := Sign(Claims{"sub": "ana", "exp": now.Add(time.Minute).Unix()}, k, "k1")
	parts := strings.Split(ok, ".")
	none := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`)) + "." + parts[1] + "."
	if _, err := Verify(none, kf, now); !errors.Is(err, ErrInvalid) {
		t.Errorf("alg none: esperava ErrInvalid, veio %v", err)
	}

	adulterado := parts[0] + "." + base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"bruno","exp":9999999999}`)) + "." + parts[2]
	if _, err := Verify(adulterado, kf, now); !errors.Is(err, ErrInvalid) {
		t.Errorf("payload adulterado: esperava ErrInvalid, veio %v", err)
	}
}

func TestJWKRoundTrip(t *testing.T) {
	k := key(t)
	pub, err := ParseJWK(PublicJWK(&k.PublicKey, "k1"))
	if err != nil {
		t.Fatal(err)
	}
	if !pub.Equal(&k.PublicKey) {
		t.Fatal("chave diferente após JWK")
	}
}

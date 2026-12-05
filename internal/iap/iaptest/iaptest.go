// Package iaptest stands in for Identity-Aware Proxy in tests: it serves a
// key set and signs the assertions IAP would put on requests.
package iaptest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/noi/sibot/internal/iap"
)

type IAP struct {
	t   *testing.T
	key *ecdsa.PrivateKey
	srv *httptest.Server
}

func New(t *testing.T) *IAP {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	p := &IAP{t: t, key: k}
	p.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		b, _ := k.PublicKey.Bytes()
		enc := base64.RawURLEncoding.EncodeToString
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{
			{"kty": "EC", "crv": "P-256", "alg": "ES256", "kid": "test", "x": enc(b[1:33]), "y": enc(b[33:])},
		}})
	}))
	t.Cleanup(p.srv.Close)
	return p
}

// Verifier checks assertions for audience against this IAP's keys.
func (p *IAP) Verifier(audience string) *iap.Verifier {
	v, err := iap.New(iap.Config{Audience: audience, KeysURL: p.srv.URL})
	if err != nil {
		p.t.Fatal(err)
	}
	return v
}

// Assertion is what IAP would send for email to the service with audience.
func (p *IAP) Assertion(audience, email string) string {
	enc := func(v any) string {
		raw, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(raw)
	}
	now := time.Now()
	in := enc(map[string]string{"alg": "ES256", "kid": "test", "typ": "JWT"}) + "." + enc(map[string]any{
		"iss": iap.Issuer, "aud": audience, "sub": "accounts.google.com:" + email, "email": email,
		"iat": now.Unix(), "exp": now.Add(10 * time.Minute).Unix(),
	})
	digest := sha256.Sum256([]byte(in))
	r, s, err := ecdsa.Sign(rand.Reader, p.key, digest[:])
	if err != nil {
		p.t.Fatal(err)
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return in + "." + base64.RawURLEncoding.EncodeToString(sig)
}

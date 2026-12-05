package iap

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const aud = "/projects/123456789/locations/asia-northeast1/services/sibot-admin"

type signer struct {
	kid string
	key *ecdsa.PrivateKey
}

func newSigner(t *testing.T, kid string) signer {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return signer{kid: kid, key: k}
}

func (s signer) jwk(t *testing.T) map[string]string {
	t.Helper()
	b, err := s.key.PublicKey.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	enc := base64.RawURLEncoding.EncodeToString
	return map[string]string{"kty": "EC", "crv": "P-256", "alg": "ES256", "use": "sig", "kid": s.kid, "x": enc(b[1:33]), "y": enc(b[33:])}
}

func (s signer) sign(t *testing.T, hdr map[string]string, c map[string]any) string {
	t.Helper()
	enc := func(v any) string {
		raw, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(raw)
	}
	in := enc(hdr) + "." + enc(c)
	digest := sha256.Sum256([]byte(in))
	r, sv, err := ecdsa.Sign(rand.Reader, s.key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	sv.FillBytes(sig[32:])
	return in + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func keyServer(t *testing.T, fetches *atomic.Int32, signers ...*signer) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fetches.Add(1)
		var keys []map[string]string
		for _, s := range signers {
			keys = append(keys, s.jwk(t))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": keys})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestVerify(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	good := newSigner(t, "k1")
	other := newSigner(t, "k1")
	var fetches atomic.Int32
	srv := keyServer(t, &fetches, &good)
	v, err := New(Config{Audience: aud, KeysURL: srv.URL, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	hdr := map[string]string{"alg": "ES256", "kid": "k1", "typ": "JWT"}
	claims := func(mod func(map[string]any)) map[string]any {
		c := map[string]any{
			"iss": Issuer, "aud": aud, "sub": "accounts.google.com:1234", "email": "alice@example.com",
			"iat": now.Add(-time.Minute).Unix(), "exp": now.Add(9 * time.Minute).Unix(),
		}
		if mod != nil {
			mod(c)
		}
		return c
	}

	id, err := v.Verify(ctx, good.sign(t, hdr, claims(nil)))
	if err != nil || id != (Identity{Email: "alice@example.com", Subject: "accounts.google.com:1234"}) {
		t.Fatalf("Verify = %+v, %v", id, err)
	}
	for name, tok := range map[string]string{
		"other key":       other.sign(t, hdr, claims(nil)),
		"other audience":  good.sign(t, hdr, claims(func(c map[string]any) { c["aud"] = "/projects/1/apps/x" })),
		"other issuer":    good.sign(t, hdr, claims(func(c map[string]any) { c["iss"] = "https://accounts.google.com" })),
		"expired":         good.sign(t, hdr, claims(func(c map[string]any) { c["exp"] = now.Add(-time.Minute).Unix() })),
		"issued later":    good.sign(t, hdr, claims(func(c map[string]any) { c["iat"] = now.Add(time.Minute).Unix() })),
		"no email":        good.sign(t, hdr, claims(func(c map[string]any) { delete(c, "email") })),
		"alg none":        good.sign(t, map[string]string{"alg": "none", "kid": "k1"}, claims(nil)),
		"HS256":           good.sign(t, map[string]string{"alg": "HS256", "kid": "k1"}, claims(nil)),
		"unknown key":     good.sign(t, map[string]string{"alg": "ES256", "kid": "k9"}, claims(nil)),
		"not a JWT":       "abc",
		"empty":           "",
		"tampered claims": tamper(good.sign(t, hdr, claims(nil)), claims(func(c map[string]any) { c["email"] = "mallory@example.com" })),
		"truncated sig":   good.sign(t, hdr, claims(nil))[:100],
	} {
		if _, err := v.Verify(ctx, tok); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	if _, err := v.Verify(ctx, good.sign(t, hdr, claims(func(c map[string]any) { c["exp"] = now.Add(-20 * time.Second).Unix() }))); err != nil {
		t.Errorf("expired within the skew: %v", err)
	}
	// The unknown kid fetched again once; within a minute it doesn't again.
	if n := fetches.Load(); n != 1 {
		t.Errorf("fetched keys %d times, want 1", n)
	}
	now = now.Add(2 * time.Minute)
	_, _ = v.Verify(ctx, good.sign(t, map[string]string{"alg": "ES256", "kid": "k9"}, claims(nil)))
	if n := fetches.Load(); n != 2 {
		t.Errorf("fetched keys %d times after a minute, want 2", n)
	}
}

func tamper(tok string, c map[string]any) string {
	raw, _ := json.Marshal(c)
	parts := strings.SplitN(tok, ".", 3)
	return parts[0] + "." + base64.RawURLEncoding.EncodeToString(raw) + "." + parts[2]
}

func TestCloudRunAudience(t *testing.T) {
	if got := CloudRunAudience("123456789", "asia-northeast1", "sibot-admin"); got != aud {
		t.Errorf("CloudRunAudience = %q", got)
	}
}

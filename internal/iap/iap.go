// Package iap verifies the JWT that Identity-Aware Proxy puts on each request
// it lets through (x-goog-iap-jwt-assertion), so a service behind IAP can
// trust who the user is, and refuse a request that didn't come through IAP.
//
// https://cloud.google.com/iap/docs/signed-headers-howto
package iap

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Header carries IAP's signed JWT.
const Header = "X-Goog-Iap-Jwt-Assertion"

const (
	Issuer = "https://cloud.google.com/iap"
	// KeysURL serves IAP's public keys as a JWK set. They rotate.
	KeysURL = "https://www.gstatic.com/iap/verify/public_key-jwk"
	// skew is how far IAP's clock and this one may disagree.
	skew = 30 * time.Second
	// keysTTL is how long fetched keys are used before fetching again;
	// an unknown key ID fetches sooner, at most once per keysMinRefresh.
	keysTTL        = 6 * time.Hour
	keysMinRefresh = time.Minute
)

// CloudRunAudience is the aud IAP signs for a Cloud Run service it fronts
// directly, without a load balancer.
func CloudRunAudience(projectNumber, region, service string) string {
	return "/projects/" + projectNumber + "/locations/" + region + "/services/" + service
}

// Identity is who IAP let through.
type Identity struct {
	// Email is the user's (or service account's) email.
	Email string
	// Subject is IAP's stable ID for the user ("accounts.google.com:…").
	Subject string
}

var ErrInvalid = errors.New("iap: invalid assertion")

type Verifier struct {
	audience string
	keysURL  string
	client   *http.Client
	now      func() time.Time

	mu      sync.Mutex
	keys    map[string]*ecdsa.PublicKey
	fetched time.Time
}

type Config struct {
	// Audience is the aud to require; see CloudRunAudience.
	Audience string
	// KeysURL defaults to KeysURL; HTTPClient to one with a timeout; Now
	// to time.Now.
	KeysURL    string
	HTTPClient *http.Client
	Now        func() time.Time
}

func New(cfg Config) (*Verifier, error) {
	if cfg.Audience == "" {
		return nil, errors.New("iap: empty audience")
	}
	v := &Verifier{audience: cfg.Audience, keysURL: cfg.KeysURL, client: cfg.HTTPClient, now: cfg.Now}
	if v.keysURL == "" {
		v.keysURL = KeysURL
	}
	if v.client == nil {
		v.client = &http.Client{Timeout: 10 * time.Second}
	}
	if v.now == nil {
		v.now = time.Now
	}
	return v, nil
}

type header struct {
	Alg string `json:"alg"`
	Kid string `json:"kid"`
}

type claims struct {
	Iss   string `json:"iss"`
	Aud   string `json:"aud"`
	Sub   string `json:"sub"`
	Email string `json:"email"`
	Exp   int64  `json:"exp"`
	Iat   int64  `json:"iat"`
}

// Verify checks the assertion's ES256 signature against IAP's keys, its
// issuer, audience and times, and says who it is for.
func (v *Verifier) Verify(ctx context.Context, assertion string) (Identity, error) {
	parts := strings.Split(assertion, ".")
	if len(parts) != 3 {
		return Identity{}, fmt.Errorf("%w: not a JWT", ErrInvalid)
	}
	var h header
	if err := decodePart(parts[0], &h); err != nil {
		return Identity{}, fmt.Errorf("%w: header: %w", ErrInvalid, err)
	}
	if h.Alg != "ES256" {
		return Identity{}, fmt.Errorf("%w: alg %q, want ES256", ErrInvalid, h.Alg)
	}
	key, err := v.key(ctx, h.Kid)
	if err != nil {
		return Identity{}, err
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(sig) != 64 {
		return Identity{}, fmt.Errorf("%w: malformed signature", ErrInvalid)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	r, s := new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])
	if !ecdsa.Verify(key, digest[:], r, s) {
		return Identity{}, fmt.Errorf("%w: bad signature", ErrInvalid)
	}
	var c claims
	if err := decodePart(parts[1], &c); err != nil {
		return Identity{}, fmt.Errorf("%w: claims: %w", ErrInvalid, err)
	}
	now := v.now()
	switch {
	case c.Iss != Issuer:
		return Identity{}, fmt.Errorf("%w: issuer %q", ErrInvalid, c.Iss)
	case c.Aud != v.audience:
		return Identity{}, fmt.Errorf("%w: audience %q, want %q", ErrInvalid, c.Aud, v.audience)
	case now.After(time.Unix(c.Exp, 0).Add(skew)):
		return Identity{}, fmt.Errorf("%w: expired", ErrInvalid)
	case now.Add(skew).Before(time.Unix(c.Iat, 0)):
		return Identity{}, fmt.Errorf("%w: issued in the future", ErrInvalid)
	case c.Email == "" || c.Sub == "":
		return Identity{}, fmt.Errorf("%w: no email or subject", ErrInvalid)
	}
	return Identity{Email: c.Email, Subject: c.Sub}, nil
}

func decodePart(s string, v any) error {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}

// key returns the key with the ID, fetching the set when it is stale or
// doesn't have it.
func (v *Verifier) key(ctx context.Context, kid string) (*ecdsa.PublicKey, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	now := v.now()
	if k, ok := v.keys[kid]; ok && now.Sub(v.fetched) < keysTTL {
		return k, nil
	}
	if v.keys == nil || now.Sub(v.fetched) >= keysMinRefresh {
		keys, err := v.fetch(ctx)
		if err != nil {
			if k, ok := v.keys[kid]; ok {
				return k, nil
			}
			return nil, fmt.Errorf("iap: fetch keys: %w", err)
		}
		v.keys, v.fetched = keys, now
	}
	if k, ok := v.keys[kid]; ok {
		return k, nil
	}
	return nil, fmt.Errorf("%w: unknown key %q", ErrInvalid, kid)
}

type jwkSet struct {
	Keys []struct {
		Kty string `json:"kty"`
		Crv string `json:"crv"`
		Kid string `json:"kid"`
		X   string `json:"x"`
		Y   string `json:"y"`
	} `json:"keys"`
}

func (v *Verifier) fetch(ctx context.Context) (map[string]*ecdsa.PublicKey, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.keysURL, nil)
	if err != nil {
		return nil, err
	}
	res, err := v.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", v.keysURL, res.Status)
	}
	var set jwkSet
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&set); err != nil {
		return nil, err
	}
	keys := map[string]*ecdsa.PublicKey{}
	for _, k := range set.Keys {
		if k.Kty != "EC" || k.Crv != "P-256" {
			continue
		}
		x, errX := base64.RawURLEncoding.DecodeString(k.X)
		y, errY := base64.RawURLEncoding.DecodeString(k.Y)
		if errX != nil || errY != nil || len(x) != 32 || len(y) != 32 {
			continue
		}
		pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), append(append([]byte{4}, x...), y...))
		if err != nil {
			continue
		}
		keys[k.Kid] = pub
	}
	if len(keys) == 0 {
		return nil, errors.New("no P-256 keys in the set")
	}
	return keys, nil
}

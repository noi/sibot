package github

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/noi/sibot/internal/client/repo"
)

func testKey(t *testing.T) (*rsa.PrivateKey, []byte) {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return k, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)})
}

var now = time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)

type recorded struct {
	method, path, auth string
	body               map[string]any
}

func stub(t *testing.T, key *rsa.PrivateKey) (*Client, func() []recorded) {
	t.Helper()
	var (
		mu   sync.Mutex
		reqs []recorded
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		reqs = append(reqs, recorded{r.Method, r.URL.Path, r.Header.Get("Authorization"), body})
		mu.Unlock()
		if r.Header.Get("X-GitHub-Api-Version") == "" {
			t.Errorf("%s: no API version", r.URL.Path)
		}
		auth := r.Header.Get("Authorization")
		if strings.HasPrefix(auth, "Bearer ") && !validJWT(t, key, strings.TrimPrefix(auth, "Bearer ")) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"message":"A JSON web token could not be decoded"}`)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /app":
			_, _ = io.WriteString(w, `{"id":42,"slug":"sibot-acme"}`)
		case "GET /app/installations":
			_, _ = io.WriteString(w, `[{"id":7,"account":{"login":"acme","type":"Organization"},"permissions":{"contents":"write","metadata":"read"}}]`)
		case "POST /app/installations/7/access_tokens":
			_, _ = io.WriteString(w, `{"token":"ghs_scoped","expires_at":"2026-11-29T10:00:00Z"}`)
		case "GET /installation/repositories":
			_, _ = io.WriteString(w, `{"repositories":[{"full_name":"acme/web"},{"full_name":"acme/api"}]}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"message":"Not Found"}`)
		}
	}))
	t.Cleanup(srv.Close)
	return New(Config{BaseURL: srv.URL, Now: func() time.Time { return now }}), func() []recorded {
		mu.Lock()
		defer mu.Unlock()
		return append([]recorded(nil), reqs...)
	}
}

func validJWT(t *testing.T, key *rsa.PrivateKey, jwt string) bool {
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		return false
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, sum[:], sig) != nil {
		return false
	}
	raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var c struct {
		Iat, Exp int64
		Iss      string
	}
	_ = json.Unmarshal(raw, &c)
	if c.Iss != "42" || c.Iat > now.Unix() || c.Exp-c.Iat > 600 {
		t.Errorf("claims = %+v", c)
	}
	return true
}

func TestApp(t *testing.T) {
	key, pemKey := testKey(t)
	c, reqs := stub(t, key)
	ctx := context.Background()
	cr := repo.Credentials{AppID: 42, PrivateKey: pemKey}

	app, err := c.GetApp(ctx, cr)
	if err != nil || app != (repo.App{ID: 42, Slug: "sibot-acme"}) {
		t.Fatalf("GetApp = %+v, %v", app, err)
	}
	insts, err := c.ListInstallations(ctx, cr)
	want := []repo.Installation{{ID: 7, Account: "acme", AccountType: "Organization", Contents: repo.Write, Repositories: []string{"acme/web", "acme/api"}}}
	if err != nil || !reflect.DeepEqual(insts, want) {
		t.Errorf("ListInstallations = %+v, %v", insts, err)
	}
	// Listing repositories uses a token that can only read metadata.
	for _, r := range reqs() {
		if r.path == "/app/installations/7/access_tokens" {
			if perms, _ := r.body["permissions"].(map[string]any); !reflect.DeepEqual(perms, map[string]any{"metadata": "read"}) {
				t.Errorf("listing token permissions = %v", perms)
			}
		}
		if r.path == "/installation/repositories" && r.auth != "token ghs_scoped" {
			t.Errorf("repositories listed with %q", r.auth)
		}
	}

	tok, err := c.CreateToken(ctx, cr, 7, []string{"acme/web"}, repo.Read)
	if err != nil || tok.Value != "ghs_scoped" || !tok.ExpiresAt.Equal(time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("CreateToken = %+v, %v", tok, err)
	}
	last := reqs()[len(reqs())-1]
	wantBody := map[string]any{"repositories": []any{"web"}, "permissions": map[string]any{"contents": "read", "metadata": "read"}}
	if !reflect.DeepEqual(last.body, wantBody) {
		t.Errorf("token request = %v, want %v", last.body, wantBody)
	}
	if _, err := c.CreateToken(ctx, cr, 7, nil, repo.Read); err == nil {
		t.Error("token for no repositories (which would mean all of them): no error")
	}
}

func TestBadKey(t *testing.T) {
	key, _ := testKey(t)
	_, other := testKey(t)
	c, _ := stub(t, key)
	if _, err := c.GetApp(context.Background(), repo.Credentials{AppID: 42, PrivateKey: other}); !errors.Is(err, repo.ErrBadKey) {
		t.Errorf("wrong key: err = %v, want ErrBadKey", err)
	}
	for _, bad := range []string{"", "not a key", "-----BEGIN RSA PRIVATE KEY-----\nAAAA\n-----END RSA PRIVATE KEY-----\n"} {
		if err := ParseKey([]byte(bad)); !errors.Is(err, repo.ErrBadKey) {
			t.Errorf("ParseKey(%q): err = %v", bad, err)
		}
	}
}

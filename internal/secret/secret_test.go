package secret

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mustKey(t *testing.T) *Key {
	t.Helper()
	k, err := Parse(Generate())
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestSealOpen(t *testing.T) {
	k := mustKey(t)
	sealed := k.Seal([]byte("xoxb-123"), "bot/1/slack_bot_token")
	if bytes.Contains(sealed, []byte("xoxb-123")) {
		t.Fatal("plaintext visible in sealed value")
	}
	got, err := k.Open(sealed, "bot/1/slack_bot_token")
	if err != nil || string(got) != "xoxb-123" {
		t.Fatalf("Open = %q, %v", got, err)
	}
	if again := k.Seal([]byte("xoxb-123"), "bot/1/slack_bot_token"); bytes.Equal(again, sealed) {
		t.Error("two seals of the same value are identical; the nonce isn't random")
	}
}

func TestOpenRejects(t *testing.T) {
	k := mustKey(t)
	sealed := k.Seal([]byte("xoxb-123"), "bot/1/slack_bot_token")

	if _, err := k.Open(sealed, "bot/2/slack_bot_token"); !errors.Is(err, ErrCorrupt) {
		t.Errorf("other aad: err = %v, want ErrCorrupt", err)
	}
	if _, err := mustKey(t).Open(sealed, "bot/1/slack_bot_token"); !errors.Is(err, ErrWrongKey) {
		t.Errorf("other key: err = %v, want ErrWrongKey", err)
	}
	flipped := bytes.Clone(sealed)
	flipped[len(flipped)-1] ^= 1
	if _, err := k.Open(flipped, "bot/1/slack_bot_token"); !errors.Is(err, ErrCorrupt) {
		t.Errorf("tampered: err = %v, want ErrCorrupt", err)
	}
	for _, bad := range [][]byte{nil, {version}, sealed[:10]} {
		if _, err := k.Open(bad, "bot/1/slack_bot_token"); !errors.Is(err, ErrCorrupt) {
			t.Errorf("Open(%x): err = %v, want ErrCorrupt", bad, err)
		}
	}
}

func TestParse(t *testing.T) {
	text := Generate()
	a, err := Parse(text + "\n")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := Parse(text)
	if a.ID() != b.ID() || len(a.ID()) != 2*idSize {
		t.Errorf("IDs %q and %q, want equal and %d hex digits", a.ID(), b.ID(), 2*idSize)
	}
	if mustKey(t).ID() == a.ID() {
		t.Error("two generated keys share an ID")
	}
	for _, bad := range []string{"", "not base64!", "c2hvcnQ="} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("Parse(%q): no error", bad)
		}
	}
}

func TestLoad(t *testing.T) {
	ctx := context.Background()
	text := Generate()
	path := filepath.Join(t.TempDir(), "master.key")
	if err := os.WriteFile(path, []byte(text+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const version = "projects/p/secrets/sibot-master-key/versions/latest"
	var asked []string
	access := func(_ context.Context, name string) ([]byte, error) {
		asked = append(asked, name)
		if name != version {
			return nil, errors.New("not found")
		}
		return []byte(text + "\n"), nil
	}
	want, _ := Parse(text)
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

	for name, vars := range map[string]map[string]string{
		"file":           {EnvKeyFile: path},
		"inline":         {EnvKey: text},
		"Secret Manager": {EnvKeySecret: version},
	} {
		k, err := Load(ctx, env(vars), access)
		if err != nil || k.ID() != want.ID() {
			t.Errorf("%s: Load = %v, %v", name, k, err)
		}
	}
	if len(asked) != 1 {
		t.Errorf("Secret Manager asked for %v, want only the Secret Manager case", asked)
	}
	if _, err := Load(ctx, env(nil), access); !errors.Is(err, ErrNoKey) {
		t.Errorf("unset: err = %v, want ErrNoKey", err)
	}
	for _, both := range []map[string]string{
		{EnvKeyFile: path, EnvKey: text},
		{EnvKeyFile: path, EnvKeySecret: version},
		{EnvKey: text, EnvKeySecret: version},
	} {
		if _, err := Load(ctx, env(both), access); err == nil || !strings.Contains(err.Error(), "set only one") {
			t.Errorf("%v: err = %v", both, err)
		}
	}
	if _, err := Load(ctx, env(map[string]string{EnvKeyFile: path + ".missing"}), access); err == nil {
		t.Error("missing file: no error")
	}
	if _, err := Load(ctx, env(map[string]string{EnvKeySecret: "projects/p/secrets/other/versions/1"}), access); err == nil || !strings.Contains(err.Error(), "Secret Manager") {
		t.Errorf("missing secret: err = %v", err)
	}
}

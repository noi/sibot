package gcp

import (
	"context"
	"encoding/base64"
	"fmt"
	"hash/crc32"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/api/option"
)

func TestAccessSecretVersion(t *testing.T) {
	const name = "projects/my-project/secrets/sibot-master-key/versions/latest"
	payload := []byte("c2VjcmV0\n")
	crc := int64(crc32.Checksum(payload, crc32.MakeTable(crc32.Castagnoli)))
	var crcField = fmt.Sprintf(`"%d"`, crc)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/"+name+":access" {
			http.Error(w, `{"error":{"code":404,"message":"not found"}}`, http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"name":%q,"payload":{"data":%q,"dataCrc32c":%s}}`,
			"projects/123/secrets/sibot-master-key/versions/3", base64.StdEncoding.EncodeToString(payload), crcField)
	}))
	defer srv.Close()
	sm := SecretManager{opts: []option.ClientOption{option.WithEndpoint(srv.URL + "/"), option.WithoutAuthentication()}}
	ctx := context.Background()

	got, err := sm.AccessSecretVersion(ctx, name)
	if err != nil || string(got) != string(payload) {
		t.Errorf("AccessSecretVersion = %q, %v", got, err)
	}
	if _, err := sm.AccessSecretVersion(ctx, "projects/my-project/secrets/other/versions/1"); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("a missing secret: err = %v", err)
	}
	crcField = `"1"`
	if _, err := sm.AccessSecretVersion(ctx, name); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Errorf("a corrupt payload: err = %v", err)
	}
	for _, bad := range []string{"sibot-master-key", "projects/p/secrets/s", "projects/p/secrets/s/versions/"} {
		if _, err := sm.AccessSecretVersion(ctx, bad); err == nil || !strings.Contains(err.Error(), "want projects/") {
			t.Errorf("%q: err = %v", bad, err)
		}
	}
}

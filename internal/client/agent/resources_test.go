package agent

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestCloudConfig(t *testing.T) {
	for _, tt := range []struct {
		n    Networking
		want string
	}{
		{
			Networking{Type: Limited},
			`{"type":"cloud","networking":{"type":"limited","allowed_hosts":[],"allow_package_managers":false,"allow_mcp_servers":false}}`,
		},
		{
			Networking{Type: Limited, AllowedHosts: []string{"api.github.com"}, AllowPackageManagers: true},
			`{"type":"cloud","networking":{"type":"limited","allowed_hosts":["api.github.com"],"allow_package_managers":true,"allow_mcp_servers":false}}`,
		},
		{
			Networking{Type: Unrestricted, AllowedHosts: []string{"ignored.example"}},
			`{"type":"cloud","networking":{"type":"unrestricted","allow_package_managers":false,"allow_mcp_servers":false}}`,
		},
	} {
		got := CloudConfig(tt.n)
		if string(got) != tt.want {
			t.Errorf("CloudConfig(%+v)\n got %s\nwant %s", tt.n, got, tt.want)
		}
		back, err := ParseNetworking(got)
		if err != nil {
			t.Fatal(err)
		}
		if tt.n.Type == Unrestricted {
			tt.n.AllowedHosts = nil
		}
		if tt.n.AllowedHosts == nil && back.AllowedHosts != nil && len(back.AllowedHosts) == 0 {
			back.AllowedHosts = nil
		}
		if !reflect.DeepEqual(back, tt.n) {
			t.Errorf("round trip: %+v, want %+v", back, tt.n)
		}
	}
	for _, bad := range []string{`{}`, `{"type":"self_hosted"}`, `{"type":"cloud","networking":{"type":"open"}}`, `nope`} {
		if _, err := ParseNetworking(json.RawMessage(bad)); err == nil {
			t.Errorf("ParseNetworking(%s): no error", bad)
		}
	}
}

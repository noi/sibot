package strictyaml_test

import (
	"testing"

	"github.com/noi/sibot/internal/strictyaml"
)

type doc struct {
	A int `yaml:"a"`
}

func TestUnmarshal(t *testing.T) {
	tests := []struct {
		in      string
		want    int
		wantErr bool
	}{
		{"a: 1\n", 1, false},
		{"", 0, false},
		{"# only a comment\n", 0, false},
		{"---\na: 2\n", 2, false},
		{"b: 1\n", 0, true},
		{"a: 1\n---\na: 2\n", 0, true},
		{"a: [1\n", 0, true},
		{"a: 1\na: 2\n", 0, true},
	}
	for _, tt := range tests {
		var d doc
		err := strictyaml.Unmarshal([]byte(tt.in), &d)
		if (err != nil) != tt.wantErr || (!tt.wantErr && d.A != tt.want) {
			t.Errorf("Unmarshal(%q) = %+v, %v", tt.in, d, err)
		}
	}
}

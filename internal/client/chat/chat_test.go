package chat

import "testing"

func TestCompareTS(t *testing.T) {
	for _, tt := range []struct {
		a, b string
		want int
	}{
		{"1700000000.000100", "1700000000.000200", -1},
		{"1700000000.000200", "1700000000.000100", 1},
		{"999999999.900000", "1700000000.000100", -1},
		{"1700000000.000100", "1700000000.000100", 0},
	} {
		if got := CompareTS(tt.a, tt.b); got != tt.want {
			t.Errorf("CompareTS(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
	}
}

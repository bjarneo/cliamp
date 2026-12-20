package audioinfo

import "testing"

func TestParseDuration(t *testing.T) {
	tests := []struct {
		in   string
		want int
	}{
		{"NaN", 0},
		{"Inf", 0},
		{"+Inf", 0},
		{"-Inf", 0},
		{"-1", 0},
		{"0", 0},
		{"", 0},
		{"N/A", 0},
		{"12.5\n", 12},
		{"2147483647", 2147483647},
		{"2147483647.9", 0},
		{"2147483648", 0},
		{"1e30", 0},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			if got := parseDuration(tt.in); got != tt.want {
				t.Fatalf("parseDuration(%q) = %d, want %d", tt.in, got, tt.want)
			}
		})
	}
}

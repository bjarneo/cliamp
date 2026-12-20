package resolve

import "testing"

func TestParseISODurationSeconds(t *testing.T) {
	tests := []struct {
		input string
		want  int
	}{
		{"PT1H2M3S", 3723},
		{"PT45M", 2700},
		{"PT90S", 90},
		{"PT0S", 0},
		{"", 0},
		{"P1D", 0},
		{"PT2147483647S", 2147483647},
		{"PT2147483648S", 0},
		{"PT596523H", 2147482800},
		{"PT596524H", 0},
		{"PT35791394M", 2147483640},
		{"PT35791395M", 0},
		{"PT596523H14M7S", 2147483647},
		{"PT596523H14M8S", 0},
		{"PT5124095576030432H", 0},
		{"PT9223372036854775807S", 0},
		{"PT99999999999999999999S", 0},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			if got := parseISODurationSeconds(tt.input); got != tt.want {
				t.Errorf("parseISODurationSeconds(%q) = %d, want %d", tt.input, got, tt.want)
			}
		})
	}
}

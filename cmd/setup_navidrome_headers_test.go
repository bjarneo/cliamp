package cmd

import (
	"strings"
	"testing"

	"github.com/bjarneo/cliamp/config"
)

func TestNavidromeHeadersSetupText(t *testing.T) {
	const secret = "SECRET-VALUE"
	tests := []struct {
		name       string
		headers    map[string]string
		wantDetail string
		wantHint   string
	}{
		{"no table", nil, "", ""},
		{"empty table", map[string]string{}, "", ""},
		{
			"one header",
			map[string]string{"X-Secret-Name": secret},
			"Headers: 1 in [navidrome.headers], sent to this server",
			"[navidrome.headers] has 1 header. cliamp sends them to this server. Remove the table if they are for another server.",
		},
		{
			"two headers",
			map[string]string{"X-A": secret, "X-B": secret},
			"Headers: 2 in [navidrome.headers], sent to this server",
			"[navidrome.headers] has 2 headers. cliamp sends them to this server. Remove the table if they are for another server.",
		},
	}
	var spec providerSpec
	for _, p := range providers() {
		if p.key == "navidrome" {
			spec = p
		}
	}
	if spec.resultHint == nil {
		t.Fatal("navidrome spec has no resultHint")
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config.Config{}
			cfg.Navidrome = config.NavidromeConfig{URL: "u", User: "a", Password: "p", Headers: tt.headers}
			if got := navidromeHeadersDetail(cfg); got != tt.wantDetail {
				t.Errorf("detail = %q, want %q", got, tt.wantDetail)
			}
			if got := spec.resultHint(cfg); got != tt.wantHint {
				t.Errorf("hint = %q, want %q", got, tt.wantHint)
			}
			all := strings.Join(spec.statusDetails(cfg, nil), "\n") + spec.resultHint(cfg)
			for _, leak := range []string{secret, "X-Secret-Name", "X-A"} {
				if strings.Contains(all, leak) {
					t.Errorf("setup text shows %q", leak)
				}
			}
			if tt.wantDetail != "" && !strings.Contains(strings.Join(spec.statusDetails(cfg, nil), "\n"), tt.wantDetail) {
				t.Errorf("statusDetails misses %q", tt.wantDetail)
			}
		})
	}
}

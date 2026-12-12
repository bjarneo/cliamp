package pluginservice

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWriteAllowlistBlocksSymlinkParentTraversal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks require elevated privileges on Windows")
	}
	base := t.TempDir()
	allowed := filepath.Join(base, "allowed")
	outsideParent := filepath.Join(base, "outside")
	outsideSub := filepath.Join(outsideParent, "sub")
	if err := os.MkdirAll(allowed, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideSub, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(allowed, "link")
	if err := os.Symlink(outsideSub, link); err != nil {
		t.Skipf("symlink: %v", err)
	}

	rules := writeRules{allow: []string{allowed}}
	escapeTarget := link + "/../escaped.txt"
	if rules.allows(escapeTarget) {
		t.Fatalf("writeRules.allows(%q) = true, want false (symlink + .. escape)", escapeTarget)
	}

	s := testService(t, "test", nil, nil)
	s.rules = rules
	for _, method := range []string{"fs.write", "fs.append", "fs.remove", "fs.mkdir"} {
		callError(t, s, method, args{"path": escapeTarget, "content": "x"})
	}
	if _, err := os.Stat(filepath.Join(outsideParent, "escaped.txt")); err == nil {
		t.Fatal("escaped.txt was created outside allowlist")
	}
}

func TestWriteRulesDenyTelegramSessionAndRadioFiles(t *testing.T) {
	home := t.TempDir()
	cfg := filepath.Join(home, ".config", "cliamp")
	data := filepath.Join(home, ".local", "share", "cliamp")
	t.Setenv("HOME", home)
	t.Setenv("CLIAMP_CONFIG_DIR", cfg)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))

	rules := loadWriteRules()
	for _, path := range []string{
		filepath.Join(data, "telegram.session"),
		filepath.Join(cfg, "radio_favorites.toml"),
		filepath.Join(cfg, "radio_countries.toml"),
	} {
		if rules.allows(path) {
			t.Errorf("loadWriteRules().allows(%q) = true, want false", path)
		}
	}
}

func TestBlockedExecFlagYTDLPBypasses(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		blocked bool
	}{
		{"--alias", []string{"--alias", "--x", " --exec id", "--x", "https://example.com"}, true},
		{"--netrc-cmd", []string{"--netrc-cmd", "id", "https://example.com"}, true},
		{"--js-runtimes", []string{"--js-runtimes", "/tmp/evil", "https://example.com"}, true},
		{"--ffmpeg-location", []string{"--ffmpeg-location", "/tmp/evil", "https://example.com"}, true},
		{"--downloader", []string{"--downloader", "/tmp/evil", "https://example.com"}, true},
		{"--external-downloader", []string{"--external-downloader", "/tmp/evil", "https://example.com"}, true},
		{"optparse prefix --exec-b", []string{"--exec-b", "id", "https://example.com"}, true},
		{"optparse prefix --config-l", []string{"--config-l", "/tmp/cfg", "https://example.com"}, true},
		{"optparse prefix --plugin-d", []string{"--plugin-d", "/tmp/plugs", "https://example.com"}, true},
		{"optparse prefix --netrc-c", []string{"--netrc-c", "id", "https://example.com"}, true},
		{"optparse prefix --ali", []string{"--ali", "--x", " --exec id"}, true},
		{"safe --netrc allowed", []string{"--netrc", "https://example.com"}, false},
		{"safe --extract-audio allowed", []string{"--extract-audio", "https://example.com"}, false},
		{"safe --all-formats allowed", []string{"--all-formats", "https://example.com"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := blockedExecFlag("yt-dlp", tt.args)
			if (got != "") != tt.blocked {
				t.Fatalf("blockedExecFlag(yt-dlp, %v) = %q, want blocked=%v", tt.args, got, tt.blocked)
			}
		})
	}
}

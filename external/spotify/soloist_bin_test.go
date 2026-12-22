package spotify

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestSoloistDownloadArchive(t *testing.T) {
	tests := []struct {
		goos, goarch string
		wantArchive  string
		wantBin      string
		wantOK       bool
	}{
		{"linux", "amd64", "soloist_release_x86_64.tar.gz", "soloist", true},
		{"linux", "arm64", "soloist_release_arm64.tar.gz", "soloist", true},
		{"linux", "arm", "soloist_release_arm32.tar.gz", "soloist", true},
		{"darwin", "arm64", "soloist_release_osx_arm64.tar.gz", "soloist", true},
		{"darwin", "amd64", "", "", false},
		{"windows", "amd64", "soloist_release_windows_x86_64.zip", "soloist.exe", true},
		{"windows", "arm64", "", "", false},
		{"freebsd", "amd64", "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.goos+"/"+tt.goarch, func(t *testing.T) {
			arch, bin, ok := SoloistDownloadArchive(tt.goos, tt.goarch)
			if ok != tt.wantOK || arch != tt.wantArchive || bin != tt.wantBin {
				t.Errorf("SoloistDownloadArchive(%q,%q) = (%q,%q,%v), want (%q,%q,%v)",
					tt.goos, tt.goarch, arch, bin, ok, tt.wantArchive, tt.wantBin, tt.wantOK)
			}
		})
	}
}

func makeTarGz(t *testing.T, name string, payload []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{
		Name:     name,
		Mode:     0o755,
		Size:     int64(len(payload)),
		Typeflag: tar.TypeReg,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeZip(t *testing.T, name string, payload []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDownloadSoloistExtractsTarGzAndZip(t *testing.T) {
	tarPayload := []byte("#!/bin/sh\necho 'Soloist 1.4.0.3'\n")
	zipPayload := []byte("MZ-fake-windows-soloist-exe")
	tarArchive := makeTarGz(t, "nested/soloist", tarPayload)
	zipArchive := makeZip(t, "soloist.exe", zipPayload)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/soloist_release_x86_64.tar.gz":
			_, _ = w.Write(tarArchive)
		case "/soloist_release_windows_x86_64.zip":
			_, _ = w.Write(zipArchive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	origBase := soloistDownloadBaseURL
	soloistDownloadBaseURL = srv.URL
	t.Cleanup(func() { soloistDownloadBaseURL = origBase })

	t.Run("linux tar.gz", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		var lastRead int64
		gotPath, err := downloadSoloistFor(context.Background(), "linux", "amd64", func(downloaded, _ int64) {
			lastRead = downloaded
		})
		if err != nil {
			t.Fatalf("downloadSoloistFor(linux/amd64) error = %v", err)
		}
		if lastRead != int64(len(tarArchive)) {
			t.Errorf("progress downloaded = %d, want %d", lastRead, len(tarArchive))
		}
		data, err := os.ReadFile(gotPath)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(data, tarPayload) {
			t.Errorf("extracted payload = %q, want %q", data, tarPayload)
		}
		if runtime.GOOS != "windows" {
			info, err := os.Stat(gotPath)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm()&0o111 == 0 {
				t.Errorf("binary mode = %o, want executable", info.Mode().Perm())
			}
		}
	})

	t.Run("windows zip", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		gotPath, err := downloadSoloistFor(context.Background(), "windows", "amd64", nil)
		if err != nil {
			t.Fatalf("downloadSoloistFor(windows/amd64) error = %v", err)
		}
		if !strings.HasSuffix(gotPath, ".exe") {
			t.Errorf("windows path = %q, want .exe suffix", gotPath)
		}
		data, err := os.ReadFile(gotPath)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(data, zipPayload) {
			t.Errorf("extracted payload = %q, want %q", data, zipPayload)
		}
	})

	t.Run("unsupported platform", func(t *testing.T) {
		_, err := downloadSoloistFor(context.Background(), "darwin", "amd64", nil)
		if !errors.Is(err, ErrSoloistUnsupportedPlatform) {
			t.Fatalf("error = %v, want ErrSoloistUnsupportedPlatform", err)
		}
	})
}

func TestSoloistMissingError(t *testing.T) {
	tests := []struct {
		goos, goarch string
		want         error
	}{
		{"linux", "amd64", ErrSoloistNotInstalled},
		{"windows", "amd64", ErrSoloistNotInstalled},
		{"windows", "arm64", ErrSoloistUnsupportedPlatform},
		{"darwin", "amd64", ErrSoloistUnsupportedPlatform},
	}
	for _, tt := range tests {
		t.Run(tt.goos+"/"+tt.goarch, func(t *testing.T) {
			err := soloistMissingError(tt.goos, tt.goarch)
			if !errors.Is(err, tt.want) {
				t.Fatalf("soloistMissingError(%q,%q) = %v, want %v", tt.goos, tt.goarch, err, tt.want)
			}
			if tt.want == ErrSoloistUnsupportedPlatform && !strings.Contains(err.Error(), "librespot") {
				t.Errorf("error %q does not name the librespot backend", err)
			}
		})
	}
}

// The update command replaces only the managed binary, so the advice for an
// expired build depends on soloist_path.
func TestSoloistUpdateAdvice(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	managed, err := SoloistManagedBinaryPath()
	if err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(home, managed)
	if err != nil {
		t.Fatal(err)
	}
	const update = "Run 'cliamp spotify soloist update' to download a newer build"
	const replace = "Put a newer build at the path in soloist_path, or remove soloist_path and run 'cliamp spotify soloist update'"
	for _, tt := range []struct {
		name, path, want string
	}{
		{"unset", " ", update},
		{"managed binary", managed, update},
		{"managed binary with a tilde", "~/" + filepath.ToSlash(rel), update},
		{"other file", filepath.Join(home, "soloist"), replace},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := SoloistUpdateAdvice(tt.path); got != tt.want {
				t.Errorf("advice = %q, want %q", got, tt.want)
			}
			err := soloistExpiredError(tt.path)
			if !errors.Is(err, ErrSoloistExpired) || !strings.HasSuffix(err.Error(), tt.want) {
				t.Errorf("error = %q, want ErrSoloistExpired with the advice", err)
			}
		})
	}
}

func TestParseSoloistVersionOutput(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name         string
		raw          string
		wantExpired  bool
		wantExpiring bool
		wantBuild    bool
	}{
		{
			name:         "fresh epoch build",
			raw:          "Soloist 1.4.0.3 (build 1795197722)", // 2026-11-20 -> 75d left
			wantExpired:  false,
			wantExpiring: false,
			wantBuild:    true,
		},
		{
			name:         "expiring soon epoch build",
			raw:          "Soloist 1.4.0.1 (build 1789000000)", // ~2026-09-10 -> ~4d left
			wantExpired:  false,
			wantExpiring: true,
			wantBuild:    true,
		},
		{
			name:         "expired epoch build",
			raw:          "Soloist 1.0.0 (build 1780000000)", // ~2026-05-28 -> expired
			wantExpired:  true,
			wantExpiring: false,
			wantBuild:    true,
		},
		{
			name:         "iso date fallback",
			raw:          "soloist 1.4.0 built 2026-12-01",
			wantExpired:  false,
			wantExpiring: false,
			wantBuild:    true,
		},
		{
			name:         "no timestamp",
			raw:          "soloist dev",
			wantExpired:  false,
			wantExpiring: false,
			wantBuild:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := ParseSoloistVersionOutput(tt.raw, now)
			if info.BuildTime.IsZero() == tt.wantBuild {
				t.Errorf("BuildTime = %v, wantBuild = %v", info.BuildTime, tt.wantBuild)
			}
			if info.Expired != tt.wantExpired {
				t.Errorf("Expired = %v, want %v (build=%v expires=%v)", info.Expired, tt.wantExpired, info.BuildTime, info.ExpiresAt)
			}
			if info.ExpiringSoon != tt.wantExpiring {
				t.Errorf("ExpiringSoon = %v, want %v (daysLeft=%d)", info.ExpiringSoon, tt.wantExpiring, info.DaysLeft)
			}
		})
	}
}

func TestHasSoloistSession(t *testing.T) {
	t.Run("empty or runtime files only", func(t *testing.T) {
		dir := t.TempDir()
		if HasSoloistSession(dir) {
			t.Fatal("empty dir reported paired")
		}
		for _, f := range []string{"soloist.pid", "ws.addr", "ws.port"} {
			if err := os.WriteFile(filepath.Join(dir, f), []byte("1"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := WriteSoloistAudioPrefs(dir, "lossless"); err != nil {
			t.Fatal(err)
		}
		if HasSoloistSession(dir) {
			t.Fatal("dir with only runtime files and global prefs reported paired")
		}
	})

	t.Run("per-user settings directory present", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, "settings", "Users", "alice-user"), 0o700); err != nil {
			t.Fatal(err)
		}
		if !HasSoloistSession(dir) {
			t.Fatal("dir with settings/Users/<user> reported unpaired")
		}
	})

	t.Run("root credentials file present", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "credentials.json"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		if !HasSoloistSession(dir) {
			t.Fatal("dir with credentials.json reported unpaired")
		}
	})
}

func TestSoloistLosslessPrefs(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings")
	paths := []string{filepath.Join(settings, "prefs"), filepath.Join(settings, "Users", "listener", "prefs")}
	for _, path := range paths {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		initial := "audio.allow_downgrade=true\naudio.play_bitrate_enumeration=3\naudio.play_bitrate_non_metered_enumeration=4\n"
		if err := os.WriteFile(path, []byte(initial), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Repeat startup with the explicit preference to catch duplicate keys.
	for _, quality := range []string{"", "lossless"} {
		if err := WriteSoloistAudioPrefs(dir, quality); err != nil {
			t.Fatal(err)
		}
		for _, path := range paths {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			text := string(data)
			for _, want := range []string{
				"audio.play_bitrate_enumeration=5",
				"audio.play_bitrate_non_metered_enumeration=5",
				"audio.play_bitrate_non_metered_migrated=true",
				"audio.allow_downgrade=false",
			} {
				key, _, _ := strings.Cut(want, "=")
				if strings.Count(text, key+"=") != 1 || !strings.Contains(text, want+"\n") {
					t.Errorf("quality %q: want one %s in %s:\n%s", quality, want, path, text)
				}
			}
		}
	}
}

func TestSoloistRejectsUnreadableProfiles(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings")
	if err := os.Mkdir(settings, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(settings, "Users"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteSoloistAudioPrefs(dir, "lossless"); err == nil {
		t.Fatal("accepted global quality without access to the profile overrides")
	}
	if _, err := os.Stat(filepath.Join(settings, "prefs")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected no global prefs after the profile error, got %v", err)
	}
}

func TestWriteSoloistAudioPrefsPreservesEngineKeys(t *testing.T) {
	dir := t.TempDir()
	userPrefs := filepath.Join(dir, "settings", "Users", "alice", "prefs")
	if err := os.MkdirAll(filepath.Dir(userPrefs), 0o700); err != nil {
		t.Fatal(err)
	}
	initial := "core.clock_delta=42\naudio.crossfade_v2=true\naudio.crossfade.time_v2=5000\naudio.play_bitrate_enumeration=3\naudio.allow_downgrade=false\n"
	if err := os.WriteFile(userPrefs, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := WriteSoloistAudioPrefs(dir, "very_high"); err != nil {
		t.Fatalf("WriteSoloistAudioPrefs() error = %v", err)
	}

	for _, path := range []string{filepath.Join(dir, "settings", "prefs"), userPrefs} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		text := string(data)
		for _, want := range []string{
			"audio.crossfade_v2=false",
			"audio.normalize_v2=false",
			"audio.play_bitrate_enumeration=4",
			"audio.play_bitrate_non_metered_enumeration=4",
			"audio.play_bitrate_non_metered_migrated=true",
		} {
			if !strings.Contains(text, want) {
				t.Errorf("%s missing %q:\n%s", path, want, text)
			}
		}
		if strings.Contains(text, "audio.crossfade.time_v2") {
			t.Errorf("%s retained stale crossfade time:\n%s", path, text)
		}
		if strings.Contains(text, "audio.allow_downgrade=false") {
			t.Errorf("%s retained the lossless policy for very_high", path)
		}
	}
	userText, _ := os.ReadFile(userPrefs)
	if !strings.Contains(string(userText), "core.clock_delta=42") {
		t.Errorf("per-user prefs lost engine key:\n%s", userText)
	}
}

func TestResolveSoloistAPIKey(t *testing.T) {
	t.Setenv("SOLOIST_API_KEY", "from-env")
	if k, src := ResolveSoloistAPIKey("from-cfg"); k != "from-cfg" || src != "config" {
		t.Errorf("got (%q, %q), want (from-cfg, config)", k, src)
	}
	if k, src := ResolveSoloistAPIKey(""); k != "from-env" || src != "SOLOIST_API_KEY" {
		t.Errorf("got (%q, %q), want (from-env, SOLOIST_API_KEY)", k, src)
	}
	t.Setenv("SOLOIST_API_KEY", "")
	if k, src := ResolveSoloistAPIKey(""); k != "" || src != "" {
		t.Errorf("got (%q, %q), want empty", k, src)
	}
}

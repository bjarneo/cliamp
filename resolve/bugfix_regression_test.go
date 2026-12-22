package resolve

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/bjarneo/cliamp/playlist"
)

func TestParseXiaoyuzhouSchemaJSONPreservesHTMLEntitiesInRawScript(t *testing.T) {
	doc := `<!doctype html><html><head>
<script name="schema:podcast-show" type="application/ld+json">
{"name":"Episode &quot;One&quot;","timeRequired":"PT12M30S","associatedMedia":{"contentUrl":"https://cdn.example.com/ep1.m4a"},"partOfSeries":{"name":"Show &quot;A&quot;"}}
</script>
</head></html>`

	track, err := parseXiaoyuzhouEpisodeHTML("https://www.xiaoyuzhoufm.com/episode/abc", doc)
	if err != nil {
		t.Fatalf("parseXiaoyuzhouEpisodeHTML() error = %v", err)
	}
	if track.Path != "https://cdn.example.com/ep1.m4a" {
		t.Fatalf("Path = %q", track.Path)
	}
	if track.DurationSecs != 750 {
		t.Fatalf("DurationSecs = %d, want 750", track.DurationSecs)
	}
	if track.Artist == "" || track.Title == "" {
		t.Fatalf("missing metadata: %+v", track)
	}
}

func TestFetchUserPlaylistsReadsTheBrowserCookies(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX shell fixture")
	}
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "ytdl.args")
	script := filepath.Join(dir, "yt-dlp")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$TEST_YTDL_ARGS\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TEST_YTDL_ARGS", argsFile)

	SetYTDLCookiesForHost("www.youtube.com", "firefox")
	t.Cleanup(func() { SetYTDLCookiesForHost("www.youtube.com", "") })

	if _, err := FetchUserPlaylists(""); err != nil {
		t.Fatalf("FetchUserPlaylists() error = %v", err)
	}
	raw, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "\n--cookies-from-browser\nfirefox\n") {
		t.Fatalf("yt-dlp args = %q, want the cookies of firefox", string(raw))
	}
}

func FetchUserPlaylists(browser string) ([]playlist.PlaylistInfo, error) {
	return FetchUserPlaylistsContext(context.Background(), browser)
}

package pluginmgr

import (
	"slices"
	"strings"
	"testing"
)

func TestResolveSourceGitHub(t *testing.T) {
	urls, name, err := resolveSource("user/cliamp-plugin-cool")
	if err != nil {
		t.Fatal(err)
	}
	if name != "cool" {
		t.Fatalf("name = %q, want %q", name, "cool")
	}
	want := "https://raw.githubusercontent.com/user/cliamp-plugin-cool/HEAD/cool.wasm"
	if len(urls) != 1 || urls[0] != want {
		t.Fatalf("urls = %v, want [%s]", urls, want)
	}
}

func TestResolveSourceGitHubWithTag(t *testing.T) {
	urls, name, err := resolveSource("user/cliamp-plugin-cool@v1.0")
	if err != nil {
		t.Fatal(err)
	}
	if name != "cool" {
		t.Fatalf("name = %q, want %q", name, "cool")
	}
	want := "https://raw.githubusercontent.com/user/cliamp-plugin-cool/v1.0/cool.wasm"
	if urls[0] != want {
		t.Fatalf("url = %q, want %q", urls[0], want)
	}
}

func TestResolveSourceGitLab(t *testing.T) {
	urls, name, err := resolveSource("gitlab:user/cliamp-plugin-vis")
	if err != nil {
		t.Fatal(err)
	}
	if name != "vis" {
		t.Fatalf("name = %q, want %q", name, "vis")
	}
	want := "https://gitlab.com/user/cliamp-plugin-vis/-/raw/HEAD/vis.wasm"
	if urls[0] != want {
		t.Fatalf("url = %q, want %q", urls[0], want)
	}
}

// A GitLab repository can be in a subgroup.
func TestResolveSourceGitLabSubgroup(t *testing.T) {
	urls, name, err := resolveSource("gitlab:group/sub/cliamp-plugin-vis@v1")
	if err != nil {
		t.Fatal(err)
	}
	want := "https://gitlab.com/group/sub/cliamp-plugin-vis/-/raw/v1/vis.wasm"
	if name != "vis" || urls[0] != want {
		t.Fatalf("name = %q, url = %q, want vis from %q", name, urls[0], want)
	}
}

func TestResolveSourceCodeberg(t *testing.T) {
	urls, name, err := resolveSource("codeberg:user/cliamp-plugin-eq")
	if err != nil {
		t.Fatal(err)
	}
	if name != "eq" {
		t.Fatalf("name = %q, want %q", name, "eq")
	}
	want := "https://codeberg.org/user/cliamp-plugin-eq/raw/branch/HEAD/eq.wasm"
	if urls[0] != want {
		t.Fatalf("url = %q, want %q", urls[0], want)
	}
}

func TestResolveSourceCodebergWithTag(t *testing.T) {
	urls, _, err := resolveSource("codeberg:user/cliamp-plugin-eq@v2")
	if err != nil {
		t.Fatal(err)
	}
	want := "https://codeberg.org/user/cliamp-plugin-eq/raw/tag/v2/eq.wasm"
	if urls[0] != want {
		t.Fatalf("url = %q, want %q", urls[0], want)
	}
}

func TestResolveSourceRawURL(t *testing.T) {
	urls, name, err := resolveSource("https://example.com/my-plugin.wasm")
	if err != nil {
		t.Fatal(err)
	}
	if name != "my-plugin" {
		t.Fatalf("name = %q, want %q", name, "my-plugin")
	}
	if urls[0] != "https://example.com/my-plugin.wasm" {
		t.Fatalf("url = %q", urls[0])
	}
}

// A page of a repository gives the same download as the source.
func TestResolveSourceWebPage(t *testing.T) {
	for _, tt := range []struct{ page, source string }{
		{"https://github.com/cliamp/provider-lyrion", "cliamp/provider-lyrion"},
		{"https://www.github.com/cliamp/provider-lyrion/", "cliamp/provider-lyrion"},
		{"http://GitHub.com/cliamp/provider-lyrion.git", "cliamp/provider-lyrion"},
		{"https://github.com/cliamp/provider-lyrion?tab=readme-ov-file#install", "cliamp/provider-lyrion"},
		{"https://github.com/cliamp/provider-lyrion/tree/v1.0.0", "cliamp/provider-lyrion@v1.0.0"},
		{"https://github.com/cliamp/provider-lyrion/releases/tag/v1.0.0", "cliamp/provider-lyrion@v1.0.0"},
		{"https://github.com/cliamp/provider-lyrion/releases/tag/v1.0.0%2B1", "cliamp/provider-lyrion@v1.0.0+1"},
		{"https://github.com/user/repo/blob/main/dist/eq.wasm?raw=true", "https://github.com/user/repo/raw/main/dist/eq.wasm"},
		{"https://gitlab.com/user/cliamp-plugin-vis", "gitlab:user/cliamp-plugin-vis"},
		{"https://gitlab.com/user/cliamp-plugin-vis/-/tree/v1", "gitlab:user/cliamp-plugin-vis@v1"},
		{"https://gitlab.com/user/cliamp-plugin-vis/-/tags/v1", "gitlab:user/cliamp-plugin-vis@v1"},
		{"https://gitlab.com/user/repo/-/blob/main/vis.wasm?ref_type=heads", "https://gitlab.com/user/repo/-/raw/main/vis.wasm"},
		{"https://gitlab.com/group/sub/deep/cliamp-plugin-vis", "gitlab:group/sub/deep/cliamp-plugin-vis"},
		{"https://gitlab.com/group/sub/cliamp-plugin-vis.git", "gitlab:group/sub/cliamp-plugin-vis"},
		{"https://gitlab.com/group/sub/cliamp-plugin-vis/-/tree/v1", "gitlab:group/sub/cliamp-plugin-vis@v1"},
		{"https://gitlab.com/group/sub/repo/-/blob/main/vis.wasm", "https://gitlab.com/group/sub/repo/-/raw/main/vis.wasm"},
		{"https://codeberg.org/user/cliamp-plugin-eq", "codeberg:user/cliamp-plugin-eq"},
		{"https://codeberg.org/user/cliamp-plugin-eq/src/tag/v2", "codeberg:user/cliamp-plugin-eq@v2"},
		{"https://codeberg.org/user/repo/src/branch/main/eq.wasm", "https://codeberg.org/user/repo/raw/branch/main/eq.wasm"},
		// These addresses give a file. They stay as they are.
		{"https://github.com/user/repo/releases/download/v1/eq.wasm", "https://github.com/user/repo/releases/download/v1/eq.wasm"},
		{"https://github.com/user/repo/raw/main/eq.wasm", "https://github.com/user/repo/raw/main/eq.wasm"},
		{"https://gitlab.com/group/sub/repo/-/raw/main/vis.wasm", "https://gitlab.com/group/sub/repo/-/raw/main/vis.wasm"},
		{"https://gitlab.com/group/sub/repo/uploads/1f/vis.wasm", "https://gitlab.com/group/sub/repo/uploads/1f/vis.wasm"},
		{"https://github.com/user/repo/raw/tag/eq.wasm", "https://github.com/user/repo/raw/tag/eq.wasm"},
		{"https://example.org/user/eq.wasm?token=1", "https://example.org/user/eq.wasm?token=1"},
	} {
		urls, name, err := resolveSource(tt.page)
		if err != nil {
			t.Errorf("resolveSource(%q): %v", tt.page, err)
			continue
		}
		want := []string{tt.source}
		if !strings.HasPrefix(tt.source, "https:") {
			var wantName string
			if want, wantName, err = resolveSource(tt.source); err != nil || name != wantName {
				t.Errorf("resolveSource(%q) name = %q, want %q (%v)", tt.page, name, wantName, err)
			}
		}
		if !slices.Equal(urls, want) {
			t.Errorf("resolveSource(%q) = %q, want %q", tt.page, urls, want)
		}
	}
}

func TestResolveSourceInvalid(t *testing.T) {
	tests := []string{
		"",
		"justname",
		"too/many/parts",
		"codeberg:too/many/parts",
		"gitlab:group//repo",
		"gitlab:group/../repo",
		"gitlab:group/sub/",
		"/nope",
		"bitbucket:user/repo",
		"user/repo@../other",
		"user/repo@a/b",
		"user/repo@main?x=1",
		"user/repo@main#frag",
		"user/repo@",
		"user/repo@a b",
		"user/repo@v1\x1b[31m",
		"../repo",
		"user/..",
		"user/cliamp-plugin-",
		"user/cliamp-plugin-..",
		"user?x/repo",
		"user#x/repo",
		"user/repo\\evil",
		"https://example.com/\x1b[2J.wasm",
		"https:///missing-host.wasm",
	}

	for _, src := range tests {
		_, _, err := resolveSource(src)
		if err == nil {
			t.Errorf("resolveSource(%q) should return error", src)
		} else if strings.Contains(err.Error(), "%!w(<nil>)") {
			t.Errorf("resolveSource(%q) formatted nil error: %v", src, err)
		}
	}
}

func TestResolveSourceEscapesPathSegments(t *testing.T) {
	urls, name, err := resolveSource("user/repo@v1%2f2")
	if err != nil {
		t.Fatalf("resolveSource: %v", err)
	}
	if name != "repo" {
		t.Fatalf("name = %q, want repo", name)
	}
	want := "https://raw.githubusercontent.com/user/repo/v1%252f2/repo.wasm"
	if len(urls) != 1 || urls[0] != want {
		t.Fatalf("urls = %v, want [%s]", urls, want)
	}
}

func TestResolveSourceNonPrefixedRepo(t *testing.T) {
	urls, name, err := resolveSource("user/my-equalizer")
	if err != nil {
		t.Fatal(err)
	}
	if name != "my-equalizer" {
		t.Fatalf("name = %q, want %q", name, "my-equalizer")
	}
	want := "https://raw.githubusercontent.com/user/my-equalizer/HEAD/my-equalizer.wasm"
	if urls[0] != want {
		t.Fatalf("url = %q, want %q", urls[0], want)
	}
}
func TestProviderRepoSource(t *testing.T) {
	urls, name, err := resolveSource("cliamp/provider-lyrion@v1.0.0")
	if err != nil || name != "lyrion" || len(urls) != 1 || urls[0] != "https://raw.githubusercontent.com/cliamp/provider-lyrion/v1.0.0/lyrion.wasm" {
		t.Fatalf("%v, %s, %v", urls, name, err)
	}
}

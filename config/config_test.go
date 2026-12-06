package config

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestDefaultConfig(t *testing.T) {
	cfg := defaultConfig()

	if cfg.Repeat != "off" {
		t.Errorf("Repeat = %q, want off", cfg.Repeat)
	}
	if cfg.Speed != 1.0 {
		t.Errorf("Speed = %f, want 1.0", cfg.Speed)
	}
	if cfg.SeekStepLarge != 30 {
		t.Errorf("SeekStepLarge = %d, want 30", cfg.SeekStepLarge)
	}
	if cfg.SampleRate != 0 {
		t.Errorf("SampleRate = %d, want 0 (auto)", cfg.SampleRate)
	}
	if cfg.BufferMs != 250 {
		t.Errorf("BufferMs = %d, want 250", cfg.BufferMs)
	}
	if cfg.ResampleQuality != 4 {
		t.Errorf("ResampleQuality = %d, want 4", cfg.ResampleQuality)
	}
	if cfg.BitDepth != 16 {
		t.Errorf("BitDepth = %d, want 16", cfg.BitDepth)
	}
	if cfg.PaddingH != 0 {
		t.Errorf("PaddingH = %d, want 0", cfg.PaddingH)
	}
	if cfg.PaddingV != 0 {
		t.Errorf("PaddingV = %d, want 0", cfg.PaddingV)
	}
	if cfg.BaseWidth != 150 {
		t.Errorf("BaseWidth = %d, want 150", cfg.BaseWidth)
	}
	if cfg.BaseHeight != 24 {
		t.Errorf("BaseHeight = %d, want 24", cfg.BaseHeight)
	}
	if cfg.Spotify.Bitrate != 320 {
		t.Errorf("Spotify.Bitrate = %d, want 320", cfg.Spotify.Bitrate)
	}
	if cfg.AutoPlay {
		t.Error("AutoPlay should be false by default")
	}
	if cfg.Shuffle {
		t.Error("Shuffle should be false by default")
	}
	if cfg.Mono {
		t.Error("Mono should be false by default")
	}
}

func TestClampVolume(t *testing.T) {
	tests := []struct {
		name string
		vol  float64
		want float64
	}{
		{"within range", -10, -10},
		{"too low", -60, -50},
		{"too high", 20, 6},
		{"min boundary", -50, -50},
		{"max boundary", 6, 6},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := defaultConfig()
			cfg.Volume = tt.vol
			cfg.clamp()
			if cfg.Volume != tt.want {
				t.Errorf("Volume = %f, want %f", cfg.Volume, tt.want)
			}
		})
	}
}

func TestClampVolumeMin(t *testing.T) {
	tests := []struct {
		name string
		min  float64
		want float64
	}{
		{"default", -50, -50},
		{"custom valid", -70, -70},
		{"too low", -100, -90},
		{"too high positive", 5, 0},
		{"zero boundary", 0, 0},
		{"low boundary", -90, -90},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := defaultConfig()
			cfg.VolumeMin = tt.min
			cfg.clamp()
			if cfg.VolumeMin != tt.want {
				t.Errorf("VolumeMin = %f, want %f", cfg.VolumeMin, tt.want)
			}
		})
	}
}

func TestVolumeClampedToVolumeMin(t *testing.T) {
	tests := []struct {
		name      string
		volumeMin float64
		volume    float64
		want      float64
	}{
		{"below floor", -30, -40, -30},
		{"at floor", -30, -30, -30},
		{"above floor", -30, -10, -10},
		{"custom floor -60", -60, -70, -60},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := defaultConfig()
			cfg.VolumeMin = tt.volumeMin
			cfg.Volume = tt.volume
			cfg.clamp()
			if cfg.Volume != tt.want {
				t.Errorf("Volume = %f, want %f", cfg.Volume, tt.want)
			}
		})
	}
}

func TestClampSpeed(t *testing.T) {
	tests := []struct {
		name  string
		speed float64
		want  float64
	}{
		{"normal", 1.0, 1.0},
		{"valid slow", 0.5, 0.5},
		{"valid fast", 1.5, 1.5},
		{"too slow", 0.1, 1.0},
		{"too fast", 3.0, 1.0},
		{"min boundary", 0.25, 0.25},
		{"max boundary", 2.0, 2.0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := defaultConfig()
			cfg.Speed = tt.speed
			cfg.clamp()
			if cfg.Speed != tt.want {
				t.Errorf("Speed = %f, want %f", cfg.Speed, tt.want)
			}
		})
	}
}

func TestClampSampleRate(t *testing.T) {
	tests := []struct {
		input int
		want  int
	}{
		{0, 0},         // auto-detect preserved
		{44100, 44100}, // exact match
		{48000, 48000},
		{96000, 96000},
		{30000, 22050}, // rounds to nearest
		{45000, 44100},
		{50000, 48000},
		{100000, 96000},
		{200000, 192000},
	}
	for _, tt := range tests {
		got := clampSampleRate(tt.input)
		if got != tt.want {
			t.Errorf("clampSampleRate(%d) = %d, want %d", tt.input, got, tt.want)
		}
	}
}

func TestClampBitDepth(t *testing.T) {
	tests := []struct {
		input int
		want  int
	}{
		{8, 16},
		{16, 16},
		{24, 32},
		{32, 32},
	}
	for _, tt := range tests {
		got := clampBitDepth(tt.input)
		if got != tt.want {
			t.Errorf("clampBitDepth(%d) = %d, want %d", tt.input, got, tt.want)
		}
	}
}

func TestClampSpotifyBitrate(t *testing.T) {
	tests := []struct {
		input int
		want  int
	}{
		{-1, 320},
		{0, 320},
		{96, 96},
		{160, 160},
		{320, 320},
		{120, 96},
		{128, 96},
		{200, 160},
		{240, 160},
		{500, 320},
	}
	for _, tt := range tests {
		got := clampSpotifyBitrate(tt.input)
		if got != tt.want {
			t.Errorf("clampSpotifyBitrate(%d) = %d, want %d", tt.input, got, tt.want)
		}
	}
}

func TestClampBufferMs(t *testing.T) {
	tests := []struct {
		input int
		want  int
	}{
		{100, 100},
		{10, 50},
		{600, 600},
		{50, 50},
		{5000, 5000},
		{5001, 5000},
	}
	for _, tt := range tests {
		cfg := defaultConfig()
		cfg.BufferMs = tt.input
		cfg.clamp()
		if cfg.BufferMs != tt.want {
			t.Errorf("BufferMs(%d) = %d, want %d", tt.input, cfg.BufferMs, tt.want)
		}
	}
}

func TestClampResampleQuality(t *testing.T) {
	tests := []struct {
		input int
		want  int
	}{
		{0, 1},
		{1, 1},
		{4, 4},
		{5, 4},
	}
	for _, tt := range tests {
		cfg := defaultConfig()
		cfg.ResampleQuality = tt.input
		cfg.clamp()
		if cfg.ResampleQuality != tt.want {
			t.Errorf("ResampleQuality(%d) = %d, want %d", tt.input, cfg.ResampleQuality, tt.want)
		}
	}
}

func TestClampPadding(t *testing.T) {
	tests := []struct {
		name         string
		inH, inV     int
		wantH, wantV int
	}{
		{"negative clamped to 0", -1, -1, 0, 0},
		{"over max clamped", 20, 10, 10, 5},
		{"within range", 3, 1, 3, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := defaultConfig()
			cfg.PaddingH = tt.inH
			cfg.PaddingV = tt.inV
			cfg.clamp()
			if cfg.PaddingH != tt.wantH {
				t.Errorf("PaddingH = %d, want %d", cfg.PaddingH, tt.wantH)
			}
			if cfg.PaddingV != tt.wantV {
				t.Errorf("PaddingV = %d, want %d", cfg.PaddingV, tt.wantV)
			}
		})
	}
}

func TestClampSeekStepLarge(t *testing.T) {
	tests := []struct {
		input int
		want  int
	}{
		{30, 30},
		{1, 6},
		{700, 600},
		{6, 6},
		{600, 600},
	}
	for _, tt := range tests {
		cfg := defaultConfig()
		cfg.SeekStepLarge = tt.input
		cfg.clamp()
		if cfg.SeekStepLarge != tt.want {
			t.Errorf("SeekStepLarge(%d) = %d, want %d", tt.input, cfg.SeekStepLarge, tt.want)
		}
	}
}

func TestParseEQ(t *testing.T) {
	tests := []struct {
		name string
		val  string
		want [10]float64
	}{
		{
			name: "all zeros",
			val:  "[0, 0, 0, 0, 0, 0, 0, 0, 0, 0]",
			want: [10]float64{},
		},
		{
			name: "mixed values",
			val:  "[3, -2, 0, 1.5, -5, 0, 0, 0, 0, 0]",
			want: [10]float64{3, -2, 0, 1.5, -5, 0, 0, 0, 0, 0},
		},
		{
			name: "clamped to range",
			val:  "[15, -20, 0, 0, 0, 0, 0, 0, 0, 0]",
			want: [10]float64{12, -12, 0, 0, 0, 0, 0, 0, 0, 0},
		},
		{
			name: "fewer than 10",
			val:  "[1, 2, 3]",
			want: [10]float64{1, 2, 3, 0, 0, 0, 0, 0, 0, 0},
		},
		{
			name: "empty",
			val:  "[]",
			want: [10]float64{},
		},
		{
			name: "comment after the list",
			val:  "[1, 2, 3] # bass up",
			want: [10]float64{1, 2, 3, 0, 0, 0, 0, 0, 0, 0},
		},
		{
			name: "tab before the comment",
			val:  "[1, 2]\t# bass up",
			want: [10]float64{1, 2, 0, 0, 0, 0, 0, 0, 0, 0},
		},
		{
			name: "comment with a bracket and commas",
			val:  "[1, 2] # see [3], 4",
			want: [10]float64{1, 2, 0, 0, 0, 0, 0, 0, 0, 0},
		},
		{
			name: "comment after a list without brackets",
			val:  "1, 2, 3 # bass up",
			want: [10]float64{1, 2, 3, 0, 0, 0, 0, 0, 0, 0},
		},
		{
			name: "comment without whitespace after the bracket",
			val:  "[1, 2]#x",
			want: [10]float64{1, 2, 0, 0, 0, 0, 0, 0, 0, 0},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseEQ(tt.val)
			if got != tt.want {
				t.Errorf("parseEQ(%q) = %v, want %v", tt.val, got, tt.want)
			}
		})
	}
}

func TestParseStringSlice(t *testing.T) {
	tests := []struct {
		name string
		val  string
		want []string
	}{
		{name: "brackets and quotes", val: `["Music", "Jazz"]`, want: []string{"Music", "Jazz"}},
		{name: "no brackets", val: `Music, Jazz`, want: []string{"Music", "Jazz"}},
		{name: "empty", val: `[]`, want: []string{}},
		{name: "comment after the list", val: `["Music", "Jazz"] # two`, want: []string{"Music", "Jazz"}},
		{name: "tab before the comment", val: "['Music']\t# one", want: []string{"Music"}},
		{name: "hash inside a quoted item", val: `["Jazz # Blues"] # one`, want: []string{"Jazz # Blues"}},
		{name: "bracket inside a quoted item", val: `["a]b", "c"] # two`, want: []string{"a]b", "c"}},
		{name: "escaped quote inside an item", val: `["a\"]", "c"] # two`, want: []string{`a"]`, "c"}},
		{name: "comment after a quoted last item", val: `Music, "Jazz" # two`, want: []string{"Music", "Jazz"}},
		{name: "unquoted last item keeps its hash", val: `Music, Jazz # two`, want: []string{"Music", "Jazz # two"}},
		{name: "comment without whitespace after the bracket", val: `["Music"]#x`, want: []string{"Music"}},
		{name: "unquoted last item keeps a hash without whitespace", val: `Music, Jazz#x`, want: []string{"Music", "Jazz#x"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseStringSlice(tt.val)
			if !slices.Equal(got, tt.want) {
				t.Errorf("parseStringSlice(%q) = %q, want %q", tt.val, got, tt.want)
			}
		})
	}
}

func TestNavidromeIsSet(t *testing.T) {
	tests := []struct {
		name string
		cfg  NavidromeConfig
		want bool
	}{
		{"all set", NavidromeConfig{URL: "https://x", User: "u", Password: "p"}, true},
		{"missing URL", NavidromeConfig{User: "u", Password: "p"}, false},
		{"missing user", NavidromeConfig{URL: "https://x", Password: "p"}, false},
		{"missing password", NavidromeConfig{URL: "https://x", User: "u"}, false},
		{"all empty", NavidromeConfig{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.cfg.IsSet(); got != tt.want {
				t.Errorf("IsSet() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSpotifyIsSet(t *testing.T) {
	tests := []struct {
		name string
		cfg  SpotifyConfig
		want bool
	}{
		{"section + custom id", SpotifyConfig{Enabled: true, ClientID: "abc"}, true},
		{"section only (uses fallback)", SpotifyConfig{Enabled: true}, true},
		{"no section", SpotifyConfig{}, false},
		{"disabled", SpotifyConfig{Disabled: true, Enabled: true, ClientID: "abc"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.cfg.IsSet(); got != tt.want {
				t.Errorf("IsSet() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSpotifyResolveClientID(t *testing.T) {
	const fallback = "FALLBACK"
	tests := []struct {
		name string
		cfg  SpotifyConfig
		want string
	}{
		{"user id wins", SpotifyConfig{ClientID: "user-id"}, "user-id"},
		{"empty falls back", SpotifyConfig{}, fallback},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.cfg.ResolveClientID(fallback); got != tt.want {
				t.Errorf("ResolveClientID() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLoadLyricsOffsetMs(t *testing.T) {
	tests := []struct {
		name string
		val  string
		want int
	}{
		{"unset defaults to zero", "", 0},
		{"positive value", "lyrics_offset_ms = 1500", 1500},
		{"negative value", "lyrics_offset_ms = -500", -500},
		{"out of range clamped", "lyrics_offset_ms = 20000", 10000},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())

			path := filepath.Join(os.Getenv("HOME"), ".config", "cliamp", "config.toml")
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatalf("MkdirAll: %v", err)
			}
			if tt.val != "" {
				if err := os.WriteFile(path, []byte(tt.val+"\n"), 0o644); err != nil {
					t.Fatalf("WriteFile: %v", err)
				}
			}

			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if cfg.LyricsOffsetMs != tt.want {
				t.Fatalf("LyricsOffsetMs = %d, want %d", cfg.LyricsOffsetMs, tt.want)
			}
		})
	}
}

func TestLoadSpotifyBitrate(t *testing.T) {
	tests := []struct {
		name    string
		bitrate int
		want    int
	}{
		{"exact supported value", 160, 160},
		{"rounded to nearest supported value", 200, 160},
		{"non-positive value", 0, 320},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())

			path := filepath.Join(os.Getenv("HOME"), ".config", "cliamp", "config.toml")
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatalf("MkdirAll: %v", err)
			}
			data := []byte("[spotify]\nbitrate = " + strconv.Itoa(tt.bitrate) + "\n")
			if err := os.WriteFile(path, data, 0o644); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}

			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if cfg.Spotify.Bitrate != tt.want {
				t.Fatalf("Spotify.Bitrate = %d, want %d", cfg.Spotify.Bitrate, tt.want)
			}
		})
	}
}

func TestQobuzIsSet(t *testing.T) {
	tests := []struct {
		name string
		cfg  QobuzConfig
		want bool
	}{
		{"section present", QobuzConfig{Enabled: true}, true},
		{"explicitly disabled", QobuzConfig{Enabled: true, Disabled: true}, false},
		{"absent", QobuzConfig{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.cfg.IsSet(); got != tt.want {
				t.Errorf("IsSet() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestLoadQobuz(t *testing.T) {
	tests := []struct {
		name        string
		body        string
		wantIsSet   bool
		wantQuality int
	}{
		{"section enables, default quality", "[qobuz]\n", true, 6},
		{"explicit quality", "[qobuz]\nquality = 27\n", true, 27},
		{"disabled", "[qobuz]\nenabled = false\n", false, 6},
		{"absent", "", false, 6},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			path := filepath.Join(os.Getenv("HOME"), ".config", "cliamp", "config.toml")
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatalf("MkdirAll: %v", err)
			}
			if err := os.WriteFile(path, []byte(tt.body), 0o644); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}
			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if got := cfg.Qobuz.IsSet(); got != tt.wantIsSet {
				t.Errorf("Qobuz.IsSet() = %v, want %v", got, tt.wantIsSet)
			}
			if cfg.Qobuz.Quality != tt.wantQuality {
				t.Errorf("Qobuz.Quality = %d, want %d", cfg.Qobuz.Quality, tt.wantQuality)
			}
		})
	}
}

func TestLoadTidal(t *testing.T) {
	tests := []struct {
		name      string
		body      string
		wantIsSet bool
		wantCfg   TidalConfig
	}{
		{"section enables", "[tidal]\n", true, TidalConfig{Enabled: true}},
		{
			"full config",
			"[tidal]\nquality = \"hires\"\nclient_id = \"id\"\nclient_secret = \"sec\"\n",
			true,
			TidalConfig{Enabled: true, Quality: "hires", ClientID: "id", ClientSecret: "sec"},
		},
		{"disabled", "[tidal]\nenabled = false\n", false, TidalConfig{Enabled: true, Disabled: true}},
		{"absent", "", false, TidalConfig{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			path := filepath.Join(os.Getenv("HOME"), ".config", "cliamp", "config.toml")
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatalf("MkdirAll: %v", err)
			}
			if err := os.WriteFile(path, []byte(tt.body), 0o644); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}
			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if got := cfg.Tidal.IsSet(); got != tt.wantIsSet {
				t.Errorf("Tidal.IsSet() = %v, want %v", got, tt.wantIsSet)
			}
			if cfg.Tidal != tt.wantCfg {
				t.Errorf("Tidal = %+v, want %+v", cfg.Tidal, tt.wantCfg)
			}
		})
	}
}

func TestLoadBandcamp(t *testing.T) {
	tests := []struct {
		name      string
		body      string
		wantIsSet bool
		wantCfg   BandcampConfig
	}{
		{
			"full config",
			"[bandcamp]\nuser = \"fan\"\npassword = \"secret\"\nurl = \"https://example.test/api/subsonic\"\nbrowse_sort = \"newest\"\n",
			true,
			BandcampConfig{URL: "https://example.test/api/subsonic", User: "fan", Password: "secret", BrowseSort: "newest"},
		},
		{
			"minimal config",
			"[bandcamp]\nuser = \"fan\"\npassword = \"secret\"\n",
			true,
			BandcampConfig{User: "fan", Password: "secret"},
		},
		{
			// Fan Settings copies credentials with a stray leading space.
			"whitespace trimmed",
			"[bandcamp]\nuser = \" fan\"\npassword = \"secret \"\n",
			true,
			BandcampConfig{User: "fan", Password: "secret"},
		},
		{"missing password", "[bandcamp]\nuser = \"fan\"\n", false, BandcampConfig{User: "fan"}},
		{"section only", "[bandcamp]\n", false, BandcampConfig{}},
		{"absent", "", false, BandcampConfig{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			path := filepath.Join(os.Getenv("HOME"), ".config", "cliamp", "config.toml")
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatalf("MkdirAll: %v", err)
			}
			if err := os.WriteFile(path, []byte(tt.body), 0o644); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}
			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if got := cfg.Bandcamp.IsSet(); got != tt.wantIsSet {
				t.Errorf("Bandcamp.IsSet() = %v, want %v", got, tt.wantIsSet)
			}
			if cfg.Bandcamp != tt.wantCfg {
				t.Errorf("Bandcamp = %+v, want %+v", cfg.Bandcamp, tt.wantCfg)
			}
		})
	}
}

func TestSaveBandcampSort(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	path := filepath.Join(os.Getenv("HOME"), ".config", "cliamp", "config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	body := "[bandcamp]\nuser = \"fan\"\npassword = \"secret\"\n\n[navidrome]\nbrowse_sort = \"recent\"\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	if err := SaveBandcampSort("newest"); err != nil {
		t.Fatalf("SaveBandcampSort() error: %v", err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if cfg.Bandcamp.BrowseSort != "newest" {
		t.Errorf("Bandcamp.BrowseSort = %q, want newest", cfg.Bandcamp.BrowseSort)
	}
	// The [navidrome] section must be untouched.
	if cfg.Navidrome.BrowseSort != "recent" {
		t.Errorf("Navidrome.BrowseSort = %q, want recent (clobbered by bandcamp save)", cfg.Navidrome.BrowseSort)
	}
}

func TestPlexIsSet(t *testing.T) {
	tests := []struct {
		name string
		cfg  PlexConfig
		want bool
	}{
		{"both set", PlexConfig{URL: "http://x", Token: "t"}, true},
		{"account discovery", PlexConfig{Token: "t", ClientID: "client", ServerID: "server"}, true},
		{"no URL", PlexConfig{Token: "t"}, false},
		{"no token", PlexConfig{URL: "http://x"}, false},
		{"empty", PlexConfig{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.cfg.IsSet(); got != tt.want {
				t.Errorf("IsSet() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPlexAccountFields(t *testing.T) {
	var cfg PlexConfig
	cfg.set("client_id", `"client-1"`)
	cfg.set("server_id", `"server-1"`)
	if cfg.ClientID != "client-1" || cfg.ServerID != "server-1" {
		t.Fatalf("Plex account fields = %+v", cfg)
	}
}

func TestJellyfinIsSet(t *testing.T) {
	tests := []struct {
		name string
		cfg  JellyfinConfig
		want bool
	}{
		{"token auth", JellyfinConfig{URL: "http://x", Token: "t"}, true},
		{"password auth", JellyfinConfig{URL: "http://x", User: "u", Password: "p"}, true},
		{"no URL", JellyfinConfig{Token: "t"}, false},
		{"no auth", JellyfinConfig{URL: "http://x"}, false},
		{"user without password", JellyfinConfig{URL: "http://x", User: "u"}, false},
		{"empty", JellyfinConfig{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.cfg.IsSet(); got != tt.want {
				t.Errorf("IsSet() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestYouTubeMusicIsSet(t *testing.T) {
	tests := []struct {
		name string
		cfg  YouTubeMusicConfig
		want bool
	}{
		{"enabled section", YouTubeMusicConfig{Enabled: true}, true},
		{"cookies_from set", YouTubeMusicConfig{CookiesFrom: "chrome"}, true},
		{"cookies_from whitespace only", YouTubeMusicConfig{CookiesFrom: "   \t\n"}, false},
		{"cookies_from with disabled", YouTubeMusicConfig{Disabled: true, CookiesFrom: "chrome"}, false},
		{"disabled", YouTubeMusicConfig{Disabled: true}, false},
		{"credentials without section", YouTubeMusicConfig{ClientID: "id", ClientSecret: "secret"}, false},
		{"not configured", YouTubeMusicConfig{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.cfg.IsSet(); got != tt.want {
				t.Errorf("IsSet() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestLoadYouTubeMusicWhitespaceCookiesFrom(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	path := filepath.Join(os.Getenv("HOME"), ".config", "cliamp", "config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	data := []byte(`
[ytmusic]
cookies_from = "   "
`)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.YouTubeMusic.CookiesFrom != "" {
		t.Errorf("YouTubeMusic.CookiesFrom = %q, want empty string", cfg.YouTubeMusic.CookiesFrom)
	}
}

func TestOverridesApply(t *testing.T) {
	cfg := defaultConfig()

	vol := -15.0
	shuffle := true
	repeat := "all"
	mono := true
	theme := "dark"
	simplified := true
	sr := 48000
	play := true

	overrides := Overrides{
		Volume:     &vol,
		Shuffle:    &shuffle,
		Repeat:     &repeat,
		Mono:       &mono,
		Theme:      &theme,
		Simplified: &simplified,
		SampleRate: &sr,
		Play:       &play,
	}

	overrides.Apply(&cfg)

	if cfg.Volume != -15 {
		t.Errorf("Volume = %f, want -15", cfg.Volume)
	}
	if !cfg.Shuffle {
		t.Error("Shuffle should be true")
	}
	if cfg.Repeat != "all" {
		t.Errorf("Repeat = %q, want all", cfg.Repeat)
	}
	if !cfg.Mono {
		t.Error("Mono should be true")
	}
	if cfg.Theme != "dark" {
		t.Errorf("Theme = %q, want dark", cfg.Theme)
	}
	if !cfg.Simplified {
		t.Error("Simplified should be true")
	}
	if cfg.SampleRate != 48000 {
		t.Errorf("SampleRate = %d, want 48000", cfg.SampleRate)
	}
	if !cfg.AutoPlay {
		t.Error("AutoPlay should be true")
	}
}

func TestOverridesApplyNil(t *testing.T) {
	cfg := defaultConfig()
	original := cfg

	overrides := Overrides{} // all nil
	overrides.Apply(&cfg)

	// Nothing should change except clamp effects
	if cfg.Volume != original.Volume {
		t.Error("nil overrides changed Volume")
	}
	if cfg.Shuffle != original.Shuffle {
		t.Error("nil overrides changed Shuffle")
	}
}

func TestOverridesApplyClamps(t *testing.T) {
	cfg := defaultConfig()

	vol := 100.0 // out of range
	overrides := Overrides{Volume: &vol}
	overrides.Apply(&cfg)

	if cfg.Volume != 6 {
		t.Errorf("Volume should be clamped to 6, got %f", cfg.Volume)
	}
}

func TestOverridesApplyLowPower(t *testing.T) {
	cfg := defaultConfig()
	cfg.Visualizer = "Bars"
	lowPower := true

	Overrides{LowPower: &lowPower}.Apply(&cfg)

	if !cfg.LowPower {
		t.Fatal("LowPower = false, want true")
	}
	if cfg.Visualizer != "none" {
		t.Fatalf("Visualizer = %q, want none", cfg.Visualizer)
	}
}

func TestOverridesNoLowPowerAndVisualizerWithConfigLowPower(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte("visualizer = \"Wave\"\nlow_power = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if !cfg.LowPower || cfg.Visualizer != "none" {
		t.Fatalf("Load() = (LowPower=%v, Visualizer=%q), want (true, \"none\")", cfg.LowPower, cfg.Visualizer)
	}

	noLowPower := false
	cfgNoLP := cfg
	Overrides{LowPower: &noLowPower}.Apply(&cfgNoLP)
	if cfgNoLP.LowPower || cfgNoLP.Visualizer != "Wave" {
		t.Fatalf("--no-low-power produced (LowPower=%v, Visualizer=%q), want (false, \"Wave\")", cfgNoLP.LowPower, cfgNoLP.Visualizer)
	}

	vis := "Spectrum"
	cfgVis := cfg
	Overrides{Visualizer: &vis}.Apply(&cfgVis)
	if cfgVis.Visualizer != "Spectrum" {
		t.Fatalf("--visualizer Spectrum with low_power=true produced Visualizer=%q, want \"Spectrum\"", cfgVis.Visualizer)
	}
}

// Mock player for ApplyPlayer tests
type mockPlayer struct {
	volumeMin float64
	volume    float64
	speed     float64
	eq        [10]float64
	mono      bool
}

func (m *mockPlayer) SetVolumeMin(db float64)        { m.volumeMin = db }
func (m *mockPlayer) SetVolume(db float64)           { m.volume = db }
func (m *mockPlayer) SetSpeed(ratio float64)         { m.speed = ratio }
func (m *mockPlayer) SetEQBand(band int, dB float64) { m.eq[band] = dB }
func (m *mockPlayer) ToggleMono()                    { m.mono = !m.mono }

func TestApplyPlayer(t *testing.T) {
	cfg := defaultConfig()
	cfg.VolumeMin = -70
	cfg.Volume = -10
	cfg.Speed = 1.5
	cfg.EQ = [10]float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	cfg.EQPreset = "" // Custom
	cfg.Mono = true

	p := &mockPlayer{}
	cfg.ApplyPlayer(p)

	if p.volumeMin != -70 {
		t.Errorf("volumeMin = %f, want -70", p.volumeMin)
	}
	if p.volume != -10 {
		t.Errorf("volume = %f, want -10", p.volume)
	}
	if p.speed != 1.5 {
		t.Errorf("speed = %f, want 1.5", p.speed)
	}
	for i, want := range cfg.EQ {
		if p.eq[i] != want {
			t.Errorf("eq[%d] = %f, want %f", i, p.eq[i], want)
		}
	}
	if !p.mono {
		t.Error("mono should be true")
	}
}

func TestApplyPlayerDefaultSpeed(t *testing.T) {
	cfg := defaultConfig()
	cfg.Speed = 1.0 // default, should NOT call SetSpeed

	p := &mockPlayer{}
	cfg.ApplyPlayer(p)

	if p.speed != 0 {
		t.Errorf("speed = %f, should not have been set for 1.0x", p.speed)
	}
}

func TestApplyPlayerWithPreset(t *testing.T) {
	cfg := defaultConfig()
	cfg.EQPreset = "Rock"
	cfg.EQ = [10]float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}

	p := &mockPlayer{}
	cfg.ApplyPlayer(p)

	// With a preset set (not Custom/""), individual EQ bands should NOT be applied
	for i, v := range p.eq {
		if v != 0 {
			t.Errorf("eq[%d] = %f, want 0 (preset should skip band apply)", i, v)
		}
	}
}

// Mock playlist for ApplyPlaylist tests
type mockPlaylist struct {
	repeatCycles int
	shuffled     bool
}

func (m *mockPlaylist) CycleRepeat()   { m.repeatCycles++ }
func (m *mockPlaylist) ToggleShuffle() { m.shuffled = !m.shuffled }

func TestApplyPlaylist(t *testing.T) {
	tests := []struct {
		name        string
		repeat      string
		shuffle     bool
		wantCycles  int
		wantShuffle bool
	}{
		{"off no shuffle", "off", false, 0, false},
		{"all", "all", false, 1, false},
		{"one", "one", false, 2, false},
		{"shuffle", "off", true, 0, true},
		{"all + shuffle", "all", true, 1, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := defaultConfig()
			cfg.Repeat = tt.repeat
			cfg.Shuffle = tt.shuffle

			pl := &mockPlaylist{}
			cfg.ApplyPlaylist(pl)

			if pl.repeatCycles != tt.wantCycles {
				t.Errorf("repeat cycles = %d, want %d", pl.repeatCycles, tt.wantCycles)
			}
			if pl.shuffled != tt.wantShuffle {
				t.Errorf("shuffled = %v, want %v", pl.shuffled, tt.wantShuffle)
			}
		})
	}
}

func TestLoadExpanded(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want bool
	}{
		{name: "true", body: "expanded = true\n", want: true},
		{name: "mixed case", body: "expanded = True\n", want: true},
		{name: "false", body: "expanded = false\n", want: false},
		{name: "absent", body: "visualizer = \"Wave\"\n", want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())

			path := filepath.Join(os.Getenv("HOME"), ".config", "cliamp", "config.toml")
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatalf("MkdirAll: %v", err)
			}
			if err := os.WriteFile(path, []byte(tc.body), 0o644); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}

			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.Expanded != tc.want {
				t.Errorf("Expanded = %v, want %v", cfg.Expanded, tc.want)
			}
		})
	}
}

func TestOverridesApplyExpanded(t *testing.T) {
	cfg := defaultConfig()
	expanded := true
	Overrides{Expanded: &expanded}.Apply(&cfg)
	if !cfg.Expanded {
		t.Error("Expanded should be true after applying the override")
	}
}

func TestLoadNavidromeFormat(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{"absent", "[navidrome]\nurl = \"https://e.com\"\nuser = \"a\"\npassword = \"b\"\n", ""},
		{"raw", "[navidrome]\nurl = \"https://e.com\"\nuser = \"a\"\npassword = \"b\"\nformat = \"raw\"\n", "raw"},
		{"mp3", "[navidrome]\nurl = \"https://e.com\"\nuser = \"a\"\npassword = \"b\"\nformat = \"mp3\"\n", "mp3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			path := filepath.Join(os.Getenv("HOME"), ".config", "cliamp", "config.toml")
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatalf("MkdirAll: %v", err)
			}
			if err := os.WriteFile(path, []byte(tt.body), 0o644); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}
			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if cfg.Navidrome.Format != tt.want {
				t.Errorf("Navidrome.Format = %q, want %q", cfg.Navidrome.Format, tt.want)
			}
		})
	}
}

// TestLoadPluginKeysThatCliampReads checks that the plugin keys cliamp reads
// itself follow the value rules: a bool in any letter case with a comment,
// and a list in square brackets. Other plugin keys stay strings.
func TestLoadPluginKeysThatCliampReads(t *testing.T) {
	tests := []struct {
		name   string
		body   string
		plugin string
		key    string
		want   string
	}{
		{"enabled with a comment", "[plugins.webhook]\nenabled = false   # too noisy\n", "webhook", "enabled", "false"},
		{"enabled in capitals", "[plugins.lastfm]\nenabled = False\n", "lastfm", "enabled", "false"},
		{"enabled as a quoted string", "[plugins.lastfm]\nenabled = \"false\"\n", "lastfm", "enabled", "false"},
		{"enabled with another value", "[plugins.lastfm]\nenabled = no\n", "lastfm", "enabled", "no"},
		{"disabled in square brackets", "[plugins]\ndisabled = [\"webhook\", 'x'] # two\n", "", "disabled", "webhook,x"},
		{"disabled without brackets", "[plugins]\ndisabled = webhook, discord-rpc\n", "", "disabled", "webhook, discord-rpc"},
		{"disabled as a quoted string", "[plugins]\ndisabled = \"webhook, x\" # two\n", "", "disabled", "webhook, x"},
		{"allowed_binaries in square brackets", "[plugins]\nallowed_binaries = [\"ffprobe\", \"curl\"]\n", "", "allowed_binaries", "ffprobe,curl"},
		{"allowed_private_addresses in square brackets", "[plugins]\nallowed_private_addresses = [\"127.0.0.1:8085\", \"[::1]:9000\"]\n", "", "allowed_private_addresses", "127.0.0.1:8085,[::1]:9000"},
		{"other plugin key keeps the brackets", "[plugins.lastfm]\ntags = [\"a\", \"b\"]\n", "lastfm", "tags", `["a", "b"]`},
		{"disabled in a plugin section stays a string", "[plugins.lastfm]\ndisabled = [\"a\"]\n", "lastfm", "disabled", `["a"]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := loadConfigText(t, tt.body)
			if got := cfg.Plugins[tt.plugin][tt.key]; got != tt.want {
				t.Errorf("Plugins[%q][%q] = %q, want %q", tt.plugin, tt.key, got, tt.want)
			}
		})
	}
}

func TestCanonicalSectionPreservesPluginNameCase(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"navidrome", "navidrome"},
		{"Navidrome", "navidrome"},
		{"YT", "ytmusic"},
		{"YouTube", "ytmusic"},
		{"Plugins", "plugins"},
		{"plugins.MyPlugin", "plugins.MyPlugin"},
		{"PLUGINS.MyPlugin", "plugins.MyPlugin"},
		{"Plugins.Camel.Sub", "plugins.Camel.Sub"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			if got := canonicalSection(tt.in); got != tt.want {
				t.Errorf("canonicalSection(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}

	cfg := loadConfigText(t, "[Plugins.MyPlugin]\ntoken = \"abc\"\nenabled = True\n")
	if got := cfg.Plugins["MyPlugin"]["token"]; got != "abc" {
		t.Errorf("Plugins[\"MyPlugin\"][\"token\"] = %q, want abc", got)
	}
	if got := cfg.Plugins["MyPlugin"]["enabled"]; got != "true" {
		t.Errorf("Plugins[\"MyPlugin\"][\"enabled\"] = %q, want true", got)
	}
	if _, exists := cfg.Plugins["myplugin"]; exists {
		t.Error("plugin section key was lowercased unexpectedly")
	}
}

func TestClampResetsNonFiniteValues(t *testing.T) {
	tests := []struct {
		name      string
		volumeMin float64
		volume    float64
		speed     float64
		wantMin   float64
		wantVol   float64
		wantSpeed float64
	}{
		{name: "all NaN", volumeMin: math.NaN(), volume: math.NaN(), speed: math.NaN(), wantMin: -50, wantVol: 0, wantSpeed: 1.0},
		{name: "all +Inf", volumeMin: math.Inf(1), volume: math.Inf(1), speed: math.Inf(1), wantMin: -50, wantVol: 0, wantSpeed: 1.0},
		{name: "all -Inf", volumeMin: math.Inf(-1), volume: math.Inf(-1), speed: math.Inf(-1), wantMin: -50, wantVol: 0, wantSpeed: 1.0},
		{name: "only VolumeMin NaN keeps valid Volume", volumeMin: math.NaN(), volume: -12, speed: 1.5, wantMin: -50, wantVol: -12, wantSpeed: 1.5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := defaultConfig()
			cfg.VolumeMin = tt.volumeMin
			cfg.Volume = tt.volume
			cfg.Speed = tt.speed
			cfg.clamp()
			if cfg.VolumeMin != tt.wantMin {
				t.Errorf("VolumeMin = %v, want %v", cfg.VolumeMin, tt.wantMin)
			}
			if cfg.Volume != tt.wantVol {
				t.Errorf("Volume = %v, want %v", cfg.Volume, tt.wantVol)
			}
			if cfg.Speed != tt.wantSpeed {
				t.Errorf("Speed = %v, want %v", cfg.Speed, tt.wantSpeed)
			}
		})
	}
}

func TestOverridesApplyResetsNonFiniteVolume(t *testing.T) {
	tests := []struct {
		name string
		vol  float64
	}{
		{name: "NaN", vol: math.NaN()},
		{name: "+Inf", vol: math.Inf(1)},
		{name: "-Inf", vol: math.Inf(-1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := defaultConfig()
			cfg.Volume = -12
			v := tt.vol
			Overrides{Volume: &v}.Apply(&cfg)
			if cfg.Volume != 0 {
				t.Errorf("Volume = %v, want default 0", cfg.Volume)
			}
		})
	}
}

func TestLoadYtdlpPath(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{"unset", "", ""},
		{"quoted path", "ytdlp_path = \"/usr/local/bin/yt-dlp\"\n", "/usr/local/bin/yt-dlp"},
		{"tilde path stays literal in config", "ytdlp_path = \"~/.local/bin/yt-dlp\"\n", "~/.local/bin/yt-dlp"},
		{"env reference", "ytdlp_path = \"$CLIAMP_TEST_YTDLP\"\n", "/opt/yt-dlp"},
		{"ignored inside a section", "[netease]\nytdlp_path = \"/opt/yt-dlp\"\n", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv("CLIAMP_TEST_YTDLP", "/opt/yt-dlp")

			path := filepath.Join(os.Getenv("HOME"), ".config", "cliamp", "config.toml")
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatalf("MkdirAll: %v", err)
			}
			if err := os.WriteFile(path, []byte(tt.body), 0o644); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}

			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if cfg.YtdlpPath != tt.want {
				t.Fatalf("YtdlpPath = %q, want %q", cfg.YtdlpPath, tt.want)
			}
		})
	}
}

func TestLoadRawSectionPreservesEnvRefs(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	t.Setenv("CLIAMP_TEST_RAW_SECRET", "expanded-value")

	path, err := Path()
	if err != nil {
		t.Fatal(err)
	}
	content := strings.Join([]string{
		`theme = "tokyo-night"`,
		`ytdlp_path = "$CLIAMP_TEST_RAW_SECRET"`,
		``,
		`[navidrome]`,
		`url = "https://music.example.com" # home`,
		`user = "alice"`,
		`password = "${CLIAMP_TEST_RAW_SECRET}"`,
		``,
		`[plex]`,
		`libraries = ["Music", "Jazz"] # subset`,
		``,
		`[youtube]`,
		`cookies_from = "firefox"`,
		`enabled = true # active`,
	}, "\n") + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	top, err := LoadRawSection("")
	if err != nil {
		t.Fatalf("LoadRawSection(\"\") error = %v", err)
	}
	if top["theme"] != "tokyo-night" || top["ytdlp_path"] != "$CLIAMP_TEST_RAW_SECRET" {
		t.Fatalf("top = %v", top)
	}

	nav, err := LoadRawSection("navidrome")
	if err != nil {
		t.Fatalf("LoadRawSection(navidrome) error = %v", err)
	}
	if nav["url"] != "https://music.example.com" || nav["user"] != "alice" || nav["password"] != "${CLIAMP_TEST_RAW_SECRET}" {
		t.Fatalf("nav = %v", nav)
	}

	plx, err := LoadRawSection("plex")
	if err != nil {
		t.Fatalf("LoadRawSection(plex) error = %v", err)
	}
	if plx["libraries"] != "Music, Jazz" {
		t.Fatalf("plex libraries = %q, want %q", plx["libraries"], "Music, Jazz")
	}

	// Canonical alias: [youtube] is returned for "ytmusic".
	yt, err := LoadRawSection("ytmusic")
	if err != nil {
		t.Fatalf("LoadRawSection(ytmusic) error = %v", err)
	}
	if yt["cookies_from"] != "firefox" || yt["enabled"] != "true" {
		t.Fatalf("yt = %v", yt)
	}

	// Missing section returns empty map without error.
	absent, err := LoadRawSection("tidal")
	if err != nil || len(absent) != 0 {
		t.Fatalf("absent = %v, err = %v", absent, err)
	}
}

// TestOverridesNoWelcome checks that NoWelcome clears welcome_track and that
// no other override touches it.
func TestOverridesNoWelcome(t *testing.T) {
	cfg := defaultConfig()
	cfg.WelcomeTrack = "welcome.mp3"
	Overrides{}.Apply(&cfg)
	if cfg.WelcomeTrack != "welcome.mp3" {
		t.Fatalf("empty overrides changed WelcomeTrack to %q", cfg.WelcomeTrack)
	}
	Overrides{NoWelcome: true}.Apply(&cfg)
	if cfg.WelcomeTrack != "" {
		t.Fatalf("NoWelcome left WelcomeTrack = %q", cfg.WelcomeTrack)
	}
}

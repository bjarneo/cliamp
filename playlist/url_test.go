package playlist

import "testing"

func TestIsURL(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{"http://example.com/stream.mp3", true},
		{"https://example.com/stream.mp3", true},
		{"ytsearch:lofi hip hop", true},
		{"ytsearch1:some song", true},
		{"ytsearch10:multi result query", true},
		{"scsearch:artist name", true},
		{"scsearch1:track name", true},
		{"scsearch10:multi result query", true},
		{"ytsearchabc:bad", false},
		{"/home/user/music/song.mp3", false},
		{"relative/path.flac", false},
		{"", false},
		{"ftp://files.example.com/song.mp3", false},
		{"spotify:track:abc123", false},
		// Flag-shaped inputs must never classify as URLs: everything that does
		// reaches yt-dlp as a positional argument.
		{"--exec=touch /tmp/pwned", false},
		{"-o/tmp/out", false},
		{"--config-location=/tmp/evil.conf", false},
		{"--ytsearch:x", false},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			if got := IsURL(tt.path); got != tt.want {
				t.Errorf("IsURL(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

func TestIsM3U(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{"https://example.com/playlist.m3u", true},
		{"https://example.com/playlist.m3u8", true},
		{"https://example.com/playlist.M3U", true},
		{"/home/user/playlist.m3u", true},
		{"/home/user/playlist.m3u8", true},
		{"https://example.com/stream.mp3", false},
		{"/home/user/song.mp3", false},
		{"", false},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			if got := IsM3U(tt.path); got != tt.want {
				t.Errorf("IsM3U(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

func TestIsLocalM3U(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{"/home/user/playlist.m3u", true},
		{"/home/user/playlist.m3u8", true},
		{"https://example.com/playlist.m3u", false},
		{"/home/user/song.mp3", false},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			if got := IsLocalM3U(tt.path); got != tt.want {
				t.Errorf("IsLocalM3U(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

func TestIsPLS(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{"https://example.com/station.pls", true},
		{"https://example.com/station.PLS", true},
		{"/home/user/station.pls", true},
		{"https://example.com/stream.mp3", false},
		{"/home/user/song.mp3", false},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			if got := IsPLS(tt.path); got != tt.want {
				t.Errorf("IsPLS(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

func TestIsLocalPLS(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{"/home/user/station.pls", true},
		{"https://example.com/station.pls", false},
		{"/home/user/song.mp3", false},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			if got := IsLocalPLS(tt.path); got != tt.want {
				t.Errorf("IsLocalPLS(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

func TestIsYouTubeURL(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{"https://www.youtube.com/watch?v=dQw4w9WgXcQ", true},
		{"https://youtube.com/watch?v=abc123", true},
		{"https://youtu.be/abc123", true},
		{"https://m.youtube.com/watch?v=abc123", true},
		// YouTube Music URLs should NOT match
		{"https://music.youtube.com/watch?v=abc123", false},
		// ytsearch protocols should NOT match
		{"ytsearch:lofi hip hop", false},
		{"ytsearch1:some song", false},
		{"ytsearch10:multi result query", false},
		// Non-YouTube
		{"https://soundcloud.com/artist/track", false},
		{"/local/file.mp3", false},
		{"", false},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			if got := IsYouTubeURL(tt.path); got != tt.want {
				t.Errorf("IsYouTubeURL(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

func TestIsYouTubeMusicURL(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{"https://music.youtube.com/watch?v=abc123", true},
		{"https://www.music.youtube.com/watch?v=abc123", true},
		// Regular YouTube should NOT match
		{"https://www.youtube.com/watch?v=abc123", false},
		{"https://youtu.be/abc123", false},
		{"/local/file.mp3", false},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			if got := IsYouTubeMusicURL(tt.path); got != tt.want {
				t.Errorf("IsYouTubeMusicURL(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

func TestIsYTDL(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		// YouTube
		{"https://www.youtube.com/watch?v=abc123", true},
		{"https://youtu.be/abc123", true},
		// YouTube Music
		{"https://music.youtube.com/watch?v=abc123", true},
		// Search protocols
		{"ytsearch:lofi hip hop", true},
		{"ytsearch1:some song", true},
		{"ytsearch10:multi result query", true},
		{"scsearch:artist name", true},
		{"scsearch1:track name", true},
		{"scsearch5:multi result query", true},
		// SoundCloud
		{"https://soundcloud.com/artist/track", true},
		{"https://on.soundcloud.com/QSWjV6ABJR5SICzGB3", true},
		{"https://m.soundcloud.com/artist/track", true},
		// Flat-playlist fallback when SoundCloud exposes only the api-v2 URL.
		{"https://api-v2.soundcloud.com/tracks/101", true},
		{"https://feeds.soundcloud.com/users/soundcloud:users:123/sounds.rss", false},
		// Mixcloud
		{"https://www.mixcloud.com/artist/show/", true},
		// Bandcamp
		{"https://bandcamp.com/album", true},
		{"https://artist.bandcamp.com/album/name", true},
		// Bandcamp's Subsonic API serves plain audio for the buffered pipeline.
		{"https://bandcamp.com/api/subsonic/rest/stream.view?id=t%3A1&u=fan", false},
		{"https://bandcamp.com/api/subsonic2/rest/stream?id=1", false}, // url override, any path
		// Bilibili
		{"https://bilibili.com/video/BV123", true},
		{"https://www.bilibili.com/video/BV123", true},
		{"https://space.bilibili.com/12345", true},
		{"https://b23.tv/abc123", true},
		// NetEase
		{"https://music.163.com/song?id=12345", true},
		// Non-YTDL
		{"https://example.com/stream.mp3", false},
		{"/local/file.mp3", false},
		{"", false},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			if got := IsYTDL(tt.path); got != tt.want {
				t.Errorf("IsYTDL(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

func TestIsMixcloudURL(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{"https://www.mixcloud.com/creator/show/", true},
		{"https://m.mixcloud.com/creator/show/", true},
		{"https://mixcloud.com/creator/show/", true},
		{"https://notmixcloud.com/creator/show/", false},
		{"https://mixcloud.com.example/creator/show/", false},
		{"/local/mixcloud.com/show.mp3", false},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			if got := IsMixcloudURL(tt.path); got != tt.want {
				t.Errorf("IsMixcloudURL(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

func TestIsFeed(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{"https://example.com/feed.xml", true},
		{"https://example.com/podcast.rss", true},
		{"https://example.com/feed.atom", true},
		{"https://example.com/podcast.XML", true},
		// Non-feed
		{"https://example.com/stream.mp3", false},
		{"/local/feed.xml", false}, // not a URL
		{"", false},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			if got := IsFeed(tt.path); got != tt.want {
				t.Errorf("IsFeed(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

func TestIsXiaoyuzhouEpisode(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{"https://www.xiaoyuzhoufm.com/episode/abc123", true},
		{"https://xiaoyuzhoufm.com/episode/abc123", true},
		{"https://m.xiaoyuzhoufm.com/episode/abc123", true},
		// Not an episode path
		{"https://www.xiaoyuzhoufm.com/podcast/abc123", false},
		// Not xiaoyuzhou
		{"https://example.com/episode/abc123", false},
		{"/local/file.mp3", false},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			if got := IsXiaoyuzhouEpisode(tt.path); got != tt.want {
				t.Errorf("IsXiaoyuzhouEpisode(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

func TestNormalizeHost(t *testing.T) {
	tests := []struct {
		host string
		want string
	}{
		{"youtube.com", "youtube.com"},
		{" WWW.YouTube.COM ", "youtube.com"},
		{"m.youtube.com", "youtube.com"},
		{"www.m.example.com", "example.com"},
		{"m.www.example.com", "www.example.com"},
		{"music.163.com", "music.163.com"},
		{"", ""},
	}
	for _, tt := range tests {
		t.Run(tt.host, func(t *testing.T) {
			if got := NormalizeHost(tt.host); got != tt.want {
				t.Errorf("NormalizeHost(%q) = %q, want %q", tt.host, got, tt.want)
			}
		})
	}
}

func TestHostOf(t *testing.T) {
	tests := []struct {
		path   string
		want   string
		wantOK bool
	}{
		{"https://youtube.com/watch?v=a", "youtube.com", true},
		{"https://WWW.YouTube.COM/watch?v=a", "youtube.com", true},
		{"https://m.youtube.com/watch?v=a", "youtube.com", true},
		{"https://www.music.youtube.com/watch?v=a", "music.youtube.com", true},
		{"http://example.com:8000/live", "example.com", true},
		// Only one www. and one m. prefix go, in that order.
		{"https://m.www.example.com/", "www.example.com", true},
		// A search expression is a URL with no host.
		{"ytsearch:lofi", "", true},
		{"https://[::1/stream", "", false},
		{"/local/youtube.com.mp3", "", false},
		{"", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			got, _, ok := hostOf(tt.path)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("hostOf(%q) = %q, %v, want %q, %v", tt.path, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

// A log line, a plugin and a media control client get a URL without the login
// of a media server. The other parameters stay, so two songs of a server keep
// different URLs.
func TestWithoutLogin(t *testing.T) {
	tests := []struct {
		name, url, want string
	}{
		{"Subsonic stream", "https://music.example/rest/stream?c=cliamp&id=s1&s=salt&t=token&u=user&v=1.0.0", "https://music.example/rest/stream?c=cliamp&id=s1&v=1.0.0"},
		{"Subsonic password", "https://music.example/sub/rest/download.view?id=s1&p=enc:7365&u=user", "https://music.example/sub/rest/download.view?id=s1"},
		{"Subsonic cover", "https://music.example/rest/getCoverArt?id=s1&s=salt&t=token&u=user", "https://music.example/rest/getCoverArt?id=s1"},
		{"Jellyfin", "https://jelly.example/Items/i1/Download?ApiKey=key&api_key=key", "https://jelly.example/Items/i1/Download"},
		{"Emby", "https://emby.example/emby/Items/7/Download?api_key=key", "https://emby.example/emby/Items/7/Download"},
		{"Plex", "http://plex.example:32400/library/parts/1/a.flac?download=1&X-Plex-Token=key", "http://plex.example:32400/library/parts/1/a.flac?download=1"},
		{"address with a password", "https://me:secret@jelly.example/Items/i1/Download?api_key=key", "https://jelly.example/Items/i1/Download"},
		{"radio with a password", "https://me:secret@radio.example/live?t=30", "https://me@radio.example/live?t=30"},
		{"SSH file with a password", "ssh://me:secret@nas/music/Who? #1.mp3", "ssh://me@nas/music/Who? #1.mp3"},
		{"malformed address", "https://music.example:port/rest/stream?id=s1&s=salt&t=token&u=user", "https://music.example:port/rest/stream"},
		{"radio", "https://radio.example/live?t=30&s=128&b=2&a=1", "https://radio.example/live?t=30&s=128&b=2&a=1"},
		{"search", "ytsearch1:who are you?", "ytsearch1:who are you?"},
		{"server URI", "navidrome:track:s1%3Fu=me", "navidrome:track:s1%3Fu=me"},
		{"file", "/music/who?api_key=1.mp3", "/music/who?api_key=1.mp3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := WithoutLogin(tt.url); got != tt.want {
				t.Errorf("WithoutLogin(%q) = %q, want %q", tt.url, got, tt.want)
			}
			track := Track{Path: tt.url, AlbumArtURL: tt.url}.WithoutLogin()
			wantArt := tt.url
			if tt.want != tt.url {
				wantArt = "" // the server refuses a cover request without the login
			}
			if track.Path != tt.want || track.AlbumArtURL != wantArt {
				t.Errorf("track = %q with the cover %q, want %q and %q", track.Path, track.AlbumArtURL, tt.want, wantArt)
			}
		})
	}
}

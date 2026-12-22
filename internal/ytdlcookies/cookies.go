// Package ytdlcookies stores the browser whose cookies yt-dlp reads for each
// host.
package ytdlcookies

import (
	"net/url"
	"strings"
	"sync"

	"github.com/bjarneo/cliamp/playlist"
)

var (
	mu     sync.RWMutex
	byHost = make(map[string]string)
)

// SetForHost associates a browser cookie source with a URL host. Passing an
// empty browser removes the association.
func SetForHost(host, browser string) {
	host = playlist.NormalizeHost(host)
	if host == "" {
		return
	}

	mu.Lock()
	defer mu.Unlock()

	browser = strings.TrimSpace(browser)
	if browser == "" {
		delete(byHost, host)
		return
	}
	byHost[host] = browser
}

// Args returns the yt-dlp arguments that read the cookies for rawURL from the
// browser of its host. It returns nil when the host has no browser.
func Args(rawURL string) []string {
	mu.RLock()
	defer mu.RUnlock()
	if browser := byHost[hostForURL(rawURL)]; browser != "" {
		return []string{"--cookies-from-browser", browser}
	}
	return nil
}

func hostForURL(rawURL string) string {
	rawURL = strings.TrimSpace(rawURL)
	lower := strings.ToLower(rawURL)
	switch {
	case strings.HasPrefix(lower, "scsearch"):
		return "soundcloud.com"
	case strings.HasPrefix(lower, "ytsearch"):
		return "youtube.com"
	}

	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	host := playlist.NormalizeHost(u.Hostname())
	if host == "soundcloud.com" || strings.HasSuffix(host, ".soundcloud.com") {
		return "soundcloud.com"
	}
	return host
}

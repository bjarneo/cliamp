// Package netease implements a playlist.Provider for NetEase Cloud Music.
package netease

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bjarneo/cliamp/internal/httpclient"
	"github.com/bjarneo/cliamp/internal/ytdlbin"
	"github.com/bjarneo/cliamp/internal/ytdlp"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
	"github.com/bjarneo/cliamp/resolve"
)

var (
	_ playlist.Provider = (*Provider)(nil)
	_ provider.Searcher = (*Provider)(nil)
)

const (
	defaultAPIBase = "https://music.163.com"
	probeURL       = "https://music.163.com/#/playlist?id=3778678"
	apiTimeout     = 15 * time.Second
	// neteaseCodeOK is the application-level success code in NetEase API
	// responses. It happens to share the value of HTTP 200 but is a distinct
	// field, so it gets its own constant rather than comparing to http.StatusOK.
	neteaseCodeOK = 200
	// tracksTimeout bounds one playlist load. A long playlist needs one song
	// detail request for each songDetailBatchSize tracks. The HTTP client
	// limits each request to apiTimeout.
	tracksTimeout = 2 * time.Minute
	// songDetailBatchSize is the number of song IDs in one /api/song/detail
	// request. The endpoint returns at most about 200 songs for one request
	// and drops the other IDs without an error, so keep this value low.
	songDetailBatchSize = 100
	// maxResponseBody limits each NetEase JSON response to 20 MiB.
	maxResponseBody = 20 << 20
	// maxPages limits user playlist pagination so a looping API response stops.
	maxPages = 100
)

// ErrNotAuthenticated is returned when browser cookies do not contain a
// signed-in NetEase Cloud Music account.
var ErrNotAuthenticated = errors.New("netease: browser session is not signed in")

// Config holds settings for the NetEase provider.
type Config struct {
	Enabled     bool
	CookiesFrom string
	CookiesFile string // Netscape-format cookies file; takes precedence over CookiesFrom
	UserID      string
}

// IsSet reports whether the provider should be exposed.
func (c Config) IsSet() bool { return c.Enabled }

// Account describes the signed-in NetEase account visible through cookies.
type Account struct {
	UserID   string
	Nickname string
	VIPType  int
}

type chartPlaylist struct {
	id   string
	name string
}

var charts = []chartPlaylist{
	{id: "3778678", name: "Hot Songs"},
	{id: "3779629", name: "New Songs"},
	{id: "19723756", name: "Rising Songs"},
	{id: "2884035", name: "Original Songs"},
}

// Provider implements playlist.Provider and provider.Searcher.
type Provider struct {
	apiBase          string
	httpClient       *http.Client
	cookiesFrom      string
	cookiesFile      string
	configuredUserID string
	userID           string

	mu           sync.Mutex
	cookieHeader string
	playlists    []playlist.PlaylistInfo
	account      *Account
}

// NewFromConfig returns a provider, or nil when NetEase is not enabled.
// Registers NetEase's yt-dlp cookie source so resolution and playback use the
// same signed-in browser session, or cookies file, without affecting other
// providers.
func NewFromConfig(cfg Config) *Provider {
	if !cfg.Enabled {
		return nil
	}
	cfg.CookiesFrom = strings.TrimSpace(cfg.CookiesFrom)
	resolve.SetYTDLCookiesForHost("music.163.com", cfg.CookiesFrom)
	resolve.SetYTDLCookiesFileForHost("music.163.com", cfg.CookiesFile)
	return New(cfg)
}

// New creates a NetEase provider.
func New(cfg Config) *Provider {
	uid := strings.TrimSpace(cfg.UserID)
	return &Provider{
		apiBase:          defaultAPIBase,
		httpClient:       httpclient.NewAPI(apiTimeout),
		cookiesFrom:      strings.TrimSpace(cfg.CookiesFrom),
		cookiesFile:      strings.TrimSpace(cfg.CookiesFile),
		configuredUserID: uid,
		userID:           uid,
	}
}

func newWithBase(cfg Config, base string) *Provider {
	p := New(cfg)
	p.apiBase = strings.TrimRight(base, "/")
	return p
}

func (p *Provider) Name() string { return "NetEase Cloud Music" }

// Refresh clears cached account and playlist state.
func (p *Provider) Refresh() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cookieHeader = ""
	p.playlists = nil
	p.account = nil
	p.userID = p.configuredUserID
}

// CheckLogin verifies that the given browser has a signed-in NetEase account.
func CheckLogin(ctx context.Context, browser string) (Account, error) {
	p := New(Config{Enabled: true, CookiesFrom: browser})
	return p.Account(ctx)
}

// Account returns the signed-in account from browser cookies.
func (p *Provider) Account(ctx context.Context) (Account, error) {
	p.mu.Lock()
	if p.account != nil {
		acc := *p.account
		p.mu.Unlock()
		return acc, nil
	}
	p.mu.Unlock()

	var resp accountResponse
	if err := p.apiGet(ctx, "/api/nuser/account/get", nil, &resp); err != nil {
		return Account{}, err
	}
	if resp.Code != neteaseCodeOK {
		return Account{}, fmt.Errorf("netease: account request failed with code %d", resp.Code)
	}
	uid := resp.Account.ID
	if uid == 0 {
		uid = resp.Profile.UserID
	}
	if uid == 0 {
		return Account{}, ErrNotAuthenticated
	}
	acc := Account{
		UserID:   strconv.FormatInt(uid, 10),
		Nickname: resp.Profile.Nickname,
		VIPType:  firstNonZero(resp.Profile.VIPType, resp.Account.VIPType),
	}

	p.mu.Lock()
	p.account = &acc
	if p.userID == "" {
		p.userID = acc.UserID
	}
	p.mu.Unlock()
	return acc, nil
}

// Playlists returns account playlists followed by public chart playlists.
func (p *Provider) Playlists() ([]playlist.PlaylistInfo, error) {
	p.mu.Lock()
	if p.playlists != nil {
		out := append([]playlist.PlaylistInfo(nil), p.playlists...)
		p.mu.Unlock()
		return out, nil
	}
	userID := p.userID
	p.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), apiTimeout)
	defer cancel()

	var infos []playlist.PlaylistInfo
	if userID == "" && (p.cookiesFrom != "" || p.cookiesFile != "") {
		acc, err := p.Account(ctx)
		if err != nil {
			return nil, err
		}
		userID = acc.UserID
	}
	if userID != "" {
		userLists, err := p.userPlaylists(ctx, userID)
		if err != nil {
			return nil, err
		}
		infos = append(infos, userLists...)
	}
	infos = append(infos, chartPlaylists()...)

	p.mu.Lock()
	p.playlists = append([]playlist.PlaylistInfo(nil), infos...)
	p.mu.Unlock()
	return infos, nil
}

// Tracks returns tracks for a user playlist or built-in chart playlist.
func (p *Provider) Tracks(playlistID string) ([]playlist.Track, error) {
	id, err := cleanPlaylistID(playlistID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), tracksTimeout)
	defer cancel()

	songs, err := p.playlistSongs(ctx, id)
	if err != nil {
		return nil, err
	}
	return songsToTracks(songs), nil
}

// playlistSongs returns every song of the playlist in playlist order. The v6
// detail endpoint returns all the track IDs but only a preview of the songs.
// /api/song/detail supplies the songs that the preview does not cover. An ID
// that the song lookup does not return is left out.
func (p *Provider) playlistSongs(ctx context.Context, id string) ([]song, error) {
	params := url.Values{"id": {id}, "n": {"100000"}, "s": {"0"}}
	var resp playlistDetailResponse
	if err := p.apiGet(ctx, "/api/v6/playlist/detail", params, &resp); err != nil {
		return nil, fmt.Errorf("netease: playlist detail: %w", err)
	}
	if resp.Code != neteaseCodeOK {
		return nil, fmt.Errorf("netease: playlist detail failed with code %d", resp.Code)
	}
	known := make(map[int64]song, len(resp.Playlist.TrackIDs))
	preview := make([]song, 0, len(resp.Playlist.Tracks))
	for _, t := range resp.Playlist.Tracks {
		s := song(t)
		known[s.ID] = s
		preview = append(preview, s)
	}
	if len(resp.Playlist.TrackIDs) == 0 {
		return preview, nil
	}

	var missing []int64
	queued := map[int64]bool{}
	for _, t := range resp.Playlist.TrackIDs {
		if _, ok := known[t.ID]; !ok && !queued[t.ID] {
			queued[t.ID] = true
			missing = append(missing, t.ID)
		}
	}
	if err := p.songDetails(ctx, missing, known); err != nil {
		return nil, err
	}

	songs := make([]song, 0, len(resp.Playlist.TrackIDs))
	for _, t := range resp.Playlist.TrackIDs {
		if s, ok := known[t.ID]; ok {
			songs = append(songs, s)
		}
	}
	return songs, nil
}

// songDetails looks up the songs of ids in batches of songDetailBatchSize and
// adds each song to into. A failed batch fails the whole lookup.
func (p *Provider) songDetails(ctx context.Context, ids []int64, into map[int64]song) error {
	for start := 0; start < len(ids); start += songDetailBatchSize {
		batch := ids[start:min(start+songDetailBatchSize, len(ids))]
		params := url.Values{"ids": {idList(batch)}}
		var resp songDetailResponse
		if err := p.apiGet(ctx, "/api/song/detail", params, &resp); err != nil {
			return fmt.Errorf("netease: song detail: %w", err)
		}
		if resp.Code != neteaseCodeOK {
			return fmt.Errorf("netease: song detail failed with code %d", resp.Code)
		}
		for _, s := range resp.Songs {
			into[s.ID] = s
		}
	}
	return nil
}

// idList formats ids as the JSON array that /api/song/detail reads.
func idList(ids []int64) string {
	b := make([]byte, 0, 2+len(ids)*12)
	b = append(b, '[')
	for i, id := range ids {
		if i > 0 {
			b = append(b, ',')
		}
		b = strconv.AppendInt(b, id, 10)
	}
	return string(append(b, ']'))
}

// SearchTracks searches NetEase songs.
func (p *Provider) SearchTracks(ctx context.Context, query string, limit int) ([]playlist.Track, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 20
	}
	params := url.Values{
		"s":      {q},
		"type":   {"1"},
		"offset": {"0"},
		"limit":  {strconv.Itoa(limit)},
	}
	var resp searchResponse
	if err := p.apiGet(ctx, "/api/search/get/web", params, &resp); err != nil {
		return nil, err
	}
	if resp.Code != neteaseCodeOK {
		return nil, fmt.Errorf("netease: search failed with code %d", resp.Code)
	}
	return songsToTracks(resp.Result.Songs), nil
}

func (p *Provider) userPlaylists(ctx context.Context, userID string) ([]playlist.PlaylistInfo, error) {
	uid, err := strconv.ParseInt(strings.TrimSpace(userID), 10, 64)
	if err != nil || uid <= 0 {
		return nil, fmt.Errorf("netease: invalid user_id %q", userID)
	}
	const pageSize = 100
	var out []playlist.PlaylistInfo
	for page, offset := 0, 0; page < maxPages; page, offset = page+1, offset+pageSize {
		params := url.Values{
			"uid":    {strconv.FormatInt(uid, 10)},
			"limit":  {strconv.Itoa(pageSize)},
			"offset": {strconv.Itoa(offset)},
		}
		var resp userPlaylistsResponse
		if err := p.apiGet(ctx, "/api/user/playlist", params, &resp); err != nil {
			return nil, err
		}
		if resp.Code != neteaseCodeOK {
			return nil, fmt.Errorf("netease: playlist request failed with code %d", resp.Code)
		}
		for _, item := range resp.Playlist {
			section := "Saved Playlists"
			if item.UserID == uid {
				section = "My Playlists"
			}
			name := strings.TrimSpace(item.Name)
			if item.SpecialType == 5 {
				name = "Liked Songs"
				section = "My Playlists"
			}
			if name == "" {
				name = "Untitled Playlist"
			}
			out = append(out, playlist.PlaylistInfo{
				ID:         "user:" + strconv.FormatInt(item.ID, 10),
				Name:       name,
				TrackCount: item.TrackCount,
				Section:    section,
			})
		}
		if len(resp.Playlist) < pageSize {
			break
		}
	}
	return out, nil
}

func chartPlaylists() []playlist.PlaylistInfo {
	out := make([]playlist.PlaylistInfo, 0, len(charts))
	for _, chart := range charts {
		out = append(out, playlist.PlaylistInfo{
			ID:      "chart:" + chart.id,
			Name:    chart.name,
			Section: "Charts",
		})
	}
	return out
}

func cleanPlaylistID(id string) (string, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return "", fmt.Errorf("netease: empty playlist id")
	}
	if v, ok := strings.CutPrefix(id, "user:"); ok {
		id = v
	} else if v, ok := strings.CutPrefix(id, "chart:"); ok {
		id = v
	}
	if _, err := strconv.ParseInt(id, 10, 64); err != nil {
		return "", fmt.Errorf("netease: invalid playlist id %q", id)
	}
	return id, nil
}

func songsToTracks(songs []song) []playlist.Track {
	tracks := make([]playlist.Track, 0, len(songs))
	for _, s := range songs {
		if s.ID == 0 {
			continue
		}
		tracks = append(tracks, playlist.Track{
			Path:         songURL(s.ID),
			Title:        s.Name,
			Artist:       joinArtists(s.Artists),
			Album:        s.Album.Name,
			TrackNumber:  s.TrackNumber,
			Stream:       true,
			DurationSecs: millisToSeconds(s.DurationMS),
			ProviderMeta: map[string]string{provider.MetaNetEaseID: strconv.FormatInt(s.ID, 10)},
		})
	}
	return tracks
}

func songURL(id int64) string {
	return "https://music.163.com/#/song?id=" + strconv.FormatInt(id, 10)
}

func joinArtists(artists []artist) string {
	if len(artists) == 0 {
		return ""
	}
	names := make([]string, 0, len(artists))
	for _, a := range artists {
		if name := strings.TrimSpace(a.Name); name != "" {
			names = append(names, name)
		}
	}
	return strings.Join(names, ", ")
}

func millisToSeconds(ms int) int {
	if ms <= 0 {
		return 0
	}
	return (ms + 999) / 1000
}

func firstNonZero(values ...int) int {
	for _, v := range values {
		if v != 0 {
			return v
		}
	}
	return 0
}

func (p *Provider) apiGet(ctx context.Context, path string, params url.Values, out any) error {
	endpoint, err := url.Parse(p.apiBase + path)
	if err != nil {
		return err
	}
	if params != nil {
		endpoint.RawQuery = params.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Referer", p.apiBase+"/")
	if header, err := p.ensureCookieHeader(ctx); err != nil {
		return err
	} else if header != "" {
		req.Header.Set("Cookie", header)
	}

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("netease: http status %s", resp.Status)
	}
	if err := httpclient.ReadJSON(resp.Body, maxResponseBody, out); err != nil {
		return fmt.Errorf("netease: decode response: %w", err)
	}
	return nil
}

func (p *Provider) ensureCookieHeader(ctx context.Context) (string, error) {
	if p.cookiesFrom == "" && p.cookiesFile == "" {
		return "", nil
	}
	p.mu.Lock()
	if p.cookieHeader != "" {
		header := p.cookieHeader
		p.mu.Unlock()
		return header, nil
	}
	p.mu.Unlock()

	var header string
	var err error
	if p.cookiesFile != "" {
		header, err = fileCookieHeader(p.cookiesFile)
	} else {
		header, err = extractBrowserCookieHeader(ctx, p.cookiesFrom)
	}
	if err != nil {
		return "", err
	}
	p.mu.Lock()
	p.cookieHeader = header
	p.mu.Unlock()
	return header, nil
}

func extractBrowserCookieHeader(ctx context.Context, browser string) (string, error) {
	if _, err := ytdlbin.LookPath(); err != nil {
		return "", fmt.Errorf("%w. Install with: %s", ytdlbin.NotFoundError(), ytdlp.InstallHint())
	}
	dir, err := os.MkdirTemp("", "cliamp-netease-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	if err := os.Chmod(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "cookies.txt")

	cmdCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := ytdlbin.CommandContext(cmdCtx,
		"--cookies-from-browser", browser,
		"--cookies", path,
		"--flat-playlist",
		"--playlist-end", "1",
		"--socket-timeout", "15",
		"--print", "title",
		"--",
		probeURL,
	)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return "", fmt.Errorf("netease: load browser cookies: %s: %w", msg, err)
		}
		return "", fmt.Errorf("netease: load browser cookies: %w", err)
	}
	header, err := cookieHeaderFromNetscapeFile(path)
	if err != nil {
		return "", err
	}
	if header == "" {
		return "", fmt.Errorf("netease: no NetEase cookies found in browser session")
	}
	return header, nil
}

// fileCookieHeader reads the NetEase cookies from a Netscape-format cookies
// file, without yt-dlp.
func fileCookieHeader(path string) (string, error) {
	header, err := cookieHeaderFromNetscapeFile(path)
	if err != nil {
		return "", fmt.Errorf("netease: read cookies file: %w", err)
	}
	if header == "" {
		return "", fmt.Errorf("netease: no NetEase cookies found in %s", path)
	}
	return header, nil
}

// cookieHeaderFromNetscapeFile builds a Cookie header from the NetEase cookies
// in a Netscape cookies file. Expired entries are skipped before the first
// entry of each name is kept.
func cookieHeaderFromNetscapeFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	now := time.Now().Unix()
	seen := map[string]bool{}
	var pairs []string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "# Netscape") || strings.HasPrefix(line, "# This file") {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) < 7 {
			continue
		}
		domain := strings.TrimPrefix(fields[0], "#HttpOnly_")
		if !isNetEaseCookieDomain(domain) {
			continue
		}
		// 0 marks a session cookie, which does not expire.
		if expires, err := strconv.ParseInt(fields[4], 10, 64); err == nil && expires != 0 && expires <= now {
			continue
		}
		name := fields[5]
		value := fields[6]
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		pairs = append(pairs, name+"="+value)
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	return strings.Join(pairs, "; "), nil
}

func isNetEaseCookieDomain(domain string) bool {
	domain = strings.TrimPrefix(strings.ToLower(domain), ".")
	return domain == "163.com" || domain == "music.163.com" || strings.HasSuffix(domain, ".music.163.com")
}

type accountResponse struct {
	Code    int `json:"code"`
	Account struct {
		ID      int64 `json:"id"`
		VIPType int   `json:"vipType"`
	} `json:"account"`
	Profile struct {
		UserID   int64  `json:"userId"`
		Nickname string `json:"nickname"`
		VIPType  int    `json:"vipType"`
	} `json:"profile"`
}

type userPlaylistsResponse struct {
	Code     int            `json:"code"`
	Playlist []playlistItem `json:"playlist"`
}

type playlistItem struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	UserID      int64  `json:"userId"`
	TrackCount  int    `json:"trackCount"`
	SpecialType int    `json:"specialType"`
}

// playlistDetailResponse is the /api/v6/playlist/detail response. Tracks is a
// preview. TrackIDs lists every track in playlist order.
type playlistDetailResponse struct {
	Code     int `json:"code"`
	Playlist struct {
		Tracks   []v6Song `json:"tracks"`
		TrackIDs []struct {
			ID int64 `json:"id"`
		} `json:"trackIds"`
	} `json:"playlist"`
}

type songDetailResponse struct {
	Code  int    `json:"code"`
	Songs []song `json:"songs"`
}

// v6Song is a song in the v6 format, which uses short JSON names. It has the
// same fields as song, so song(v) converts it.
type v6Song struct {
	ID          int64    `json:"id"`
	Name        string   `json:"name"`
	DurationMS  int      `json:"dt"`
	TrackNumber int      `json:"no"`
	Artists     []artist `json:"ar"`
	Album       album    `json:"al"`
}

type searchResponse struct {
	Code   int `json:"code"`
	Result struct {
		Songs []song `json:"songs"`
	} `json:"result"`
}

type song struct {
	ID          int64    `json:"id"`
	Name        string   `json:"name"`
	DurationMS  int      `json:"duration"`
	TrackNumber int      `json:"no"`
	Artists     []artist `json:"artists"`
	Album       album    `json:"album"`
}

type artist struct {
	Name string `json:"name"`
}

type album struct {
	Name string `json:"name"`
}

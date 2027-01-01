package main

import (
	"context"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/external/emby"
	"github.com/bjarneo/cliamp/external/jellyfin"
	"github.com/bjarneo/cliamp/external/local"
	"github.com/bjarneo/cliamp/external/navidrome"
	"github.com/bjarneo/cliamp/external/plex"
	"github.com/bjarneo/cliamp/external/podcast"
	"github.com/bjarneo/cliamp/external/radio"
	"github.com/bjarneo/cliamp/external/radiometa"
	"github.com/bjarneo/cliamp/external/spotify"
	"github.com/bjarneo/cliamp/favorites"
	"github.com/bjarneo/cliamp/history"
	"github.com/bjarneo/cliamp/internal/embyapi"
	"github.com/bjarneo/cliamp/internal/httpclient"
	"github.com/bjarneo/cliamp/internal/resume"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/plugin"
	"github.com/bjarneo/cliamp/provider"
	"github.com/bjarneo/cliamp/ui/model"
)

// providerSet holds the providers of one run, in the order of the provider
// list. The player hooks, the sign-in observers and the shutdown find the
// providers in entries. A provider.CustomStreamer or a provider.Closer needs
// no code here.
type providerSet struct {
	entries []provider.Entry
	// local, favorites and history are nil when the config directory is
	// unavailable. The local provider and the Model share the two stores.
	local          *local.Provider
	favorites      *favorites.Store
	history        *history.Store
	radioFavorites *radio.Favorites
	// plugins names the step for a track whose plugin does not run.
	plugins *plugin.Manager
}

// providerKey is one provider that --provider and the provider config key
// accept.
type providerKey struct {
	key  string // the value of --provider and of the provider config key
	name string // the display name in the provider list
	// optional marks a provider that registers only when it is configured.
	// The log names each optional provider that is not configured.
	optional bool
}

// providerKeys lists the native providers that --provider accepts, in help order.
// The flag help, the flag check, the provider names and the log of skipped
// providers all come from this table. The local provider is not a
// --provider value.
var providerKeys = []providerKey{
	{key: "cliamp", name: "cliamp radio"},
	{key: "radio", name: "Radio"},
	{key: "podcast", name: "Podcasts"},
	{key: "navidrome", name: "Navidrome", optional: true},
	{key: "plex", name: "Plex", optional: true},
	{key: "jellyfin", name: "Jellyfin", optional: true},
	{key: "emby", name: "Emby", optional: true},
	{key: "spotify", name: "Spotify", optional: true},
}

// providerName returns the display name of the provider key.
func providerName(key string) string {
	for _, pk := range providerKeys {
		if pk.key == key {
			return pk.name
		}
	}
	return key
}

// providerFlagValues lists the choices for --provider in help and errors.
func providerFlagValues() string {
	var values []string
	for _, pk := range providerKeys {
		values = append(values, pk.key)
	}
	return strings.Join(values, ", ") + ", or an installed Wasm provider ID"
}

// parseProviderKey returns the provider key that the --provider value v
// names. It accepts a key or an alias in any case.
func parseProviderKey(v string) (string, error) {
	v = strings.ToLower(v)
	for _, pk := range providerKeys {
		if v == pk.key {
			return pk.key, nil
		}
	}
	id := v
	if id == "abs" {
		id = "audiobookshelf"
	}
	if plugin.InstalledProvider(id) {
		return id, nil
	}
	return "", usageErrorf("--provider must be %s (got %q)", providerFlagValues(), v)
}

// reservedProviders holds the IDs and the lower-case names that the provider of
// a plugin cannot use.
func reservedProviders() map[string]bool {
	reserved := map[string]bool{"local": true, "abs": true}
	for _, pk := range providerKeys {
		reserved[pk.key] = true
		reserved[strings.ToLower(pk.name)] = true
	}
	return reserved
}

func (s *providerSet) addPlugins(m *plugin.Manager) {
	s.plugins = m
	reserved := reservedProviders()
	for _, e := range m.Providers() {
		name := strings.ToLower(e.Name)
		if reserved[e.Key] || reserved[name] {
			logProviderSkipped(e.Name, e.Key, "duplicate provider ID or name")
			continue
		}
		reserved[e.Key], reserved[name] = true, true
		s.entries = append(s.entries, e)
		logProviderRegistered(e.Name, e.Key)
	}
}

// newNavidrome returns the client of the Navidrome server, or nil. A
// configured server takes precedence over the environment variables.
func newNavidrome(cfg config.NavidromeConfig) *navidrome.NavidromeClient {
	if nav := navidrome.NewFromConfig(cfg); nav != nil {
		return nav
	}
	return navidrome.NewFromEnv(cfg)
}

// streamOwner finds the configured server that a saved stream URL belongs to.
// The URLs of Jellyfin and Emby have one form, so the address tells them apart.
func streamOwner(cfg config.Config, nav *navidrome.NavidromeClient) playlist.StreamOwner {
	return func(rawURL string) (server, id string, ok bool) {
		if nav != nil {
			if id, ok := nav.StreamTrackID(rawURL); ok {
				return "navidrome", id, true
			}
		}
		if cfg.Jellyfin.IsSet() {
			if id, ok := embyapi.StreamItemID(cfg.Jellyfin.URL, rawURL); ok {
				return "jellyfin", id, true
			}
		}
		if cfg.Emby.IsSet() {
			if id, ok := embyapi.StreamItemID(cfg.Emby.URL, rawURL); ok {
				return "emby", id, true
			}
		}
		return "", "", false
	}
}

// buildProviders creates the public providers and the configured native accounts.
func buildProviders(cfg config.Config) *providerSet {
	nav := newNavidrome(cfg.Navidrome)
	playlist.SetStreamOwner(streamOwner(cfg, nav)) // before the stores load
	s := &providerSet{radioFavorites: radio.LoadFavorites()}
	radioProv := radio.New(radio.Options{
		Favorites:   s.radioFavorites,
		Country:     cfg.Radio.Country,
		SaveCountry: config.SaveRadioCountry,
	})
	s.favorites, s.history = favorites.New(), history.New()
	s.local = local.New(s.favorites, s.history)
	// The virtual Favorites playlist reserves the name of a Favorites.toml
	// playlist. Bookmarks became favorites. Copy the old bookmarks one time.
	if err := s.local.MigrateFavoritesFile(); err != nil {
		applog.Warn("favorites playlist migration: %v", err)
	}
	if added, err := s.local.MigrateBookmarks(); err != nil {
		applog.Warn("bookmark migration: %v", err)
	} else if added > 0 {
		applog.Info("copied %d bookmarks into favorites", added)
	}

	add := func(key string, p playlist.Provider) {
		s.entries = append(s.entries, provider.Entry{Key: key, Name: providerName(key), Provider: p})
	}
	// The cliamp radio channels come first: they are the view cliamp opens on.
	add("cliamp", radio.NewChannels())
	add("radio", radioProv)
	if s.local != nil {
		s.entries = append(s.entries, provider.Entry{Key: "local", Name: "Local", Provider: s.local})
	} else {
		logProviderSkipped("Local", "local", "config directory unavailable")
	}
	add("podcast", podcast.New(cfg.Podcast.Country))

	if nav != nil {
		nav.SaveSort = config.SaveNavidromeSort
		add("navidrome", navidrome.WithStartView(nav, cfg.Navidrome.StartView))
	}
	if p := plex.NewFromConfig(cfg.Plex); p != nil {
		add("plex", p)
	}
	if p := jellyfin.NewFromConfig(cfg.Jellyfin); p != nil {
		add("jellyfin", jellyfin.WithStartView(p, cfg.Jellyfin.StartView))
	}
	if p := emby.NewFromConfig(cfg.Emby); p != nil {
		add("emby", p)
	}
	if cfg.Spotify.IsSet() {
		clientID := cfg.Spotify.ResolveClientID(spotify.DefaultClientID)
		add("spotify", spotify.NewWithOptions(spotify.Options{
			ClientID: clientID,
			Bitrate:  cfg.Spotify.Bitrate,
			Backend:  cfg.Spotify.Backend,
			Soloist: spotify.SoloistOptions{
				APIKey:      cfg.Spotify.SoloistAPIKey,
				BinaryPath:  cfg.Spotify.SoloistPath,
				DeviceName:  cfg.Spotify.SoloistDevice,
				Quality:     cfg.Spotify.SoloistQuality,
				Capture:     cfg.Spotify.SoloistCapture,
				AudioDevice: cfg.AudioDevice,
			},
		}))
	}

	logProviderWiring(s.entries)
	return s
}

// Close releases the providers that implement provider.Closer.
func (s *providerSet) Close() {
	for _, e := range s.entries {
		if c, ok := e.Provider.(provider.Closer); ok {
			c.Close()
		}
	}
}

// localPlaylists returns the local provider for model.New. With no config
// directory it returns a nil interface. A nil *local.Provider in the
// interface would look set to the Model, which then calls it and panics.
func (s *providerSet) localPlaylists() playlist.Provider {
	if s.local == nil {
		return nil
	}
	return s.local
}

// resumeServer returns the Jellyfin or Emby provider when key names one that
// is configured. When such a server is the default provider, cliamp saves
// the list that a track was played from and restores it at the next start.
// It returns nil for any other key.
func (s *providerSet) resumeServer(key string) *embyapi.Provider {
	for _, e := range s.entries {
		if e.Key != key {
			continue
		}
		switch p := e.Provider.(type) {
		case *jellyfin.Provider:
			return p.Provider
		case *emby.Provider:
			return p.Provider
		case *embyapi.Provider:
			return p
		}
	}
	return nil
}

// registerPlayerHooks registers with p the stream factories and source
// resolvers of the providers, and the rules that pick the pipeline of a URL.
func (s *providerSet) registerPlayerHooks(p *player.Player) {
	// A saved track of a server that is not configured gets a clear error. A
	// configured server replaces its resolver below.
	notConfigured := func(key string) player.SourceResolver {
		return func(context.Context, string) (player.ResolvedSource, error) {
			return player.ResolvedSource{}, fmt.Errorf("%s is not configured", providerName(key))
		}
	}
	for _, key := range []string{"navidrome", "plex", "jellyfin", "emby"} {
		p.RegisterSourceResolver(playlist.ServerTrackURI(key, ""), notConfigured(key))
	}
	// Spotify plays without a resolver, so nothing replaces this one.
	if !slices.ContainsFunc(s.entries, func(e provider.Entry) bool { return e.Key == "spotify" }) {
		p.RegisterSourceResolver("spotify:", notConfigured("spotify"))
	}
	// So does a saved track of a plugin that does not run. A plugin that runs
	// replaces the resolver, or its longer prefix wins.
	for _, known := range plugin.ProviderPlugins {
		if known.LegacyPrefix != "" {
			p.RegisterSourceResolver(known.LegacyPrefix, func(context.Context, string) (player.ResolvedSource, error) {
				return player.ResolvedSource{}, s.plugins.TrackError(known.ID)
			})
		}
	}
	for _, prefix := range []string{"plugin://", "plugin+"} {
		p.RegisterSourceResolver(prefix, func(_ context.Context, uri string) (player.ResolvedSource, error) {
			_, rest, _ := strings.Cut(uri, "://")
			id, _, _ := strings.Cut(rest, "/")
			return player.ResolvedSource{}, s.plugins.TrackError(id)
		})
	}
	// Jellyfin and Emby tracks carry token-free URIs, as Plex tracks do. The
	// provider adds the login in memory when playback starts, and it signs in
	// again when the server ended the session.
	var servers []*embyapi.Provider
	serverSource := func(server *embyapi.Provider, source string) (player.ResolvedSource, error) {
		u, err := server.ResolveSource(source)
		return player.ResolvedSource{URL: u, Buffered: true, Refused: func(cause error) (string, error) {
			return server.SourceRefused(u, cause)
		}}, err
	}
	addServer := func(key string, server *embyapi.Provider) {
		servers = append(servers, server)
		p.RegisterSourceResolver(playlist.ServerTrackURI(key, ""), func(_ context.Context, uri string) (player.ResolvedSource, error) {
			return serverSource(server, uri)
		})
	}
	for _, e := range s.entries {
		if sp, ok := e.Provider.(*spotify.SpotifyProvider); ok && sp.UsesSoloist() {
			for _, scheme := range sp.URISchemes() {
				p.RegisterNoPreloadScheme(scheme)
				if sp.UsesPCMCapture() {
					p.RegisterStreamerFactory(scheme, sp.NewStreamer)
				} else {
					p.RegisterExternalPlayer(scheme, sp.ExternalPlayer())
				}
			}
			continue
		}
		if cs, ok := e.Provider.(provider.CustomStreamer); ok {
			for _, scheme := range cs.URISchemes() {
				p.RegisterStreamerFactory(scheme, cs.NewStreamer)
			}
		}
		switch prov := e.Provider.(type) {
		case *plugin.Source:
			prov.Register(p)
		case *plex.Provider:
			// Plex tracks carry token-free plex:track: URIs; the provider
			// adds the token in memory when playback starts.
			p.RegisterSourceResolver(plex.TrackURIPrefix, func(_ context.Context, uri string) (player.ResolvedSource, error) {
				u, err := prov.ResolveSource(uri)
				if err != nil {
					return player.ResolvedSource{}, fmt.Errorf("resolve Plex source: %w", err)
				}
				return player.ResolvedSource{URL: u, Buffered: true, Missing: func(cause error) (string, error) {
					return prov.SourceMissing(uri, u, cause)
				}}, nil
			})
		case navidromeProvider:
			p.RegisterHostHeaders(prov.HostHeaders())
			// Navidrome tracks carry token-free navidrome:track: URIs, as
			// Plex tracks do.
			p.RegisterSourceResolver(playlist.ServerTrackURI(e.Key, ""), func(_ context.Context, uri string) (player.ResolvedSource, error) {
				u, err := prov.ResolveSource(uri)
				return player.ResolvedSource{URL: u, Buffered: true}, err
			})
		case *jellyfin.Provider:
			addServer(e.Key, prov.Provider)
		case *emby.Provider:
			addServer(e.Key, prov.Provider)
		case *embyapi.Provider:
			addServer(e.Key, prov)
		}
	}
	if len(servers) > 0 {
		// A feed or a plugin can give a Jellyfin or Emby URL. Refresh it without
		// changing its logical path. The URL of another server plays as is.
		refresh := func(_ context.Context, rawURL string) (player.ResolvedSource, error) {
			for _, server := range servers {
				if server.OwnsSource(rawURL) {
					return serverSource(server, rawURL)
				}
			}
			return player.ResolvedSource{URL: rawURL}, nil
		}
		for _, scheme := range []string{"http://", "https://"} {
			p.RegisterSourceResolver(scheme, refresh)
		}
	}

	p.RegisterBufferedURLMatcher(isBufferedProviderURL)
	p.RegisterYTDLMatcher(playlist.IsYTDL)

	// Pull now-playing for stations that carry no inline ICY metadata (NTS, FIP).
	p.RegisterStreamMetadataResolver(radiometa.Resolver)
}

// isBufferedProviderURL reports whether u is a provider stream endpoint that
// needs the buffered download pipeline rather than the live-stream one. These
// are finite files with a known length, so buffering gives seeking and gapless
// playback. It matches every provider, configured or not, because history,
// favorites and saved playlists keep these URLs.
func isBufferedProviderURL(u string) bool {
	return navidrome.IsSubsonicStreamURL(u) ||
		jellyfin.IsStreamURL(u) ||
		emby.IsStreamURL(u) ||
		plex.IsStreamURL(u)
}

// observeAuthURLs sends the Spotify sign-in URL to the provider pane.
func (s *providerSet) observeAuthURLs(send func(tea.Msg)) (restore func()) {
	for _, e := range s.entries {
		if p, ok := e.Provider.(*spotify.SpotifyProvider); ok {
			spotify.SetAuthURLObserver(func(u string) {
				send(model.ProvAuthURLMsg{ProviderName: p.Name(), URL: u})
			})
			return func() { spotify.SetAuthURLObserver(nil) }
		}
	}
	return func() {}
}

// serverResumeSaver saves the play context of each track that server owns,
// so the next start can restore it. The welcome track at welcomePath is not
// saved, so it never replaces the context saved before it.
func serverResumeSaver(server *embyapi.Provider, welcomePath string) model.ResumeSaver {
	var saver resume.Saver
	return func(track playlist.Track, positionSec int, context []playlist.Track, contextIndex int) {
		if track.Path == welcomePath {
			return
		}
		if _, ok := server.RestoreTrack(track); !ok {
			return
		}
		saver.Save(resume.State{
			Path: track.Path, PositionSec: positionSec,
			Context: context, ContextIndex: contextIndex,
		})
	}
}

// restoreServerContext rebuilds the saved play context of a Jellyfin or
// Emby server. It returns the tracks, the index and the path of the track
// that played. It fails when that track is not from this server.
func restoreServerContext(state resume.State, prov *embyapi.Provider) ([]playlist.Track, int, string, bool) {
	if prov == nil || len(state.Context) == 0 {
		return nil, 0, "", false
	}
	index := state.ContextIndex
	if index < 0 || index >= len(state.Context) || state.Context[index].Path != state.Path {
		index = -1
		for i, track := range state.Context {
			if track.Path == state.Path {
				index = i
				break
			}
		}
	}
	if index < 0 {
		return nil, 0, "", false
	}
	if _, ok := prov.RestoreTrack(state.Context[index]); !ok {
		return nil, 0, "", false
	}

	tracks := append([]playlist.Track(nil), state.Context...)
	for i, track := range tracks {
		if restored, ok := prov.RestoreTrack(track); ok {
			tracks[i] = restored
		}
	}
	return tracks, index, tracks[index].Path, true
}

// logProviderRegistered records that a provider joined the active set. It
// writes to the log file only, so it never disturbs the TUI. See issue #406.
func logProviderRegistered(name, key string) {
	applog.Info("provider registered: name=%s key=%s", name, key)
}

// logProviderSkipped records why a provider did not register. It writes to
// the log file only, so it never disturbs the TUI. See issue #406.
func logProviderSkipped(name, key, reason string) {
	applog.Info("provider skipped: name=%s key=%s reason=%s", name, key, reason)
}

// logProviderWiring logs each native provider and each absent optional provider.
func logProviderWiring(providers []provider.Entry) {
	registered := make(map[string]bool, len(providers))
	for _, p := range providers {
		logProviderRegistered(p.Name, p.Key)
		registered[p.Key] = true
	}
	for _, pk := range providerKeys {
		if pk.optional && !registered[pk.key] {
			logProviderSkipped(pk.name, pk.key, "not configured")
		}
	}
}

// navidromeProvider matches the Navidrome client and its start_view wrapper.
type navidromeProvider interface {
	HostHeaders() *httpclient.HostHeaders
	ResolveSource(uri string) (string, error)
}

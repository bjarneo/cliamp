package plugin

import "slices"

// ProviderPlugin is a provider plugin of the cliamp organization on GitHub.
// Its repository is cliamp/provider-<ID>.
type ProviderPlugin struct {
	ID, Name string
	// Views are the IDs of the providers that the plugin adds to its own.
	Views []string
	// LegacyPrefix starts the path of a track that cliamp saved before the
	// provider became a plugin. The manifest of the plugin has the same prefix.
	LegacyPrefix string
}

// ProviderPlugins lists the provider plugins that docs/providers.md and the
// website name.
var ProviderPlugins = []ProviderPlugin{
	{ID: "audiobookshelf", Name: "Audiobookshelf"},
	{ID: "bandcamp", Name: "Bandcamp"},
	{ID: "ibroadcast", Name: "iBroadcast", LegacyPrefix: "ibroadcast://track/"},
	{ID: "lyrion", Name: "Lyrion", LegacyPrefix: "lyrion://track/"},
	{ID: "mixcloud", Name: "Mixcloud"},
	{ID: "netease", Name: "NetEase Cloud Music"},
	{ID: "qobuz", Name: "Qobuz", LegacyPrefix: "qobuz://track/"},
	{ID: "soundcloud", Name: "SoundCloud"},
	{ID: "telegram", Name: "Telegram", LegacyPrefix: "telegram:"},
	{ID: "tidal", Name: "Tidal", LegacyPrefix: "tidal://track/"},
	{ID: "yandex", Name: "Yandex Music", LegacyPrefix: "yandex:track:"},
	{ID: "ytmusic", Name: "YouTube Music", Views: []string{"yt", "youtube"}},
}

// FindProviderPlugin returns the provider plugin that supplies the provider id.
func FindProviderPlugin(id string) (ProviderPlugin, bool) {
	for _, p := range ProviderPlugins {
		if p.ID == id || slices.Contains(p.Views, id) {
			return p, true
		}
	}
	return ProviderPlugin{}, false
}

// InstallCommand returns the command that installs the plugin.
func (p ProviderPlugin) InstallCommand() string {
	return "cliamp plugins install cliamp/provider-" + p.ID
}

// InstallHint names the install command in a sentence.
func (p ProviderPlugin) InstallHint() string { return "Run `" + p.InstallCommand() + "`." }

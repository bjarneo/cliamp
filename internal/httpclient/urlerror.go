package httpclient

import (
	"errors"
	"net/url"
	"regexp"
)

// textURL matches an HTTP URL in a text.
var textURL = regexp.MustCompile(`(?i)https?://\S+`)

// SanitizeURLError removes the query and the password from the URL of a
// *url.Error, which http.Client and http.NewRequest return. The query of a
// Subsonic, Jellyfin, Emby or Plex URL holds the login, and an error reaches
// the log, the footer and the IPC clients.
func SanitizeURLError(err error) error {
	var ue *url.Error
	if !errors.As(err, &ue) {
		return err
	}
	if u, perr := url.Parse(ue.URL); perr == nil {
		u.RawQuery = ""
		// Keep the *url.Error wrapper so callers can still reach Timeout()
		// and Temporary() through errors.As.
		return &url.Error{Op: ue.Op, URL: u.Redacted(), Err: ue.Err}
	}
	return ue.Err
}

// SanitizeURLText removes the query and the password from each HTTP URL in
// text. ffmpeg names the URL that it opened in its error output.
func SanitizeURLText(text string) string {
	return textURL.ReplaceAllStringFunc(text, func(rawURL string) string {
		u, err := url.Parse(rawURL)
		if err != nil {
			return "(invalid URL)"
		}
		u.RawQuery = ""
		return u.Redacted()
	})
}

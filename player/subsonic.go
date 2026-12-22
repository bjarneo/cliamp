package player

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/bjarneo/cliamp/internal/httpclient"
	"github.com/bjarneo/cliamp/internal/termtext"
	"github.com/bjarneo/cliamp/playlist"
)

const (
	// maxErrorDocument is how much of an error document the player reads.
	maxErrorDocument = 16 << 10
	// maxServerMessage is how many characters of its message the player keeps.
	maxServerMessage = 200
)

// subsonicStreamError returns the error that a Subsonic server sends instead of
// the audio of rawURL, or nil when resp can hold audio. For a wrong password or
// a deleted song, such a server answers status 200 with an XML or JSON document.
func subsonicStreamError(rawURL string, resp *http.Response) error {
	if !playlist.IsSubsonicStreamURL(rawURL) {
		return nil
	}
	mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	switch mediaType {
	case "text/xml", "application/xml", "application/json":
	default:
		return nil
	}
	// A server that stops in the middle of the document must not hold the start.
	timer := time.AfterFunc(readStallTimeout, func() { resp.Body.Close() })
	defer timer.Stop()
	document, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorDocument))
	if message := subsonicMessage(rawURL, document); message != "" {
		return fmt.Errorf("the server sent an error: %s", message)
	}
	return fmt.Errorf("the server sent %s instead of audio", mediaType)
}

// subsonicMessage returns the error message of a Subsonic answer to rawURL. The
// message goes to the terminal and to the log, so it keeps no control
// characters and no login.
func subsonicMessage(rawURL string, document []byte) string {
	var answer struct {
		Response struct {
			Error struct {
				Message string `json:"message" xml:"message,attr"`
			} `json:"error" xml:"error"`
		} `json:"subsonic-response"`
	}
	if json.Unmarshal(document, &answer) != nil {
		_ = xml.Unmarshal(document, &answer.Response)
	}
	message := termtext.Clean(answer.Response.Error.Message)
	if u, err := url.Parse(rawURL); err == nil {
		// A server can repeat the request, whose query holds the login.
		query := u.Query()
		for _, name := range []string{"p", "s", "t"} {
			if secret := query.Get(name); secret != "" {
				message = strings.ReplaceAll(message, secret, "...")
			}
		}
	}
	message = strings.TrimSpace(httpclient.SanitizeURLText(message))
	if text := []rune(message); len(text) > maxServerMessage {
		message = string(text[:maxServerMessage]) + "..."
	}
	return message
}

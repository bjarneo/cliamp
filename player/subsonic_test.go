package player

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A Subsonic server answers a wrong password or a deleted song with status 200
// and a document. The start fails with the reason of the server. Any other
// answer starts as before.
func TestSubsonicErrorDocument(t *testing.T) {
	const (
		login   = "u=me&s=5a1t5a1t&t=70k3n70k3n"
		refused = "Wrong username or password"
	)
	asJSON := func(message string) string {
		return `{"subsonic-response":{"status":"failed","version":"1.16.1","error":{"code":40,"message":"` + message + `"}}}`
	}
	asXML := `<?xml version="1.0" encoding="UTF-8"?>
<subsonic-response xmlns="http://subsonic.org/restapi" status="failed" version="1.16.1"><error code="40" message="` + refused + `"></error></subsonic-response>`
	const stream = "/rest/stream.view"
	tests := []struct {
		name        string
		path        string
		contentType string
		body        string
		want        string // the end of the error, "" when the download starts
	}{
		{name: "JSON", path: stream, contentType: "application/json", body: asJSON(refused), want: "the server sent an error: " + refused},
		{name: "XML", path: "/rest/stream", contentType: "text/xml; charset=utf-8", body: asXML, want: "the server sent an error: " + refused},
		{name: "XML of Navidrome", path: stream, contentType: "application/xml", body: asXML, want: "the server sent an error: " + refused},
		{name: "control characters", path: stream, contentType: "application/json", body: asJSON(`\u001b[31mdata\u001b]0;title\u0007 not\nfound`), want: "the server sent an error: data not found"},
		{name: "stream URL in the message", path: stream, contentType: "application/json", body: asJSON("no song at https://me:pass@host/rest/stream?" + login), want: "the server sent an error: no song at https://me:xxxxx@host/rest/stream"},
		{name: "query in the message", path: stream, contentType: "application/json", body: asJSON("bad request: /rest/stream?" + login), want: "the server sent an error: bad request: /rest/stream?u=me&s=...&t=..."},
		{name: "long message", path: stream, contentType: "application/json", body: asJSON(strings.Repeat("é", 300)), want: ": " + strings.Repeat("é", maxServerMessage) + "..."},
		{name: "long document", path: stream, contentType: "application/json", body: asJSON(strings.Repeat("a", maxErrorDocument)), want: "the server sent application/json instead of audio"},
		{name: "document without a message", path: stream, contentType: "application/json", body: `{"error":"no route"}`, want: "the server sent application/json instead of audio"},
		{name: "empty document", path: stream, contentType: "text/xml", want: "the server sent text/xml instead of audio"},

		{name: "audio", path: stream, contentType: "audio/mpeg", body: "ID3 audio"},
		{name: "audio without a type", path: stream, body: "ID3 audio"},
		{name: "audio with a general type", path: stream, contentType: "application/octet-stream", body: "ID3 audio"},
		{name: "HLS playlist", path: stream, contentType: "application/vnd.apple.mpegurl", body: "#EXTM3U\n"},
		{name: "DASH manifest", path: stream, contentType: "application/dash+xml", body: "<MPD></MPD>"},
		{name: "document of another server", path: "/Audio/1/stream", contentType: "application/json", body: asJSON(refused)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header()["Content-Type"] = []string{tt.contentType}
				_, _ = io.WriteString(w, tt.body)
			}))
			defer server.Close()

			b, size, err := newNavBufferWith(t.Context(), httpClient, server.URL+tt.path+"?"+login)
			if tt.want != "" {
				if err == nil {
					_ = b.Close()
					t.Fatalf("the download starts, want the error %q", tt.want)
				}
				if !strings.HasSuffix(err.Error(), tt.want) {
					t.Fatalf("error = %q, want %q at the end", err, tt.want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			got, err := io.ReadAll(b.newReader())
			if err != nil || string(got) != tt.body || size != int64(len(tt.body)) {
				t.Fatalf("download = %q with size %d, %v, want %q", got, size, err, tt.body)
			}
		})
	}
}

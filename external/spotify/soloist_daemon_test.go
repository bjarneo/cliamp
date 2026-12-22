package spotify

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestSoloistEnv(t *testing.T) {
	tests := []struct {
		name string
		base []string
		sink string
		want []string
	}{
		{
			name: "no routing variables",
			base: []string{"HOME=/home/u", "LANG=C"},
			sink: "cliamp_soloist_1_1",
			want: []string{"HOME=/home/u", "LANG=C", "PIPEWIRE_NODE=cliamp_soloist_1_1", "PULSE_SINK=cliamp_soloist_1_1"},
		},
		{
			name: "audio_device in PIPEWIRE_NODE does not win over the capture sink",
			base: []string{"HOME=/home/u", "PIPEWIRE_NODE=omarchy_speaker_tuning"},
			sink: "cliamp_soloist_1_1",
			want: []string{"HOME=/home/u", "PIPEWIRE_NODE=cliamp_soloist_1_1", "PULSE_SINK=cliamp_soloist_1_1"},
		},
		{
			name: "an old PULSE_SINK is replaced",
			base: []string{"PULSE_SINK=other", "PIPEWIRE_NODE=other", "TERM=xterm"},
			sink: "speakers",
			want: []string{"TERM=xterm", "PIPEWIRE_NODE=speakers", "PULSE_SINK=speakers"},
		},
		{
			name: "a variable with the same prefix stays",
			base: []string{"PIPEWIRE_NODE_EXTRA=x", "PULSE_SINKS=y"},
			sink: "s",
			want: []string{"PIPEWIRE_NODE_EXTRA=x", "PULSE_SINKS=y", "PIPEWIRE_NODE=s", "PULSE_SINK=s"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := slices.Clone(tt.base)
			got := soloistEnv(base, tt.sink)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("soloistEnv() = %q, want %q", got, tt.want)
			}
			if !slices.Equal(base, tt.base) {
				t.Fatalf("soloistEnv() changed its input: %q", base)
			}
		})
	}
}

// Only a Soloist without a stored session needs a pairing. A paired Soloist
// that does not log in has a problem with the network.
func TestSoloistLoginFailureNamesTheCause(t *testing.T) {
	for _, tt := range []struct {
		name          string
		session, auth bool // a stored session, and an auth_state event with logged_in false
		wantNetwork   bool
		wantWait      time.Duration
	}{
		{name: "session, not logged in", session: true, auth: true, wantNetwork: true, wantWait: soloistLoginWaitTimeout},
		{name: "session, no answer", session: true, wantNetwork: true, wantWait: soloistLoginWaitTimeout},
		{name: "no session, not logged in", auth: true},
		{name: "no session, no answer", wantWait: soloistLoginWaitTimeout},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.session {
				if err := os.MkdirAll(filepath.Join(dir, "settings", "Users", "me-user"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			synctest.Test(t, func(t *testing.T) {
				d := &soloistDaemon{tracker: newSoloistTrackTracker(), dataDir: dir, done: make(chan struct{})}
				if tt.auth {
					d.tracker.handleEvent(soloistEvent{Type: "auth_state"})
				}
				start := time.Now()
				err := d.waitLoggedIn(t.Context())
				if got := time.Since(start); got != tt.wantWait {
					t.Errorf("wait = %v, want %v", got, tt.wantWait)
				}
				if tt.wantNetwork && (err == nil || !strings.Contains(err.Error(), "network connection")) {
					t.Errorf("error = %v, want a hint about the network connection", err)
				}
				if errors.Is(err, ErrSoloistNotPaired) == tt.wantNetwork {
					t.Errorf("error = %v, want ErrSoloistNotPaired only without a session", err)
				}
			})
		})
	}
}

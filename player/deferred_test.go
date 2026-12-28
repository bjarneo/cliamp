package player

import (
	"errors"
	"testing"
	"time"
)

func TestNewDeferredReturnsBeforeAudioOpens(t *testing.T) {
	release := make(chan struct{})
	failure := errors.New("no audio device")
	done := make(chan *Player, 1)
	go func() {
		p, err := newDeferred(Quality{SampleRate: 44100, BufferMs: 250, ResampleQuality: 4}, func(*Player) error {
			<-release
			return failure
		})
		if err != nil {
			t.Error(err)
			close(done)
			return
		}
		done <- p
	}()

	var p *Player
	select {
	case p = <-done:
	case <-time.After(time.Second):
		t.Fatal("newDeferred waited for the audio open")
	}
	if p == nil {
		return
	}
	if err := p.StreamErr(); err != nil {
		t.Fatalf("StreamErr before open finished = %v, want nil", err)
	}
	close(release)
	select {
	case <-p.audioReady:
	case <-time.After(time.Second):
		t.Fatal("audio open did not finish")
	}
	if err := p.waitAudio(); !errors.Is(err, failure) {
		t.Fatalf("waitAudio() = %v, want %v", err, failure)
	}
	if err := p.StreamErr(); !errors.Is(err, failure) {
		t.Fatalf("StreamErr() = %v, want %v", err, failure)
	}
}

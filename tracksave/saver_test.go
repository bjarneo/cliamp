package tracksave

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/playlist"
)

// Two downloads run at the same time, but only one for each track. Stop ends
// them, leaves no partial file and lets no other save start.
func TestSaverStop(t *testing.T) {
	started := t.TempDir()
	fakeYTDL(t, `touch "`+started+`/$$"; sleep 30`)
	dir := t.TempDir()
	var saver Saver
	pages := []string{pageOne, pageTwo}
	errs := make(chan error, len(pages))
	for _, page := range pages {
		go func() {
			_, err := saver.Save(t.Context(), playlist.Track{Path: page}, dir)
			errs <- err
		}()
	}
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if entries, _ := os.ReadDir(started); len(entries) == len(pages) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the downloads did not start")
		}
	}
	for _, page := range pages {
		if path, err := saver.Save(t.Context(), playlist.Track{Path: page}, dir); !errors.Is(err, ErrSaving) {
			t.Errorf("second save of %s = %q, %v, want ErrSaving", page, path, err)
		}
	}

	saver.Stop(20 * time.Second)
	if files := savedFiles(t, dir); len(files) != 0 {
		t.Errorf("files = %q, want none", files)
	}
	for range pages {
		if err := <-errs; err == nil {
			t.Error("a stopped save returned no error")
		}
	}
	if path, err := saver.Save(t.Context(), playlist.Track{Path: pageOne}, dir); err == nil {
		t.Errorf("save after Stop = %q, want an error", path)
	}
}

func TestSaverSavesATrackAgain(t *testing.T) {
	fakeYTDL(t, "")
	dir := t.TempDir()
	var saver Saver
	for range 2 {
		if _, err := saver.Save(t.Context(), playlist.Track{Path: pageOne}, dir); err != nil {
			t.Fatal(err)
		}
	}
}

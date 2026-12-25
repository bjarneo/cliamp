package main

import (
	"strings"
	"testing"

	"github.com/bjarneo/cliamp/internal/bidi"
	"github.com/bjarneo/cliamp/ipc"
)

// The commands print names in stored order when stdout is not a terminal, and
// no field mark reaches the output.
func TestOutputForAPipeStaysLogical(t *testing.T) {
	const title = "\u0633\u0644\u0627\u0645"
	track := ipc.Track{Title: title, Duration: 65}
	out, _ := captureOutput(t, func() {
		if err := printTracks([]ipc.Track{track}, 0); err != nil {
			t.Error(err)
		}
	})
	if out != "* 1  "+title+"  1:05\n" {
		t.Errorf("tracks = %+q", out)
	}

	const other = title + "  \u2502 " + title
	const titleV = "\uFEE1\uFEFC\uFEB3"
	cells := []string{"* 12", other, title + "  ", "1:05", title}
	line := markCells("* 12  "+other+"  "+title+"      1:05  "+title, cells)
	if got, want := bidi.Strip(line), "* 12  "+other+"  "+title+"      1:05  "+title; got != want {
		t.Errorf("row = %+q, want %+q", got, want)
	}
	if got, want := bidi.Frame(line), "* 12  "+titleV+" \u2502  "+titleV+"    "+titleV+"       1:05  "+titleV+" "; got != want {
		t.Errorf("row in a terminal = %+q, want %+q", got, want)
	}

	state := ipc.State{Track: &track}
	status := renderStatus(state)
	if got := bidi.Display(status, true); strings.ContainsFunc(got, bidi.IsMark) || !strings.Contains(got, "\uFEE1\uFEFC\uFEB3") {
		t.Errorf("status in a terminal = %+q", got)
	}
	line, err := expandStatus("{title}", statusFields(state))
	if err != nil || line != title {
		t.Errorf("status --format = %+q, %v", line, err)
	}
}

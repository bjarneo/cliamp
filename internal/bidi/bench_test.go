package bidi

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// benchFrame returns a frame of the size and the kind of content that the
// player draws: a title, a colored visualizer over a third of the height, and a
// playlist. The first rtl titles are Arabic, starting with the playing track.
func benchFrame(width, height, rtl int) string {
	const (
		dim    = "\x1b[38;2;86;95;137m"
		accent = "\x1b[38;2;122;162;247m"
		reset  = "\x1b[m"
	)
	title := func(i int) string {
		if i < rtl {
			return Field(fmt.Sprintf("عمرو دياب - تملي معاك %d", i))
		}
		return fmt.Sprintf("Artist Name - Track Title %d", i)
	}
	pad := func(s string) string { return s + strings.Repeat(" ", max(0, width-ansi.StringWidth(s))) }

	lines := []string{pad(accent + "♫ " + title(0) + reset)}
	for y := range height / 3 {
		var line strings.Builder
		for x := 0; x < width; x += 4 {
			fmt.Fprintf(&line, "\x1b[38;2;%d;162;247m%s%s ", 60+x, strings.Repeat(string(rune('▁'+(x+y)%8)), 3), reset)
		}
		lines = append(lines, line.String())
	}
	for i := 0; len(lines) < height; i++ {
		lines = append(lines, pad(fmt.Sprintf("%s%3d. %s%s  %s3:45%s", dim, i+1, reset, title(i), dim, reset)))
	}
	return strings.Join(lines, "\n")
}

func BenchmarkDisplay(b *testing.B) {
	for _, size := range [][2]int{{80, 24}, {160, 48}} {
		for _, content := range []struct {
			name string
			rtl  int
		}{{"plain", 0}, {"rtl_title", 1}, {"rtl_list", size[1]}} {
			frame := benchFrame(size[0], size[1], content.rtl)
			for _, on := range []bool{true, false} {
				b.Run(fmt.Sprintf("%dx%d/%s/on=%t", size[0], size[1], content.name, on), func(b *testing.B) {
					b.SetBytes(int64(len(frame)))
					b.ReportAllocs()
					for b.Loop() {
						Display(frame, on)
					}
				})
			}
		}
	}
}

package resolve

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestComparePaths(t *testing.T) {
	tests := []struct {
		name string
		want []string // in order
	}{
		{"numbers", []string{"Track 1.mp3", "Track 2.mp3", "Track 10.mp3", "Track 11.mp3"}},
		{"numbers with zeros", []string{"0.mp3", "01.mp3", "2.mp3", "003.mp3", "10.mp3"}},
		{"large numbers", []string{"9.mp3", "99999999999999999998.mp3", "99999999999999999999.mp3", "100000000000000000000.mp3"}},
		{"numbers before letters", []string{"1-02.mp3", "1-10.mp3", "2-01.mp3", "a.mp3"}},
		{"case", []string{"apple.mp3", "Banana.mp3", "cherry.mp3", "Zebra.mp3", "\u00e9a.mp3", "\u00c9b.mp3"}},
		{"folders", []string{"Album/1.mp3", "Album/2.mp3", "Album 2/1.mp3", "Album 10/1.mp3", "b.mp3"}},
		{"folders that differ only in case or zeros", []string{"CD01/1.mp3", "CD01/2.mp3", "CD1/1.mp3", "CD1/2.mp3", "Cd1/1.mp3", "Cd1/2.mp3"}},
		{"longer path", []string{"/a", "/a/b.mp3", "/a.mp3"}},
		{"not UTF-8", []string{"\xe4.mp3", "\xe5.mp3", "\xe5a.mp3"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for i, a := range tt.want {
				for j, b := range tt.want {
					if got := ComparePaths(filepath.FromSlash(a), filepath.FromSlash(b)); sign(got) != sign(i-j) {
						t.Errorf("ComparePaths(%q, %q) = %d, want the sign of %d", a, b, got, i-j)
					}
				}
			}
		})
	}
}

func sign(n int) int {
	return min(1, max(-1, n))
}

// A folder, a pattern and the arguments of both give the same order.
func TestScanOrder(t *testing.T) {
	dir := t.TempDir()
	want := []string{"apple.mp3", "Track 1.mp3", "Track 2.mp3", "Track 10.mp3", "Zebra.mp3"}
	for i, name := range want {
		want[i] = filepath.Join(dir, name)
	}
	writeFiles(t, want...)

	args := func(arg string) func() ([]string, error) {
		return func() ([]string, error) {
			got, err := Args([]string{arg})
			return trackPaths(got.Tracks), err
		}
	}
	for _, tt := range []struct {
		name string
		scan func() ([]string, error)
	}{
		{"folder", func() ([]string, error) { return AudioFiles(dir, false) }},
		{"folder with subfolders", func() ([]string, error) { return AudioFiles(dir, true) }},
		{"folder argument", args(dir)},
		{"pattern argument", args(filepath.Join(dir, "*.mp3"))},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.scan()
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, want) {
				t.Errorf("files = %q, want %q", got, want)
			}
		})
	}
}

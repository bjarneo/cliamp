package wasm

import (
	"context"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Use the upstream release artifacts without vendoring copies of the modules.
func TestMusicReleases(t *testing.T) {
	dir := os.Getenv("CLIAMP_TEST_MUSIC")
	if dir == "" {
		t.Skip("set CLIAMP_TEST_MUSIC to a Music checkout")
	}
	for _, name := range []string{"aurora", "skull", "strobe", "swarm"} {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(dir, "plugins", name, name+".wasm"))
			if err != nil {
				t.Fatal(err)
			}
			i, err := Compile(data, nil, name)
			if err != nil {
				t.Fatal(err)
			}
			defer i.Close()
			if !i.Music || !i.Visualizer || len(i.Permissions) != 0 {
				t.Fatalf("manifest: %+v", i.Manifest)
			}
			if err := i.Start(t.Context(), nil); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			for _, size := range [][2]uint32{{80, 10}, {80, 10}, {220, 55}, {1, 1}} {
				buf := make([]byte, 16+64*4)
				le := binary.LittleEndian
				le.PutUint32(buf, size[1])
				le.PutUint32(buf[4:], size[0])
				le.PutUint32(buf[16:], math.Float32bits(.85))
				out, err := i.RenderMusic(ctx, buf, MusicInput{Beat: true, Playing: true, Title: "Test"})
				if err != nil {
					t.Fatal(err)
				}
				if len(out) != 1+6*int(size[0]*size[1]) || out[0] != 255 {
					t.Fatal("wrong cell buffer")
				}
			}
		})
	}
}

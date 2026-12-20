package spotify

import (
	"slices"
	"testing"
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

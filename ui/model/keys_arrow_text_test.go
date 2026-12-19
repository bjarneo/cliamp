package model

import (
	"fmt"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

// decodeInput runs bytes through the input decoder that Bubbletea uses.
func decodeInput(t *testing.T, in string) tea.Msg {
	t.Helper()
	var d uv.EventDecoder
	n, ev := d.Decode([]byte(in))
	if n != len(in) {
		t.Fatalf("decoder used %d of %d bytes of %q", n, len(in), in)
	}
	if e, ok := ev.(uv.KeyPressEvent); ok {
		return tea.KeyPressMsg(e)
	}
	return ev
}

// updateInput returns the message that Update handles for the input bytes.
func updateInput(t *testing.T, in string) tea.Msg {
	t.Helper()
	msg := decodeInput(t, in)
	if key, ok := textFreeKey(msg); ok {
		return key
	}
	return msg
}

// Alacritty on macOS sends a named key as ESC [ base ; modifiers ; text final
// when the terminal reports the associated text. The text is a character of
// the private-use range U+F700 to U+F8FF.
func TestKeysWithPrivateUseText(t *testing.T) {
	keys := []struct {
		name  string
		base  int
		final string
		text  int
	}{
		{"up", 1, "A", 0xF700},
		{"down", 1, "B", 0xF701},
		{"right", 1, "C", 0xF703},
		{"left", 1, "D", 0xF702},
		{"home", 1, "H", 0xF729},
		{"end", 1, "F", 0xF72B},
		{"f1", 1, "P", 0xF704},
		{"f2", 1, "Q", 0xF705},
		{"f4", 1, "S", 0xF707},
		{"insert", 2, "~", 0xF727},
		{"delete", 3, "~", 0xF728},
		{"pgup", 5, "~", 0xF72C},
		{"pgdown", 6, "~", 0xF72D},
		{"f3", 13, "~", 0xF706},
		{"f5", 15, "~", 0xF708},
		{"f6", 17, "~", 0xF709},
		{"f7", 18, "~", 0xF70A},
		{"f8", 19, "~", 0xF70B},
		{"f9", 20, "~", 0xF70C},
		{"f10", 21, "~", 0xF70D},
		{"f11", 23, "~", 0xF70E},
		{"f12", 24, "~", 0xF70F},
	}
	mods := []struct {
		param  int
		prefix string
	}{
		{1, ""},
		{2, "shift+"},
		{3, "alt+"},
		{5, "ctrl+"},
		{6, "ctrl+shift+"},
	}
	for _, k := range keys {
		for _, mod := range mods {
			in := fmt.Sprintf("\x1b[%d;%d;%d%s", k.base, mod.param, k.text, k.final)
			t.Run(fmt.Sprintf("%s %d %q", k.name, k.base, mod.prefix), func(t *testing.T) {
				got, ok := updateInput(t, in).(tea.KeyPressMsg)
				if !ok {
					t.Fatalf("%q is not a key", in)
				}
				if want := mod.prefix + k.name; got.String() != want {
					t.Fatalf("%q = %q, want %q", in, got.String(), want)
				}
			})
		}
	}
}

func TestKeysWithTextStayUnchanged(t *testing.T) {
	for _, tt := range []struct {
		name string
		in   string
	}{
		{"text below the range", "\x1b[1;1;63231A"},
		{"text above the range", "\x1b[1;1;63745A"},
		{"2 parameters", "\x1b[1;63232A"},
		{"4 parameters", "\x1b[1;1;63232;1A"},
		{"final u", "\x1b[1;1;63232u"},
		{"F3 as a letter final", "\x1b[1;1;63238R"},
		{"cursor position report", "\x1b[12;40R"},
		{"plain up", "\x1b[A"},
		{"normal key with text", "\x1b[97;;97u"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			msg := tea.Msg(uv.UnknownCsiEvent(tt.in))
			if key, ok := textFreeKey(msg); ok {
				t.Fatalf("%q became the key %q", tt.in, key.String())
			}
			if _, ok := textFreeKey(decodeInput(t, tt.in)); ok {
				t.Fatalf("the decoded %q became a key", tt.in)
			}
		})
	}
}

// Update must turn the Alacritty form into the key that the playlist handles.
func TestUpdateMovesCursorOnKeyWithText(t *testing.T) {
	for _, tt := range []struct {
		name   string
		in     string
		cursor int
		want   int
	}{
		{"up", "\x1b[1;1;63232A", 1, 0},
		{"down", "\x1b[1;1;63233B", 1, 2},
		{"home", "\x1b[1;1;63273H", 2, 0},
		{"end", "\x1b[1;1;63275F", 0, 2},
		// The model has no height, so a page is 1 row.
		{"page down", "\x1b[6;1;63277~", 0, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m, _, _ := queueOpModel(t, false, "Mix", tt.cursor)
			next, _ := m.Update(decodeInput(t, tt.in))
			if got := next.(Model).plCursor; got != tt.want {
				t.Fatalf("plCursor = %d, want %d", got, tt.want)
			}
		})
	}
}

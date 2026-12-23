package model

import (
	"errors"
	"slices"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// chatFilterProvider is a provider whose list can be narrowed to some ids.
type chatFilterProvider struct {
	dialogs []playlist.PlaylistInfo
	chats   []string
	saved   []string
	err     error
	release chan struct{} // SetChats waits for it

	chatsErr, listErr error // the errors of Chats and Playlists
}

func (p *chatFilterProvider) Name() string { return "Telegram" }

func (p *chatFilterProvider) Playlists() ([]playlist.PlaylistInfo, error) {
	if p.listErr != nil {
		return nil, p.listErr
	}
	if len(p.chats) == 0 {
		return p.dialogs, nil
	}
	out := make([]playlist.PlaylistInfo, 0, len(p.chats))
	for _, dialog := range p.dialogs {
		if slices.Contains(p.chats, dialog.ID) {
			out = append(out, dialog)
		}
	}
	return out, nil
}

func (p *chatFilterProvider) Tracks(string) ([]playlist.Track, error) { return nil, nil }

func (p *chatFilterProvider) Dialogs() ([]playlist.PlaylistInfo, error) { return p.dialogs, nil }

func (p *chatFilterProvider) Chats() ([]string, error) { return p.chats, p.chatsErr }

func (p *chatFilterProvider) SetChats(chats []string) error {
	if p.release != nil {
		<-p.release
	}
	if p.err != nil {
		return p.err
	}
	p.chats = append([]string(nil), chats...)
	p.saved = append([]string(nil), chats...)
	return nil
}

func TestChatPickerMarksAndApplies(t *testing.T) {
	p := &chatFilterProvider{
		dialogs: []playlist.PlaylistInfo{
			{ID: "u:1:1", Name: "A"},
			{ID: "u:2:2", Name: "B"},
			{ID: "c:3", Name: "C"},
		},
		chats: []string{"u:2:2"},
	}
	m := &Model{
		player:   &playbackFakeEngine{},
		provider: p,
		playlist: playlist.New(),
		provPane: providerPane{lists: []playlist.PlaylistInfo{{ID: "u:2:2", Name: "B"}}},
	}

	cmd := m.startChatPicker()
	if !m.provPane.picking || !m.provPane.pickLoad || cmd == nil {
		t.Fatalf("picker did not open: %+v", m.provPane)
	}
	m.handleChatPickerLoaded(cmd().(providerPickLoadedMsg))
	if len(m.provPane.lists) != 3 {
		t.Fatalf("rows = %d, want every dialog", len(m.provPane.lists))
	}
	if !m.provPane.picked["u:2:2"] || m.provPane.picked["u:1:1"] {
		t.Fatalf("picked = %v, want only the current filter", m.provPane.picked)
	}

	m.provPane.cursor = 0
	m.handleChatPickerKey(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if !m.provPane.picked["u:1:1"] {
		t.Fatal("space did not mark the row under the cursor")
	}

	run(m, m.handleChatPickerKey(tea.KeyPressMsg{Code: tea.KeyEnter}))
	if m.provPane.picking {
		t.Fatal("enter should close the picker")
	}
	if want := []string{"u:1:1", "u:2:2"}; !slices.Equal(p.saved, want) {
		t.Fatalf("saved = %v, want %v", p.saved, want)
	}
	if len(m.provPane.lists) != 2 || m.provPane.lists[0].ID != "u:1:1" {
		t.Fatalf("rows after apply = %+v", m.provPane.lists)
	}
}

func TestChatPickerCancelRestoresRows(t *testing.T) {
	p := &chatFilterProvider{dialogs: []playlist.PlaylistInfo{{ID: "u:1:1", Name: "A"}}}
	rows := []playlist.PlaylistInfo{{ID: "u:1:1", Name: "A"}}
	m := &Model{provider: p, playlist: playlist.New(), provPane: providerPane{lists: rows, cursor: 0}}

	cmd := m.startChatPicker()
	m.handleChatPickerLoaded(cmd().(providerPickLoadedMsg))
	m.handleChatPickerKey(tea.KeyPressMsg{Code: tea.KeyEscape})

	if m.provPane.picking {
		t.Fatal("esc should close the picker")
	}
	if len(m.provPane.lists) != 1 || m.provPane.lists[0].ID != "u:1:1" {
		t.Fatalf("rows = %+v, want the original list", m.provPane.lists)
	}
	if p.saved != nil {
		t.Fatalf("cancel should not save: %v", p.saved)
	}
}

// A picker without the marks of the saved filter would replace that filter with
// an empty one on enter, so it does not open.
func TestChatPickerNeedsTheSavedFilter(t *testing.T) {
	flood := errors.New("flood wait")
	for _, tt := range []struct {
		name              string
		chatsErr, listErr error
	}{
		{"the filter fails", flood, nil},
		{"the chats of the filter fail", nil, flood},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rows := []playlist.PlaylistInfo{{ID: "u:2:2", Name: "B"}}
			p := &chatFilterProvider{
				dialogs:  []playlist.PlaylistInfo{{ID: "u:1:1", Name: "A"}, rows[0]},
				chats:    []string{"u:2:2"},
				chatsErr: tt.chatsErr,
				listErr:  tt.listErr,
			}
			m := &Model{player: &playbackFakeEngine{}, provider: p, playlist: playlist.New(), provPane: providerPane{lists: rows}}
			run(m, m.startChatPicker())
			if m.provPane.picking || !errors.Is(m.err, flood) {
				t.Errorf("picker open = %t with the error %v, want it closed with %v", m.provPane.picking, m.err, flood)
			}
			if !slices.Equal(m.provPane.lists, rows) {
				t.Errorf("rows = %+v, want the original list", m.provPane.lists)
			}
		})
	}
}

func TestChatPickerAllMeansNoFilter(t *testing.T) {
	p := &chatFilterProvider{
		dialogs: []playlist.PlaylistInfo{{ID: "u:1:1", Name: "A"}, {ID: "u:2:2", Name: "B"}},
	}
	m := &Model{player: &playbackFakeEngine{}, provider: p, playlist: playlist.New(), provPane: providerPane{}}

	cmd := m.startChatPicker()
	m.handleChatPickerLoaded(cmd().(providerPickLoadedMsg))
	m.handleChatPickerKey(tea.KeyPressMsg{Text: "a"})
	run(m, m.handleChatPickerKey(tea.KeyPressMsg{Code: tea.KeyEnter}))

	if len(p.saved) != 0 {
		t.Fatalf("saved = %v, want no filter for every chat", p.saved)
	}
	if len(m.provPane.lists) != 2 {
		t.Fatalf("rows = %d, want every chat", len(m.provPane.lists))
	}
}

// A provider can take a long time to save the filter, and the save can fail. The
// keys keep working in that time, and the pane shows the filter that the
// provider has.
func TestChatPickerWaitsForTheSave(t *testing.T) {
	all := []playlist.PlaylistInfo{{ID: "u:1:1", Name: "A"}, {ID: "u:2:2", Name: "B"}}
	for _, tt := range []struct {
		name   string
		esc    bool
		err    error
		status string
		rows   []playlist.PlaylistInfo
	}{
		{name: "saved", status: "Showing 1 chat.", rows: all[1:]},
		{name: "failed", err: errors.New("disk is full"), status: "Chats not saved: disk is full", rows: all},
		{name: "saved after esc", esc: true, status: "Showing 1 chat.", rows: all[1:]},
		{name: "failed after esc", esc: true, err: errors.New("disk is full"), status: "Chats not saved: disk is full", rows: all},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := &chatFilterProvider{dialogs: slices.Clone(all), err: tt.err, release: make(chan struct{})}
			m := newLayoutTestModel(80, 24)
			m.provider, m.focus = p, focusProvider
			m.provPane.setLists(slices.Clone(all))
			run(&m, press(t, &m, "ctrl+p"))
			press(t, &m, "down", "space")

			pressed := make(chan tea.Cmd, 1)
			go func() { pressed <- press(t, &m, "enter") }()
			var save tea.Cmd
			select {
			case save = <-pressed:
			case <-time.After(5 * time.Second):
				close(p.release)
				<-pressed
				t.Fatal("the key waits for the provider")
			}
			if want := "Saving the chats…"; m.status.text != want {
				t.Errorf("status = %q, want %q", m.status.text, want)
			}
			if tt.esc {
				press(t, &m, "esc")
			}
			close(p.release)
			run(&m, save)
			if m.status.text != tt.status || !slices.Equal(m.provPane.lists, tt.rows) || m.provPane.picking || m.provPane.loading {
				t.Errorf("status %q, rows %v, picking %v, loading %v, want %q and %v", m.status.text, m.provPane.lists, m.provPane.picking, m.provPane.loading, tt.status, tt.rows)
			}
		})
	}
}

// refreshableChats is a chat provider that provider.refresh can read again.
type refreshableChats struct{ chatFilterProvider }

func (*refreshableChats) Refresh() {}

// provider.refresh loads the rows of the filter again. The open picker keeps
// every chat, so Enter saves the chats that the user marked.
func TestChatPickerKeepsItsRowsDuringARefresh(t *testing.T) {
	p := &refreshableChats{chatFilterProvider{
		dialogs: []playlist.PlaylistInfo{{ID: "u:1:1", Name: "A"}, {ID: "u:2:2", Name: "B"}, {ID: "c:3", Name: "C"}},
		chats:   []string{"u:1:1"},
	}}
	m := newLayoutTestModel(80, 24)
	m.provider, m.focus = p, focusProvider
	m.providers = []provider.Entry{{Key: "telegram", Name: "Telegram", Provider: p}}
	run(&m, press(t, &m, "ctrl+p"))
	press(t, &m, "down", "space")

	call := ipcCall(t, "provider.refresh", ipc.Params{Provider: "telegram"})
	run(&m, run(&m, sendMsg(&m, call)))
	if job, _ := call.Call.Jobs.Get(call.Call.JobID); job.State != ipc.JobSucceeded {
		t.Fatalf("job = %+v, want a refresh", job)
	}
	if !slices.Equal(m.provPane.lists, p.dialogs) {
		t.Fatalf("rows = %+v, want every chat", m.provPane.lists)
	}

	run(&m, press(t, &m, "enter"))
	if want := []string{"u:1:1", "u:2:2"}; !slices.Equal(p.saved, want) {
		t.Fatalf("saved = %q, want the marked chats %q", p.saved, want)
	}
}

// codeAuthStub signs in with a code the pane types.
type codeAuthStub struct {
	prompt  string
	saved   []string
	dialogs []playlist.PlaylistInfo
}

func (p *codeAuthStub) Name() string { return "Telegram" }
func (p *codeAuthStub) Playlists() ([]playlist.PlaylistInfo, error) {
	return p.dialogs, nil
}
func (p *codeAuthStub) Tracks(string) ([]playlist.Track, error) { return nil, nil }
func (p *codeAuthStub) Prompt() string                          { return p.prompt }
func (p *codeAuthStub) Authenticate(code string) error {
	p.saved = append(p.saved, code)
	return nil
}

func TestAuthCodeInputSendsTheCode(t *testing.T) {
	p := &codeAuthStub{prompt: "The code was sent to your app"}
	m := &Model{provider: p, playlist: playlist.New()}

	m.provPane.signIn = true
	m.handleProviderPaneKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.authCode.active {
		t.Fatal("enter on the sign-in prompt should open the code input")
	}
	if m.authCode.hint != p.prompt {
		t.Fatalf("hint = %q, want the provider prompt", m.authCode.hint)
	}

	m.handleAuthCodeKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.authCode.active || m.authCode.err == "" {
		t.Fatal("empty code should keep the input with an error")
	}

	for _, r := range []string{"4", "2", "4", "2", "4", "2"} {
		m.handleAuthCodeKey(tea.KeyPressMsg{Text: r})
	}
	cmd := m.handleAuthCodeKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("enter should return the authentication command")
	}
	if msg := cmd().(provAuthDoneMsg); msg.err != nil {
		t.Fatalf("authenticate: %v", msg.err)
	}

	if !slices.Equal(p.saved, []string{"424242"}) {
		t.Fatalf("saved codes = %v, want once with 424242", p.saved)
	}
	if m.authCode.active {
		t.Fatal("enter should close the input")
	}
}

func TestAuthCodeInputEscCancels(t *testing.T) {
	p := &codeAuthStub{}
	m := &Model{provider: p, playlist: playlist.New()}
	m.provPane.signIn = true
	m.handleProviderPaneKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.handleAuthCodeKey(tea.KeyPressMsg{Text: "9"})
	m.handleAuthCodeKey(tea.KeyPressMsg{Code: tea.KeyEscape})

	if len(p.saved) != 0 {
		t.Fatalf("esc should not authenticate: %v", p.saved)
	}
	if m.provPane.signIn {
		// The pane keeps asking: esc only closed the input.
		_ = m.provPane.signIn
	}
}

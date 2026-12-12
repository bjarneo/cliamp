package cmd

// setup_plex.go holds the Plex part of the setup wizard that the generic
// provider flow does not cover: the browser sign-in, the server list, the
// sign-out and the revoke of a sign-in that setup did not save.

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/external/plex"
	"github.com/bjarneo/cliamp/internal/browser"
)

// plexSignedIn reports whether [plex] holds a token that sign-out can remove.
func plexSignedIn(cfg config.Config) bool { return cfg.Plex.Token != "" }

func plexSignedOut(cfg config.Config) bool { return !plexSignedIn(cfg) }

// plexSignOut revokes an account token at plex.tv. Tests replace it.
var plexSignOut = func(ctx context.Context, token, clientID string) error {
	return plex.NewAccountAPI().SignOut(ctx, token, clientID)
}

// plexSignOutTimeout bounds the revoke and the check that follows it.
const plexSignOutTimeout = 30 * time.Second

func plexSetupClientID() (string, error) {
	if cfg, err := config.Load(); err == nil && cfg.Plex.ClientID != "" {
		return cfg.Plex.ClientID, nil
	}
	return plex.NewClientIdentifier()
}

type plexServerChoice struct {
	server   plex.ReachableServer
	token    string
	clientID string
}

// plexPendingSignIn is an approved Plex sign-in that is not saved yet.
type plexPendingSignIn struct {
	token    string
	clientID string
}

// plexState is the Plex part of the setup model.
type plexState struct {
	authURL    string
	authStatus string
	// authCopied is set after c sent authURL to the clipboard.
	authCopied bool

	// gen identifies the running browser sign-in. Esc raises it, so the
	// messages of a cancelled sign-in are dropped.
	gen uint64
	// cancel stops the wait for the browser. It is set from the start of
	// a sign-in until the browser approves it or the sign-in ends.
	cancel context.CancelFunc

	servers      []plexServerChoice
	serverCursor int

	// pending is a sign-in that the browser approved and setup has not
	// saved yet. It is revoked when setup does not save it.
	pending *plexPendingSignIn
	// busy is set while a sign-out or revoke runs; Ctrl+C then sets
	// quitRequested and setup quits when the run ends cleanly.
	busy          bool
	quitRequested bool
}

// ----- Messages and commands ----------------------------------------------

type plexAuthStartedMsg struct {
	gen      uint64
	ctx      context.Context // ends when the user cancels the sign-in
	api      *plex.AccountAPI
	session  *plex.SignInSession
	clientID string
	err      error
}

type plexAuthApprovedMsg struct {
	gen      uint64
	api      *plex.AccountAPI
	clientID string
	token    string
	err      error
}

type plexAuthDoneMsg struct {
	clientID string
	token    string
	servers  []plex.ReachableServer
	err      error
}

// plexSignOutDoneMsg ends a Plex sign-out. account reports a browser
// sign-in, whose token cliamp revokes; err is the revoke failure, if any.
type plexSignOutDoneMsg struct {
	account bool
	err     error
}

// plexDiscardDoneMsg ends the revoke of an approved sign-in that setup did
// not save. cause is why it was not saved; nil means the user cancelled.
type plexDiscardDoneMsg struct {
	cause error
	err   error
}

func beginPlexAuthCmd(ctx context.Context, gen uint64, clientID string) tea.Cmd {
	return func() tea.Msg {
		api := plex.NewAccountAPI()
		startCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		session, err := api.BeginSignIn(startCtx, clientID)
		return plexAuthStartedMsg{gen: gen, ctx: ctx, api: api, session: session, clientID: clientID, err: err}
	}
}

func waitPlexAuthCmd(ctx context.Context, gen uint64, api *plex.AccountAPI, session *plex.SignInSession, clientID string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		token, err := session.Wait(ctx)
		return plexAuthApprovedMsg{gen: gen, api: api, clientID: clientID, token: token, err: err}
	}
}

func discoverPlexServersCmd(api *plex.AccountAPI, token, clientID string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		servers, err := api.ReachableServers(ctx, token, clientID)
		return plexAuthDoneMsg{clientID: clientID, token: token, servers: servers, err: err}
	}
}

// plexSignOutCmd revokes the token of a browser sign-in. A manual token was
// copied from Plex Web and belongs to that session, so it is only removed.
func plexSignOutCmd(cfg config.PlexConfig) tea.Cmd {
	account := cfg.ClientID != "" && cfg.ServerID != ""
	return func() tea.Msg {
		if !account {
			return plexSignOutDoneMsg{}
		}
		ctx, cancel := context.WithTimeout(context.Background(), plexSignOutTimeout)
		defer cancel()
		return plexSignOutDoneMsg{account: true, err: plexSignOut(ctx, cfg.Token, cfg.ClientID)}
	}
}

// plexDiscardCmd revokes a token that browser sign-in approved but setup
// will not save, so no unused device stays in the Plex account.
func plexDiscardCmd(pending plexPendingSignIn, cause error) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), plexSignOutTimeout)
		defer cancel()
		return plexDiscardDoneMsg{cause: cause, err: plexSignOut(ctx, pending.token, pending.clientID)}
	}
}

// plexRevokeLateCmd revokes a token that the browser approved in the moment
// the user cancelled the sign-in. The wizard has left the sign-in by then,
// so the result is not shown.
func plexRevokeLateCmd(token, clientID string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), plexSignOutTimeout)
		defer cancel()
		_ = plexSignOut(ctx, token, clientID)
		return nil
	}
}

func openBrowserCmd(rawURL string) tea.Cmd {
	return func() tea.Msg {
		_ = browser.Open(rawURL)
		return nil
	}
}

// ----- Flow ----------------------------------------------------------------

// resetPlex clears the Plex state when a provider opens.
func (m *setupModel) resetPlex() {
	m.stopPlexWait()
	m.plex.authURL, m.plex.authStatus, m.plex.authCopied = "", "", false
	m.plex.servers, m.plex.serverCursor = nil, 0
	// A Ctrl+C that ended in a warning must not quit a later run.
	m.plex.quitRequested = false
}

// stopPlexWait ends the wait for the browser and drops its late messages.
func (m *setupModel) stopPlexWait() {
	m.plex.gen++
	if m.plex.cancel != nil {
		m.plex.cancel()
		m.plex.cancel = nil
	}
}

// submitPlex runs the Plex choices that do not go through the generic
// probe. done is false for a manual setup, which continues in submitForm.
func (m *setupModel) submitPlex() (model tea.Model, cmd tea.Cmd, done bool) {
	switch m.values[keyPlexAuth] {
	case "signout":
		cfg, err := config.Load()
		if err != nil {
			m.resultErr = err
			m.stage = stageResult
			return m, nil, true
		}
		m.stage = stageValidating
		m.spinFrame = 0
		m.plex.busy = true
		m.plex.authStatus = "Signing out of Plex…"
		return m, tea.Batch(spinTickCmd(), plexSignOutCmd(cfg.Plex)), true

	case "account":
		clientID, err := plexSetupClientID()
		if err != nil {
			m.resultErr = err
			m.stage = stageResult
			return m, nil, true
		}
		m.stopPlexWait()
		ctx, cancel := context.WithCancel(context.Background())
		m.plex.cancel = cancel
		m.stage = stageValidating
		m.spinFrame = 0
		m.plex.authURL = ""
		m.plex.authStatus = "Starting Plex sign-in…"
		return m, tea.Batch(spinTickCmd(), beginPlexAuthCmd(ctx, m.plex.gen, clientID)), true

	case "libraries":
		// Only the library filter changes. The saved login stays as it
		// is in the file, also a token that is a $NAME reference.
		var body []config.KeyValue
		if libraries := setupStringList(m.values["libraries"]); libraries != "" {
			body = append(body, rawKV("libraries", libraries))
		}
		m.stage = stageResult
		if err := config.SaveSection("plex", body, []string{"libraries"}); err != nil {
			m.saveFailed = err
			return m, nil, true
		}
		m.reloadSnapshot()
		m.prefilled = maps.Clone(m.values)
		m.resultText = "Saved the music libraries in [plex]."
		m.resultNote = "Restart cliamp if it is running; it reads the libraries at start."
		return m, nil, true

	case "manual":
		// A manual setup keeps the saved client_id, so a later browser
		// sign-in is the same Plex device.
		if cfg, err := config.Load(); err == nil {
			m.values["client_id"] = cfg.Plex.ClientID
		}
	}
	return m, nil, false
}

// plexRunning reports whether the validating stage shows a Plex sign-in,
// sign-out or revoke and not the generic probe.
func (m *setupModel) plexRunning() bool {
	return m.plex.busy || m.plex.pending != nil || m.plex.cancel != nil
}

// plexRunningKey handles the keys of the validating stage while a Plex step
// runs: Esc cancels, and c copies the sign-in address while it is shown.
func (m *setupModel) plexRunningKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch {
	case msg.Code == tea.KeyEscape:
		return m.cancelPlex()
	case msg.String() == "c" && m.plex.authURL != "":
		// The terminal gives no answer, so the screen only says that
		// the address was sent.
		m.plex.authCopied = true
		return m, tea.SetClipboard(m.plex.authURL)
	}
	return m, nil
}

// cancelPlex handles Esc while a Plex step runs. A sign-out or revoke runs
// to its end. An approved sign-in is revoked. A sign-in that still waits
// for the browser is dropped.
func (m *setupModel) cancelPlex() (tea.Model, tea.Cmd) {
	switch {
	case m.plex.busy:
		return m, nil
	case m.plex.pending != nil:
		return m.discardPlexSignIn(nil)
	}
	m.stopPlexWait()
	m.plex.authURL, m.plex.authStatus = "", ""
	if len(m.visible) > 0 {
		m.stage = stageForm
	} else {
		m.stage = stagePicker
	}
	return m, nil
}

// quitPlex handles Ctrl+C while a Plex step runs. handled is false when
// setup can quit at once.
func (m *setupModel) quitPlex() (model tea.Model, cmd tea.Cmd, handled bool) {
	switch {
	case m.plex.busy:
		// Finish the sign-out or revoke and its config write first.
		m.plex.quitRequested = true
		m.plex.authStatus = strings.TrimSuffix(m.plex.authStatus, "…") + "; quitting when done…"
		return m, nil, true
	case m.plex.pending != nil:
		m.plex.quitRequested = true
		model, cmd = m.discardPlexSignIn(nil)
		return model, cmd, true
	}
	return m, nil, false
}

func (m *setupModel) plexUpdate(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case plexAuthStartedMsg:
		if msg.gen != m.plex.gen {
			return m, nil
		}
		if msg.err != nil {
			return m.onPlexAuthError(msg.err)
		}
		m.plex.authURL = msg.session.URL()
		m.plex.authCopied = false
		m.plex.authStatus = "Waiting for Plex browser sign-in…"
		return m, tea.Batch(openBrowserCmd(m.plex.authURL), waitPlexAuthCmd(msg.ctx, msg.gen, msg.api, msg.session, msg.clientID))

	case plexAuthApprovedMsg:
		if msg.gen != m.plex.gen {
			// The user cancelled. A token that still arrived is not used.
			if msg.err == nil && msg.token != "" {
				return m, plexRevokeLateCmd(msg.token, msg.clientID)
			}
			return m, nil
		}
		if msg.err != nil {
			return m.onPlexAuthError(msg.err)
		}
		m.stopPlexWait()
		m.plex.pending = &plexPendingSignIn{token: msg.token, clientID: msg.clientID}
		m.plex.authURL = ""
		m.plex.authStatus = "Finding reachable Plex servers…"
		return m, discoverPlexServersCmd(msg.api, msg.token, msg.clientID)

	case plexAuthDoneMsg:
		// A sign-in that was cancelled while discovery ran is already
		// being revoked; its late result must not be saved.
		if m.plex.pending == nil || m.plex.pending.token != msg.token {
			return m, nil
		}
		if msg.err != nil {
			return m.discardPlexSignIn(msg.err)
		}
		m.plex.servers = make([]plexServerChoice, 0, len(msg.servers))
		for _, server := range msg.servers {
			m.plex.servers = append(m.plex.servers, plexServerChoice{server: server, token: msg.token, clientID: msg.clientID})
		}
		m.plex.serverCursor = 0
		if len(m.plex.servers) == 1 {
			return m.savePlexServer(m.plex.servers[0])
		}
		m.stage = stagePlexServer
		return m, nil

	case plexSignOutDoneMsg:
		return m.finishPlexSignOut(msg)

	case plexDiscardDoneMsg:
		return m.finishPlexDiscard(msg)
	}
	return m, nil
}

func (m *setupModel) onPlexAuthError(err error) (tea.Model, tea.Cmd) {
	m.stopPlexWait()
	m.resultErr = err
	m.awaitingSave = false
	m.stage = stageResult
	return m, nil
}

func (m *setupModel) plexServerKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		if m.plex.pending == nil {
			m.stage = stageMenu
			return m, nil
		}
		return m.discardPlexSignIn(nil)
	case "up", "k", "ctrl+p":
		if m.plex.serverCursor > 0 {
			m.plex.serverCursor--
		}
	case "down", "j", "ctrl+n":
		if m.plex.serverCursor < len(m.plex.servers)-1 {
			m.plex.serverCursor++
		}
	case "pgup", "ctrl+u":
		m.plex.serverCursor = clampIndex(m.plex.serverCursor-m.cardRows()+4, len(m.plex.servers))
	case "pgdown", "ctrl+d":
		m.plex.serverCursor = clampIndex(m.plex.serverCursor+m.cardRows()-4, len(m.plex.servers))
	case "home", "g":
		m.plex.serverCursor = 0
	case "end", "G":
		m.plex.serverCursor = max(0, len(m.plex.servers)-1)
	case "enter":
		if len(m.plex.servers) == 0 {
			return m, nil
		}
		return m.savePlexServer(m.plex.servers[m.plex.serverCursor])
	}
	return m, nil
}

// savePlexServer saves the approved sign-in with the chosen server. When
// the config cannot be written, the sign-in is revoked, since nothing will
// use it.
func (m *setupModel) savePlexServer(choice plexServerChoice) (tea.Model, tea.Cmd) {
	m.applyPlexServer(choice)
	m.persistAndDone(false)
	if err := m.saveFailed; err != nil {
		m.saveFailed = nil
		return m.discardPlexSignIn(fmt.Errorf("write config: %w", err))
	}
	m.plex.pending = nil
	return m, nil
}

func (m *setupModel) applyPlexServer(choice plexServerChoice) {
	m.values["url"] = choice.server.URL
	m.values["token"] = choice.token
	m.values["client_id"] = choice.clientID
	m.values["server_id"] = choice.server.ClientIdentifier
	m.values[keyPlexAuth] = "account"
}

// finishPlexSignOut removes the saved credentials whether or not Plex
// revoked the token, so a failed revoke never leaves the token behind. The
// library filter goes too, since a new sign-in asks for it again. The
// client_id stays, so the next sign-in is the same Plex device. A browser
// sign-in also drops its server and found address.
func (m *setupModel) finishPlexSignOut(msg plexSignOutDoneMsg) (tea.Model, tea.Cmd) {
	removed := []string{"token", "libraries"}
	if msg.account {
		removed = append(removed, "server_id", "url")
	}
	m.plex.busy = false
	m.stage = stageResult
	if err := config.SaveSection("plex", nil, removed); err != nil {
		// The token is still in the file. Say what Plex did with it, so
		// the user knows whether the saved token still works.
		const byHand = "Remove token from [plex] by hand."
		m.saveFailed = err
		switch {
		case !msg.account:
			m.resultNote = byHand
		case msg.err == nil:
			m.resultNote = "Plex revoked the token.\n" + byHand
		default:
			m.resultNote = plexRemoveDeviceHint + "\n" +
				plexRevokeWarning(msg.err, "The token is still in [plex]") + ".\n" +
				msg.err.Error() + "\n" + byHand
		}
		return m, nil
	}
	m.reloadSnapshot()
	if m.plex.quitRequested && (msg.err == nil || !msg.account) {
		return m, tea.Quit
	}
	m.resultErr = nil
	// The provider is off now, so the result offers no next step.
	m.resultDisabled = true
	const restart = "Restart cliamp if it is running; it keeps the token in memory."
	switch {
	case !msg.account:
		m.resultText = "Removed the token from [plex]."
		m.resultNote = "A token copied from Plex Web stays valid there.\n" + restart
	case msg.err == nil:
		m.resultText = "Signed out of Plex."
		m.resultNote = "Plex revoked the token, and it is removed from [plex].\n" + restart
	default:
		m.resultWarning = true
		m.warnText = plexRevokeWarning(msg.err, "Removed the token from [plex]")
		m.resultNote = plexRemoveDeviceHint + "\n" + msg.err.Error() + "\n" + restart
	}
	return m, nil
}

// plexRemoveDeviceHint tells the user what to do about a token that may
// still work. It is the first line of a result note: a short terminal cuts
// the end of the result card.
const plexRemoveDeviceHint = "Check Authorized Devices in your Plex account and remove this device if it is listed."

// plexRevokeWarning names what is known after a failed revoke: plex.tv
// still accepting the token means it was not revoked; any other failure
// leaves it unknown.
func plexRevokeWarning(err error, done string) string {
	if errors.Is(err, plex.ErrTokenStillAccepted) {
		return done + ", but Plex did not revoke the token"
	}
	return done + ", but could not confirm that Plex revoked the token"
}

// discardPlexSignIn starts the revoke of the pending sign-in.
func (m *setupModel) discardPlexSignIn(cause error) (tea.Model, tea.Cmd) {
	pending := *m.plex.pending
	m.plex.pending = nil
	m.plex.servers = nil
	m.plex.busy = true
	m.stage = stageValidating
	m.spinFrame = 0
	m.plex.authURL = ""
	m.plex.authStatus = "Revoking the unused Plex sign-in…"
	if m.plex.quitRequested {
		m.plex.authStatus = "Revoking the unused Plex sign-in; quitting when done…"
	}
	return m, tea.Batch(spinTickCmd(), plexDiscardCmd(pending, cause))
}

// finishPlexDiscard shows how the revoke ended. A quit request ends setup
// only when the revoke is confirmed; otherwise the warning stays on screen.
func (m *setupModel) finishPlexDiscard(msg plexDiscardDoneMsg) (tea.Model, tea.Cmd) {
	m.plex.busy = false
	if m.plex.quitRequested && msg.err == nil && msg.cause == nil {
		return m, tea.Quit
	}
	m.stage = stageResult
	m.awaitingSave = false
	m.resultErr = msg.cause
	m.resultText = "Plex sign-in cancelled."
	m.resultNote = "Plex revoked the new token; nothing was saved."
	m.resultWarning = false
	// Nothing was saved, so the result offers no next step.
	m.resultDisabled = true
	if msg.err != nil {
		what := "Plex sign-in cancelled"
		if msg.cause != nil {
			what = "Plex sign-in not saved"
		}
		m.resultErr = nil
		m.resultWarning = true
		m.warnText = plexRevokeWarning(msg.err, what)
		m.resultNote = plexRemoveDeviceHint
		if msg.cause != nil {
			m.resultNote += "\n" + msg.cause.Error()
		}
		m.resultNote += "\n" + msg.err.Error()
	}
	return m, nil
}

// ----- View ----------------------------------------------------------------

// viewPlexRunning is the validating screen of a Plex sign-in, sign-out or
// revoke.
func (m *setupModel) viewPlexRunning() string {
	s := m.styles
	innerW := max(24, m.cardWidth()-6)
	frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	status := m.plex.authStatus
	if status == "" {
		status = "Starting Plex sign-in…"
	}
	lines := []string{s.accentBold.Render(frames[m.spinFrame%len(frames)]) + " " + s.text.Render(status)}
	if m.plex.authURL != "" {
		// The address is longer than the card, and a wrapped address
		// opens only up to the line break. So each line is a hyperlink
		// to the whole address, and c copies it.
		link := func(text string) string {
			return ansi.SetHyperlink(m.plex.authURL) + text + ansi.ResetHyperlink()
		}
		linkW := max(1, m.cardWidth()-6)
		lines = append(lines, "",
			s.dim.Render("If the browser did not open:"),
			link(s.accentBold.Render(truncateWidth("Open the Plex sign-in page", linkW))),
			link(s.dim.Render(truncateWidth(m.plex.authURL, linkW))),
			"")
		if m.plex.authCopied {
			lines = append(lines, wrapPlain(s.ok, "Sent the address to the clipboard.", innerW)...)
		} else {
			lines = append(lines, wrapPlain(s.dim, "Press c to copy the address.", innerW)...)
		}
	}
	lines = append(lines, "")
	if m.plex.busy {
		lines = append(lines, wrapPlain(s.dim, "This takes a moment. Ctrl+C quits when it is done.", innerW)...)
	} else {
		lines = append(lines, wrapPlain(s.dim, "Press Esc to cancel the sign-in.", innerW)...)
	}
	return m.card(strings.Join(lines, "\n"))
}

func (m *setupModel) viewPlexServers() string {
	s := m.styles
	// The real width inside the card border and padding, with no lower
	// bound: a wider line would wrap and break the two-line rows.
	innerW := max(1, m.cardWidth()-6)
	innerH := m.cardRows()
	lines := []string{s.accentBold.Render("Select a Plex Media Server"), ""}
	// The title and the two scroll marks take four lines of the card.
	first, last := plexServerWindow(len(m.plex.servers), m.plex.serverCursor, innerH-4)
	if first > 0 {
		lines = append(lines, s.dim.Render(fmt.Sprintf("  ↑ %d more", first)))
	}
	// A row must stay on one line each for the name and the address:
	// plexServerWindow counts two lines per server.
	rowW := max(1, innerW-4)
	for i := first; i < last; i++ {
		choice := m.plex.servers[i]
		suffix := " (shared)"
		if choice.server.Owned {
			suffix = " (owned)"
		}
		label := truncateWidth(choice.server.Name, rowW-len(suffix)) + suffix
		if i == m.plex.serverCursor {
			lines = append(lines, s.accentBold.Render("▸ ● "+label))
		} else {
			lines = append(lines, s.dim.Render("  ○ ")+s.text.Render(label))
		}
		lines = append(lines, "    "+s.dim.Render(truncateWidth(choice.server.URL, rowW)))
	}
	if more := len(m.plex.servers) - last; more > 0 {
		lines = append(lines, s.dim.Render(fmt.Sprintf("  ↓ %d more", more)))
	}
	return m.card(strings.Join(clipLines(lines, innerW, innerH), "\n"))
}

// plexServerWindow returns the rows [first, last) of the server list that
// fit the given number of lines, two lines per server, with the cursor
// always inside.
func plexServerWindow(count, cursor, lines int) (first, last int) {
	rows := max(lines/2, 1)
	if rows >= count {
		return 0, count
	}
	first = min(max(cursor-rows/2, 0), count-rows)
	return first, first + rows
}

// truncateWidth shortens s to width terminal cells, ending with an
// ellipsis, so a long server name or URL takes one line. It counts cells,
// not runes: a CJK character takes two.
func truncateWidth(s string, width int) string {
	return ansi.Truncate(s, width, "…")
}

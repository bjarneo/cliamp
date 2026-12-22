package model

import (
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/internal/fuzzy"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/resolve"
)

// fbEntry is a single item in the file browser listing.
type fbEntry struct {
	name     string
	path     string
	isDir    bool
	isAudio  bool
	isParent bool
}

// fbTracksResolvedMsg carries tracks resolved from file browser selections.
type fbTracksResolvedMsg struct {
	tracks         []playlist.Track
	replace        bool
	toPlaylist     bool
	targetPlaylist string
	queue          uint64 // the queue generation when a replace started
	err            error
}

func (m *Model) fbCount() int {
	return m.fileBrowser.viewCount(len(m.fileBrowser.entries))
}

func (m *Model) fbEntry(idx int) fbEntry {
	if m.fileBrowser.isFiltered() {
		return m.fileBrowser.entries[m.fileBrowser.filtered[idx]]
	}
	return m.fileBrowser.entries[idx]
}

// fbVisible returns the file-browser list height. The browser renders inline in
// the playlist region, so it shares the playlist's row budget.
func (m *Model) fbVisible() int {
	visible := m.effectivePlaylistVisible()
	if m.fileBrowser.err != "" {
		return max(1, visible-1)
	}
	return visible
}

// fbMaybeAdjustScroll keeps the cursor visible in the current file-browser window.
func (m *Model) fbMaybeAdjustScroll(visible int) {
	clampScroll(&m.fileBrowser.cursor, &m.fileBrowser.scroll, m.fbCount(), visible)
}

// openFileBrowser shows the file browser overlay on the folder it showed last,
// or on the start folder. The returned command reads the folder.
func (m *Model) openFileBrowser() tea.Cmd {
	fb := &m.fileBrowser
	fb.filterList = filterList{}
	fb.selected = make(map[string]bool)
	fb.err = ""
	fb.targetPlaylist = ""
	fb.confirmReplace = false
	fb.visible = true
	if fb.loading != "" && fb.loading == fb.dir {
		return nil // The browser closed before this folder loaded.
	}
	dir := fb.dir
	if dir == "" {
		dir = os.ExpandEnv(m.initialDir)
		if strings.HasPrefix(dir, "~") {
			if home, _ := os.UserHomeDir(); home != "" {
				dir = filepath.Join(home, dir[1:])
			}
		}
		if dir == "" {
			dir = fbHomeDir()
		}
	}
	return m.loadFBDir(dir, "")
}

func (m *Model) openFileBrowserForPlaylist(name string) tea.Cmd {
	cmd := m.openFileBrowser()
	m.fileBrowser.targetPlaylist = name
	return cmd
}

func fbHomeDir() string {
	if home, _ := os.UserHomeDir(); home != "" {
		return home
	}
	return "/"
}

// fbDirLoadedMsg carries the rows of a folder that the file browser opened.
type fbDirLoadedMsg struct {
	gen     uint64
	dir     string
	entries []fbEntry
	reveal  string // path of the row that gets the cursor
	err     error
}

// loadFBDir shows dir without rows and returns the command that reads them. A
// folder on a slow disk then never stops the keys and the screen. When the
// start folder is not a folder, the command reads the home folder instead.
func (m *Model) loadFBDir(dir, reveal string) tea.Cmd {
	fb := &m.fileBrowser
	start := fb.dir == ""
	fb.dir, fb.loading = dir, dir
	fb.entries = nil
	fb.err = ""
	fb.filterList = filterList{}
	clear(fb.selected)
	msg := fbDirLoadedMsg{gen: nextRequest(&m.requests.folder), dir: dir, reveal: reveal}
	return func() tea.Msg {
		if start {
			if info, err := os.Stat(dir); err != nil || !info.IsDir() {
				msg.dir = fbHomeDir()
			}
		}
		msg.entries, msg.err = readFBDir(msg.dir)
		return msg
	}
}

// handleFBDirLoaded shows the rows of the folder that the browser opened last.
func (m *Model) handleFBDirLoaded(msg fbDirLoadedMsg) {
	if msg.gen != m.requests.folder {
		return
	}
	fb := &m.fileBrowser
	fb.dir, fb.loading = msg.dir, ""
	fb.entries = msg.entries
	if msg.err != nil {
		fb.err = msg.err.Error()
	}
	cursor := max(0, slices.IndexFunc(fb.entries, func(e fbEntry) bool { return e.path == msg.reveal }))
	if fb.isFiltered() {
		// The user typed a filter while the folder loaded.
		fb.savedCursor = cursor
		m.fbUpdateFilter()
		return
	}
	fb.cursor = cursor
	m.fbMaybeAdjustScroll(m.fbVisible())
}

// readFBDir returns the rows of dir: the parent folder, the folders and then
// the files, without the hidden ones. It returns the parent row with an error.
func readFBDir(dir string) ([]fbEntry, error) {
	rows := []fbEntry{{
		name:     "..",
		path:     filepath.Dir(dir),
		isDir:    true,
		isParent: true,
	}}

	// Get entries sorted by name, dirs and files mixed
	entries, err := os.ReadDir(dir)
	if err != nil {
		return rows, err
	}

	var files []fbEntry
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		fullPath := filepath.Join(dir, name)
		// Detect directories and directory-like entries.
		dirType := "" // Name suffix for directories and some non-regular file types.
		isAudio := false
		if e.IsDir() {
			dirType = "/"
		} else if !e.Type().IsRegular() {
			if e.Type()&os.ModeSymlink != 0 {
				if info, statErr := os.Stat(fullPath); statErr == nil {
					if info.IsDir() {
						dirType = "@"
					} else if info.Mode().IsRegular() {
						isAudio = playlist.IsAudioFile(name)
					}
				}
			} else if os.PathSeparator == '\\' && e.Type()&os.ModeIrregular != 0 {
				// Try to support directory junctions on Windows (mklink /J).
				// Go do not support such files, it treats them as os.ModeIrregular (?---------).
				dirType = "?"
			}
		} else {
			isAudio = playlist.IsAudioFile(name)
		}
		if dirType != "" {
			rows = append(rows, fbEntry{
				name:  name + dirType,
				path:  fullPath,
				isDir: true,
			})
		} else {
			files = append(files, fbEntry{
				name:    name,
				path:    fullPath,
				isAudio: isAudio,
			})
		}
	}
	return append(rows, files...), nil
}

// fbUpdateFilter rebuilds the filtered view from the current search query.
// With no query, entries keep their natural directory order; otherwise matches
// are ranked by fuzzy relevance (best match first). The parent ("..") entry is
// never shown while filtering.
func (m *Model) fbUpdateFilter() {
	m.fileBrowser.filtered = nil
	m.fileBrowser.cursor = 0
	m.fileBrowser.scroll = 0
	if m.fileBrowser.filter == "" {
		for i, e := range m.fileBrowser.entries {
			if !e.isParent {
				m.fileBrowser.filtered = append(m.fileBrowser.filtered, i)
			}
		}
		return
	}
	type match struct{ idx, score int }
	matches := make([]match, 0, len(m.fileBrowser.entries))
	for i, e := range m.fileBrowser.entries {
		if e.isParent {
			continue
		}
		if score, ok := fuzzy.Match(m.fileBrowser.filter, e.name); ok {
			matches = append(matches, match{i, score})
		}
	}
	sort.SliceStable(matches, func(a, b int) bool {
		return matches[a].score > matches[b].score
	})
	for _, mt := range matches {
		m.fileBrowser.filtered = append(m.fileBrowser.filtered, mt.idx)
	}
}

func (m *Model) handleFileBrowserSearchKey(msg tea.KeyPressMsg) tea.Cmd {
	if m.filterKey(&m.fileBrowser.filterList, "file-browser-search", msg, len(m.fileBrowser.entries), m.fbUpdateFilter) {
		m.fbMaybeAdjustScroll(m.fbVisible())
	}
	return nil
}

// handleFileBrowserKey processes key presses while the file browser is open.
func (m *Model) handleFileBrowserKey(msg tea.KeyPressMsg) tea.Cmd {
	if m.fileBrowser.filtering {
		return m.handleFileBrowserSearchKey(msg)
	}
	if m.fileBrowser.confirmReplace {
		switch msg.String() {
		case "enter":
			m.fileBrowser.confirmReplace = false
			return m.fbConfirm(true)
		case "esc", "R":
			m.fileBrowser.confirmReplace = false
		default:
			m.status.Show("Enter confirms replace, Esc cancels.", statusTTLShort)
		}
		return nil
	}

	key := msg.String()
	if key == "esc" && m.fileBrowser.filter != "" {
		m.fileBrowser.cancelFilter()
		m.fbMaybeAdjustScroll(m.fbVisible())
		return nil
	}
	if (key == "up" || key == "k") && m.fileBrowser.filter != "" && m.fileBrowser.cursor == 0 {
		m.fileBrowser.filtering = true
		return nil
	}
	if visible := m.fbVisible(); stepListCursor(key, &m.fileBrowser.cursor, m.fbCount(), visible) {
		m.fbMaybeAdjustScroll(visible)
		return nil
	}
	switch key {
	case "esc", "o", "q":
		m.fileBrowser.visible = false
		m.fileBrowser.clearFilter()
		if m.fileBrowser.targetPlaylist != "" {
			// Esc acts as "done": commit anything still selected, then
			// refresh the provider pane so track/dir counts update.
			return m.fbCommitAndRefresh()
		}

	case "ctrl+x":
		m.toggleExpandedView()
		m.fbMaybeAdjustScroll(m.fbVisible())

	case "/":
		m.fileBrowser.beginFilter()
		m.fbUpdateFilter()
		return nil

	case "right", "l":
		return m.fbDescend()

	case "enter":
		if len(m.fileBrowser.selected) > 0 {
			if m.fileBrowser.targetPlaylist != "" {
				// Adding to a playlist: refresh the list so track/dir
				// counts update right away.
				return m.fbCommitAndRefresh()
			}
			return m.fbConfirm(false)
		}
		return m.fbDescend()

	case "backspace", "left", "h":
		return m.loadFBDir(filepath.Dir(m.fileBrowser.dir), m.fileBrowser.dir)

	case "~":
		if home, _ := os.UserHomeDir(); home != "" && m.fileBrowser.dir != home {
			return m.loadFBDir(home, "")
		}

	case ".":
		if wd, _ := os.Getwd(); wd != "" && m.fileBrowser.dir != wd {
			return m.loadFBDir(wd, "")
		}

	case "space":
		count := m.fbCount()
		if m.fileBrowser.cursor < count {
			e := m.fbEntry(m.fileBrowser.cursor)
			if !e.isParent && (e.isAudio || e.isDir) {
				if m.fileBrowser.selected[e.path] {
					delete(m.fileBrowser.selected, e.path)
				} else {
					m.fileBrowser.selected[e.path] = true
				}
			}
			if m.fileBrowser.cursor < count-1 {
				m.fileBrowser.cursor++
			}
		}
		m.fbMaybeAdjustScroll(m.fbVisible())

	case "a":
		// Toggle select all audio files in current view.
		var selectAll bool
		count := m.fbCount()
		for i := 0; i < count; i++ {
			e := m.fbEntry(i)
			// If we found at least one unselected file then all files should be selected:
			// set selectAll flag and skip checking selection of remaining files.
			if e.isAudio && (selectAll || !m.fileBrowser.selected[e.path]) {
				selectAll, m.fileBrowser.selected[e.path] = true, true
			}
		}
		if !selectAll {
			// All files in current view selected: clear selection for them.
			for i := 0; i < count; i++ {
				e := m.fbEntry(i)
				if e.isAudio {
					delete(m.fileBrowser.selected, e.path)
				}
			}
		}

	case "R":
		if m.fileBrowser.targetPlaylist != "" {
			return nil
		}
		if len(m.fileBrowser.selected) == 0 {
			m.status.Warning("Select files first (Space).", statusTTLDefault)
			return nil
		}
		if m.playlist != nil && m.playlist.Len() > 0 {
			m.fileBrowser.confirmReplace = true
			return nil
		}
		return m.fbConfirm(true)

	case "w":
		if len(m.fileBrowser.selected) > 0 && m.fileBrowser.targetPlaylist == "" {
			return m.fbConfirmToPlaylist()
		}
		if m.fileBrowser.cursor < m.fbCount() && m.fileBrowser.targetPlaylist == "" {
			e := m.fbEntry(m.fileBrowser.cursor)
			if !e.isParent && (e.isAudio || e.isDir) {
				m.fileBrowser.selected[e.path] = true
				return m.fbConfirmToPlaylist()
			}
		}

	case "D":
		// Add the selected directory (or the current directory) as a [[dir]]
		// source on the target playlist instead of expanding it into tracks.
		if m.fileBrowser.targetPlaylist != "" {
			m.fbAddDirSource()
		}
	}

	// Change drive letter on Windows by pressing alt+[c..z]
	if os.PathSeparator == '\\' {
		if len(key) == 5 && strings.HasPrefix(key, "alt+") && 'c' <= key[4] && key[4] <= 'z' {
			return m.loadFBDir(strings.ToUpper(key[4:])+":\\", "")
		}
	}

	return nil
}

// fbCommitAndRefresh confirms the pending selection and re-pulls the provider
// playlist list so dirs/tracks/duration counts reflect the write. Used when
// the browser is targeted at a playlist (Enter confirm or Esc-as-done).
func (m *Model) fbCommitAndRefresh() tea.Cmd {
	cmd := m.fbConfirm(false)
	if cmd == nil {
		// Directory-only commit: the write landed synchronously, so pull
		// playlist counts now. A resolver command refreshes from its
		// fbTracksResolvedMsg handler instead — batching a fetch here
		// would read Playlists() before the tracks are written.
		return m.refreshPaneAfterLocalWrite()
	}
	return cmd
}

// fbDescend opens the directory under the cursor (or plays a highlighted
// audio file immediately). Shared by l/→ and Enter. Returns the command that
// reads the directory, or the async track-resolution command of the file.
func (m *Model) fbDescend() tea.Cmd {
	if m.fileBrowser.cursor >= m.fbCount() {
		return nil
	}
	e := m.fbEntry(m.fileBrowser.cursor)
	if e.isDir {
		reveal := ""
		if e.isParent {
			reveal = m.fileBrowser.dir
		}
		return m.loadFBDir(e.path, reveal)
	} else if e.isAudio {
		m.fileBrowser.selected[e.path] = true
		return m.fbConfirm(false)
	}
	return nil
}

// fbConfirm collects selected paths, closes the overlay, and returns an async
// command that resolves the paths into tracks. Paths are emitted in the
// directory listing's natural (alphabetical) order so albums play in track
// order rather than the random map iteration order.
//
// When the browser targets a playlist, selected directories become [[dir]]
// sources instead of being expanded into explicit tracks; only audio files
// are resolved as tracks.
func (m *Model) fbConfirm(replace bool) tea.Cmd {
	paths := make([]string, 0, len(m.fileBrowser.selected))
	for _, e := range m.fileBrowser.entries {
		if m.fileBrowser.selected[e.path] {
			paths = append(paths, e.path)
		}
	}
	m.fileBrowser.visible = false
	if len(paths) == 0 {
		return nil
	}

	target := m.fileBrowser.targetPlaylist
	if target != "" && plMgrVirtualPlaylistName(target) == "" {
		paths = m.fbSplitDirSources(target, paths)
		if len(paths) == 0 {
			return nil
		}
	}

	var queue uint64
	if replace {
		queue = nextRequest(&m.requests.queue)
	}
	return func() tea.Msg {
		r, err := resolve.Args(paths)
		if err != nil {
			return fbTracksResolvedMsg{err: err, replace: replace, queue: queue}
		}
		return fbTracksResolvedMsg{tracks: r.Tracks, replace: replace, targetPlaylist: target, queue: queue}
	}
}

// fbSplitDirSources adds every directory in paths to target as a [[dir]]
// source and returns the remaining audio-file paths. Paths that are neither an
// entry in the current listing nor directories (e.g. loose files already
// gone from disk) stay untouched for resolution to report.
func (m *Model) fbSplitDirSources(target string, paths []string) []string {
	isDir := make(map[string]bool, len(m.fileBrowser.entries))
	for _, e := range m.fileBrowser.entries {
		isDir[e.path] = e.isDir && !e.isParent
	}
	var dirs, files []string
	for _, p := range paths {
		if isDir[p] {
			dirs = append(dirs, p)
		} else {
			files = append(files, p)
		}
	}
	if len(dirs) > 0 {
		m.plMgrAddDirSources(target, dirs)
	}
	return files
}

func (m *Model) fbConfirmToPlaylist() tea.Cmd {
	paths := make([]string, 0, len(m.fileBrowser.selected))
	for _, e := range m.fileBrowser.entries {
		if m.fileBrowser.selected[e.path] {
			paths = append(paths, e.path)
		}
	}
	m.fileBrowser.visible = false

	return func() tea.Msg {
		r, err := resolve.Args(paths)
		if err != nil {
			return fbTracksResolvedMsg{err: err}
		}
		return fbTracksResolvedMsg{tracks: r.Tracks, toPlaylist: true}
	}
}

package cmd

import (
	"fmt"
	"image/color"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/internal/bidi"
	"github.com/bjarneo/cliamp/theme"
	"github.com/bjarneo/cliamp/ui"
)

const (
	setupMaxFrameWidth = 112
	setupMaxCardWidth  = 84
	setupSplitMinWidth = 76
	setupDefaultWidth  = 96
	setupDefaultHeight = 28
)

type setupStyles struct {
	palette       ui.Palette
	title         lipgloss.Style
	text          lipgloss.Style
	textBold      lipgloss.Style
	dim           lipgloss.Style
	accent        lipgloss.Style
	accentBold    lipgloss.Style
	ok            lipgloss.Style
	warn          lipgloss.Style
	err           lipgloss.Style
	keyPill       lipgloss.Style
	badgeOK       lipgloss.Style
	badgeDim      lipgloss.Style
	badgeAccent   lipgloss.Style
	card          lipgloss.Style
	cardFocused   lipgloss.Style
	activeField   lipgloss.Style
	errorField    lipgloss.Style
	inactiveField lipgloss.Style
}

func setupStylesFromTheme(t theme.Theme) setupStyles {
	p := ui.PaletteFor(t)
	fg := func(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }

	return setupStyles{
		palette:     p,
		title:       fg(p.Title).Bold(true),
		text:        fg(p.Text),
		textBold:    fg(p.Text).Bold(true),
		dim:         fg(p.Dim),
		accent:      fg(p.Accent),
		accentBold:  fg(p.Accent).Bold(true),
		ok:          fg(p.Playing).Bold(true),
		warn:        fg(p.Warning).Bold(true),
		err:         fg(p.Error).Bold(true),
		keyPill:     lipgloss.NewStyle().Foreground(p.KeyFG).Background(p.KeyBG).Bold(true),
		badgeOK:     fg(p.Playing).Bold(true),
		badgeDim:    fg(p.Dim),
		badgeAccent: fg(p.Accent).Bold(true),
		card: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(p.Dim).
			Padding(1, 2),
		cardFocused: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(p.Accent).
			Padding(1, 2),
		activeField: lipgloss.NewStyle().
			Border(lipgloss.ThickBorder(), false, false, false, true).
			BorderForeground(p.Accent).
			PaddingLeft(1),
		errorField: lipgloss.NewStyle().
			Border(lipgloss.ThickBorder(), false, false, false, true).
			BorderForeground(p.Error).
			PaddingLeft(1),
		inactiveField: lipgloss.NewStyle().PaddingLeft(2),
	}
}

func (m *setupModel) viewWidth() int {
	if m.w <= 0 {
		return setupDefaultWidth
	}
	return m.w
}

func (m *setupModel) viewHeight() int {
	if m.h <= 0 {
		return setupDefaultHeight
	}
	return m.h
}

func (m *setupModel) tooSmall() bool {
	return m.viewWidth() < 40 || m.viewHeight() < 10
}

func (m *setupModel) shortView() bool { return m.viewHeight() < 18 }

func (m *setupModel) frameWidth() int {
	w := m.viewWidth() - 4
	if w < 44 {
		w = max(24, m.viewWidth()-2)
	}
	return min(setupMaxFrameWidth, w)
}

func (m *setupModel) cardWidth() int {
	return min(setupMaxCardWidth, m.frameWidth())
}

// bodyBudget returns the vertical line budget available for the main content
// region between the top header bar and the bottom footer bar.
func (m *setupModel) bodyBudget() int {
	if m.shortView() {
		return m.viewHeight() - 2 // One header and one footer.
	}
	return m.viewHeight() - 5 // Two header rows, footer and outer margins.
}

func (m *setupModel) cardRows() int {
	if m.shortView() {
		return m.bodyBudget()
	}
	return m.bodyBudget() - 4
}

// View renders the active onboarding screen inside a responsive alt-screen frame.
func (m *setupModel) View() tea.View {
	if m.tooSmall() {
		msg := ansi.Wrap("Resize to 40x10. Ctrl+C quits.", m.viewWidth(), "")
		v := tea.NewView(ui.FitRect(msg, m.viewWidth(), m.viewHeight()))
		v.AltScreen = true
		return v
	}
	fw := m.frameWidth()
	header := m.renderHeader(fw)
	if m.shortView() {
		header, _, _ = strings.Cut(header, "\n")
	} else {
		header = "\n" + header
	}

	var body string
	switch m.stage {
	case stageMenu:
		body = m.viewMenu(fw)
	case stageAppearance:
		body = m.viewAppearance(fw)
	case stageStartup:
		body = m.viewStartup()
	case stageTools:
		body = m.viewTools()
	case stagePicker:
		body = m.viewPicker()
	case stageForm:
		body = m.viewForm()
	case stageConfirm:
		body = m.viewConfirm()
	case stageDisableConfirm:
		body = m.viewDisableConfirm()
	case stageValidating:
		body = m.viewValidating()
	case stagePlexServer:
		body = m.viewPlexServers()
	case stageSoloistPrompt:
		body = m.viewSoloistPrompt()
	case stageResult:
		body = m.viewResult()
	}

	hints := m.setupHints(fw)
	footer := m.viewFooter(hints, fw)
	if m.showHelp {
		lines := []string{m.styles.accentBold.Render("Keyboard shortcuts")}
		if m.cardRows() >= 12 {
			lines = append(lines, "")
		}
		for i := 0; i < len(hints); i++ {
			line := hints[i]
			if m.cardRows() < 12 && i+1 < len(hints) && ansi.StringWidth(line+hints[i+1])+4 <= m.cardWidth()-6 {
				i++
				line += "    " + hints[i]
			}
			lines = append(lines, line)
		}
		if m.editingText() {
			lines = append(lines, m.styles.text.Render("Home / End   Start or end"), m.styles.text.Render("Ctrl+W       Delete word"), m.styles.text.Render("Ctrl+U       Clear to start"))
		} else if m.stage == stageMenu {
			lines = append(lines, m.styles.text.Render("Shift+letter  Open provider"), m.styles.text.Render("Home / End    First or last"), m.styles.text.Render("PgUp / PgDn   Move by page"))
		}
		body = m.card(strings.Join(clipLines(lines, m.cardWidth()-6, m.cardRows()), "\n"))
		footer = m.styles.textBold.Render("Esc") + m.styles.dim.Render(" Back  ") + m.styles.textBold.Render("Ctrl+K") + m.styles.dim.Render(" Close help")
	}
	// Always reserve the footer, including when a provider returns long text.
	rows := clipLines(strings.Split(body, "\n"), fw, m.bodyBudget())
	body = strings.Join(fitToHeight(rows, m.bodyBudget()), "\n")
	content := header + "\n" + body + "\n" + footer

	// Center horizontally when the terminal has spare columns.
	leftPad := max(0, (m.viewWidth()-fw)/2)
	if leftPad > 0 {
		prefix := strings.Repeat(" ", leftPad)
		lines := strings.Split(content, "\n")
		for i, l := range lines {
			lines[i] = prefix + l
		}
		content = strings.Join(lines, "\n")
	}
	view := tea.NewView(bidi.Display(content, m.bidi))
	view.AltScreen = true
	if bg := m.styles.palette.Background; bg != nil {
		view.BackgroundColor = bg
		view.ForegroundColor = m.styles.palette.Text
	}
	return view
}

func (m *setupModel) renderHeader(width int) string {
	s := m.styles
	left := s.title.Render("CLIAMP SETUP")
	sub := "Music and providers"
	if m.stage != stageMenu {
		sub = m.breadcrumb()
	}
	if sub != "" {
		left += s.dim.Render("  " + sub)
	}

	rule := s.dim.Render(strings.Repeat("─", width))
	if m.stage != stageMenu {
		if !m.showHelp && ansi.StringWidth(left)+13 <= width {
			left = spread(left, s.dim.Render("Ctrl+K Help"), width)
		}
		return ansi.Truncate(left, width, "…") + "\n" + rule
	}
	configured := m.configuredProviderCount()
	confPill := s.ok.Render("● Ready to play")
	if configured > 0 {
		confPill = s.ok.Render(fmt.Sprintf("● %d configured", configured))
	}
	ffPill := s.warn.Render("ffmpeg ✗")
	if m.tools.ffmpegFound {
		ffPill = s.ok.Render("ffmpeg ✓")
	}
	ytPill := s.warn.Render("yt-dlp ✗")
	if m.tools.ytdlpFound {
		ytPill = s.ok.Render("yt-dlp ✓")
	}

	sep := s.dim.Render(" · ")
	fullRight := confPill + sep + ffPill + sep + ytPill
	var right string
	switch {
	case ansi.StringWidth(left)+2+ansi.StringWidth(fullRight) <= width:
		right = fullRight
	case ansi.StringWidth(left)+2+ansi.StringWidth(confPill) <= width:
		right = confPill
	default:
		left = ansi.Truncate(left, width, "…")
	}

	topLine := left
	if right != "" {
		topLine = spread(left, right, width)
	}
	return topLine + "\n" + rule
}

func (m *setupModel) breadcrumb() string {
	switch m.stage {
	case stageAppearance:
		return "Appearance"
	case stageStartup:
		return "Startup & Folders"
	case stageTools:
		return "System & Tools"
	case stagePicker:
		if m.pidx >= 0 && m.pidx < len(m.provs) {
			return m.provs[m.pidx].name
		}
	case stageForm:
		if m.pidx >= 0 && m.pidx < len(m.provs) {
			spec := m.provs[m.pidx]
			if spec.picker != nil {
				return bidi.Field(spec.name) + " › Step 2 of 2"
			}
			return bidi.Field(spec.name) + " › Configure"
		}
	case stageConfirm:
		title, _ := m.confirmText()
		return title + " › Save Changes"
	case stageDisableConfirm:
		if m.pidx >= 0 && m.pidx < len(m.provs) {
			if m.provs[m.pidx].toggleAction(m.cfg) == "enable" {
				return bidi.Field(m.provs[m.pidx].name) + " › Enable"
			}
			return bidi.Field(m.provs[m.pidx].name) + " › Disable"
		}
	case stageValidating:
		if m.pidx >= 0 && m.pidx < len(m.provs) {
			return bidi.Field(m.provs[m.pidx].name) + " › Verify"
		}
	case stagePlexServer:
		if m.pidx >= 0 && m.pidx < len(m.provs) {
			return bidi.Field(m.provs[m.pidx].name) + " › Server"
		}
	case stageSoloistPrompt:
		if m.pidx >= 0 && m.pidx < len(m.provs) {
			return bidi.Field(m.provs[m.pidx].name) + " › Soloist"
		}
	case stageResult:
		if m.pidx >= 0 && m.pidx < len(m.provs) {
			return bidi.Field(m.provs[m.pidx].name) + " › Result"
		}
	}
	return ""
}

// card wraps body in a centered rounded card sized to cardWidth.
func (m *setupModel) card(body string) string {
	cw := m.cardWidth()
	style := m.styles.card
	if m.shortView() {
		style = lipgloss.NewStyle().Padding(0, 1)
	}
	rendered := style.Width(cw).Render(body)
	fw := m.frameWidth()
	if fw > cw {
		pad := strings.Repeat(" ", (fw-cw)/2)
		lines := strings.Split(rendered, "\n")
		for i, l := range lines {
			lines[i] = pad + l
		}
		return strings.Join(lines, "\n")
	}
	return rendered
}

// ----- Menu View ---------------------------------------------------------

type menuDisplayRow struct {
	isHeader bool
	cat      setupCategory
	entryIdx int // index into visible menu entries
}

func (m *setupModel) buildMenuRows(entries []menuEntry) []menuDisplayRow {
	rows := make([]menuDisplayRow, 0, len(entries)+4)
	var lastCat setupCategory = -1
	for i, e := range entries {
		if e.category != lastCat {
			rows = append(rows, menuDisplayRow{isHeader: true, cat: e.category})
			lastCat = e.category
		}
		rows = append(rows, menuDisplayRow{entryIdx: i})
	}
	return rows
}

func (m *setupModel) viewMenu(fw int) string {
	budget := m.bodyBudget()
	// A provider can miss its settings because of such a line.
	notice := m.cfg.IgnoredNotice()
	if notice != "" {
		notice = m.styles.warn.Render(ansi.Truncate(notice, fw, "…")) + "\n"
		budget--
	}
	if m.shortView() {
		return notice + m.renderMenuList(fw, budget)
	}
	if m.splitMenu() {
		return notice + m.viewMenuSplit(fw, budget)
	}
	return notice + m.viewMenuCompact(fw, budget)
}

// splitMenu reports whether the menu has a detail card beside the list.
func (m *setupModel) splitMenu() bool {
	return m.frameWidth() >= setupSplitMinWidth && !m.shortView()
}

func (m *setupModel) viewMenuSplit(fw, budget int) string {
	const gap = 2
	leftOuterW := min(42, max(34, fw*38/100))
	rightOuterW := fw - leftOuterW - gap

	// Card borders + vertical padding take 4 lines (2 border + 2 padding).
	innerH := max(6, budget-4)
	leftInnerW := leftOuterW - 6   // 2 border + 4 horizontal padding
	rightInnerW := rightOuterW - 6 // 2 border + 4 horizontal padding

	leftBody := m.renderMenuList(leftInnerW, innerH)
	rightBody := m.renderMenuDetail(rightInnerW, innerH)

	leftCard := m.styles.cardFocused.Width(leftOuterW).Render(leftBody)
	rightCard := m.styles.card.Width(rightOuterW).Render(rightBody)

	return joinSideBySide(leftCard, rightCard, gap)
}

func (m *setupModel) viewMenuCompact(fw, budget int) string {
	// Reserve 4 lines for the compact preview strip below the list when room allows.
	summaryLines := 0
	if budget >= 14 {
		summaryLines = 4
	}
	listCardH := max(8, budget-summaryLines)
	innerH := max(4, listCardH-4)
	innerW := max(20, fw-6)

	listBody := m.renderMenuList(innerW, innerH)
	out := m.styles.cardFocused.Width(fw).Render(listBody)
	if summaryLines > 0 {
		out += "\n" + m.renderCompactDetailStrip(fw)
	}
	return out
}

func (m *setupModel) renderMenuList(width, height int) string {
	s := m.styles
	entries := m.visibleMenuEntries()
	var lines []string

	// Optional notice or filter bar at the top of the list.
	if m.menuFiltering {
		count := s.dim.Render(fmt.Sprintf("%d/%d", len(entries), len(m.menuEntries)))
		prompt := m.filterPrompt(m.menuFilter, m.menuFiltering, width-ansi.StringWidth(count)-1)
		lines = append(lines, spread(prompt, count, width))
	} else if m.menuError != nil {
		lines = append(lines, s.err.Render(ansi.Truncate("✗ "+m.menuError.Error(), width, "…")))
	} else if m.menuNotice != "" {
		lines = append(lines, s.ok.Render(ansi.Truncate("✓ "+m.menuNotice, width, "…")))
	} else if m.pluginErr != nil {
		lines = append(lines, s.err.Render(ansi.Truncate("✗ "+m.pluginErr.Error(), width, "…")))
	}

	// Reserve 1 line at bottom for scroll/config indicator.
	listBudget := max(3, height-len(lines)-1)

	if len(entries) == 0 {
		lines = append(lines, "")
		lines = append(lines, s.textBold.Render("No matches"))
		if !m.splitMenu() {
			lines = append(lines, m.missingPluginRows(width)...)
		}
		lines = append(lines, s.text.Render("Ctrl+U clears the search."))
		return strings.Join(fitToHeight(lines, height), "\n")
	}

	rows := m.buildMenuRows(entries)
	cursorRow := 0
	for i, r := range rows {
		if !r.isHeader && r.entryIdx == m.menuCursor {
			cursorRow = i
			break
		}
	}

	// Keep the cursor row (and its section header when immediately above) in view.
	scroll := m.menuScroll
	if cursorRow < scroll {
		scroll = cursorRow
	}
	if cursorRow == scroll && cursorRow > 0 && rows[cursorRow-1].isHeader {
		scroll = cursorRow - 1
	}
	if cursorRow >= scroll+listBudget {
		scroll = cursorRow - listBudget + 1
	}
	if maxScroll := max(0, len(rows)-listBudget); scroll > maxScroll {
		scroll = maxScroll
	}
	if scroll < 0 {
		scroll = 0
	}
	m.menuScroll = scroll

	end := min(len(rows), scroll+listBudget)
	for i := scroll; i < end; i++ {
		r := rows[i]
		if r.isHeader {
			label := "── " + r.cat.label() + " "
			rem := max(0, width-ansi.StringWidth(label))
			lines = append(lines, s.dim.Render(ansi.Truncate(label+strings.Repeat("─", rem), width, "")))
			continue
		}
		entry := entries[r.entryIdx]
		selected := r.entryIdx == m.menuCursor
		lines = append(lines, m.renderMenuEntryRow(entry, selected, width))
	}

	for len(lines) < height-1 {
		lines = append(lines, "")
	}

	// Bottom indicator line inside left pane.
	var metaLeft, metaRight string
	if scroll > 0 || end < len(rows) {
		metaLeft = s.dim.Render(fmt.Sprintf("%d of %d", m.menuCursor+1, len(entries)))
		arrows := ""
		if scroll > 0 {
			arrows += "↑"
		}
		if end < len(rows) {
			arrows += "↓"
		}
		metaRight = s.dim.Render(arrows + " scroll")
	} else {
		metaLeft = s.dim.Render(ansi.Truncate(shortenHome(m.cfgPath), width, "…"))
	}
	lines = append(lines, spread(metaLeft, metaRight, width))
	return strings.Join(fitToHeight(lines, height), "\n")
}

func (m *setupModel) renderMenuEntryRow(entry menuEntry, selected bool, width int) string {
	s := m.styles
	marker := "  "
	if selected {
		marker = s.accentBold.Render("▸ ")
	}

	if entry.kind == menuGeneral {
		name := entry.title
		if width < 32 && entry.id == "appearance" {
			name = "Appearance"
		}
		tag := m.generalSummaryBadge(entry.id)
		var nameRendered string
		if selected {
			nameRendered = s.accentBold.Render(name)
		} else {
			nameRendered = s.text.Render(name)
		}
		tagStyle := s.dim
		if entry.id == "tools" && m.tools.readyCount() < 2 {
			tagStyle = s.warn
		}
		left := marker + nameRendered
		right := tagStyle.Render(bidi.Field(ansi.Truncate(tag, max(0, width-ansi.StringWidth(left)-1), "…")))
		return spread(left, right, width)
	}

	spec := m.provs[entry.provIdx]
	isConf := spec.isReady(m.cfg)
	isDefault := spec.isDefault(m.cfg.Provider)

	dot := s.dim.Render("○ ")
	if isConf {
		dot = s.ok.Render("● ")
	}

	var nameRendered string
	if selected {
		nameRendered = s.accentBold.Render(bidi.Field(spec.name))
	} else {
		nameRendered = s.text.Render(bidi.Field(spec.name))
	}

	var rightParts []string
	if spec.plugin != nil && !isConf {
		switch spec.status(m.cfg) {
		case "Unavailable":
			rightParts = append(rightParts, s.warn.Render("Check"))
		case "Disabled":
			rightParts = append(rightParts, s.dim.Render("Off"))
		case "Not signed in":
			rightParts = append(rightParts, s.warn.Render("Sign in"))
		default:
			rightParts = append(rightParts, s.warn.Render("Set up"))
		}
	}
	if isDefault {
		rightParts = append(rightParts, s.accentBold.Render("★"))
	}
	if spec.shortcut != "" {
		rightParts = append(rightParts, s.dim.Render(spec.shortcut))
	}
	right := strings.Join(rightParts, " ")
	left := marker + dot + nameRendered
	if right == "" {
		return bidi.Truncate(left, width, "…")
	}
	availLeft := max(8, width-ansi.StringWidth(right)-1)
	left = bidi.Truncate(left, availLeft, "…")
	return spread(left, right, width)
}

func (m *setupModel) generalSummaryBadge(id string) string {
	switch id {
	case "appearance":
		t := m.activeTheme.Name
		if m.activeTheme.IsDefault() {
			t = "default"
		}
		return t
	case "startup":
		if m.cfg.Provider != "" {
			return m.cfg.Provider
		}
		return "cliamp"
	case "tools":
		if m.tools.readyCount() == 2 {
			return "2/2 ready"
		}
		return fmt.Sprintf("%d/2 ready", m.tools.readyCount())
	default:
		return ""
	}
}

func (m *setupModel) renderMenuDetail(width, height int) string {
	s := m.styles
	entry, ok := m.selectedMenuEntry()
	if !ok {
		lines := []string{s.accentBold.Render("Find a setting or provider"), ""}
		if rows := m.missingPluginRows(width); rows != nil {
			lines = append(lines, rows...)
		} else {
			lines = append(lines, s.text.Render("Try theme, folders, or Spotify."))
		}
		return strings.Join(fitToHeight(lines, height), "\n")
	}

	if entry.kind == menuGeneral {
		return m.renderGeneralDetail(entry.id, width, height)
	}
	return m.renderProviderDetail(m.provs[entry.provIdx], width, height)
}

func (m *setupModel) renderGeneralDetail(id string, width, height int) string {
	s := m.styles
	var lines []string

	switch id {
	case "appearance":
		themeName := m.activeTheme.Name
		if m.activeTheme.IsDefault() {
			themeName = "Terminal colors"
		}
		visName := m.cfg.Visualizer
		if visName == "" {
			visName = "Bars"
		}
		lines = append(lines, s.accentBold.Render("Appearance & Theme"), "")
		lines = append(lines,
			s.dim.Render("Theme       ")+s.textBold.Render(bidi.Field(themeName)),
			s.dim.Render("Visualizer  ")+s.textBold.Render(bidi.Field(visName)),
			"",
			m.renderSwatchRow(),
		)
		lines = append(lines, "", s.textBold.Render("No account needed"))
		lines = append(lines, wrapPlain(s.text, "Start with cliamp radio, podcasts, or local files. Add a service at any time. Press / and type its name, such as Tidal.", width)...)

	case "startup":
		startProv := m.cfg.Provider
		if startProv == "" {
			startProv = "cliamp radio"
		}
		initDir := m.cfg.InitialDirectory
		if initDir == "" {
			initDir = "~"
		}
		dlDir := m.cfg.Downloads.Directory
		if dlDir == "" {
			dlDir = "~/Music/cliamp"
		}
		podCtry := m.cfg.Podcast.Country
		if podCtry == "" {
			podCtry = "us"
		}
		lines = append(lines,
			spread(s.accentBold.Render("Startup & Folders"), s.badgeDim.Render("Preferences"), width),
			"",
		)
		lines = append(lines, wrapPlain(s.text, "Choose the source that opens at start, and your folders.", width)...)
		lines = append(lines,
			"",
			s.dim.Render("CURRENT"),
			"  "+s.dim.Render("Startup:    ")+s.textBold.Render(bidi.Field(ansi.Truncate(startProv, max(8, width-14), "…"))),
			"  "+s.dim.Render("Music dir:  ")+s.text.Render(bidi.Field(ansi.Truncate(initDir, max(8, width-14), "…"))),
			"  "+s.dim.Render("Downloads:  ")+s.text.Render(bidi.Field(ansi.Truncate(dlDir, max(8, width-14), "…"))),
			"  "+s.dim.Render("Podcasts:   ")+s.text.Render(podCtry),
			"",
			s.dim.Render("IN THE PLAYER"),
		)
		lines = append(lines, wrapPlain(s.text, "Press R for radio, O for podcasts or o for local files.", width)...)

	case "tools":
		lines = append(lines,
			spread(s.accentBold.Render("System & Tools"), m.toolsBadge(), width),
			"",
		)
		lines = append(lines, wrapPlain(s.text, "Optional tools support more audio formats and web URLs.", width)...)
		lines = append(lines,
			"",
			s.dim.Render("AUDIO DECODERS"),
			"  "+s.ok.Render("✓ ")+s.text.Render("Built-in: MP3, FLAC, Ogg, WAV"),
		)
		if m.tools.ffmpegFound {
			lines = append(lines, "  "+s.ok.Render("✓ ")+s.text.Render("ffmpeg: ")+s.dim.Render(bidi.Field(ansi.Truncate(m.tools.ffmpegPath, max(8, width-12), "…"))))
		} else {
			lines = append(lines, "  "+s.warn.Render("✗ ")+s.warn.Render("ffmpeg not found"))
			lines = append(lines, listItem(s.dim, "", m.tools.ffmpegHint, width)...)
		}
		lines = append(lines, "", s.dim.Render("STREAM EXTRACTOR"))
		if m.tools.ytdlpFound {
			lines = append(lines, "  "+s.ok.Render("✓ ")+s.text.Render("yt-dlp: ")+s.dim.Render(bidi.Field(ansi.Truncate(m.tools.ytdlpPath, max(8, width-12), "…"))))
		} else {
			lines = append(lines, "  "+s.warn.Render("✗ ")+s.warn.Render("yt-dlp not found"))
			lines = append(lines, listItem(s.dim, "", m.tools.ytdlpHint, width)...)
		}
		lines = append(lines, "")
		lines = append(lines, wrapPlain(s.dim, "Press Enter to inspect or set a custom ytdlp_path binary.", width)...)
	}

	action := s.accentBold.Render("Enter") + s.text.Render(" Open settings")
	if id == "appearance" {
		action = s.accentBold.Render("Enter") + s.text.Render(" Preview appearance")
	}
	lines = append(fitToHeight(wholeBlocks(lines, height-1), height-1), action)
	return strings.Join(clipLines(fitToHeight(lines, height), width, height), "\n")
}

func (m *setupModel) renderProviderDetail(spec providerSpec, width, height int) string {
	s := m.styles
	isConf := spec.isReady(m.cfg)
	isDefault := spec.isDefault(m.cfg.Provider)

	var badges []string
	if isConf {
		badges = append(badges, s.badgeOK.Render("● "+spec.status(m.cfg)))
	} else {
		badges = append(badges, s.badgeDim.Render("○ "+spec.status(m.cfg)))
	}
	if isDefault {
		badges = append(badges, s.badgeAccent.Render("★ Startup"))
	}
	if spec.shortcut != "" {
		badges = append(badges, s.keyPill.Render(" "+spec.shortcut+" "))
	}

	var lines []string
	lines = append(lines, spread(s.accentBold.Render(bidi.Field(spec.name)), strings.Join(badges, "  "), width))
	lines = append(lines, "")
	lines = append(lines, wrapPlain(s.text, spec.summaryLine, width)...)

	// The sign-in happens in the player.
	if spec.status(m.cfg) == "Not signed in" {
		lines = append(lines, "", s.dim.Render("NEXT STEP"))
		lines = append(lines, wrapPlain(s.text, spec.nextStep, width)...)
	}

	// Current saved config summary when configured.
	if (isConf || spec.plugin != nil) && spec.statusDetails != nil {
		raw := m.rawCache[spec.section]
		if details := spec.statusDetails(m.cfg, raw); len(details) > 0 {
			label := "CURRENT CONFIGURATION"
			if spec.plugin != nil {
				label = "PLUGIN DETAILS"
			}
			lines = append(lines, "", s.dim.Render(label))
			for _, d := range details {
				lines = append(lines, "  "+s.text.Render(ansi.Truncate(d, max(8, width-2), "…")))
			}
		}
	}

	// What the user needs before starting.
	if len(spec.needs) > 0 {
		lines = append(lines, "", s.dim.Render("WHAT YOU NEED"))
		for _, item := range spec.needs {
			lines = append(lines, listItem(s.text, "•", item, width)...)
		}
	}

	if spec.category == catSelfHosted {
		lines = append(lines, "", s.dim.Render("TOOLS"))
		if m.tools.ffmpegFound {
			lines = append(lines, "  "+s.ok.Render("✓ ")+s.text.Render("ffmpeg")+s.dim.Render(" installed"))
		} else {
			lines = append(lines, listItem(s.dim, "○", "ffmpeg optional: Needed for AAC, ALAC, Opus, and WMA files", width)...)
		}
	}

	if spec.docs != "" {
		lines = append(lines, "")
		lines = append(lines, wrapPlain(s.dim, "Guide: cliamp.stream → "+spec.docs, width)...)
	}

	// Pin action hint to bottom line of the detail card.
	var actions []string
	toggle := spec.toggleAction(m.cfg)
	verb := "configure"
	switch {
	case toggle == "enable":
		verb = "enable"
	case spec.plugin != nil && (len(spec.fields) == 0 || !spec.plugin.Enabled(m.cfg)):
		verb = "details"
	case isConf:
		verb = "edit"
	}
	actions = append(actions, s.accentBold.Render("Enter")+s.dim.Render(" "+verb))
	if spec.canStart(m.cfg) && !isDefault {
		actions = append(actions, s.accentBold.Render("d")+s.dim.Render(" set startup"))
	}
	if toggle == "disable" {
		actions = append(actions, s.accentBold.Render("x")+s.dim.Render(" disable"))
	}

	lines = append(fitToHeight(wholeBlocks(lines, height-2), height-1), ansi.Truncate(strings.Join(actions, "   "), width, "…"))
	return strings.Join(clipLines(fitToHeight(lines, height), width, height), "\n")
}

func (m *setupModel) renderCompactDetailStrip(width int) string {
	s := m.styles
	entry, ok := m.selectedMenuEntry()
	if !ok {
		return ""
	}
	var title, text string
	if entry.kind == menuGeneral {
		switch entry.id {
		case "appearance":
			title = s.accentBold.Render("Appearance") + s.dim.Render(" · Theme and visualizer with live preview")
			text = "Radio and local files need no account."
		case "startup":
			title = s.accentBold.Render("Startup & Folders") + s.dim.Render(" · Default source and folders")
			text = "Set which provider opens when cliamp starts."
		case "tools":
			title = s.accentBold.Render("System & Tools") + "  " + m.toolsBadge()
			text = "Inspect ffmpeg and yt-dlp readiness or set a custom ytdlp_path."
		}
	} else {
		spec := m.provs[entry.provIdx]
		status := s.dim.Render(strings.ToLower(spec.status(m.cfg)))
		if spec.isReady(m.cfg) {
			status = s.ok.Render(strings.ToLower(spec.status(m.cfg)))
		}
		title = s.accentBold.Render(bidi.Field(spec.name)) + s.dim.Render(" · ") + status
		text = spec.summaryLine
	}
	// The text has 2 rows under the title.
	w := max(10, width-4)
	rows := fitToHeight(wrapTextWidth(text, w), 3)
	if rows[2] != "" {
		rows[1] = ansi.Truncate(rows[1]+" "+rows[2], w, "…")
	}
	return "  " + ansi.Truncate(title, w, "…") + "\n  " + s.dim.Render(rows[0]) + "\n  " + s.dim.Render(rows[1])
}

func (m *setupModel) toolsBadge() string {
	s := m.styles
	if m.tools.readyCount() == 2 {
		return s.badgeOK.Render("✓ All tools ready")
	}
	return s.warn.Render(fmt.Sprintf("⚠ %d/2 tools ready", m.tools.readyCount()))
}

// ----- Appearance View (Live Theme & Visualizer Preview) -----------------

func (m *setupModel) viewAppearance(fw int) string {
	budget := m.bodyBudget()
	s := m.styles
	a := &m.appearance

	if fw >= 92 && !m.shortView() {
		const gap = 2
		leftOuterW := min(34, max(28, fw*32/100))
		midOuterW := min(28, max(22, fw*26/100))
		rightOuterW := fw - leftOuterW - midOuterW - gap*2
		innerH := max(8, budget-4)

		themeCardStyle := s.card
		visCardStyle := s.card
		if a.focus == 0 {
			themeCardStyle = s.cardFocused
		} else {
			visCardStyle = s.cardFocused
		}

		leftBody := m.renderAppearanceThemeList(leftOuterW-6, innerH)
		midBody := m.renderAppearanceVisList(midOuterW-6, innerH)
		rightBody := m.renderThemePreviewPane(rightOuterW-6, innerH)

		c1 := themeCardStyle.Width(leftOuterW).Render(leftBody)
		c2 := visCardStyle.Width(midOuterW).Render(midBody)
		c3 := s.card.Width(rightOuterW).Render(rightBody)
		return joinSideBySide(joinSideBySide(c1, c2, gap), c3, gap)
	}

	if fw >= setupSplitMinWidth && !m.shortView() {
		left := fw * 45 / 100
		rows := m.cardRows()
		var list string
		if a.focus == 1 {
			list = m.renderAppearanceVisList(left-6, rows)
		} else {
			list = m.renderAppearanceThemeList(left-6, rows)
		}
		preview := m.renderThemePreviewPane(fw-left-8, rows)
		return joinSideBySide(s.cardFocused.Width(left).Render(list), s.card.Width(fw-left-2).Render(preview), 2)
	}

	// Keep the active list and the preview together on narrow terminals.
	innerW := max(24, m.cardWidth()-6)
	innerH := m.cardRows()
	var lines []string

	errExtra := 0
	if a.err != nil {
		errExtra = 1
	}
	previewRows := min(6, max(3, innerH-7-errExtra))
	if a.selectedVis() == "None" {
		previewRows = 1
	}
	listH := innerH - 1 - previewRows - errExtra
	if a.focus == 0 {
		lines = append(lines, strings.Split(m.renderAppearanceThemeList(innerW, listH), "\n")...)
	} else {
		lines = append(lines, strings.Split(m.renderAppearanceVisList(innerW, listH), "\n")...)
	}
	lines = append(lines, "")
	if previewRows >= 3 {
		lines = append(lines, a.spectrum(innerW, previewRows)...)
	} else {
		lines = append(lines, s.dim.Render("Visualizer off"))
	}
	if a.err != nil {
		lines = append(lines, s.err.Render(ansi.Truncate("✗ "+a.err.Error(), innerW, "…")))
	}
	return m.card(strings.Join(fitToHeight(lines, innerH), "\n"))
}

func (m *setupModel) filterPrompt(query string, active bool, width int) string {
	return m.styles.accentBold.Render("/ ") + m.editor.renderInput(setupFilter.key, query, false, active, width-2, m.styles)
}

func (m *setupModel) renderAppearanceThemeList(width, height int) string {
	s := m.styles
	a := &m.appearance
	vis := a.visibleThemes()

	var lines []string
	title := s.accentBold.Render("Theme")
	if a.focus != 0 {
		title = s.dim.Render("Theme")
	}
	lines = append(lines, spread(title, s.dim.Render(fmt.Sprintf("%d/%d", min(a.themeCursor+1, len(vis)), len(vis))), width))
	if a.focus == 0 && (a.filtering || a.filter != "") {
		lines = append(lines, m.filterPrompt(a.filter, a.filtering, width))
	} else {
		lines = append(lines, "")
	}

	listH := max(1, height-len(lines))
	if len(vis) == 0 {
		lines = append(lines, s.dim.Render("No matching themes."))
		return strings.Join(fitToHeight(lines, height), "\n")
	}

	cur := clampIndex(a.themeCursor, len(vis))
	a.themeCursor = cur
	if cur < a.themeScroll {
		a.themeScroll = cur
	}
	if cur >= a.themeScroll+listH {
		a.themeScroll = cur - listH + 1
	}
	if maxS := max(0, len(vis)-listH); a.themeScroll > maxS {
		a.themeScroll = maxS
	}

	end := min(len(vis), a.themeScroll+listH)
	for i := a.themeScroll; i < end; i++ {
		t := a.themes[vis[i]]
		name := t.Name
		if t.IsDefault() {
			name = "Default (terminal)"
		}
		saved := (t.IsDefault() && theme.IsDefaultName(m.cfg.Theme)) || (!t.IsDefault() && strings.EqualFold(t.Name, m.cfg.Theme))
		marker := "  "
		if i == cur && a.focus == 0 {
			marker = s.accentBold.Render("▸ ")
		}
		suffix := ""
		if saved {
			suffix = s.ok.Render(" ●")
		}
		label := bidi.Field(ansi.Truncate(name, max(6, width-4), "…"))
		if i == cur && a.focus == 0 {
			lines = append(lines, marker+s.accentBold.Render(label)+suffix)
		} else if i == cur {
			lines = append(lines, marker+s.textBold.Render(label)+suffix)
		} else {
			lines = append(lines, marker+s.text.Render(label)+suffix)
		}
	}
	return strings.Join(clipLines(fitToHeight(lines, height), width, height), "\n")
}

func (m *setupModel) renderAppearanceVisList(width, height int) string {
	s := m.styles
	a := &m.appearance
	vis := a.visibleVis()

	var lines []string
	title := s.accentBold.Render("Visualizer")
	if a.focus != 1 {
		title = s.dim.Render("Visualizer")
	}
	lines = append(lines, spread(title, s.dim.Render(fmt.Sprintf("%d/%d", min(a.visCursor+1, len(vis)), len(vis))), width))
	if a.focus == 1 && (a.filtering || a.filter != "") {
		lines = append(lines, m.filterPrompt(a.filter, a.filtering, width))
	} else {
		lines = append(lines, "")
	}

	listH := max(1, height-len(lines))
	if len(vis) == 0 {
		lines = append(lines, s.dim.Render("No matching modes."))
		return strings.Join(fitToHeight(lines, height), "\n")
	}

	cur := clampIndex(a.visCursor, len(vis))
	a.visCursor = cur
	if cur < a.visScroll {
		a.visScroll = cur
	}
	if cur >= a.visScroll+listH {
		a.visScroll = cur - listH + 1
	}
	if maxS := max(0, len(vis)-listH); a.visScroll > maxS {
		a.visScroll = maxS
	}

	savedVis := m.cfg.Visualizer
	if savedVis == "" {
		savedVis = "Bars"
	}

	end := min(len(vis), a.visScroll+listH)
	for i := a.visScroll; i < end; i++ {
		name := a.visModes[vis[i]]
		marker := "  "
		if i == cur && a.focus == 1 {
			marker = s.accentBold.Render("▸ ")
		}
		suffix := ""
		if strings.EqualFold(name, savedVis) {
			suffix = s.ok.Render(" ●")
		}
		label := bidi.Field(ansi.Truncate(name, max(6, width-4), "…"))
		if i == cur && a.focus == 1 {
			lines = append(lines, marker+s.accentBold.Render(label)+suffix)
		} else if i == cur {
			lines = append(lines, marker+s.textBold.Render(label)+suffix)
		} else {
			lines = append(lines, marker+s.text.Render(label)+suffix)
		}
	}
	return strings.Join(clipLines(fitToHeight(lines, height), width, height), "\n")
}

func (m *setupModel) renderSwatchRow() string {
	p := m.styles.palette
	sw := func(c color.Color, label string) string {
		return lipgloss.NewStyle().Foreground(c).Render("██") + " " + m.styles.dim.Render(label)
	}
	return strings.Join([]string{
		sw(p.Accent, "accent"),
		sw(p.Playing, "ok"),
		sw(p.Warning, "warn"),
		sw(p.Error, "err"),
	}, " ")
}

// ----- Startup & Folders View --------------------------------------------

func (m *setupModel) viewStartup() string {
	s := m.styles
	st := &m.startup
	innerW := max(24, m.cardWidth()-6)
	innerH := m.cardRows()

	head := []string{s.textBold.Render("Choose a source and folders")}
	head = m.formHeader(head, st.err, innerW, innerH)

	blocks := make([][]string, len(startupFieldSpecs))

	// Field 0: Default startup provider selector.
	provOpt := st.options[st.provIdx]
	provLabel := startupFieldSpecs[0].label
	provVal := s.accentBold.Render("◀  ") + s.textBold.Render(ansi.Truncate(provOpt.label, max(8, innerW-12), "…")) + s.accentBold.Render("  ▶")
	if st.cursor != 0 {
		provVal = s.text.Render(ansi.Truncate(provOpt.label, max(8, innerW-4), "…"))
	}
	provBlock := provLabel + "\n" + provVal
	if st.cursor == 0 {
		provBlock += "\n" + strings.Join(wrapPlain(s.dim, startupFieldSpecs[0].help, max(12, innerW-4)), "\n")
		blocks[0] = strings.Split(s.activeField.Render(provBlock), "\n")
	} else {
		blocks[0] = strings.Split(s.inactiveField.Render(provBlock), "\n")
	}

	// Fields 1..3: Text inputs.
	vals := []string{"", st.initialDir, st.downloadsDir, st.podcastCtry}
	placeholders := []string{"", "~", "~/Music/cliamp", "us"}
	for i := 1; i < len(startupFieldSpecs); i++ {
		f := startupFieldSpecs[i]
		focused := st.cursor == i
		label := f.label
		val := vals[i]

		var extraBadge string
		if (i == 1 || i == 2) && strings.TrimSpace(val) != "" {
			if pathIsDir(val) {
				extraBadge = "  " + s.ok.Render("✓ exists")
			} else {
				extraBadge = "  " + s.dim.Render("○ not created yet")
			}
		}

		var renderedVal string
		if focused {
			renderedVal = m.editor.renderInput(f.key, val, false, true, innerW-4, s)
		} else if val == "" {
			renderedVal = s.dim.Render(placeholders[i])
		} else {
			renderedVal = s.text.Render(bidi.Field(ansi.Truncate(val, max(8, innerW-4), "…")))
		}

		block := ansi.Truncate(label+extraBadge, max(12, innerW-4), "…") + "\n" + renderedVal
		if focused && f.help != "" {
			block += "\n" + strings.Join(wrapPlain(s.dim, f.help, max(12, innerW-4)), "\n")
		}
		if focused {
			blocks[i] = strings.Split(s.activeField.Render(block), "\n")
		} else {
			blocks[i] = strings.Split(s.inactiveField.Render(block), "\n")
		}
	}

	return m.fieldWindow(head, blocks, st.cursor)
}

// ----- System & Tools View -----------------------------------------------

func (m *setupModel) viewTools() string {
	s := m.styles
	innerW := max(24, m.cardWidth()-6)
	innerH := m.cardRows()

	var lines []string
	lines = append(lines, spread(s.accentBold.Render("System & Tools"), m.toolsBadge(), innerW), "")
	lines = append(lines, s.dim.Render("RUNTIME READINESS"))
	lines = append(lines, "  "+s.ok.Render("✓ ")+s.textBold.Render("Native decoders")+s.dim.Render("  MP3, FLAC, Ogg Vorbis, WAV"))
	if m.tools.ffmpegFound {
		lines = append(lines, "  "+s.ok.Render("✓ ")+s.textBold.Render("ffmpeg")+"  "+s.dim.Render(bidi.Field(ansi.Truncate(m.tools.ffmpegPath, max(10, innerW-12), "…"))))
	} else {
		lines = append(lines, "  "+s.warn.Render("✗ ")+s.warn.Render("ffmpeg missing")+s.dim.Render("  AAC, ALAC, Opus, WMA"))
		lines = append(lines, "    "+s.dim.Render(m.tools.ffmpegHint))
	}
	if m.tools.ytdlpFound {
		lines = append(lines, "  "+s.ok.Render("✓ ")+s.textBold.Render("yt-dlp")+"  "+s.dim.Render(bidi.Field(ansi.Truncate(m.tools.ytdlpPath, max(10, innerW-12), "…"))))
	} else {
		lines = append(lines, "  "+s.warn.Render("✗ ")+s.warn.Render("yt-dlp missing")+s.dim.Render("  Web URLs and search"))
		lines = append(lines, "    "+s.dim.Render(m.tools.ytdlpHint))
	}

	if len(lines)+5 > innerH {
		// Keep the path field and the result of the last check on screen.
		lines = []string{spread(s.accentBold.Render("System & Tools"), m.toolsBadge(), innerW)}
		if !m.tools.ffmpegFound {
			lines = append(lines, s.warn.Render("ffmpeg missing: "+m.tools.ffmpegHint))
		}
		if !m.tools.ytdlpFound {
			lines = append(lines, s.warn.Render("yt-dlp missing: "+m.tools.ytdlpHint))
		}
	}
	lines = append(lines, "")
	if m.toolsView.err != nil {
		lines = append(lines, s.err.Render(ansi.Truncate("✗ "+m.toolsView.err.Error(), innerW, "…")), "")
	} else if m.toolsView.note != "" {
		lines = append(lines, s.ok.Render(ansi.Truncate("✓ "+m.toolsView.note, innerW, "…")), "")
	}

	val := m.editor.renderInput(ytdlpPathField.key, m.toolsView.ytdlpPath, false, true, innerW-4, s)
	block := ytdlpPathField.label + "\n" + val + "\n" + strings.Join(wrapPlain(s.dim, ytdlpPathField.help, max(12, innerW-4)), "\n")
	if m.toolsView.err != nil {
		lines = append(lines, strings.Split(s.errorField.Render(block), "\n")...)
	} else {
		lines = append(lines, strings.Split(s.activeField.Render(block), "\n")...)
	}

	return m.card(strings.Join(clipLines(lines, innerW, innerH), "\n"))
}

// ----- Provider Picker View ----------------------------------------------

func (m *setupModel) viewPicker() string {
	s := m.styles
	spec := m.provs[m.pidx]
	p := spec.picker
	innerW := max(24, m.cardWidth()-6)
	innerH := m.cardRows()

	var headerLines []string
	stepBadge := s.dim.Render("Step 1")
	if len(spec.fields) > 0 {
		stepBadge = s.dim.Render("Step 1 of 2")
	}
	headerLines = append(headerLines, spread(s.accentBold.Render(bidi.Field(spec.name)), stepBadge, innerW), "")
	for _, line := range spec.intro {
		headerLines = append(headerLines, wrapPlain(s.dim, line, innerW)...)
	}
	headerLines = append(headerLines, "", s.textBold.Render(p.label), "")

	if len(headerLines)+len(m.pickerOpts) > innerH {
		headerLines = []string{s.textBold.Render(p.label), ""}
	}
	optBudget := innerH - len(headerLines)
	if optBudget < len(m.pickerOpts) {
		optBudget-- // position indicator
	}
	if m.pickerCursor < m.pickerScroll {
		m.pickerScroll = m.pickerCursor
	}
	if m.pickerCursor >= m.pickerScroll+optBudget {
		m.pickerScroll = m.pickerCursor - optBudget + 1
	}
	opts := m.pickerOpts
	if maxS := max(0, len(opts)-optBudget); m.pickerScroll > maxS {
		m.pickerScroll = maxS
	}

	var optLines []string
	end := min(len(opts), m.pickerScroll+optBudget)
	for i := m.pickerScroll; i < end; i++ {
		opt := opts[i]
		marker := "  "
		text := s.text.Render(opt.label)
		if i == m.pickerCursor {
			marker = s.accentBold.Render("▸ ")
			text = s.accentBold.Render(opt.label)
		} else {
			marker = s.dim.Render(marker)
		}
		if ansi.StringWidth(marker+text) > innerW && i == m.pickerCursor {
			wrapped := wrapTextWidth(opt.label, innerW-2)
			if len(wrapped)-1 <= optBudget-(end-m.pickerScroll) {
				optLines = append(optLines, marker+s.accentBold.Render(wrapped[0]))
				for _, rest := range wrapped[1:] {
					optLines = append(optLines, "  "+s.accentBold.Render(rest))
				}
				continue
			}
		}
		optLines = append(optLines, ansi.Truncate(marker+text, innerW, "…"))
	}
	if m.pickerScroll > 0 || end < len(opts) {
		optLines = append(optLines, s.dim.Render(fmt.Sprintf("  showing %d-%d of %d", m.pickerScroll+1, end, len(opts))))
	}

	all := append(headerLines, optLines...)
	return m.card(strings.Join(clipLines(all, innerW, innerH), "\n"))
}

// ----- Provider Form View ------------------------------------------------

// Leave space for the active label, value, help and position. The breadcrumb
// already names the form, so drop the introduction before a validation error.
func (m *setupModel) formHeader(head []string, err error, width, rows int) []string {
	var message []string
	if err != nil {
		prefix := "✗ "
		for _, line := range wrapTextWidth(err.Error(), width-2) {
			message = append(message, m.styles.err.Render(prefix+line))
			prefix = "  "
		}
		message = append(message, "")
	}
	if len(head)+1+len(message) > rows-5 {
		return message[:min(len(message), rows-5)]
	}
	return append(append(head, ""), message...)
}

func (m *setupModel) viewForm() string {
	s := m.styles
	spec := m.provs[m.pidx]
	innerW := max(24, m.cardWidth()-6)
	innerH := m.cardRows()

	var head []string
	if spec.picker != nil && m.pickerCursor < len(m.pickerOpts) {
		head = append(head, s.textBold.Render(ansi.Truncate(m.pickerOpts[m.pickerCursor].label, innerW, "…")))
	} else {
		for _, line := range spec.intro {
			head = append(head, wrapPlain(s.dim, line, innerW)...)
		}
	}
	head = m.formHeader(head, m.formErr, innerW, innerH)

	// Render each visible field as a discrete block so we can scroll cleanly by field.
	blocks := make([][]string, len(m.visible))
	for i, idx := range m.visible {
		f := spec.fields[idx]
		blocks[i] = m.renderFormField(f, i == m.fcursor, innerW)
	}

	return m.fieldWindow(head, blocks, m.fcursor)
}

// Keep whole fields around the active input. Drop blank rows before fields.
func (m *setupModel) fieldWindow(head []string, blocks [][]string, cursor int) string {
	rows := m.cardRows() - len(head)
	if len(blocks) == 0 {
		return m.card(strings.Join(head, "\n"))
	}
	total := 0
	for _, block := range blocks {
		total += len(block)
	}
	gap := total+len(blocks)-1 <= rows
	start, end := 0, len(blocks)
	if total > rows {
		rows-- // reserve the position below the fields
		start, end = cursor, cursor+1
		left := rows - len(blocks[cursor])
		for end < len(blocks) && len(blocks[end]) <= left {
			left -= len(blocks[end])
			end++
		}
		for start > 0 && len(blocks[start-1]) <= left {
			start--
			left -= len(blocks[start])
		}
	}
	for i, block := range blocks[start:end] {
		if gap && i > 0 {
			head = append(head, "")
		}
		head = append(head, block[:min(rows, len(block))]...)
	}
	if start > 0 || end < len(blocks) {
		head = append(head, m.styles.dim.Render(fmt.Sprintf("Field %d of %d", cursor+1, len(blocks))))
	}
	return m.card(strings.Join(clipLines(head, m.cardWidth()-6, m.cardRows()), "\n"))
}

func (m *setupModel) renderFormField(f fieldSpec, focused bool, innerW int) []string {
	s := m.styles
	val := m.values[f.key]
	label := f.label
	if f.required {
		label += s.accentBold.Render(" *")
	}
	if f.savedSecret && val == "" {
		label += "  " + s.dim.Render("Saved · type to replace")
	}
	if f.secret && val != "" {
		switch {
		case focused && m.revealSecrets:
			label += "  " + s.warn.Render("Visible")
		case isUntouchedSecret(f, val, m.prefilled):
			label += "  " + s.dim.Render("Saved · type to replace")
		default:
			label += "  " + s.dim.Render("Ctrl+T to reveal")
		}
	}

	masked := f.secret && !(focused && m.revealSecrets)
	var valueLine string
	if len(f.choices) > 0 {
		choice := firstSet(val, f.defaultV)
		if choice == "" {
			choice = "Select"
		}
		if focused {
			valueLine = s.accentBold.Render("← " + choice + " →")
		} else {
			valueLine = s.text.Render(choice)
		}
	} else if focused {
		valueLine = m.editor.renderInput(f.key, val, masked, true, innerW-4, s)
		if f.savedSecret && val == "" {
			valueLine += s.dim.Render(" Leave blank to keep")
		}
		if val == "" && f.defaultV != "" {
			valueLine += s.dim.Render(" Default: " + f.defaultV)
		}
	} else if val == "" {
		placeholder := "(empty)"
		if f.savedSecret {
			placeholder = "••••••••"
		}
		if f.defaultV != "" {
			placeholder = fmt.Sprintf("(default: %s)", f.defaultV)
		}
		valueLine = s.dim.Render(placeholder)
	} else {
		display := val
		if masked {
			display = strings.Repeat("•", utf8.RuneCountInString(val))
		}
		valueLine = s.text.Render(bidi.Field(ansi.Truncate(display, max(8, innerW-4), "…")))
	}

	var blockLines []string
	blockLines = append(blockLines, label, valueLine)
	if focused && f.help != "" {
		for _, hline := range strings.Split(f.help, "\n") {
			blockLines = append(blockLines, wrapPlain(s.dim, hline, max(12, innerW-4))...)
		}
	}

	block := strings.Join(blockLines, "\n")
	var styled string
	switch {
	case focused && m.formErr != nil && m.formErrKey == f.key:
		styled = s.errorField.Render(block)
	case focused:
		styled = s.activeField.Render(block)
	default:
		styled = s.inactiveField.Render(block)
	}
	return strings.Split(styled, "\n")
}

// ----- Confirm / Disable / Validating / Result Views ---------------------

func (m *setupModel) viewConfirm() string {
	s := m.styles
	title, place := m.confirmText()
	var b strings.Builder
	b.WriteString(s.accentBold.Render(title))
	b.WriteString("\n\n")
	b.WriteString(s.text.Render("Save the changes to " + place + "?"))
	b.WriteString("\n\n")
	b.WriteString(s.keyPill.Render(" y ") + s.dim.Render(" save   ") +
		s.keyPill.Render(" n ") + s.dim.Render(" discard   ") +
		s.keyPill.Render(" Esc ") + s.dim.Render(" keep editing"))
	return m.card(b.String())
}

func (m *setupModel) viewDisableConfirm() string {
	s := m.styles
	spec := m.provs[m.pidx]
	if spec.plugin != nil {
		action := spec.toggleAction(m.cfg)
		verb := "Disable"
		if action == "enable" {
			verb = "Enable"
		}
		return m.card(s.accentBold.Render(verb+" "+spec.name+"?") + "\n\n" + s.text.Render("Your saved settings and credentials stay available.") + "\n\n" + s.keyPill.Render(" y ") + s.dim.Render(" "+action+"   ") + s.keyPill.Render(" n ") + s.dim.Render(" cancel"))
	}
	var b strings.Builder
	b.WriteString(s.accentBold.Render("Disable " + spec.name))
	b.WriteString("\n\n")
	b.WriteString(s.text.Render("Write enabled = false in [" + spec.section + "]?"))
	b.WriteString("\n")
	b.WriteString(s.dim.Render("Your saved credentials and other keys stay in config.toml so you can re-enable later."))
	b.WriteString("\n\n")
	b.WriteString(s.keyPill.Render(" y ") + s.dim.Render(" disable   ") +
		s.keyPill.Render(" n ") + s.dim.Render(" cancel"))
	return m.card(b.String())
}

func (m *setupModel) viewValidating() string {
	if m.plexRunning() {
		return m.viewPlexRunning()
	}
	if m.soloistRunning() {
		return m.viewSoloistRunning()
	}
	s := m.styles
	frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	frame := frames[m.spinFrame%len(frames)]
	body := s.accentBold.Render(frame) + " " +
		s.text.Render("Verifying connection to "+m.provs[m.pidx].name+"…") + "\n\n" +
		s.dim.Render("Press Esc to cancel and return to the form.")
	return m.card(body)
}

func (m *setupModel) viewResult() string {
	s := m.styles
	spec := m.provs[m.pidx]
	innerW := max(24, m.cardWidth()-6)
	innerH := m.cardRows()

	lines := []string{s.accentBold.Render(bidi.Field(spec.name)), ""}

	if m.saveFailed != nil {
		lines = append(lines, s.err.Render("✗ Failed to write config"), "")
		// The note says what the user must do, so it comes before the
		// error text: a short terminal cuts the end of the card.
		if m.resultNote != "" {
			lines = append(lines, wrapPlain(s.text, m.resultNote, innerW)...)
			lines = append(lines, "")
		}
		lines = append(lines, wrapPlain(s.text, m.saveFailed.Error(), innerW)...)
		lines = append(lines, "")
		lines = append(lines, wrapPlain(s.dim, "Press Enter or Esc to return to the menu, or q to quit.", innerW)...)
		return m.card(strings.Join(clipLines(lines, innerW, innerH), "\n"))
	}

	if m.awaitingSave {
		lines = append(lines, s.err.Render("✗ Validation failed"), "")
		lines = append(lines, wrapPlain(s.text, m.resultErr.Error(), innerW)...)
		lines = append(lines, "")
		lines = append(lines, wrapPlain(s.dim, "Edit the form, retry the check, or save anyway when the server is offline.", innerW)...)
		return m.card(strings.Join(clipLines(lines, innerW, innerH), "\n"))
	}

	if m.resultErr != nil {
		lines = append(lines, wrapPlain(s.text, s.err.Render("✗ ")+m.resultErr.Error(), innerW)...)
		lines = append(lines, "")
		if m.resultNote != "" {
			lines = append(lines, wrapPlain(s.text, m.resultNote, innerW)...)
			lines = append(lines, "")
		}
		lines = append(lines, wrapPlain(s.dim, "Press Enter or Esc to return to the menu, or q to quit.", innerW)...)
		return m.card(strings.Join(clipLines(lines, innerW, innerH), "\n"))
	}

	if m.resultWarning {
		title := "Saved without verification"
		if m.warnText != "" {
			title = m.warnText
		}
		lines = append(lines, wrapPlain(s.warn, "⚠ "+title, innerW)...)
	} else {
		lines = append(lines, s.ok.Render(ansi.Truncate("✓ "+m.resultText, innerW, "…")))
	}
	if spec.resultHint != nil && m.resultErr == nil && m.saveFailed == nil {
		if hint := spec.resultHint(m.cfg); hint != "" {
			lines = append(lines, "")
			lines = append(lines, wrapPlain(s.text, hint, innerW)...)
		}
	}
	// The note comes before the config path: a short terminal cuts the
	// end of the card.
	if m.resultNote != "" {
		lines = append(lines, "")
		lines = append(lines, wrapPlain(s.text, m.resultNote, innerW)...)
		lines = append(lines, "")
	}
	lines = append(lines, s.dim.Render(ansi.Truncate(shortenHome(m.cfgPath), innerW, "…")))

	if m.resultDefaultSet {
		lines = append(lines, "", s.accentBold.Render("★ Set as default startup provider."))
	}

	if spec.nextStep != "" && !m.resultDisabled && !m.resultWarning && m.resultNote == "" {
		lines = append(lines, "", s.dim.Render("NEXT STEP"))
		if m.canOpenProvider() {
			lines = append(lines, s.accentBold.Render("p")+s.text.Render(" Open "+spec.name+" in the player"))
		}
		lines = append(lines, wrapPlain(s.text, spec.nextStep, innerW)...)
	}

	lines = append(lines, "")
	if !m.resultDisabled && !m.resultDefaultSet && spec.isProvider() && !spec.isDefault(m.cfg.Provider) {
		lines = append(lines, wrapPlain(s.dim, "Press d to make this your startup provider, Enter to continue, or q to quit.", innerW)...)
	} else {
		lines = append(lines, wrapPlain(s.dim, "Press Enter or Esc to configure another item, or q to quit.", innerW)...)
	}
	return m.card(strings.Join(clipLines(lines, innerW, innerH), "\n"))
}

// ----- Footer ------------------------------------------------------------

func (m *setupModel) setupHints(width int) []string {
	s := m.styles
	pill := func(key, label string) string {
		if width < 68 && key != "/" {
			key = strings.ReplaceAll(key, "/", "")
		}
		if label != "" {
			r, size := utf8.DecodeRuneInString(label)
			label = strings.ToUpper(string(r)) + label[size:]
		}
		return s.textBold.Render(key) + s.dim.Render(" "+label)
	}

	var items []string
	switch m.stage {
	case stageMenu:
		if m.menuFiltering {
			items = []string{pill("Enter", "open"), pill("↑/↓", "move"), pill("Esc", "cancel")}
			if len(m.menuFiltered) == 0 {
				items = []string{pill("Ctrl+U", "clear"), pill("Esc", "cancel")}
			}
		} else {
			items = []string{pill("Enter", "open"), pill("/", "filter")}
			if m.canLaunch {
				items = append(items, pill("p", "player"))
			}
			items = append(items, pill("↑/↓", "move"))
			if entry, ok := m.selectedMenuEntry(); ok && entry.kind == menuProvider {
				spec := m.provs[entry.provIdx]
				if spec.canStart(m.cfg) && !spec.isDefault(m.cfg.Provider) {
					items = append(items, pill("d", "startup"))
				}
				if action := spec.toggleAction(m.cfg); action != "" {
					items = append(items, pill("x", action))
				}
			}
			items = append(items, pill("q", "quit"))
		}
	case stageAppearance:
		if m.appearance.filtering {
			items = []string{pill("Enter", "apply"), pill("↑/↓", "preview"), pill("Ctrl+S", "save"), pill("Esc", "cancel")}
		} else {
			switchTo := "visualizer"
			if m.appearance.focus == 1 {
				switchTo = "theme"
			}
			items = []string{pill("Enter", "save"), pill("Tab", switchTo), pill("/", "filter"), pill("↑/↓", "preview"), pill("Esc", "cancel")}
			if width < 48 {
				items = []string{pill("Enter", "save"), pill("Tab", "swap"), pill("/", "find"), pill("Esc", "back")}
			}
		}
	case stageStartup:
		if m.startup.cursor == 0 {
			items = []string{pill("Ctrl+S", "save"), pill("←/→", "source"), pill("↑/↓", "field"), pill("Esc", "back")}
		} else {
			items = []string{pill("↑/↓", "field"), pill("Ctrl+S", "save"), pill("Esc", "back")}
		}
	case stageTools:
		items = []string{pill("Enter", "save"), pill("Ctrl+R", "re-check"), pill("Esc", "back")}
	case stagePicker:
		items = []string{pill("↑/↓", "choose"), pill("Enter", "continue"), pill("Esc", "back")}
	case stageForm:
		enter := "next"
		if m.fcursor == len(m.visible)-1 {
			enter = "save"
		}
		items = []string{pill("Ctrl+S", "save"), pill("↑/↓", "field"), pill("Enter", enter)}
		if len(m.visible) > 0 && len(m.provs[m.pidx].fields[m.visible[m.fcursor]].choices) > 0 {
			items = append([]string{pill("←/→", "choose")}, items...)
		}
		if len(m.visible) > 0 && m.provs[m.pidx].fields[m.visible[m.fcursor]].secret {
			action := "reveal"
			if m.revealSecrets {
				action = "hide"
			}
			items = append(items, pill("Ctrl+T", action))
		}
		items = append(items, pill("Esc", "back"))
	case stageConfirm:
		items = []string{pill("y", "save"), pill("n", "discard"), pill("Esc", "keep editing")}
	case stageDisableConfirm:
		items = []string{pill("y", m.provs[m.pidx].toggleAction(m.cfg)), pill("n", "cancel")}
	case stageValidating:
		items = []string{pill("Esc", "cancel"), pill("Ctrl+C", "quit")}
		if m.plex.busy {
			items = []string{pill("Ctrl+C", "quit when done")}
		} else if m.plex.authURL != "" {
			items = []string{pill("c", "copy address"), pill("Esc", "cancel"), pill("Ctrl+C", "quit")}
		}
	case stagePlexServer:
		items = []string{pill("↑/↓", "choose"), pill("Enter", "select"), pill("Esc", "cancel")}
	case stageSoloistPrompt:
		items = []string{pill("Enter", "yes"), pill("Esc", "skip"), pill("Ctrl+C", "quit")}
	case stageResult:
		if m.awaitingSave {
			items = []string{pill("e", "edit"), pill("r", "retry"), pill("y", "save anyway"), pill("n", "discard"), pill("q", "quit")}
		} else {
			if m.canOpenProvider() {
				items = append(items, pill("p", "open "+m.provs[m.pidx].name))
			}
			if !m.resultDisabled && !m.resultDefaultSet && m.pidx >= 0 && m.provs[m.pidx].isProvider() && !m.provs[m.pidx].isDefault(m.cfg.Provider) && m.resultErr == nil && m.saveFailed == nil {
				items = append(items, pill("d", "set startup"))
			}
			items = append(items, pill("Enter", "menu"), pill("q", "quit"))
		}
	}

	return items
}

func (m *setupModel) viewFooter(items []string, width int) string {
	// Keep the exit action and drop whole hints instead of cutting off a key.
	if len(items) == 0 {
		return ""
	}
	last := items[len(items)-1]
	line := ""
	for _, item := range items[:len(items)-1] {
		if ansi.StringWidth(line)+ansi.StringWidth(item)+2+ansi.StringWidth(last) <= width {
			line += item + "  "
		}
	}
	line += last
	help := "  " + m.styles.textBold.Render("Ctrl+K") + m.styles.dim.Render(" Help")
	if m.stage == stageMenu && ansi.StringWidth(line)+ansi.StringWidth(help) <= width {
		line += help
	}
	return line
}

// ----- Layout Helpers ----------------------------------------------------

func joinSideBySide(left, right string, gap int) string {
	lLines := strings.Split(left, "\n")
	rLines := strings.Split(right, "\n")
	maxH := max(len(lLines), len(rLines))
	leftW := 0
	for _, l := range lLines {
		leftW = max(leftW, ansi.StringWidth(l))
	}
	spacer := strings.Repeat(" ", gap)
	out := make([]string, maxH)
	for i := range maxH {
		var l, r string
		if i < len(lLines) {
			l = lLines[i]
		}
		if i < len(rLines) {
			r = rLines[i]
		}
		pad := max(0, leftW-ansi.StringWidth(l))
		out[i] = l + strings.Repeat(" ", pad) + spacer + r
	}
	return strings.Join(out, "\n")
}

func clipLines(lines []string, maxW, maxH int) []string {
	if maxH > 0 && len(lines) > maxH {
		lines = lines[:maxH]
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		if maxW > 0 && ansi.StringWidth(l) > maxW {
			out[i] = ansi.Truncate(l, maxW, "…")
		} else {
			out[i] = l
		}
	}
	return out
}

func fitToHeight(lines []string, height int) []string {
	if height <= 0 {
		return nil
	}
	if len(lines) > height {
		return lines[:height]
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	return lines
}

// wholeBlocks shortens lines to height without half a block. A blank row ends a
// block. A row with an indent of 2 starts an item of a list. The list stays as
// long as 1 item fits under its heading. The text below the title is the
// exception. It can be a long error, so its first rows always stay.
func wholeBlocks(lines []string, height int) []string {
	if len(lines) <= height {
		return lines
	}
	indent := func(row, n int) bool {
		return strings.HasPrefix(ansi.Strip(lines[row]), strings.Repeat(" ", n))
	}
	for end := height; end > 2; end-- {
		if lines[end] == "" || indent(end, 2) && !indent(end, 4) && indent(end-1, 2) {
			return lines[:end]
		}
	}
	return lines[:max(0, height)]
}

// listItem wraps text into the rows of a list item with a mark.
func listItem(style lipgloss.Style, mark, text string, width int) []string {
	rows := wrapTextWidth(text, max(12, width-4))
	for i, row := range rows {
		rows[i] = style.Render(fmt.Sprintf("  %-1s %s", mark, row))
		mark = ""
	}
	return rows
}

func wrapPlain(style lipgloss.Style, text string, width int) []string {
	if text == "" {
		return []string{""}
	}
	raw := wrapTextWidth(text, width)
	out := make([]string, len(raw))
	for i, l := range raw {
		out[i] = style.Render(l)
	}
	return out
}

func wrapTextWidth(s string, maxW int) []string {
	if maxW <= 0 {
		return nil
	}
	return strings.Split(ansi.Wrap(s, maxW, ""), "\n")
}

func shortenHome(path string) string {
	if path == "" {
		return ""
	}
	home := expandUserPath("~")
	if home != "" && home != "~" && strings.HasPrefix(path, home+string('/')) {
		return "~" + path[len(home):]
	}
	return path
}

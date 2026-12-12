package cmd

import (
	"fmt"
	"image/color"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/theme"
	"github.com/bjarneo/cliamp/ui"
)

const (
	setupMaxFrameWidth = 112
	setupMaxCardWidth  = 84
	setupSplitMinWidth = 92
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
	case stageChats:
		body = m.viewChats()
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
		lines := []string{m.styles.accentBold.Render("Keyboard shortcuts"), ""}
		lines = append(lines, hints...)
		if m.editingText() {
			lines = append(lines, m.styles.dim.Render("Home / End   Start or end"), m.styles.dim.Render("Ctrl+W       Delete word"), m.styles.dim.Render("Ctrl+U       Clear to start"))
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
	view := tea.NewView(content)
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

	configured := m.configuredProviderCount()
	confPill := s.dim.Render("○ 0 configured")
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
	rule := s.dim.Render(strings.Repeat("─", width))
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
			return m.provs[m.pidx].name + " › Step 1"
		}
	case stageForm:
		if m.pidx >= 0 && m.pidx < len(m.provs) {
			spec := m.provs[m.pidx]
			if spec.picker != nil {
				return spec.name + " › Step 2 of 2"
			}
			return spec.name + " › Configure"
		}
	case stageChats:
		return "Telegram › Pick Chats"
	case stageConfirm:
		if m.pidx >= 0 && m.pidx < len(m.provs) {
			return m.provs[m.pidx].name + " › Save Changes"
		}
	case stageDisableConfirm:
		if m.pidx >= 0 && m.pidx < len(m.provs) {
			return m.provs[m.pidx].name + " › Disable"
		}
	case stageValidating:
		if m.pidx >= 0 && m.pidx < len(m.provs) {
			return m.provs[m.pidx].name + " › Verify"
		}
	case stagePlexServer:
		if m.pidx >= 0 && m.pidx < len(m.provs) {
			return m.provs[m.pidx].name + " › Server"
		}
	case stageSoloistPrompt:
		if m.pidx >= 0 && m.pidx < len(m.provs) {
			return m.provs[m.pidx].name + " › Soloist"
		}
	case stageResult:
		if m.pidx >= 0 && m.pidx < len(m.provs) {
			return m.provs[m.pidx].name + " › Result"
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
	if m.shortView() {
		return m.renderMenuList(fw, budget)
	}
	if fw >= setupSplitMinWidth {
		return m.viewMenuSplit(fw, budget)
	}
	return m.viewMenuCompact(fw, budget)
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
	if m.menuFiltering || m.menuFilter != "" {
		count := s.dim.Render(fmt.Sprintf("%d/%d", len(entries), len(m.menuEntries)))
		prompt := m.filterPrompt(m.menuFilter, m.menuFiltering, width-ansi.StringWidth(count)-1)
		lines = append(lines, spread(prompt, count, width))
	} else if m.menuNotice != "" {
		lines = append(lines, s.ok.Render(ansi.Truncate("✓ "+m.menuNotice, width, "…")))
	}

	// Reserve 1 line at bottom for scroll/config indicator.
	listBudget := max(3, height-len(lines)-1)

	if len(entries) == 0 {
		lines = append(lines, "")
		lines = append(lines, s.dim.Render("No matches."))
		lines = append(lines, s.dim.Render("Press Esc to clear the filter."))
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
		right := tagStyle.Render(tag)
		left := marker + nameRendered
		availLeft := max(8, width-ansi.StringWidth(right)-1)
		left = ansi.Truncate(left, availLeft, "…")
		return spread(left, right, width)
	}

	spec := m.provs[entry.provIdx]
	isConf := spec.configured != nil && spec.configured(m.cfg)
	isDefault := strings.EqualFold(m.cfg.Provider, spec.key)

	dot := s.dim.Render("○ ")
	if isConf {
		dot = s.ok.Render("● ")
	}

	var nameRendered string
	if selected {
		nameRendered = s.accentBold.Render(spec.name)
	} else if isConf {
		nameRendered = s.text.Render(spec.name)
	} else {
		nameRendered = s.dim.Render(spec.name)
	}

	var rightParts []string
	if isDefault {
		rightParts = append(rightParts, s.accentBold.Render("★"))
	}
	if spec.shortcut != "" {
		rightParts = append(rightParts, s.dim.Render(spec.shortcut))
	}
	right := strings.Join(rightParts, " ")
	left := marker + dot + nameRendered
	if right == "" {
		return ansi.Truncate(left, width, "…")
	}
	availLeft := max(8, width-ansi.StringWidth(right)-1)
	left = ansi.Truncate(left, availLeft, "…")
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
		lines := []string{
			s.accentBold.Render("Welcome to cliamp"),
			"",
			s.text.Render("Select an item on the left to configure it."),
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
		visName := m.cfg.Visualizer
		if visName == "" {
			visName = "Bars"
		}
		lines = append(lines,
			spread(s.accentBold.Render("Appearance & Theme"), s.badgeDim.Render("Live preview"), width),
			"",
		)
		lines = append(lines, wrapPlain(s.text, "Choose the color theme and default visualizer for cliamp.", width)...)
		lines = append(lines,
			"",
			s.dim.Render("CURRENT"),
			"  "+s.dim.Render("Theme:      ")+s.textBold.Render(themeName),
			"  "+s.dim.Render("Visualizer: ")+s.textBold.Render(visName),
			"",
			s.dim.Render("ACTIVE PALETTE"),
			"  "+m.renderSwatchRow(),
			"",
			s.dim.Render("READY OUT OF THE BOX"),
		)
		lines = append(lines, wrapPlain(s.dim, "cliamp radio, Internet Radio, Podcasts, and Local files work immediately with no account setup.", width)...)

	case "startup":
		startProv := m.cfg.Provider
		if startProv == "" {
			startProv = "cliamp (cliamp radio)"
		}
		initDir := m.cfg.InitialDirectory
		if initDir == "" {
			initDir = "(current directory)"
		}
		dlDir := m.cfg.Downloads.Directory
		if dlDir == "" {
			dlDir = "~/Music/cliamp (default)"
		}
		podCtry := m.cfg.Podcast.Country
		if podCtry == "" {
			podCtry = "us (default)"
		}
		lines = append(lines,
			spread(s.accentBold.Render("Startup & Folders"), s.badgeDim.Render("Preferences"), width),
			"",
		)
		lines = append(lines, wrapPlain(s.text, "Set which source opens on launch and where local browsing and downloads live.", width)...)
		lines = append(lines,
			"",
			s.dim.Render("CURRENT"),
			"  "+s.dim.Render("Startup:    ")+s.textBold.Render(ansi.Truncate(startProv, max(8, width-14), "…")),
			"  "+s.dim.Render("Music dir:  ")+s.text.Render(ansi.Truncate(initDir, max(8, width-14), "…")),
			"  "+s.dim.Render("Downloads:  ")+s.text.Render(ansi.Truncate(dlDir, max(8, width-14), "…")),
			"  "+s.dim.Render("Podcasts:   ")+s.text.Render(podCtry),
			"",
			s.dim.Render("READY OUT OF THE BOX"),
		)
		lines = append(lines, wrapPlain(s.dim, "Local files (`cliamp ~/Music`), cliamp radio, Internet Radio (`R`), and Podcasts (`O`) require no setup.", width)...)

	case "tools":
		lines = append(lines,
			spread(s.accentBold.Render("System & Tools"), m.toolsBadge(), width),
			"",
		)
		lines = append(lines, wrapPlain(s.text, "Optional runtime tools unlock extra codecs and web providers.", width)...)
		lines = append(lines,
			"",
			s.dim.Render("AUDIO DECODERS"),
			"  "+s.ok.Render("✓ ")+s.text.Render("Built-in: MP3, FLAC, Ogg Vorbis, WAV"),
		)
		if m.tools.ffmpegFound {
			lines = append(lines, "  "+s.ok.Render("✓ ")+s.text.Render("ffmpeg: ")+s.dim.Render(ansi.Truncate(m.tools.ffmpegPath, max(8, width-12), "…")))
		} else {
			lines = append(lines,
				"  "+s.warn.Render("✗ ")+s.warn.Render("ffmpeg not found"),
				"    "+s.dim.Render("Install: "+m.tools.ffmpegHint),
			)
		}
		lines = append(lines, "", s.dim.Render("STREAM EXTRACTOR"))
		if m.tools.ytdlpFound {
			lines = append(lines, "  "+s.ok.Render("✓ ")+s.text.Render("yt-dlp: ")+s.dim.Render(ansi.Truncate(m.tools.ytdlpPath, max(8, width-12), "…")))
		} else {
			lines = append(lines,
				"  "+s.warn.Render("✗ ")+s.warn.Render("yt-dlp not found"),
				"    "+s.dim.Render("Install: "+m.tools.hint("yt-dlp")),
			)
		}
		lines = append(lines, "")
		lines = append(lines, wrapPlain(s.dim, "Press Enter to inspect or set a custom ytdlp_path binary.", width)...)
	}

	for len(lines) < height-1 {
		lines = append(lines, "")
	}
	action := s.accentBold.Render("Enter") + s.dim.Render(" open settings")
	lines = append(lines[:min(len(lines), height-1)], action)
	return strings.Join(clipLines(fitToHeight(lines, height), width, height), "\n")
}

func (m *setupModel) renderProviderDetail(spec providerSpec, width, height int) string {
	s := m.styles
	isConf := spec.configured != nil && spec.configured(m.cfg)
	isDefault := strings.EqualFold(m.cfg.Provider, spec.key)

	var badges []string
	if isConf {
		badges = append(badges, s.badgeOK.Render("● Configured"))
	} else {
		badges = append(badges, s.badgeDim.Render("○ Not set"))
	}
	if isDefault {
		badges = append(badges, s.badgeAccent.Render("★ Startup"))
	}
	if spec.shortcut != "" {
		badges = append(badges, s.keyPill.Render(" "+spec.shortcut+" "))
	}

	var lines []string
	lines = append(lines, spread(s.accentBold.Render(spec.name), strings.Join(badges, "  "), width))
	lines = append(lines, "")
	lines = append(lines, wrapPlain(s.text, spec.summaryLine, width)...)

	// Current saved config summary when configured.
	if isConf && spec.statusDetails != nil {
		raw := m.rawCache[spec.section]
		if details := spec.statusDetails(m.cfg, raw); len(details) > 0 {
			lines = append(lines, "", s.dim.Render("CURRENT CONFIGURATION"))
			for _, d := range details {
				lines = append(lines, "  "+s.text.Render(ansi.Truncate(d, max(8, width-2), "…")))
			}
		}
	}

	// What the user needs before starting.
	if len(spec.needs) > 0 {
		lines = append(lines, "", s.dim.Render("WHAT YOU NEED"))
		for _, item := range spec.needs {
			wrapped := wrapTextWidth(item, max(12, width-4))
			for j, wline := range wrapped {
				prefix := "  • "
				if j > 0 {
					prefix = "    "
				}
				lines = append(lines, s.text.Render(prefix+wline))
			}
		}
	}

	// Runtime tool readiness for this provider.
	if len(spec.tools) > 0 {
		lines = append(lines, "", s.dim.Render("TOOLS"))
		for _, req := range spec.tools {
			if m.tools.has(req.name) {
				lines = append(lines, "  "+s.ok.Render("✓ ")+s.text.Render(req.name)+s.dim.Render(" installed"))
			} else if req.required {
				lines = append(lines, "  "+s.warn.Render("⚠ ")+s.warn.Render(req.name+" missing")+s.dim.Render(" ("+req.note+")"))
				lines = append(lines, "    "+s.dim.Render("Install: "+m.tools.hint(req.name)))
			} else {
				lines = append(lines, "  "+s.dim.Render("○ "+req.name+" optional: "+req.note))
			}
		}
	}

	if spec.docs != "" {
		lines = append(lines, "", s.dim.Render("Guide: cliamp.stream → "+spec.docs))
	}

	// Pin action hint to bottom line of the detail card.
	var actions []string
	if isConf {
		actions = append(actions, s.accentBold.Render("Enter")+s.dim.Render(" edit"))
		if !isDefault {
			actions = append(actions, s.accentBold.Render("d")+s.dim.Render(" set startup"))
		}
		if spec.canDisable {
			actions = append(actions, s.accentBold.Render("x")+s.dim.Render(" disable"))
		}
	} else {
		actions = append(actions, s.accentBold.Render("Enter")+s.dim.Render(" configure"))
	}

	if len(lines) > height-2 {
		lines = lines[:height-2]
	}
	for len(lines) < height-1 {
		lines = append(lines, "")
	}
	lines = append(lines, ansi.Truncate(strings.Join(actions, "   "), width, "…"))
	return strings.Join(clipLines(fitToHeight(lines, height), width, height), "\n")
}

func (m *setupModel) renderCompactDetailStrip(width int) string {
	s := m.styles
	entry, ok := m.selectedMenuEntry()
	if !ok {
		return ""
	}
	var line1, line2 string
	if entry.kind == menuGeneral {
		switch entry.id {
		case "appearance":
			line1 = s.accentBold.Render("Appearance") + s.dim.Render(" · Theme and visualizer with live preview")
			line2 = s.dim.Render("Built-in cliamp radio, Radio, Podcasts, and Local files work immediately.")
		case "startup":
			line1 = s.accentBold.Render("Startup & Folders") + s.dim.Render(" · Default source, music and download paths")
			line2 = s.dim.Render("Set which provider opens when cliamp starts.")
		case "tools":
			line1 = s.accentBold.Render("System & Tools") + "  " + m.toolsBadge()
			line2 = s.dim.Render("Inspect ffmpeg and yt-dlp readiness or set a custom ytdlp_path.")
		}
	} else {
		spec := m.provs[entry.provIdx]
		status := s.dim.Render("not configured")
		if spec.configured != nil && spec.configured(m.cfg) {
			status = s.ok.Render("configured")
		}
		line1 = s.accentBold.Render(spec.name) + s.dim.Render(" · ") + status
		if warn := m.missingRequiredToolWarning(spec); warn != "" {
			line2 = s.warn.Render("⚠ " + warn)
		} else {
			line2 = s.dim.Render(spec.summaryLine)
		}
	}
	return "  " + ansi.Truncate(line1, max(10, width-4), "…") + "\n" +
		"  " + ansi.Truncate(line2, max(10, width-4), "…") + "\n"
}

func (m *setupModel) toolsBadge() string {
	s := m.styles
	if m.tools.readyCount() == 2 {
		return s.badgeOK.Render("✓ All tools ready")
	}
	return s.warn.Render(fmt.Sprintf("⚠ %d of 2 tools ready", m.tools.readyCount()))
}

func (m *setupModel) missingRequiredToolWarning(spec providerSpec) string {
	for _, req := range spec.tools {
		if req.required && !m.tools.has(req.name) {
			return fmt.Sprintf("%s is missing. Install: %s", req.name, m.tools.hint(req.name))
		}
	}
	return ""
}

// ----- Appearance View (Live Theme & Visualizer Preview) -----------------

func (m *setupModel) viewAppearance(fw int) string {
	budget := m.bodyBudget()
	s := m.styles
	a := &m.appearance

	if fw >= setupSplitMinWidth && !m.shortView() {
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

	// Compact single-card layout with active tab + mini swatch preview.
	innerW := max(24, m.cardWidth()-6)
	innerH := m.cardRows()
	var lines []string

	tTab := s.dim.Render("  Theme  ")
	vTab := s.dim.Render("  Visualizer  ")
	if a.focus == 0 {
		tTab = s.keyPill.Render(" Theme ")
	} else {
		vTab = s.keyPill.Render(" Visualizer ")
	}
	tabs := tTab + "  " + vTab
	if ansi.StringWidth(tabs)+12 <= innerW {
		tabs = spread(tabs, s.dim.Render("Tab switch"), innerW)
	}
	lines = append(lines, tabs)
	lines = append(lines, "")

	errExtra := 0
	if a.err != nil {
		errExtra = 1
	}
	listH := max(3, innerH-4-errExtra)
	if a.focus == 0 {
		lines = append(lines, strings.Split(m.renderAppearanceThemeList(innerW, listH), "\n")...)
	} else {
		lines = append(lines, strings.Split(m.renderAppearanceVisList(innerW, listH), "\n")...)
	}
	swatches := m.renderSwatchRow()
	if ansi.StringWidth(swatches) > innerW {
		swatches = strings.ReplaceAll(swatches, "  ", " ")
	}
	lines = append(lines, "", swatches)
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
	lines = append(lines, spread(title, s.dim.Render(fmt.Sprintf("%d", len(vis))), width))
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
		if i == cur {
			marker = s.accentBold.Render("▸ ")
		}
		suffix := ""
		if saved {
			suffix = s.ok.Render(" ●")
		}
		label := ansi.Truncate(name, max(6, width-4), "…")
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
	lines = append(lines, spread(title, s.dim.Render(fmt.Sprintf("%d", len(vis))), width))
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
		if i == cur {
			marker = s.accentBold.Render("▸ ")
		}
		suffix := ""
		if strings.EqualFold(name, savedVis) {
			suffix = s.ok.Render(" ●")
		}
		label := ansi.Truncate(name, max(6, width-4), "…")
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

func (m *setupModel) renderThemePreviewPane(width, height int) string {
	s := m.styles
	p := s.palette
	selTheme := m.appearance.selectedTheme()
	selVis := m.appearance.selectedVis()

	lowStyle := lipgloss.NewStyle().Foreground(p.SpectrumLow)
	midStyle := lipgloss.NewStyle().Foreground(p.SpectrumMid)
	highStyle := lipgloss.NewStyle().Foreground(p.SpectrumHigh)
	seekFill := lipgloss.NewStyle().Foreground(p.SeekBar)

	// Mini spectrum equalizer (4 rows tall) rendered in the theme's spectrum palette.
	bars := []int{3, 6, 8, 5, 7, 4, 8, 7, 5, 6, 4, 7, 5, 3, 2, 4}
	numBars := min(len(bars), max(6, width/2))
	specRows := make([]string, 4)
	for row := 3; row >= 0; row-- {
		var rb strings.Builder
		for i := range numBars {
			h := bars[i]
			cell := "  "
			if h >= (row+1)*2 {
				cell = "██"
			} else if h == row*2+1 {
				cell = "▄▄"
			}
			switch {
			case row >= 3:
				rb.WriteString(highStyle.Render(cell))
			case row >= 2:
				rb.WriteString(midStyle.Render(cell))
			default:
				rb.WriteString(lowStyle.Render(cell))
			}
		}
		specRows[3-row] = rb.String()
	}

	barW := max(8, width-12)
	fillW := barW * 45 / 100
	seekLine := s.text.Render("01:42 ") +
		seekFill.Render(strings.Repeat("━", fillW)+"●") +
		s.dim.Render(strings.Repeat("─", max(0, barW-fillW-1))) +
		s.dim.Render(" 04:03")

	themeTitle := selTheme.Name
	if selTheme.IsDefault() {
		themeTitle = "Default"
	}
	var lines []string
	lines = append(lines,
		spread(s.title.Render("LIVE PREVIEW"), s.accentBold.Render(ansi.Truncate(themeTitle, max(8, width-14), "…")), width),
		"",
		s.ok.Render("▶ ")+s.accentBold.Render("Midnight City")+s.dim.Render(" · M83"),
		"",
	)
	lines = append(lines, specRows...)
	lines = append(lines,
		"",
		ansi.Truncate(seekLine, width, ""),
		"",
		s.dim.Render("VISUALIZER"),
		s.textBold.Render(selVis),
	)
	if blurb := visualizerBlurb(selVis); blurb != "" {
		lines = append(lines, wrapPlain(s.dim, blurb, width)...)
	}
	lines = append(lines,
		"",
		s.dim.Render("PALETTE"),
		m.renderSwatchRow(),
	)
	if m.appearance.err != nil {
		lines = append(lines, "", s.err.Render("✗ "+m.appearance.err.Error()))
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
	}, "  ")
}

// ----- Startup & Folders View --------------------------------------------

func (m *setupModel) viewStartup() string {
	s := m.styles
	st := &m.startup
	innerW := max(24, m.cardWidth()-6)
	innerH := m.cardRows()

	head := []string{
		s.accentBold.Render("Startup & Folders"),
		ansi.Truncate(s.dim.Render("Choose the default startup provider and local paths."), innerW, "…"),
	}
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
	placeholders := []string{"", "(current directory)", "~/Music/cliamp", "us"}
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
			renderedVal = s.text.Render(ansi.Truncate(val, max(8, innerW-4), "…"))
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

	fieldBudget := innerH - len(head) - 1
	start := 0
	for start < st.cursor {
		used := 0
		for j := start; j <= st.cursor; j++ {
			used += len(blocks[j]) + 1
		}
		if used <= fieldBudget {
			break
		}
		start++
	}
	var fieldLines []string
	lastShown := start - 1
	for i := start; i < len(blocks); i++ {
		need := len(blocks[i])
		if len(fieldLines) > 0 {
			need++
		}
		if len(fieldLines) > 0 && len(fieldLines)+need > fieldBudget {
			break
		}
		if len(fieldLines) > 0 {
			fieldLines = append(fieldLines, "")
		}
		fieldLines = append(fieldLines, blocks[i]...)
		lastShown = i
	}
	if start > 0 || lastShown < len(blocks)-1 {
		fieldLines = append(fieldLines, s.dim.Render(fmt.Sprintf("field %d of %d", st.cursor+1, len(blocks))))
	}

	all := append(head, fieldLines...)
	return m.card(strings.Join(clipLines(all, innerW, innerH), "\n"))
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
		lines = append(lines, "  "+s.ok.Render("✓ ")+s.textBold.Render("ffmpeg")+"  "+s.dim.Render(ansi.Truncate(m.tools.ffmpegPath, max(10, innerW-12), "…")))
	} else {
		lines = append(lines, "  "+s.warn.Render("✗ ")+s.warn.Render("ffmpeg missing")+s.dim.Render("  AAC, ALAC, Opus, WMA, Qobuz, Tidal"))
		lines = append(lines, "    "+s.dim.Render("Install: "+m.tools.ffmpegHint))
	}
	if m.tools.ytdlpFound {
		lines = append(lines, "  "+s.ok.Render("✓ ")+s.textBold.Render("yt-dlp")+"  "+s.dim.Render(ansi.Truncate(m.tools.ytdlpPath, max(10, innerW-12), "…")))
	} else {
		lines = append(lines, "  "+s.warn.Render("✗ ")+s.warn.Render("yt-dlp missing")+s.dim.Render("  YouTube, SoundCloud, Mixcloud, NetEase"))
		lines = append(lines, "    "+s.dim.Render("Install: "+m.tools.hint("yt-dlp")))
	}

	if len(lines)+5 > innerH {
		// Keep the path field and the result of the last check on screen.
		lines = []string{spread(s.accentBold.Render("System & Tools"), m.toolsBadge(), innerW)}
		if !m.tools.ffmpegFound {
			lines = append(lines, s.warn.Render("ffmpeg missing: "+m.tools.ffmpegHint))
		}
		if !m.tools.ytdlpFound {
			lines = append(lines, s.warn.Render("yt-dlp missing: "+m.tools.hint("yt-dlp")))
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
	headerLines = append(headerLines, spread(s.accentBold.Render(spec.name), stepBadge, innerW), "")
	for _, line := range spec.intro {
		headerLines = append(headerLines, wrapPlain(s.dim, line, innerW)...)
	}
	if warn := m.missingRequiredToolWarning(spec); warn != "" {
		headerLines = append(headerLines, "", s.warn.Render("⚠ "+ansi.Truncate(warn, max(12, innerW-2), "…")))
	}
	headerLines = append(headerLines, "", s.textBold.Render(p.label), "")

	if len(headerLines)+4 > innerH {
		headerLines = []string{s.textBold.Render(p.label), ""}
	}
	optBudget := innerH - len(headerLines) - 1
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
		marker := "  ○ "
		text := s.text.Render(opt.label)
		if i == m.pickerCursor {
			marker = s.accentBold.Render("▸ ● ")
			text = s.accentBold.Render(opt.label)
		} else {
			marker = s.dim.Render(marker)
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
	stepBadge := s.dim.Render("Configure")
	if spec.picker != nil {
		stepBadge = s.dim.Render("Step 2 of 2")
	}
	head = append(head, spread(s.accentBold.Render(spec.name), stepBadge, innerW), "")
	for _, line := range spec.intro {
		head = append(head, wrapPlain(s.dim, line, innerW)...)
	}
	if warn := m.missingRequiredToolWarning(spec); warn != "" {
		head = append(head, "", s.warn.Render("⚠ "+ansi.Truncate(warn, max(12, innerW-2), "…")))
	}
	head = m.formHeader(head, m.formErr, innerW, innerH)

	// Render each visible field as a discrete block so we can scroll cleanly by field.
	blocks := make([][]string, len(m.visible))
	for i, idx := range m.visible {
		f := spec.fields[idx]
		blocks[i] = m.renderFormField(f, i == m.fcursor, innerW)
	}

	fieldBudget := innerH - len(head) - 1
	if m.fcursor < m.formScroll {
		m.formScroll = m.fcursor
	}
	// Ensure active field fits inside fieldBudget.
	for m.formScroll < m.fcursor {
		used := 0
		for j := m.formScroll; j <= m.fcursor; j++ {
			used += len(blocks[j]) + 1
		}
		if used <= fieldBudget {
			break
		}
		m.formScroll++
	}

	var fieldLines []string
	lastShown := m.formScroll - 1
	for i := m.formScroll; i < len(blocks); i++ {
		need := len(blocks[i])
		if len(fieldLines) > 0 {
			need++ // blank separator line between fields
		}
		if len(fieldLines) > 0 && len(fieldLines)+need > fieldBudget {
			break
		}
		if len(fieldLines) > 0 {
			fieldLines = append(fieldLines, "")
		}
		fieldLines = append(fieldLines, blocks[i]...)
		lastShown = i
	}
	if m.formScroll > 0 || lastShown < len(blocks)-1 {
		fieldLines = append(fieldLines, s.dim.Render(fmt.Sprintf("field %d of %d", m.fcursor+1, len(blocks))))
	}

	all := append(head, fieldLines...)
	return m.card(strings.Join(clipLines(all, innerW, innerH), "\n"))
}

func (m *setupModel) renderFormField(f fieldSpec, focused bool, innerW int) []string {
	s := m.styles
	if f.key == keyPickChats {
		var lines []string
		var title string
		if focused {
			title = s.accentBold.Render(f.label) + "  " + s.keyPill.Render(" Enter ")
		} else {
			title = s.text.Render(f.label)
		}
		lines = append(lines, title)
		if focused && f.help != "" {
			lines = append(lines, s.dim.Render(f.help))
		}
		if summary := m.chatsSummary(); summary != "" {
			lines = append(lines, s.dim.Render(summary))
		}
		block := strings.Join(lines, "\n")
		if focused {
			return strings.Split(s.activeField.Render(block), "\n")
		}
		return strings.Split(s.inactiveField.Render(block), "\n")
	}

	val := m.values[f.key]
	label := f.label
	if f.required {
		label += s.accentBold.Render(" *")
	}
	if f.secret && val != "" {
		switch {
		case isUntouchedSecret(f, val, m.prefilled):
			label += "  " + s.dim.Render("(saved - type to replace)")
		case m.revealSecrets:
			label += "  " + s.warn.Render("(visible)")
		default:
			label += "  " + s.dim.Render("(ctrl+t reveal)")
		}
	}

	masked := f.secret && !m.revealSecrets
	var valueLine string
	if focused {
		valueLine = m.editor.renderInput(f.key, val, masked, true, innerW-4, s)
	} else if val == "" {
		placeholder := "(empty)"
		if f.defaultV != "" {
			placeholder = fmt.Sprintf("(default: %s)", f.defaultV)
		}
		valueLine = s.dim.Render(placeholder)
	} else {
		display := val
		if masked {
			display = strings.Repeat("•", utf8.RuneCountInString(val))
		}
		valueLine = s.text.Render(ansi.Truncate(display, max(8, innerW-4), "…"))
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

// ----- Confirm / Disable / Chats / Validating / Result Views -------------

func (m *setupModel) viewConfirm() string {
	s := m.styles
	spec := m.provs[m.pidx]
	var b strings.Builder
	b.WriteString(s.accentBold.Render(spec.name))
	b.WriteString("\n\n")
	b.WriteString(s.text.Render("Save the changes to [" + spec.section + "]?"))
	b.WriteString("\n\n")
	b.WriteString(s.keyPill.Render(" y ") + s.dim.Render(" save   ") +
		s.keyPill.Render(" n ") + s.dim.Render(" discard   ") +
		s.keyPill.Render(" Esc ") + s.dim.Render(" keep editing"))
	return m.card(b.String())
}

func (m *setupModel) viewDisableConfirm() string {
	s := m.styles
	spec := m.provs[m.pidx]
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

func (m *setupModel) viewChats() string {
	s := m.styles
	innerW := max(24, m.cardWidth()-6)
	var b strings.Builder
	b.WriteString(s.accentBold.Render("Telegram Chats"))
	b.WriteString("\n\n")
	b.WriteString(s.dim.Render("Space marks a chat. Enter saves the selection."))
	b.WriteString("\n\n")

	if m.chatLoading {
		frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
		b.WriteString(s.accentBold.Render(frames[m.spinFrame%len(frames)]) + " " + s.text.Render("Listing account dialogs…"))
		b.WriteString("\n\n")
		b.WriteString(s.dim.Render("Esc cancels."))
		return m.card(b.String())
	}

	if m.chatErr != nil {
		b.WriteString(s.err.Render("✗ Could not list dialogs"))
		b.WriteString("\n\n")
		for _, line := range wrapTextWidth(m.chatErr.Error(), innerW) {
			b.WriteString(s.text.Render(line) + "\n")
		}
		b.WriteString("\n")
		b.WriteString(s.dim.Render("Esc returns to the form, where you can type usernames manually."))
		return m.card(b.String())
	}

	if m.chatNote != "" {
		b.WriteString(s.warn.Render("⚠ " + m.chatNote))
		b.WriteString("\n\n")
	}
	if m.chatWarn != nil {
		b.WriteString(s.warn.Render("⚠ " + m.chatWarn.Error()))
		b.WriteString("\n\n")
	}

	if len(m.chatItems) == 0 {
		b.WriteString(s.text.Render("The account has no dialogs."))
		b.WriteString("\n\n")
		b.WriteString(s.dim.Render("Esc returns to the form."))
		return m.card(b.String())
	}

	pageSize := min(chatPageSize, max(5, m.bodyBudget()-12))
	start := 0
	if m.chatCursor >= pageSize {
		start = m.chatCursor - pageSize + 1
	}
	end := min(start+pageSize, len(m.chatItems))
	checked := 0
	for i := range m.chatItems {
		if m.chatChecked[i] {
			checked++
		}
	}
	for i := start; i < end; i++ {
		option := m.chatItems[i]
		box := s.dim.Render("[ ]")
		if m.chatChecked[i] {
			box = s.ok.Render("[x]")
		}
		line := box + " " + s.text.Render(option.Name)
		if option.Section != "" {
			line += "  " + s.dim.Render(option.Section)
		}
		if i == m.chatCursor {
			b.WriteString(ansi.Truncate(s.accentBold.Render("▸ ")+line, innerW, "…"))
		} else {
			b.WriteString(ansi.Truncate("  "+line, innerW, "…"))
		}
		b.WriteString("\n")
	}
	b.WriteString("\n")
	b.WriteString(s.dim.Render(fmt.Sprintf("%d of %d selected", checked, len(m.chatItems))))
	if start > 0 || end < len(m.chatItems) {
		b.WriteString(s.dim.Render(fmt.Sprintf("   showing %d-%d", start+1, end)))
	}
	b.WriteString("\n\n")
	b.WriteString(s.dim.Render("Selecting every chat means no filter: future chats appear too."))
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

	lines := []string{s.accentBold.Render(spec.name), ""}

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

	if spec.nextStep != "" && !m.resultDisabled {
		lines = append(lines, "", s.dim.Render("NEXT STEP"))
		lines = append(lines, wrapPlain(s.text, spec.nextStep, innerW)...)
	}

	if !m.resultDisabled {
		if warn := m.missingRequiredToolWarning(spec); warn != "" {
			lines = append(lines, "")
			lines = append(lines, wrapPlain(s.warn, "⚠ "+warn, innerW)...)
		}
	}

	lines = append(lines, "")
	switch {
	case m.signInAction != nil:
		lines = append(lines, wrapPlain(s.dim, fmt.Sprintf("Press s to %s, Enter or Esc to continue, or q to quit.", m.signInLabel), innerW)...)
	case !m.resultDisabled && !m.resultDefaultSet && !strings.EqualFold(m.cfg.Provider, spec.key):
		lines = append(lines, wrapPlain(s.dim, "Press d to make this your startup provider, Enter to continue, or q to quit.", innerW)...)
	default:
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
			items = []string{pill("Enter", "open"), pill("↑/↓", "move"), pill("Esc", "clear")}
		} else {
			items = []string{pill("Enter", "open"), pill("/", "filter"), pill("↑/↓", "move")}
			if entry, ok := m.selectedMenuEntry(); ok && entry.kind == menuProvider {
				spec := m.provs[entry.provIdx]
				if spec.configured != nil && spec.configured(m.cfg) {
					if !strings.EqualFold(m.cfg.Provider, spec.key) {
						items = append(items, pill("d", "startup"))
					}
					if spec.canDisable {
						items = append(items, pill("x", "disable"))
					}
				}
			}
			if m.menuFilter != "" {
				items = append(items, pill("Esc", "clear"))
			} else {
				items = append(items, pill("q", "quit"))
			}
		}
	case stageAppearance:
		if m.appearance.filtering {
			items = []string{pill("Enter", "apply"), pill("↑/↓", "preview"), pill("Esc", "clear")}
		} else {
			back := "cancel"
			if m.appearance.filter != "" {
				back = "clear"
			}
			items = []string{pill("Enter", "save"), pill("Tab", "switch"), pill("/", "filter"), pill("↑/↓", "preview"), pill("Esc", back)}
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
		if spec := m.provs[m.pidx]; len(m.visible) > 0 {
			f := spec.fields[m.visible[m.fcursor]]
			if f.key == keyPickChats {
				items = []string{pill("Enter", "pick chats"), pill("↑/↓", "field"), pill("Ctrl+S", "save"), pill("Esc", "back")}
			} else {
				if spec.pickChats != nil && f.key == "chats" {
					items = append(items, pill("Ctrl+P", "pick chats"))
				}
				if f.secret {
					items = append(items, pill("Ctrl+T", "reveal"))
				}
				items = append(items, pill("Esc", "back"))
			}
		} else {
			items = append(items, pill("Esc", "back"))
		}
	case stageChats:
		if m.chatLoading {
			items = []string{pill("Esc", "cancel")}
		} else {
			items = []string{pill("↑/↓", "move"), pill("Space", "toggle"), pill("a", "all"), pill("n", "none"), pill("Enter", "save"), pill("Esc", "back")}
		}
	case stageConfirm:
		items = []string{pill("y", "save"), pill("n", "discard"), pill("Esc", "keep editing")}
	case stageDisableConfirm:
		items = []string{pill("y", "disable"), pill("n", "cancel")}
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
		items = []string{pill("y", "yes"), pill("n", "skip"), pill("Ctrl+C", "quit")}
	case stageResult:
		switch {
		case m.awaitingSave:
			items = []string{pill("e", "edit"), pill("r", "retry"), pill("y", "save anyway"), pill("n", "discard"), pill("q", "quit")}
		case m.signInAction != nil:
			items = []string{pill("s", m.signInLabel), pill("Enter", "menu"), pill("q", "quit")}
		default:
			if !m.resultDisabled && !m.resultDefaultSet && m.pidx >= 0 && !strings.EqualFold(m.cfg.Provider, m.provs[m.pidx].key) && m.resultErr == nil && m.saveFailed == nil {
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
	if ansi.StringWidth(line)+ansi.StringWidth(help) <= width {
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
	var out []string
	for _, para := range strings.Split(s, "\n") {
		words := strings.Fields(para)
		if len(words) == 0 {
			out = append(out, "")
			continue
		}
		line := words[0]
		for _, w := range words[1:] {
			if ansi.StringWidth(line)+1+ansi.StringWidth(w) <= maxW {
				line += " " + w
			} else {
				out = append(out, ansi.Truncate(line, maxW, "…"))
				line = w
			}
		}
		out = append(out, ansi.Truncate(line, maxW, "…"))
	}
	return out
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

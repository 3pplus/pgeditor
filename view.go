package main

// Layout and rendering.
//
//   ┌ header bar (1 line) ───────────────────────────────────────┐
//   │╭ Tables ──────╮╭ schema.table ────────────────────────────╮│
//   ││ list         ││ grid                                     ││
//   │╰──────────────╯╰──────────────────────────────────────────╯│
//   │ status bar (1 line)                                         │
//   │ key hints (1 line)                                          │
//   └─────────────────────────────────────────────────────────────┘
//
// Dialogs are drawn on top of this frame with overlay() from text.go.
// Every line is padded to exactly m.width cells, so the frame never shifts.

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

const (
	chromeLines = 3 // header bar + status bar + key hints
	minSidebar  = 22
	maxSidebar  = 48
	maxColWidth = 32
)

// ---------- geometry (shared with update.go) ----------

func (m model) bodyHeight() int { return maxInt(6, m.height-chromeLines) }

func (m model) sidebarWidth() int {
	w := len("Tables") + 6
	for _, t := range m.tables {
		tw := width(t.FullName()) + width(formatCount(t)) + 6
		if t.matview() {
			tw += 3 // " mv" tag
		}
		w = maxInt(w, tw)
	}
	return clamp(w, minSidebar, minInt(maxSidebar, maxInt(minSidebar, m.width*2/5)))
}

func (m model) gridWidth() int { return maxInt(20, m.width-m.sidebarWidth()) }

// filterLines is the number of lines the table filter takes in the sidebar.
func (m model) filterLines() int {
	if m.filtering || m.filterInput.Value() != "" {
		return 2
	}
	return 0
}

func (m model) tableListRows() int {
	return maxInt(1, m.bodyHeight()-2-m.filterLines())
}

// visibleRows is the number of data rows that fit in the grid pane
// (pane height minus two border lines, the header line and its rule).
func (m model) visibleRows() int { return maxInt(1, m.bodyHeight()-4) }

// availWidth is the usable width inside the grid pane borders.
func (m model) availWidth() int { return maxInt(10, m.gridWidth()-2) }

func (m model) colWidths() []int {
	widths := make([]int, len(m.cols))
	for i, c := range m.cols {
		widths[i] = width(c.Name)
		if contains(m.pk, c.Name) {
			widths[i]++
		}
	}
	for _, row := range m.rows {
		for i, p := range row {
			if l := width(clean(cellText(p))); l > widths[i] {
				widths[i] = l
			}
		}
	}
	for i := range widths {
		widths[i] = clamp(widths[i], 3, maxColWidth)
	}
	return widths
}

// Each grid column takes its width plus one space of padding on each side;
// columns are separated by one separator character.
func visibleCols(widths []int, off, avail int) []int {
	var vis []int
	used := 0
	for i := off; i < len(widths); i++ {
		need := widths[i] + 2
		if len(vis) > 0 {
			need++
		}
		if len(vis) > 0 && used+need > avail {
			break
		}
		used += need
		vis = append(vis, i)
	}
	return vis
}

func (m *model) fixScroll() {
	vr := m.visibleRows()
	if m.rowCur < m.rowOff {
		m.rowOff = m.rowCur
	}
	if m.rowCur >= m.rowOff+vr {
		m.rowOff = m.rowCur - vr + 1
	}
	m.rowOff = clamp(m.rowOff, 0, maxInt(0, len(m.rows)-vr))

	if len(m.cols) == 0 {
		return
	}
	if m.colCur < m.colOff {
		m.colOff = m.colCur
	}
	widths := m.colWidths()
	for m.colOff < m.colCur {
		vis := visibleCols(widths, m.colOff, m.availWidth())
		if len(vis) > 0 && m.colCur <= vis[len(vis)-1] {
			break
		}
		m.colOff++
	}
}

func (m *model) fixTableScroll() {
	n := len(m.visibleTables())
	rows := m.tableListRows()
	m.tableCursor = clamp(m.tableCursor, 0, maxInt(0, n-1))
	if m.tableCursor < m.tableOff {
		m.tableOff = m.tableCursor
	}
	if m.tableCursor >= m.tableOff+rows {
		m.tableOff = m.tableCursor - rows + 1
	}
	m.tableOff = clamp(m.tableOff, 0, maxInt(0, n-rows))
}

// ---------- frame ----------

func (m model) View() string {
	if m.err != nil {
		return st.err.Render("Connection error: " + m.err.Error())
	}
	if m.width == 0 || m.height == 0 {
		return "Starting…"
	}
	if m.width < 40 || m.height < 10 {
		return st.warn.Render(fmt.Sprintf("Terminal too small (%dx%d). Need at least 40x10.", m.width, m.height))
	}

	left := m.viewTablePane()
	right := m.viewGridPane()
	body := lipgloss.JoinHorizontal(lipgloss.Top, left, right)

	frame := strings.Join([]string{
		m.viewHeaderBar(),
		body,
		m.viewStatusBar(),
		m.viewKeyHints(),
	}, "\n")

	if m.dialog == dlgNone {
		return frame
	}
	dlg := m.viewDialog()
	dw, dh := lipgloss.Width(dlg), lipgloss.Height(dlg)
	x := maxInt(0, (m.width-dw)/2)
	y := maxInt(0, (m.height-dh)/2)
	return overlay(frame, dlg, x, y, m.width)
}

func (m model) viewHeaderBar() string {
	left := st.badge.Render(" pgeditor " + version + " ")
	parts := []string{}
	if m.dbName != "" {
		parts = append(parts, st.barText.Bold(true).Render(m.dbName))
		info := []string{m.dbSize, fmt.Sprintf("%d tables", len(m.tables))}
		if m.server.Version != "" {
			info = append(info, "PG "+m.server.Version)
		}
		if m.dbUser != "" {
			info = append(info, m.dbUser+"@"+m.dbHost)
		}
		parts = append(parts, st.bar.Render(strings.Join(info, " "+gl.Dot+" ")))
	}
	mid := st.bar.Render(" ") + strings.Join(parts, st.bar.Render("  "))
	right := st.bar.Render(st.pal.Name + " ")
	gap := m.width - width(left) - width(mid) - width(right)
	if gap < 1 {
		return padLine(left+mid, m.width)
	}
	return left + mid + st.bar.Render(strings.Repeat(" ", gap)) + right
}

func (m model) mode() string {
	switch m.dialog {
	case dlgEdit:
		return "EDIT"
	case dlgInsert:
		return "ADD ROW"
	case dlgConfirm:
		return "DELETE"
	case dlgSearch:
		return "SEARCH"
	case dlgHelp:
		return "HELP"
	case dlgDDL:
		return "DDL"
	case dlgSave:
		return "SAVE"
	}
	if m.focus == focusTables {
		if m.filtering {
			return "FILTER"
		}
		return "TABLES"
	}
	return "DATA"
}

func (m model) viewStatusBar() string {
	badge := st.badge.Render(" " + m.mode() + " ")

	var info []string
	if m.focus == focusTables {
		if t, ok := m.cursorTable(); ok {
			if t.Populated {
				info = append(info, t.FullName(), formatCount(t)+" rows", t.Size)
			} else {
				info = append(info, t.FullName(), "not populated", t.Size)
			}
			if t.matview() {
				info = append(info, "materialized view")
			}
		}
	} else if m.loaded {
		if len(m.rows) > 0 {
			info = append(info, fmt.Sprintf("row %s/%s", groupInt(int64(m.page*pageSize+m.rowCur+1)), groupInt(int64(m.total))))
		} else {
			info = append(info, "no rows")
		}
		if len(m.cols) > 0 {
			c := m.cols[m.colCur]
			info = append(info, fmt.Sprintf("col %s (%s)", c.Name, c.TypeDisplay))
		}
		info = append(info, fmt.Sprintf("page %d/%d", m.page+1, m.totalPages()))
		if m.search != "" {
			info = append(info, fmt.Sprintf("search %q", m.search))
		}
		switch {
		case m.cur.matview():
			info = append(info, "read-only (materialized view)")
		case len(m.pk) == 0:
			info = append(info, "read-only (no primary key)")
		}
	}
	mid := st.bar.Render(" " + strings.Join(info, " "+gl.Dot+" ") + " ")

	msg := m.status
	if m.loading && msg == "" {
		msg = "Loading…"
	}
	msgStyle := st.barText
	switch m.statusKind {
	case stOk:
		msgStyle = st.ok.Background(lipgloss.Color(st.pal.BarBg))
	case stErr:
		msgStyle = st.err.Background(lipgloss.Color(st.pal.BarBg))
	}
	// The message has priority: the info text is shortened first.
	right := ""
	if msg != "" {
		msgW := minInt(width(clean(msg)), maxInt(10, m.width-width(badge)-2))
		right = msgStyle.Render(fit(clean(msg), msgW) + " ")
	}
	if room := m.width - width(badge) - width(right); width(mid) > room {
		plain := " " + strings.Join(info, " "+gl.Dot+" ") + " "
		mid = st.bar.Render(fit(plain, maxInt(0, room-1)) + " ")
		if room <= 1 {
			mid = ""
		}
	}
	gap := m.width - width(badge) - width(mid) - width(right)
	return padLine(badge+mid+st.bar.Render(strings.Repeat(" ", maxInt(0, gap)))+right, m.width)
}

// keyHints renders "key desc" pairs separated by two spaces.
func keyHints(pairs ...string) string {
	var parts []string
	for i := 0; i+1 < len(pairs); i += 2 {
		parts = append(parts, st.helpKey.Render(pairs[i])+" "+st.helpDesc.Render(pairs[i+1]))
	}
	return " " + strings.Join(parts, "  ")
}

func (m model) viewKeyHints() string {
	var s string
	switch {
	case m.dialog != dlgNone:
		s = "" // dialogs show their own keys
	case m.focus == focusTables && m.filtering:
		s = keyHints("type", "filter", gl.ArrowsUD, "move", "enter", "done", "esc", "clear")
	case m.focus == focusTables:
		s = keyHints(gl.ArrowsUD, "move", "enter", "open", "/", "filter", "D", "DDL", "tab", "data", "r", "refresh", "t", "theme", "?", "help", "q", "quit")
	case m.cur.matview():
		s = keyHints(gl.Arrows, "move", "/", "search", "< >", "page", "D", "DDL",
			"tab", "tables", "z", "zebra", "?", "help", "q", "quit")
	default:
		s = keyHints(gl.Arrows, "move", "enter", "edit", "a", "add", "d", "delete", "/", "search", "< >", "page",
			"D", "DDL", "tab", "tables", "z", "zebra", "?", "help", "q", "quit")
	}
	return padLine(s, m.width)
}

// ---------- panes ----------

// box draws a rounded pane of exactly w x h cells around content lines.
// title is drawn into the top border, footer into the bottom border.
func box(title, footer string, lines []string, w, h int, focused bool) string {
	bs := st.border
	ts := st.muted
	if focused {
		bs = st.focusBorder
		ts = st.accent
	}
	iw := w - 2
	var out []string

	top := bs.Render(gl.TL + gl.H)
	if title != "" {
		t := " " + fit(title, minInt(width(title), maxInt(0, iw-4))) + " "
		top += ts.Render(t)
	}
	top += bs.Render(strings.Repeat(gl.H, maxInt(0, w-width(top)-1)) + gl.TR)
	out = append(out, top)

	for i := 0; i < h-2; i++ {
		l := ""
		if i < len(lines) {
			l = lines[i]
		}
		out = append(out, bs.Render(gl.V)+padLine(l, iw)+bs.Render(gl.V))
	}

	bot := bs.Render(gl.BL)
	if footer != "" {
		f := " " + fit(footer, minInt(width(footer), maxInt(0, iw-4))) + " "
		fill := maxInt(0, iw-width(f)-1)
		bot += bs.Render(strings.Repeat(gl.H, fill)) + st.muted.Render(f) + bs.Render(gl.H)
	} else {
		bot += bs.Render(strings.Repeat(gl.H, iw))
	}
	bot += bs.Render(gl.BR)
	out = append(out, bot)
	return strings.Join(out, "\n")
}

func (m model) viewTablePane() string {
	w, h := m.sidebarWidth(), m.bodyHeight()
	iw := w - 2
	focused := m.focus == focusTables && m.dialog == dlgNone
	var lines []string

	if m.filterLines() > 0 {
		fi := m.filterInput
		fi.Width = maxInt(1, iw-4)
		prompt := st.muted.Render(" / ")
		if m.filtering {
			prompt = st.accent.Render(" / ")
		}
		lines = append(lines, prompt+fi.View())
		lines = append(lines, st.border.Render(strings.Repeat(gl.H, iw)))
	}

	vis := m.visibleTables()
	rows := m.tableListRows()
	end := minInt(len(vis), m.tableOff+rows)
	for i := m.tableOff; i < end; i++ {
		t := m.tables[vis[i]]
		count := formatCount(t)
		tag := ""
		if t.matview() {
			tag = " mv"
		}
		nameW := iw - 2 - width(count) - 1 - width(tag)
		name := clean(t.FullName())
		if width(name) > nameW {
			name = fit(name, nameW)
		}
		schema, rel := splitName(name, t)

		isCur := i == m.tableCursor
		isOpen := m.loaded && t.FullName() == m.cur.FullName()

		base := st.row
		if isCur && focused {
			base = st.rowSel
		} else if isCur {
			base = st.zebra
		}
		schemaSt := base.Foreground(lipgloss.Color(st.pal.Muted))
		relSt := base
		if isOpen {
			relSt = relSt.Foreground(lipgloss.Color(st.pal.Accent))
		}
		if isCur && focused {
			relSt = relSt.Bold(true)
		}
		countSt := base.Foreground(lipgloss.Color(st.pal.Muted))

		pad := maxInt(0, nameW-width(name))
		line := base.Render(" ") + schemaSt.Render(schema) + relSt.Render(rel) +
			countSt.Render(tag) + base.Render(strings.Repeat(" ", pad+1)) + countSt.Render(count) + base.Render(" ")
		lines = append(lines, padLine(line, iw))
	}
	if len(vis) == 0 {
		msg := "no tables"
		if m.filterInput.Value() != "" {
			msg = "no match"
		}
		if m.conn == nil {
			msg = "connecting…"
		}
		lines = append(lines, st.muted.Render(" "+msg))
	}

	footer := ""
	if len(vis) > rows {
		footer = fmt.Sprintf("%d/%d", m.tableCursor+1, len(vis))
	}
	return box("Tables", footer, lines, w, h, focused)
}

// splitName splits a (possibly truncated) display name into the schema part
// including the dot and the table part, for colouring.
func splitName(display string, t tableRef) (string, string) {
	prefix := t.Schema + "."
	if strings.HasPrefix(display, prefix) {
		return prefix, display[len(prefix):]
	}
	return "", display
}

func (m model) viewGridPane() string {
	w, h := m.gridWidth(), m.bodyHeight()
	iw := w - 2
	focused := m.focus == focusGrid && m.dialog == dlgNone

	if !m.loaded {
		hint := []string{"", st.muted.Render("  Select a table on the left and press Enter.")}
		if m.loading {
			hint = []string{"", st.muted.Render("  Loading…")}
		}
		return box("Data", "", hint, w, h, focused)
	}

	title := m.cur.FullName()
	if m.search != "" {
		title += fmt.Sprintf("  search %q", m.search)
	}
	var lines []string

	if len(m.cols) == 0 {
		lines = append(lines, st.muted.Render(" (table has no columns)"))
		return box(title, "", lines, w, h, focused)
	}
	if !m.cur.Populated {
		lines = append(lines, "",
			st.warn.Render(" Materialized view is not populated (created WITH NO DATA)."),
			st.muted.Render(" Run REFRESH MATERIALIZED VIEW in psql to fill it. Press D for its DDL."))
		return box(title, "", lines, w, h, focused)
	}

	widths := m.colWidths()
	vis := visibleCols(widths, m.colOff, m.availWidth())

	// header
	var hdr, rule []string
	for _, ci := range vis {
		c := m.cols[ci]
		name := c.Name
		if contains(m.pk, name) {
			name += "*"
		}
		// The current column's name is underlined (text only, not the
		// padding), so the column is visible even when the cursor row is
		// scrolled out of view.
		label := clean(name)
		if width(label) > widths[ci] {
			label = fit(label, widths[ci])
		}
		pad := strings.Repeat(" ", widths[ci]-width(label))
		hs := st.header
		if ci == m.colCur && focused {
			hs = hs.Underline(true)
		}
		cell := hs.Render(label) + pad
		if c.numeric() {
			cell = pad + hs.Render(label)
		}
		hdr = append(hdr, " "+cell+" ")
		rule = append(rule, strings.Repeat(gl.H, widths[ci]+2))
	}
	lines = append(lines, strings.Join(hdr, st.border.Render(gl.ColSep)))
	ruleLine := strings.Join(rule, gl.Cross)
	ruleLine += strings.Repeat(gl.H, maxInt(0, iw-width(ruleLine)))
	lines = append(lines, st.border.Render(ruleLine))

	// rows
	end := minInt(len(m.rows), m.rowOff+m.visibleRows())
	for i := m.rowOff; i < end; i++ {
		lines = append(lines, m.renderRow(i, vis, widths, iw, focused))
	}
	if len(m.rows) == 0 {
		msg := " (no rows)"
		if m.search != "" {
			msg = " (no rows match the search)"
		}
		lines = append(lines, st.muted.Render(msg))
	}

	// footer: column position and hidden columns
	footer := ""
	if len(vis) > 0 {
		hiddenL := vis[0]
		hiddenR := len(m.cols) - 1 - vis[len(vis)-1]
		if hiddenL > 0 || hiddenR > 0 {
			footer = fmt.Sprintf("cols %d-%d of %d", vis[0]+1, vis[len(vis)-1]+1, len(m.cols))
		}
	}
	return box(title, footer, lines, w, h, focused)
}

func (m model) renderRow(i int, vis, widths []int, iw int, focused bool) string {
	base := st.row
	switch {
	case i == m.rowCur:
		base = st.rowSel
	case m.zebra && i%2 == 1:
		base = st.zebra
	}
	sep := base.Foreground(lipgloss.Color(st.pal.Border)).Render(gl.ColSep)

	var b strings.Builder
	for k, ci := range vis {
		if k > 0 {
			b.WriteString(sep)
		}
		p := m.rows[i][ci]
		txt := clean(cellText(p))
		if m.cols[ci].numeric() && p != nil {
			txt = fitRight(txt, widths[ci])
		} else {
			txt = fit(txt, widths[ci])
		}
		cs := base
		if p == nil {
			cs = cs.Foreground(lipgloss.Color(st.pal.Null)).Italic(true)
		}
		if i == m.rowCur && ci == m.colCur {
			if focused {
				cs = st.cellSel
			} else {
				cs = base.Bold(true)
			}
		}
		b.WriteString(cs.Render(" " + txt + " "))
	}
	line := b.String()
	if pad := iw - width(line); pad > 0 {
		line += base.Render(strings.Repeat(" ", pad))
	}
	return padLine(line, iw)
}

// ---------- dialogs ----------

// dialogBox draws a dialog frame with a title in the top border and the key
// hints in the bottom border.
func dialogBox(title, hints string, body []string, w int, bs lipgloss.Style) string {
	iw := w - 2
	var out []string
	t := " " + fit(title, minInt(width(title), maxInt(0, iw-4))) + " "
	out = append(out, bs.Render(gl.TL+gl.H)+bs.Bold(true).Render(t)+bs.Render(strings.Repeat(gl.H, maxInt(0, iw-1-width(t)))+gl.TR))
	out = append(out, bs.Render(gl.V)+strings.Repeat(" ", iw)+bs.Render(gl.V))
	for _, l := range body {
		out = append(out, bs.Render(gl.V)+padLine(" "+l, iw)+bs.Render(gl.V))
	}
	out = append(out, bs.Render(gl.V)+strings.Repeat(" ", iw)+bs.Render(gl.V))
	if hints != "" {
		out = append(out, bs.Render(gl.V)+padLine(hints, iw)+bs.Render(gl.V))
	}
	out = append(out, bs.Render(gl.BL+strings.Repeat(gl.H, iw)+gl.BR))
	return strings.Join(out, "\n")
}

func (m model) dialogWidth(want int) int {
	return clamp(want, 30, maxInt(30, m.width-4))
}

func (m model) viewDialog() string {
	switch m.dialog {
	case dlgEdit:
		return m.viewEdit()
	case dlgInsert:
		return m.viewInsert()
	case dlgConfirm:
		return m.viewConfirm()
	case dlgSearch:
		return m.viewSearch()
	case dlgHelp:
		return m.viewHelp()
	case dlgDDL:
		return m.viewDDL()
	case dlgSave:
		return m.viewSave()
	}
	return ""
}

// inputLine renders a text input view behind an accent prompt.
func inputLine(view string, w int) string {
	return st.accent.Render("› ") + padLine(view, w-2)
}

func (m model) pkDescription() string {
	var parts []string
	for _, p := range m.pk {
		for i, c := range m.cols {
			if c.Name == p {
				parts = append(parts, p+"="+clean(cellText(m.rows[m.rowCur][i])))
			}
		}
	}
	return strings.Join(parts, ", ")
}

// dialogError wraps the last error message to at most four lines.
func (m model) dialogError(w int) []string {
	lines := strings.Split(ansi.Wrap(clean(m.status), w, ""), "\n")
	if len(lines) > 4 {
		lines = lines[:4]
		lines[3] = fit(lines[3], w-1) + gl.Ellipsis
	}
	for i := range lines {
		lines[i] = st.err.Render(lines[i])
	}
	return lines
}

func (m model) viewEdit() string {
	w := m.dialogWidth(72)
	iw := w - 4
	c := m.cols[m.colCur]
	ti := m.input
	ti.Width = maxInt(1, iw-3)
	body := []string{
		st.muted.Render("Column  ") + st.text.Bold(true).Render(clean(c.Name)) + st.muted.Render("  "+c.TypeDisplay),
		st.muted.Render("Row     ") + st.text.Render(fit(m.pkDescription(), iw-8)),
		"",
		inputLine(ti.View(), iw),
	}
	if m.statusKind == stErr && m.status != "" {
		body = append(body, "")
		body = append(body, m.dialogError(iw)...)
	}
	hints := keyHints("enter", "save", "ctrl+n", "NULL", "esc", "cancel")
	return dialogBox("Edit "+m.cur.FullName(), hints, body, w, st.dialogB)
}

func (m model) viewSearch() string {
	w := m.dialogWidth(64)
	iw := w - 4
	ti := m.searchInput
	ti.Width = maxInt(1, iw-3)
	body := []string{
		st.muted.Render("Case-insensitive substring match across all columns."),
		"",
		inputLine(ti.View(), iw),
	}
	hints := keyHints("enter", "search (empty clears)", "esc", "cancel")
	return dialogBox("Search "+m.cur.FullName(), hints, body, w, st.dialogB)
}

func (m model) viewInsert() string {
	w := m.dialogWidth(80)
	iw := w - 4
	var body []string
	if len(m.form) == 0 {
		body = append(body, st.muted.Render("All columns are generated; a row with default values will be inserted."))
	}

	labW := 0
	for _, ci := range m.formCols {
		labW = maxInt(labW, width(clean(m.cols[ci].Name)))
	}
	labW = minInt(labW, 24)
	typeW := 0
	for _, ci := range m.formCols {
		typeW = maxInt(typeW, width(m.cols[ci].Type))
	}
	typeW = minInt(typeW, 12)
	inW := maxInt(8, iw-labW-typeW-6)

	// Scroll the field list when it does not fit on screen.
	maxFields := maxInt(3, m.height-12)
	start := 0
	if m.formIdx >= maxFields {
		start = m.formIdx - maxFields + 1
	}
	end := minInt(len(m.form), start+maxFields)
	if start > 0 {
		body = append(body, st.muted.Render(fmt.Sprintf("%s %d more", gl.Up, start)))
	}
	for i := start; i < end; i++ {
		c := m.cols[m.formCols[i]]
		lab := fit(clean(c.Name), labW)
		typ := fit(c.Type, typeW)
		ti := m.form[i]
		ti.Width = maxInt(1, inW-1)
		var labS string
		if i == m.formIdx {
			labS = st.accent.Render(lab)
		} else {
			labS = st.text.Render(lab)
		}
		body = append(body, labS+"  "+st.muted.Render(typ)+"  "+inputLine(ti.View(), inW+2))
	}
	if end < len(m.form) {
		body = append(body, st.muted.Render(fmt.Sprintf("%s %d more", gl.Down, len(m.form)-end)))
	}
	body = append(body, "", st.muted.Render("Empty fields are omitted, so the column default (or NULL) applies."))
	if m.statusKind == stErr && m.status != "" {
		body = append(body, m.dialogError(iw)...)
	}
	hints := keyHints("tab", "next", "shift+tab", "previous", "ctrl+s", "insert", "esc", "cancel")
	return dialogBox("Add row to "+m.cur.FullName(), hints, body, w, st.dialogB)
}

func (m model) viewConfirm() string {
	w := m.dialogWidth(72)
	iw := w - 4
	labW := 0
	for _, c := range m.cols {
		labW = maxInt(labW, width(clean(c.Name)))
	}
	labW = minInt(labW, 24)

	var body []string
	maxLines := maxInt(3, m.height-12)
	for i, c := range m.cols {
		if i >= maxLines {
			body = append(body, st.muted.Render(fmt.Sprintf("%s %d more columns", gl.Ellipsis, len(m.cols)-i)))
			break
		}
		p := m.rows[m.rowCur][i]
		vs := st.text
		if p == nil {
			vs = st.null
		}
		body = append(body, st.muted.Render(fit(clean(c.Name), labW))+"  "+vs.Render(fit(clean(cellText(p)), iw-labW-2)))
	}
	if m.statusKind == stErr && m.status != "" {
		body = append(body, "")
		body = append(body, m.dialogError(iw)...)
	}
	body = append(body, "", st.err.Render("Delete this row permanently?"))
	hints := keyHints("y", "delete", "n/esc", "cancel")
	return dialogBox("Delete row from "+m.cur.FullName(), hints, body, w, st.err)
}

func (m model) viewHelp() string {
	w := m.dialogWidth(66)
	k := func(key, desc string) string {
		return st.helpKey.Render(fit(key, 16)) + st.text.Render(desc)
	}
	h := func(s string) string { return st.accent.Render(s) }
	body := []string{
		h("Keys"),
		k("tab", "switch between table list and data"),
		k("t", "toggle dark / light theme"),
		k("z", "toggle zebra striping"),
		k("?", "this help"),
		k("q / ctrl+c", "quit"),
		k(gl.ArrowsUD+" j k", "move"),
		k("enter l", "open table"),
		k("/", "filter tables (esc clears)"),
		k("r", "refresh counts and sizes"),
		k("D", "show DDL of the table under the cursor"),
		k(gl.Arrows+" h j k l", "move cell cursor"),
		k("g G / 0 $", "first/last row, first/last column"),
		k("pgup pgdn", "one screen up/down"),
		k("< > , .", "previous / next page (100 rows)"),
		k("enter e", "edit cell (ctrl+n sets NULL)"),
		k("a / d", "add row / delete row"),
		k("/", "search all columns"),
		k("r", "reload page"),
		k("D", "show DDL (w saves it to a file)"),
		k("esc", "clear search, then back to tables"),
		"--------",
		h("SPDX-License-Identifier: BSD-2-Clause"),
		h("(c) javor.evstatiev@3pplus.at"),
	}
	// Drop lines from the end if the terminal is too short.
	if max := m.height - 6; len(body) > max && max > 0 {
		body = body[:max]
	}
	return dialogBox("Help/About", keyHints("esc", "close"), body, w, st.dialogB)
}

// ---------- DDL dialog ----------

// DDL dialog geometry: almost full screen. dialogBox adds 5 lines (border,
// blank, blank, hints, border); one more line shows the position/status.
func (m model) ddlDialogWidth() int { return maxInt(30, m.width-6) }
func (m model) ddlViewRows() int    { return maxInt(1, m.height-4-6) }
func (m model) ddlViewCols() int    { return maxInt(10, m.ddlDialogWidth()-4) }

func (m model) ddlMaxWidth() int {
	w := 0
	for _, l := range m.ddlLines {
		w = maxInt(w, width(expandTabs(l)))
	}
	return w
}

func expandTabs(s string) string { return strings.ReplaceAll(s, "\t", "    ") }

func (m model) viewDDL() string {
	w := m.ddlDialogWidth()
	cols := m.ddlViewCols()
	rows := m.ddlViewRows()

	// The literal state is carried over lines, so a multi-line comment
	// literal is coloured correctly even when scrolled into the middle.
	inLit := false
	for i := 0; i < m.ddlRow && i < len(m.ddlLines); i++ {
		_, inLit = highlightSQL(expandTabs(m.ddlLines[i]), inLit)
	}
	var body []string
	end := minInt(len(m.ddlLines), m.ddlRow+rows)
	for i := m.ddlRow; i < end; i++ {
		var hl string
		hl, inLit = highlightSQL(clean(expandTabs(m.ddlLines[i])), inLit)
		if m.ddlCol > 0 {
			hl = ansi.Cut(hl, m.ddlCol, m.ddlCol+cols)
		} else {
			hl = ansi.Truncate(hl, cols, "")
		}
		body = append(body, hl)
	}
	for len(body) < rows {
		body = append(body, "")
	}

	// Position line, or the status message (for example the saved path).
	pos := fmt.Sprintf("lines %d-%d of %d", m.ddlRow+1, end, len(m.ddlLines))
	if mw := m.ddlMaxWidth(); mw > cols {
		pos += fmt.Sprintf("  %s  col %d of %d", gl.Dot, m.ddlCol+1, mw)
	}
	status := st.muted.Render(pos)
	switch {
	case m.status != "" && m.statusKind == stOk:
		status = st.ok.Render(fit(clean(m.status), cols))
	case m.status != "" && m.statusKind == stErr:
		status = st.err.Render(fit(clean(m.status), cols))
	}
	body = append(body, status)

	hints := keyHints(gl.ArrowsUD, "scroll", "pgup pgdn", "page", "g G", "top/end", "←→", "sideways", "w", "save", "esc", "close")
	if gl.Arrows != "←→" {
		hints = keyHints(gl.ArrowsUD, "scroll", "pgup pgdn", "page", "g G", "top/end", "h l", "sideways", "w", "save", "esc", "close")
	}
	return dialogBox("DDL "+m.ddlRef.FullName(), hints, body, w, st.dialogB)
}

func (m model) viewSave() string {
	w := m.dialogWidth(maxInt(72, minInt(m.width-4, width(m.saveInput.Value())+8)))
	iw := w - 4
	ti := m.saveInput
	ti.Width = maxInt(1, iw-3)
	body := []string{
		st.muted.Render("Save the DDL of ") + st.text.Bold(true).Render(clean(m.ddlRef.FullName())) + st.muted.Render(" to:"),
		"",
		inputLine(ti.View(), iw),
	}
	hints := keyHints("enter", "save", "esc", "back")
	if m.saveConfirm {
		body = append(body, "", st.warn.Render("The file exists. Overwrite it? (y/n)"))
		hints = keyHints("y", "overwrite", "n/esc", "change name")
	} else if m.statusKind == stErr && m.status != "" {
		body = append(body, "")
		body = append(body, m.dialogError(iw)...)
	}
	return dialogBox("Save DDL", hints, body, w, st.dialogB)
}

// sqlKeywords are coloured in the DDL view. Only upper-case words are
// matched: the catalog functions write keywords in upper case and
// identifiers in lower case, so this needs no SQL parser.
var sqlKeywords = map[string]bool{}

func init() {
	for _, k := range strings.Fields(`CREATE TABLE UNLOGGED MATERIALIZED VIEW INDEX UNIQUE ON USING
		PRIMARY KEY FOREIGN REFERENCES CHECK CONSTRAINT EXCLUDE DEFAULT NOT NULL
		GENERATED ALWAYS BY AS IDENTITY STORED VIRTUAL COLLATE PARTITION OF FOR
		VALUES FROM TO IN WITH MODULUS REMAINDER INHERITS TRIGGER BEFORE AFTER
		INSTEAD INSERT UPDATE DELETE TRUNCATE OR EACH ROW STATEMENT EXECUTE
		FUNCTION PROCEDURE WHEN COMMENT IS COLUMN SELECT WHERE AND JOIN LEFT
		RIGHT INNER OUTER FULL CROSS GROUP ORDER HAVING LIMIT OFFSET UNION ALL
		DISTINCT CASE THEN ELSE END DATA NO MATCH SIMPLE ACTION CASCADE RESTRICT
		SET DEFERRABLE INITIALLY DEFERRED IMMEDIATE INCLUDE NULLS ASC DESC
		FIRST LAST RANGE LIST HASH MINVALUE MAXVALUE ONLY TRUE FALSE LIKE ILIKE
		BETWEEN EXISTS ANY INTERVAL CAST OVER WINDOW LATERAL VALID
		CURRENT_DATE CURRENT_TIMESTAMP CURRENT_TIME LOCALTIMESTAMP CURRENT_USER`) {
		sqlKeywords[k] = true
	}
}

// highlightSQL colours one line: keywords in the accent colour, '...'
// literals in the ok colour, -- comments muted. inLit says whether the line
// starts inside a string literal; the state at the end is returned.
func highlightSQL(line string, inLit bool) (string, bool) {
	var b strings.Builder
	rs := []rune(line)
	i := 0
	flushText := func(s string) { b.WriteString(st.text.Render(s)) }
	for i < len(rs) {
		switch {
		case inLit:
			j := i
			for j < len(rs) {
				if rs[j] == '\'' {
					if j+1 < len(rs) && rs[j+1] == '\'' {
						j += 2
						continue
					}
					j++
					inLit = false
					break
				}
				j++
			}
			b.WriteString(st.ok.Render(string(rs[i:j])))
			i = j
		case rs[i] == '\'':
			inLit = true
			b.WriteString(st.ok.Render("'"))
			i++
		case rs[i] == '-' && i+1 < len(rs) && rs[i+1] == '-':
			b.WriteString(st.muted.Render(string(rs[i:])))
			i = len(rs)
		case rs[i] == '"':
			j := i + 1
			for j < len(rs) && rs[j] != '"' {
				j++
			}
			j = minInt(j+1, len(rs))
			flushText(string(rs[i:j]))
			i = j
		case isWordRune(rs[i]):
			j := i
			for j < len(rs) && isWordRune(rs[j]) {
				j++
			}
			w := string(rs[i:j])
			if sqlKeywords[w] {
				b.WriteString(st.accent.Render(w))
			} else {
				flushText(w)
			}
			i = j
		default:
			j := i
			for j < len(rs) && !isWordRune(rs[j]) && rs[j] != '\'' && rs[j] != '"' &&
				!(rs[j] == '-' && j+1 < len(rs) && rs[j+1] == '-') {
				j++
			}
			flushText(string(rs[i:j]))
			i = j
		}
	}
	return b.String(), inLit
}

func isWordRune(r rune) bool {
	return r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
}

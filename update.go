package main

// Key handling and state changes.
//
// Input routing, in order:
//   1. Ctrl+C always quits.
//   2. An open dialog receives all keys.
//   3. The table filter, while being typed, receives all keys except
//      navigation keys.
//   4. Global keys (q, ?, Tab, t, z, D).
//   5. The focused pane.
//
// Only one database command runs at a time (pgx.Conn is not safe for
// concurrent use); m.loading guards this.

import (
	"os"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.fixScroll()
		m.fixTableScroll()
		return m, nil

	case connectedMsg:
		m.loading = false
		if msg.Err != nil {
			if m.conn == nil {
				m.err = msg.Err
				return m, tea.Quit
			}
			m.setStatus(stErr, "Refresh failed: "+msg.Err.Error())
			return m, nil
		}
		// Keep the cursor on the same table across refreshes.
		prev := ""
		if t, ok := m.cursorTable(); ok {
			prev = t.FullName()
		}
		if m.conn == nil {
			m.setStatus(stInfo, "")
		}
		m.conn = msg.Conn
		if cfg := m.conn.Config(); cfg != nil {
			m.dbUser = cfg.User
			m.dbHost = cfg.Host
			if cfg.Port != 0 && !strings.HasPrefix(cfg.Host, "/") {
				m.dbHost += ":" + strconv.Itoa(int(cfg.Port))
			}
		}
		m.tables = msg.Tables
		m.dbName, m.dbSize = msg.DBName, msg.DBSize
		m.server = msg.Server
		m.tableCursor = 0
		for i, ti := range m.visibleTables() {
			if m.tables[ti].FullName() == prev {
				m.tableCursor = i
			}
		}
		if len(m.tables) == 0 {
			m.setStatus(stInfo, "No accessible user tables in this database.")
		}
		m.fixTableScroll()
		return m, nil

	case tableLoadedMsg:
		m.loading = false
		if msg.Err != nil {
			m.setStatus(stErr, msg.Err.Error())
			return m, nil
		}
		if msg.Ref.FullName() != m.cur.FullName() {
			m.rowCur, m.colCur, m.rowOff, m.colOff = 0, 0, 0, 0
		}
		m.cur = msg.Ref
		m.loaded = true
		m.cols, m.pk, m.rows = msg.Cols, msg.PK, msg.Rows
		m.page, m.total = msg.Page, msg.Total
		m.rowCur = clamp(m.rowCur, 0, maxInt(0, len(m.rows)-1))
		m.colCur = clamp(m.colCur, 0, maxInt(0, len(m.cols)-1))
		m.fixScroll()
		return m, nil

	case ddlMsg:
		m.loading = false
		if msg.Err != nil {
			m.setStatus(stErr, "DDL failed: "+msg.Err.Error())
			return m, nil
		}
		m.ddlRef = msg.Ref
		m.ddlLines = strings.Split(strings.TrimRight(msg.Text, "\n"), "\n")
		m.ddlRow, m.ddlCol = 0, 0
		m.setStatus(stInfo, "")
		m.dialog = dlgDDL
		return m, nil

	case savedMsg:
		if msg.Err != nil {
			m.setStatus(stErr, "Save failed: "+msg.Err.Error())
			m.dialog = dlgSave
			m.saveConfirm = false
			return m, m.saveInput.Focus()
		}
		m.saveInput.Blur()
		m.dialog = dlgDDL
		m.setStatus(stOk, "Saved to "+msg.Path)
		return m, nil

	case opDoneMsg:
		m.loading = false
		if msg.Err != nil {
			// Keep the dialog open so the input is not lost.
			m.setStatus(stErr, "Failed: "+msg.Err.Error())
			return m, m.refocusDialog()
		}
		m.closeDialog()
		m.setStatus(stOk, msg.Info)
		return m.startLoad(m.reload())

	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			return m, tea.Quit
		}
		if m.dialog != dlgNone {
			return m.updateDialog(msg)
		}
		if m.focus == focusTables && m.filtering {
			return m.updateFilter(msg)
		}
		switch msg.String() {
		case "q":
			return m, tea.Quit
		case "?":
			m.dialog = dlgHelp
			return m, nil
		case "tab", "shift+tab":
			m.setStatus(stInfo, "")
			if m.focus == focusTables && m.loaded {
				m.focus = focusGrid
			} else {
				m.focus = focusTables
			}
			return m, nil
		case "t":
			m.toggleTheme()
			return m, nil
		case "z":
			m.zebra = !m.zebra
			return m, nil
		case "D":
			// Table pane: the table under the cursor. Grid: the open table.
			ref, ok := m.cur, m.loaded
			if m.focus == focusTables {
				ref, ok = m.cursorTable()
			}
			if !ok {
				return m, nil
			}
			m.setStatus(stInfo, "")
			return m.startLoad(fetchDDL(m.conn, m.server, m.dbName, ref))
		}
		if m.focus == focusTables {
			return m.updateTables(msg)
		}
		return m.updateGrid(msg)
	}

	// Non-key messages (cursor blink and similar) go to the active input.
	return m.forwardToInput(msg)
}

func (m *model) setStatus(k statusKind, s string) {
	m.statusKind, m.status = k, s
}

// startLoad runs a database command unless one is already running.
func (m model) startLoad(cmd tea.Cmd) (tea.Model, tea.Cmd) {
	if m.loading {
		m.setStatus(stInfo, "Busy, please wait…")
		return m, nil
	}
	m.loading = true
	return m, cmd
}

func (m *model) toggleTheme() {
	if st.pal.Name == "dark" {
		st = newStyles(lightPalette)
	} else {
		st = newStyles(darkPalette)
	}
	restyleInput(&m.input)
	restyleInput(&m.searchInput)
	restyleInput(&m.filterInput)
	restyleInput(&m.saveInput)
	for i := range m.form {
		restyleInput(&m.form[i])
	}
	m.setStatus(stInfo, "Theme: "+st.pal.Name)
}

// ---------- table pane ----------

// visibleTables returns indexes into m.tables that match the filter.
func (m model) visibleTables() []int {
	f := strings.ToLower(strings.TrimSpace(m.filterInput.Value()))
	out := make([]int, 0, len(m.tables))
	for i, t := range m.tables {
		if f == "" || strings.Contains(strings.ToLower(t.FullName()), f) {
			out = append(out, i)
		}
	}
	return out
}

func (m model) cursorTable() (tableRef, bool) {
	vis := m.visibleTables()
	if m.tableCursor < 0 || m.tableCursor >= len(vis) {
		return tableRef{}, false
	}
	return m.tables[vis[m.tableCursor]], true
}

func (m *model) moveTableCursor(delta int) {
	n := len(m.visibleTables())
	m.tableCursor = clamp(m.tableCursor+delta, 0, maxInt(0, n-1))
	m.fixTableScroll()
}

func (m model) updateTables(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "up", "k":
		m.moveTableCursor(-1)
	case "down", "j":
		m.moveTableCursor(1)
	case "pgup":
		m.moveTableCursor(-m.tableListRows())
	case "pgdown":
		m.moveTableCursor(m.tableListRows())
	case "home", "g":
		m.moveTableCursor(-len(m.tables))
	case "end", "G":
		m.moveTableCursor(len(m.tables))
	case "/":
		m.filtering = true
		return m, m.filterInput.Focus()
	case "esc":
		if m.filterInput.Value() != "" {
			m.filterInput.SetValue("")
			m.tableCursor = 0
			m.fixTableScroll()
		}
	case "r":
		m.setStatus(stInfo, "")
		return m.startLoad(refreshTables(m.conn))
	case "enter", "right", "l":
		t, ok := m.cursorTable()
		if !ok {
			return m, nil
		}
		if m.loaded && t.FullName() == m.cur.FullName() {
			m.focus = focusGrid
			return m, nil
		}
		if m.loading {
			m.setStatus(stInfo, "Busy, please wait…")
			return m, nil
		}
		m.cur = t
		m.rowCur, m.colCur, m.rowOff, m.colOff = 0, 0, 0, 0
		m.page, m.search = 0, ""
		m.setStatus(stInfo, "")
		m.focus = focusGrid
		return m.startLoad(m.reload())
	}
	return m, nil
}

func (m model) updateFilter(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "esc":
		m.filtering = false
		m.filterInput.Blur()
		m.filterInput.SetValue("")
		m.tableCursor = 0
		m.fixTableScroll()
		return m, nil
	case "enter", "tab":
		m.filtering = false
		m.filterInput.Blur()
		if k.String() == "enter" && len(m.visibleTables()) == 1 {
			return m.updateTables(k)
		}
		return m, nil
	case "up", "down", "pgup", "pgdown":
		return m.updateTables(k)
	}
	var cmd tea.Cmd
	before := m.filterInput.Value()
	m.filterInput, cmd = m.filterInput.Update(k)
	if m.filterInput.Value() != before {
		m.tableCursor = 0
		m.tableOff = 0
	}
	return m, cmd
}

// ---------- grid pane ----------

func (m model) updateGrid(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if !m.loaded {
		return m, nil
	}
	lastRow := maxInt(0, len(m.rows)-1)
	lastCol := maxInt(0, len(m.cols)-1)
	m.setStatus(stInfo, "")

	switch k.String() {
	case "enter", "e", "a", "d":
		if m.cur.matview() {
			m.setStatus(stErr, "Materialized view is read-only.")
			return m, nil
		}
		if !m.cur.Populated {
			return m, nil
		}
	}

	switch k.String() {
	case "esc":
		if m.search != "" {
			m.search, m.page = "", 0
			m.rowCur, m.rowOff = 0, 0
			return m.startLoad(m.reload())
		}
		m.focus = focusTables
		return m.startLoad(refreshTables(m.conn))

	case "up", "k":
		m.rowCur = clamp(m.rowCur-1, 0, lastRow)
	case "down", "j":
		m.rowCur = clamp(m.rowCur+1, 0, lastRow)
	case "pgup":
		m.rowCur = clamp(m.rowCur-m.visibleRows(), 0, lastRow)
	case "pgdown":
		m.rowCur = clamp(m.rowCur+m.visibleRows(), 0, lastRow)
	case "g":
		m.rowCur = 0
	case "G":
		m.rowCur = lastRow
	case "left", "h":
		m.colCur = clamp(m.colCur-1, 0, lastCol)
	case "right", "l":
		m.colCur = clamp(m.colCur+1, 0, lastCol)
	case "home", "0":
		m.colCur = 0
	case "end", "$":
		m.colCur = lastCol

	case ">", ".":
		if m.page+1 >= m.totalPages() {
			m.setStatus(stInfo, "Already on the last page.")
			return m, nil
		}
		m.page++
		m.rowCur, m.rowOff = 0, 0
		return m.startLoad(m.reload())

	case "<", ",":
		if m.page == 0 {
			m.setStatus(stInfo, "Already on the first page.")
			return m, nil
		}
		m.page--
		m.rowCur, m.rowOff = 0, 0
		return m.startLoad(m.reload())

	case "/":
		m.searchInput.SetValue(m.search)
		m.searchInput.CursorEnd()
		m.setStatus(stInfo, "")
		m.dialog = dlgSearch
		return m, m.searchInput.Focus()

	case "r":
		return m.startLoad(m.reload())

	case "enter", "e":
		if len(m.rows) == 0 {
			m.setStatus(stInfo, "No rows to edit. Press a to add one.")
			return m, nil
		}
		if len(m.pk) == 0 {
			m.setStatus(stErr, "Table has no primary key: editing is disabled.")
			return m, nil
		}
		if m.cols[m.colCur].ReadOnly {
			m.setStatus(stErr, "Column is GENERATED ALWAYS and cannot be edited.")
			return m, nil
		}
		val := ""
		if p := m.rows[m.rowCur][m.colCur]; p != nil {
			val = *p
		}
		m.input.SetValue(val)
		m.input.CursorEnd()
		m.setStatus(stInfo, "")
		m.dialog = dlgEdit
		return m, m.input.Focus()

	case "a":
		m.form, m.formCols, m.formIdx = nil, nil, 0
		for i, c := range m.cols {
			if c.ReadOnly {
				continue
			}
			ph := "empty = NULL"
			if c.Auto {
				ph = "empty = default"
			}
			m.form = append(m.form, newInput(1000, ph))
			m.formCols = append(m.formCols, i)
		}
		m.setStatus(stInfo, "")
		m.dialog = dlgInsert
		if len(m.form) > 0 {
			return m, m.form[0].Focus()
		}
		return m, nil

	case "d":
		if len(m.rows) == 0 {
			return m, nil
		}
		if len(m.pk) == 0 {
			m.setStatus(stErr, "Table has no primary key: deleting is disabled.")
			return m, nil
		}
		m.setStatus(stInfo, "")
		m.dialog = dlgConfirm
		return m, nil

	default:
		return m, nil
	}

	m.fixScroll()
	return m, nil
}

// ---------- dialogs ----------

func (m *model) closeDialog() {
	m.dialog = dlgNone
	m.input.Blur()
	m.searchInput.Blur()
	m.saveInput.Blur()
	for i := range m.form {
		m.form[i].Blur()
	}
}

// refocusDialog restores input focus after a failed save.
func (m model) refocusDialog() tea.Cmd {
	switch m.dialog {
	case dlgEdit:
		return m.input.Focus()
	case dlgInsert:
		if len(m.form) > 0 {
			return m.form[m.formIdx].Focus()
		}
	}
	return nil
}

func (m model) updateDialog(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch m.dialog {
	case dlgHelp:
		switch k.String() {
		case "esc", "?", "q", "enter":
			m.dialog = dlgNone
		}
		return m, nil

	case dlgDDL:
		return m.updateDDL(k)

	case dlgSave:
		return m.updateSave(k)

	case dlgSearch:
		switch k.String() {
		case "esc":
			m.closeDialog()
			return m, nil
		case "enter":
			m.search = strings.TrimSpace(m.searchInput.Value())
			m.closeDialog()
			m.page = 0
			m.rowCur, m.rowOff = 0, 0
			return m.startLoad(m.reload())
		}
		var cmd tea.Cmd
		m.searchInput, cmd = m.searchInput.Update(k)
		return m, cmd

	case dlgEdit:
		switch k.String() {
		case "esc":
			m.closeDialog()
			return m, nil
		case "enter":
			v := m.input.Value()
			return m.startLoad(updateCell(m.conn, m.cur, m.cols, m.pk, m.rows[m.rowCur], m.colCur, &v))
		case "ctrl+n":
			return m.startLoad(updateCell(m.conn, m.cur, m.cols, m.pk, m.rows[m.rowCur], m.colCur, nil))
		}
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(k)
		return m, cmd

	case dlgInsert:
		switch k.String() {
		case "esc":
			m.closeDialog()
			return m, nil
		case "ctrl+s":
			return m.submitInsert()
		case "enter":
			if len(m.form) == 0 || m.formIdx == len(m.form)-1 {
				return m.submitInsert()
			}
			return m.moveForm(1)
		case "tab", "down":
			return m.moveForm(1)
		case "shift+tab", "up":
			return m.moveForm(-1)
		}
		if len(m.form) == 0 {
			return m, nil
		}
		var cmd tea.Cmd
		m.form[m.formIdx], cmd = m.form[m.formIdx].Update(k)
		return m, cmd

	case dlgConfirm:
		switch k.String() {
		case "y", "Y":
			return m.startLoad(deleteRow(m.conn, m.cur, m.cols, m.pk, m.rows[m.rowCur]))
		case "n", "N", "esc", "q":
			m.closeDialog()
		}
		return m, nil
	}
	return m, nil
}

func (m model) submitInsert() (tea.Model, tea.Cmd) {
	var names, values []string
	for i, ci := range m.formCols {
		if v := m.form[i].Value(); v != "" {
			names = append(names, m.cols[ci].Name)
			values = append(values, v)
		}
	}
	return m.startLoad(insertRow(m.conn, m.cur, names, values))
}

func (m model) moveForm(delta int) (tea.Model, tea.Cmd) {
	if len(m.form) == 0 {
		return m, nil
	}
	m.form[m.formIdx].Blur()
	m.formIdx = clamp(m.formIdx+delta, 0, len(m.form)-1)
	return m, m.form[m.formIdx].Focus()
}

// forwardToInput passes non-key messages (for example cursor blinking) to
// whichever text input currently has focus.
func (m model) forwardToInput(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	var ti *textinput.Model
	switch {
	case m.dialog == dlgEdit:
		ti = &m.input
	case m.dialog == dlgSearch:
		ti = &m.searchInput
	case m.dialog == dlgSave:
		ti = &m.saveInput
	case m.dialog == dlgInsert && len(m.form) > 0:
		ti = &m.form[m.formIdx]
	case m.filtering:
		ti = &m.filterInput
	default:
		return m, nil
	}
	*ti, cmd = ti.Update(msg)
	return m, cmd
}

// ---------- DDL dialog ----------

func (m model) updateDDL(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	page := maxInt(1, m.ddlViewRows())
	last := maxInt(0, len(m.ddlLines)-page)
	if k.String() != "w" {
		m.setStatus(stInfo, "") // the "Saved to" message gives way to the position line
	}
	switch k.String() {
	case "esc", "q", "D":
		m.dialog = dlgNone
		m.setStatus(stInfo, "")
		return m, nil
	case "up", "k":
		m.ddlRow--
	case "down", "j":
		m.ddlRow++
	case "pgup":
		m.ddlRow -= page
	case "pgdown", " ":
		m.ddlRow += page
	case "home", "g":
		m.ddlRow = 0
	case "end", "G":
		m.ddlRow = last
	case "left", "h":
		m.ddlCol -= 8
	case "right", "l":
		m.ddlCol += 8
	case "0":
		m.ddlCol = 0
	case "w":
		m.saveInput.SetValue(defaultDDLPath(m.dbName, m.ddlRef))
		m.saveInput.CursorEnd()
		m.saveConfirm = false
		m.setStatus(stInfo, "")
		m.dialog = dlgSave
		return m, m.saveInput.Focus()
	}
	m.ddlRow = clamp(m.ddlRow, 0, last)
	m.ddlCol = clamp(m.ddlCol, 0, maxInt(0, m.ddlMaxWidth()-m.ddlViewCols()))
	return m, nil
}

func (m model) updateSave(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.saveConfirm {
		switch k.String() {
		case "y", "Y":
			m.saveConfirm = false
			return m, saveDDL(expandPath(m.saveInput.Value()), m.ddlText())
		case "n", "N", "esc":
			m.saveConfirm = false
			m.setStatus(stInfo, "")
			return m, m.saveInput.Focus()
		}
		return m, nil
	}
	switch k.String() {
	case "esc":
		m.saveInput.Blur()
		m.setStatus(stInfo, "")
		m.dialog = dlgDDL
		return m, nil
	case "enter":
		path := expandPath(m.saveInput.Value())
		if path == "" {
			m.setStatus(stErr, "Please enter a file name.")
			return m, nil
		}
		if st, err := os.Stat(path); err == nil && st.IsDir() {
			m.setStatus(stErr, "That is a directory; please add a file name.")
			return m, nil
		}
		if fileExists(path) {
			m.saveConfirm = true
			m.saveInput.Blur()
			return m, nil
		}
		return m, saveDDL(path, m.ddlText())
	}
	var cmd tea.Cmd
	m.saveInput, cmd = m.saveInput.Update(k)
	return m, cmd
}

func (m model) ddlText() string { return strings.Join(m.ddlLines, "\n") + "\n" }

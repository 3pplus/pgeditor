package main

// pgeditor: a keyboard-driven terminal editor for PostgreSQL tables.
//
// File layout:
//   main.go     types, model, command-line options, start-up
//   update.go   key handling and state changes (Bubble Tea Update)
//   view.go     layout and rendering (Bubble Tea View)
//   theme.go    colour palettes, styles and glyph sets
//   text.go     width-safe text helpers and the dialog overlay
//   database.go SQL for listing, loading and editing
//   ddl.go      DDL reconstruction from the catalog, and saving it
//
// Design decisions are recorded in DESIGN.md.

import (
	_ "embed"
	"fmt"
	"os"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/jackc/pgx/v5"
)

//go:embed VERSION
var versionFile string

var version = strings.TrimSpace(versionFile)

const pageSize = 100

type tableRef struct {
	Schema    string
	Name      string
	Kind      string // pg_class.relkind: r table, p partitioned table, m materialized view
	Populated bool   // false only for a materialized view created WITH NO DATA
	Rows      int64  // -1 = unknown
	Approx    bool   // true = planner estimate
	Size      string // total size incl. indexes
}

// matview reports whether the relation is a materialized view. Materialized
// views are strictly read-only in pgeditor (no edit, add, delete or refresh).
func (t tableRef) matview() bool { return t.Kind == "m" }

func (t tableRef) FullName() string { return t.Schema + "." + t.Name }

type colInfo struct {
	Name        string
	Type        string // pg_type.typname, for example int4, text, timestamptz
	TypeDisplay string // format_type(), for example "character varying(50)"
	Auto        bool
	ReadOnly    bool
}

// numeric reports whether values of this column are right-aligned.
func (c colInfo) numeric() bool {
	switch c.Type {
	case "int2", "int4", "int8", "numeric", "float4", "float8", "money", "oid":
		return true
	}
	return false
}

type focusPane int

const (
	focusTables focusPane = iota
	focusGrid
)

type dialogKind int

const (
	dlgNone dialogKind = iota
	dlgEdit
	dlgInsert
	dlgConfirm
	dlgSearch
	dlgHelp
	dlgDDL
	dlgSave
)

type statusKind int

const (
	stInfo statusKind = iota
	stOk
	stErr
)

type model struct {
	conn       *pgx.Conn
	connString string
	width      int
	height     int
	err        error // fatal connection error, printed after exit

	status     string
	statusKind statusKind
	loading    bool

	// options
	themeName string // auto, dark, light (as requested)
	zebra     bool

	dbName string
	dbSize string
	dbUser string
	dbHost string
	server serverInfo

	// table pane
	focus       focusPane
	tables      []tableRef
	tableCursor int // index into visibleTables()
	tableOff    int
	filtering   bool
	filterInput textinput.Model

	// grid pane
	loaded bool // a table has been opened
	cur    tableRef
	cols   []colInfo
	pk     []string
	rows   [][]*string
	rowCur int
	colCur int
	rowOff int
	colOff int
	page   int
	total  int
	search string

	// dialogs
	dialog      dialogKind
	input       textinput.Model
	searchInput textinput.Model
	form        []textinput.Model
	formCols    []int
	formIdx     int

	// DDL dialog and save dialog
	ddlRef      tableRef
	ddlLines    []string
	ddlRow      int // first visible line
	ddlCol      int // horizontal scroll in cells
	saveInput   textinput.Model
	saveConfirm bool // file exists: waiting for y/n
}

type connectedMsg struct {
	Conn   *pgx.Conn
	Tables []tableRef
	DBName string
	DBSize string
	Server serverInfo
	Err    error
}

type ddlMsg struct {
	Ref  tableRef
	Text string
	Err  error
}

type savedMsg struct {
	Path string
	Err  error
}

type tableLoadedMsg struct {
	Ref   tableRef
	Cols  []colInfo
	PK    []string
	Rows  [][]*string
	Page  int
	Total int
	Err   error
}

type opDoneMsg struct {
	Info string
	Err  error
}

type options struct {
	conn    string
	theme   string
	ascii   bool
	noZebra bool
}

const usage = `pgeditor - terminal editor for PostgreSQL tables

Usage:
  pgeditor [options] [connection-string]

Options:
  --theme auto|dark|light   colour theme (default auto, or $PGEDITOR_THEME)
  --ascii                   draw borders and markers with ASCII only
  --no-zebra                start without zebra striping (toggle with z)
  -v, --version             print version and exit
  -h, --help                show this help

Connection string examples:
  "postgres://user@localhost:5432/appdb?sslmode=disable"
  "host=localhost dbname=appdb user=appuser"
Without a connection string, PG* environment variables and ~/.pgpass apply.
Valid sslmode values: disable, allow, prefer, require, verify-ca, verify-full.
`

// parseArgs accepts options before or after the connection string.
func parseArgs(args []string) (options, error) {
	o := options{theme: os.Getenv("PGEDITOR_THEME")}
	if o.theme == "" {
		o.theme = "auto"
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-v" || a == "--version":
			fmt.Println("pgeditor", version)
			os.Exit(0)
		case a == "-h" || a == "--help":
			fmt.Print(usage)
			os.Exit(0)
		case a == "--ascii":
			o.ascii = true
		case a == "--no-zebra":
			o.noZebra = true
		case a == "--theme" || a == "-t":
			if i+1 >= len(args) {
				return o, fmt.Errorf("%s needs a value: auto, dark or light", a)
			}
			i++
			o.theme = args[i]
		case strings.HasPrefix(a, "--theme="):
			o.theme = strings.TrimPrefix(a, "--theme=")
		case strings.HasPrefix(a, "-") && len(a) > 1:
			return o, fmt.Errorf("unknown option %s (see --help)", a)
		default:
			if o.conn != "" {
				return o, fmt.Errorf("more than one connection string given")
			}
			o.conn = a
		}
	}
	switch strings.ToLower(o.theme) {
	case "auto", "dark", "light":
	default:
		return o, fmt.Errorf("invalid theme %q: use auto, dark or light", o.theme)
	}
	return o, nil
}

func main() {
	opts, err := parseArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(2)
	}

	if opts.ascii {
		gl = asciiGlyphs
	}
	// Resolve the theme before Bubble Tea takes over the terminal, because
	// "auto" may query the terminal for its background colour.
	st = newStyles(resolveTheme(opts.theme))

	m := model{
		connString: opts.conn,
		themeName:  opts.theme,
		zebra:      !opts.noZebra,
		loading:    true,
		status:     "Connecting…",
	}
	m.input = newInput(1000, "")
	m.searchInput = newInput(200, "text to find in any column")
	m.filterInput = newInput(100, "filter tables")
	m.saveInput = newInput(400, "file name")

	final, err := tea.NewProgram(m, tea.WithAltScreen()).Run()
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	if fm, ok := final.(model); ok && fm.err != nil {
		fmt.Fprintln(os.Stderr, "connection error:", fm.err)
		os.Exit(1)
	}
}

// newInput creates a text input styled with the active theme.
func newInput(limit int, placeholder string) textinput.Model {
	ti := textinput.New()
	ti.CharLimit = limit
	ti.Placeholder = placeholder
	ti.Prompt = ""
	restyleInput(&ti)
	return ti
}

func restyleInput(ti *textinput.Model) {
	ti.TextStyle = st.inputText
	ti.PlaceholderStyle = st.faint
	ti.Cursor.Style = st.accent
}

func (m model) Init() tea.Cmd {
	return connect(m.connString)
}

func (m model) reload() tea.Cmd {
	return loadTable(m.conn, m.server, m.cur, m.page, m.search)
}

func (m model) totalPages() int {
	if m.total == 0 {
		return 1
	}
	return (m.total + pageSize - 1) / pageSize
}

// ---------- small helpers ----------

func formatCount(t tableRef) string {
	if !t.Populated {
		return "no data"
	}
	if t.Rows < 0 {
		return "?"
	}
	s := groupInt(t.Rows)
	if t.Approx {
		return "~" + s
	}
	return s
}

func groupInt(n int64) string {
	s := fmt.Sprintf("%d", n)
	var out []byte
	for i := 0; i < len(s); i++ {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, s[i])
	}
	return string(out)
}

func cellText(p *string) string {
	if p == nil {
		return "NULL"
	}
	return *p
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

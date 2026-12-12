package main

// Theme, colour palette and glyph set.
//
// All colours used anywhere in the UI come from a palette defined here, so a
// new theme only needs a new palette value. Colours are given as hex values;
// Lip Gloss downsamples them automatically for 256-colour and 16-colour
// terminals (for example tmux without truecolor support).
//
// See DESIGN.md, sections "Theme" and "Glyphs and character width".

import (
	"os"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

type palette struct {
	Name string

	Fg      string // normal text
	Muted   string // secondary text (hints, schema names, counts)
	Faint   string // very low emphasis (dimmed background behind dialogs)
	Border  string // unfocused pane border and grid separators
	Focus   string // focused pane border
	Accent  string // headings, header bar badge, key names in help
	OnAcc   string // text drawn on top of Accent
	BarBg   string // header bar and status bar background
	RowBg   string // selected row background
	CellBg  string // selected cell background
	CellFg  string // selected cell text
	Zebra   string // background of every second grid row
	DialogB string // dialog border
	Null    string // NULL values
	Ok      string // success messages
	Warn    string // warnings
	Err     string // errors
}

// Neutral blue/grey palettes, close to the GitHub "dimmed" and "light" schemes.
var darkPalette = palette{
	Name:    "dark",
	Fg:      "#c9d1d9",
	Muted:   "#8b949e",
	Faint:   "#484f58",
	Border:  "#30363d",
	Focus:   "#58a6ff",
	Accent:  "#58a6ff",
	OnAcc:   "#0d1117",
	BarBg:   "#161b22",
	RowBg:   "#1f2a37",
	CellBg:  "#1f6feb",
	CellFg:  "#ffffff",
	Zebra:   "#161b22",
	DialogB: "#58a6ff",
	Null:    "#6e7681",
	Ok:      "#3fb950",
	Warn:    "#d29922",
	Err:     "#f85149",
}

var lightPalette = palette{
	Name:    "light",
	Fg:      "#24292f",
	Muted:   "#57606a",
	Faint:   "#afb8c1",
	Border:  "#d0d7de",
	Focus:   "#0969da",
	Accent:  "#0969da",
	OnAcc:   "#ffffff",
	BarBg:   "#eaeef2",
	RowBg:   "#ddf4ff",
	CellBg:  "#0969da",
	CellFg:  "#ffffff",
	Zebra:   "#f6f8fa",
	DialogB: "#0969da",
	Null:    "#8c959f",
	Ok:      "#1a7f37",
	Warn:    "#9a6700",
	Err:     "#cf222e",
}

// styles holds every Lip Gloss style built from the active palette.
type styles struct {
	pal palette

	text, muted, faint, accent, null lipgloss.Style
	ok, warn, err                    lipgloss.Style
	bar, badge, barText              lipgloss.Style
	border, focusBorder, dialogB     lipgloss.Style
	header                           lipgloss.Style
	row, rowSel, cellSel, zebra      lipgloss.Style
	helpKey, helpDesc                lipgloss.Style
	inputPrompt, inputText           lipgloss.Style
}

func newStyles(p palette) styles {
	c := func(s string) lipgloss.Color { return lipgloss.Color(s) }
	fg := func(s string) lipgloss.Style { return lipgloss.NewStyle().Foreground(c(s)) }
	return styles{
		pal:         p,
		text:        fg(p.Fg),
		muted:       fg(p.Muted),
		faint:       fg(p.Faint),
		accent:      fg(p.Accent).Bold(true),
		null:        fg(p.Null).Italic(true),
		ok:          fg(p.Ok),
		warn:        fg(p.Warn),
		err:         fg(p.Err).Bold(true),
		bar:         lipgloss.NewStyle().Background(c(p.BarBg)).Foreground(c(p.Muted)),
		badge:       lipgloss.NewStyle().Background(c(p.Accent)).Foreground(c(p.OnAcc)).Bold(true),
		barText:     lipgloss.NewStyle().Background(c(p.BarBg)).Foreground(c(p.Fg)),
		border:      fg(p.Border),
		focusBorder: fg(p.Focus),
		dialogB:     fg(p.DialogB),
		header:      fg(p.Accent).Bold(true),
		row:         fg(p.Fg),
		rowSel:      lipgloss.NewStyle().Background(c(p.RowBg)).Foreground(c(p.Fg)),
		cellSel:     lipgloss.NewStyle().Background(c(p.CellBg)).Foreground(c(p.CellFg)).Bold(true),
		zebra:       lipgloss.NewStyle().Background(c(p.Zebra)).Foreground(c(p.Fg)),
		helpKey:     fg(p.Accent).Bold(true),
		helpDesc:    fg(p.Muted),
		inputPrompt: fg(p.Accent),
		inputText:   fg(p.Fg),
	}
}

// st is the active style set. It is replaced when the theme is toggled.
var st = newStyles(darkPalette)

// resolveTheme turns "auto", "dark" or "light" into a palette.
//
// "auto" uses, in this order: the COLORFGBG environment variable (set by
// some terminals), then an OSC 11 background query via Lip Gloss. The query
// is skipped by the library inside tmux/screen and when output is not a
// terminal; in those cases "dark" is assumed. Use --theme light or
// PGEDITOR_THEME=light to override.
func resolveTheme(name string) palette {
	switch strings.ToLower(name) {
	case "light":
		return lightPalette
	case "dark":
		return darkPalette
	}
	if v := os.Getenv("COLORFGBG"); v != "" {
		parts := strings.Split(v, ";")
		if bg, err := strconv.Atoi(parts[len(parts)-1]); err == nil {
			// 7 (white) and 9-15 (bright colours) are light backgrounds.
			if bg == 7 || (bg >= 9 && bg <= 15) {
				return lightPalette
			}
			return darkPalette
		}
	}
	if lipgloss.HasDarkBackground() {
		return darkPalette
	}
	return lightPalette
}

// glyphs holds all non-ASCII characters drawn by the UI itself (cell data is
// not affected). Only characters that every common terminal renders exactly
// one cell wide are used; see DESIGN.md.
type glyphs struct {
	H, V, TL, TR, BL, BR string // pane borders
	Cross, TDown         string // grid header separator
	ColSep               string // separator between grid columns
	Ellipsis             string // truncation marker
	Newline              string // shown in place of line breaks in cells
	Dot                  string // separator in header and status bars
	Up, Down             string // scroll hints
	Arrows, ArrowsUD     string // key hints for arrow keys
}

var unicodeGlyphs = glyphs{
	H: "─", V: "│", TL: "╭", TR: "╮", BL: "╰", BR: "╯",
	Cross: "┼", TDown: "┬",
	ColSep:   "│",
	Ellipsis: "…",
	Newline:  "↵",
	Dot:      "·",
	Up:       "↑", Down: "↓",
	Arrows: "←↑↓→", ArrowsUD: "↑↓",
}

var asciiGlyphs = glyphs{
	H: "-", V: "|", TL: "+", TR: "+", BL: "+", BR: "+",
	Cross: "+", TDown: "+",
	ColSep:   "|",
	Ellipsis: "~",
	Newline:  "/",
	Dot:      "-",
	Up:       "^", Down: "v",
	Arrows: "arrows", ArrowsUD: "up/down",
}

var gl = unicodeGlyphs

# pgeditor design notes

This file records UI and architecture decisions and the reasons behind them, for future developers and AI coding agents. When you change one of these behaviours, update the matching section here.

Version covered: **0.2.0**

## 1. Goals for 0.2.0

The 0.1 interface had four problems reported by the user:

1. The selected row shifted one column to the right, breaking the grid.
2. Colours were hard-coded 256-colour values (pink, purple) that ignored the terminal theme.
3. Selection was shown by inverting colours (`Reverse(true)`), which looked harsh and inconsistent between the table list and the grid.
4. The overall layout (one full page per screen, no borders or status bar) looked dated.

Target terminals: GNOME Terminal, tmux, Windows Terminal (including WSL).

## 2. Root cause of the row shift

0.1 drew a `▶` marker in front of the selected row and two spaces in front of other rows. U+25B6 is an emoji-capable character with "ambiguous" East Asian width. Windows Terminal, recent VTE (GNOME Terminal) and some fonts render it two cells wide, so the selected row was one cell wider than the others.

A second, related bug: column widths were measured with rune counts (`len([]rune(s))`), so East Asian text and emoji (two cells each) also broke alignment.

**Decisions**

- No marker glyph in front of rows. Selection is shown only with background colour (section 4).
- All on-screen widths are measured in terminal cells with `ansi.StringWidth` (`text.go: width`), and truncation uses `ansi.Truncate`. Never use `len()` or rune counts for layout.
- Every frame line is padded to exactly the terminal width (`padLine`), so a miscalculation in one place cannot shift later lines.

## 3. Glyphs and character width

The UI only uses characters that every target terminal draws one cell wide in its default configuration: rounded box drawing (`╭╮╰╯─│┼`), `…`, `·`, `↵`, `↑↓←→`. None of these have an emoji presentation. Characters with emoji variants (`▶`, `✔`, `⚠`, `↔` and similar) are deliberately avoided.

Box-drawing characters are still "ambiguous width". If a terminal is configured to draw ambiguous characters wide (GNOME Terminal: Preferences → Compatibility → Ambiguous-width characters), borders misalign. For that case and for very limited terminals, `--ascii` switches every UI glyph to ASCII (`theme.go: asciiGlyphs`). Cell data is never altered by this switch.

All UI glyphs live in the `glyphs` struct in `theme.go`; do not hard-code new symbols in `view.go`.

## 4. Selection and highlighting

| Element | Style | Reason |
|---|---|---|
| Selected grid row | Subtle full-width background (`RowBg`) | Shows the row without changing any widths. |
| Selected cell (grid focused) | Accent background (`CellBg`) with white bold text, including the one-space padding on each side | Reads as a "pill"; clearer than inversion and independent of the cell's own colours. |
| Selected cell (grid not focused) | Bold only | Keeps the position visible without suggesting it has focus. |
| Current column header | Underlined name (text only, not the padding) | Shows the column even when the cursor row is scrolled away. |
| Table list cursor | `RowBg` background, bold name when the list is focused; zebra background when not focused | Same visual language as the grid. |
| Open table in the list | Accent-coloured name | Shows which table the grid displays. |

Inversion (`Reverse`) is not used anywhere.

## 5. Theme

- One `palette` struct (`theme.go`) holds every colour; `newStyles` builds all Lip Gloss styles from it. Adding a theme means adding a palette value.
- Two palettes: neutral blue/grey `dark` and `light`, close to GitHub's dimmed and light schemes. Colours are hex; Lip Gloss downsamples them for 256- and 16-colour terminals (for example tmux without truecolor).
- `--theme auto|dark|light`, default `auto`, overridable with `PGEDITOR_THEME`.
- `auto` checks `COLORFGBG` first, then asks the terminal for its background colour (OSC 11, via `lipgloss.HasDarkBackground`). This runs **before** Bubble Tea starts, because the reply arrives on stdin. The library does not query inside tmux/screen; then `dark` is assumed. That is why `PGEDITOR_THEME` exists.
- `t` toggles dark/light at runtime. Text inputs are restyled at the same time (`restyleInput`), because they copy their styles on creation.

## 6. Layout

```
header bar   pgeditor 0.2.0 | database | size · tables · user@host:port | theme
body         ╭ Tables ╮╭ schema.table  search "x" ───────────────╮
             │ list   ││ grid                                     │
             ╰ n/m ───╯╰──────────────────────── cols 3-7 of 12 ─╯
status bar   MODE | row / column (type) / page / search / read-only | message
key hints    context-dependent short key list (? for full help)
```

- **Two panes** (requested). Tab switches focus; the focused pane has an accent border and title. The sidebar width follows the longest `schema.table` plus its row count, limited to 22-48 columns and at most 40 % of the terminal.
- **Pane borders are drawn by hand** (`view.go: box`) instead of Lip Gloss borders, because Lip Gloss 1.x cannot put titles or footers into a border, and hand-drawing keeps exact control of widths.
- **Grid columns**: width = longest value on the current page, clamped to 3-32 cells; one space of padding on each side; `│` separators. Numeric types (`int2/4/8`, `numeric`, `float4/8`, `money`, `oid`) are right-aligned, using `udt_name` from `information_schema.columns`.
- **Zebra striping** on odd rows (`Zebra` background), on by default, `z` toggles, `--no-zebra` starts without it.
- **NULL** is drawn as italic, dimmed `NULL`, so it is distinguishable from the text "NULL" in most cases.
- **Status bar**: the message (green for success, red for errors) has priority; the info text is shortened first when space is short. Messages are cleared on the next grid key or pane switch.
- Minimum terminal size 40×10; below that a short notice is shown instead of a broken layout.

## 7. Dialogs as overlays

Edit, add row, delete confirmation, search and help are drawn as centred dialogs over the normal frame (`text.go: overlay`).

- Lip Gloss 1.x has no layer compositing. `overlay` strips the styling of the background lines, draws them faint, and splices the dialog in using `ansi.Truncate` / `ansi.TruncateLeft`. Stripping avoids colour bleeding at the cut points and also gives the usual "dimmed background" modal look. If a wide character straddles a cut point, `padLine` restores the exact width.
- Dialog key hints are part of the dialog; the bottom key-hint line is empty while a dialog is open.
- When a save fails, the dialog stays open and shows the database error (wrapped, up to four lines), so the user does not lose their input.
- The add-row form scrolls when a table has more columns than fit on screen; each field shows the column name and type.
- The delete dialog has a red border and title, to separate it visually from harmless dialogs.

## 8. Input routing (update.go)

Order: Ctrl+C → open dialog → table filter while typing → global keys (`q ? Tab t z`) → focused pane. Keeping one fixed order prevents keys like `q` or `t` from firing while the user types into an input.

## 9. One database command at a time

`pgx.Conn` is not safe for concurrent use, and Bubble Tea runs commands in goroutines. `model.loading` is set when a database command starts and cleared when its result message arrives; `startLoad` refuses new commands meanwhile ("Busy, please wait…"). Without this, quickly opening two tables could fail with "conn busy".

## 10. Display safety

`text.go: clean` replaces control characters (including ESC, C1 controls and DEL) in database values with `?`, maps newlines to `↵` and tabs to a space. Without this, a value such as `\x1b[31m` would change the terminal state and could break the layout. Cell text always goes through `clean` before measuring or drawing.

## 11. Error output on exit

A failed initial connection sets `model.err` and quits. `main` reads the final model returned by `Program.Run` and prints the error to stderr with exit code 1. (Before 0.1.1 the error disappeared with the alternate screen and the program exited with 0.)

## 12. Testing done for 0.2.0

Against PostgreSQL 18 with tables in several schemas (including a quoted schema name with a space), East Asian text, emoji, multi-line values, `NULL`s, a 150,000-row table, a table without primary key and a value with an embedded escape sequence:

- Rendering checked in xterm (dark and light background), inside tmux, at 120×32 and 70×18, with and without `--ascii`.
- Edit, set `NULL`, invalid input (dialog keeps the error), insert, delete, search, paging, table filter, theme toggle.
- Cross-compiled for Linux, FreeBSD and Windows (amd64). Windows Terminal was not available for testing; see APPLY.md for the manual checklist.

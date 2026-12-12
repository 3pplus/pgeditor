# pgeditor design notes

This file records UI and architecture decisions and the reasons behind them, for future developers and AI coding agents. When you change one of these behaviours, update the matching section here.

Version covered: **0.3.0** (sections 1–12 were written for 0.2.0, sections 13–18 for 0.3.0)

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
- **Grid columns**: width = longest value on the current page, clamped to 3-32 cells; one space of padding on each side; `│` separators. Numeric types (`int2/4/8`, `numeric`, `float4/8`, `money`, `oid`) are right-aligned, using the type name (`pg_type.typname`; up to 0.2.0 `udt_name` from `information_schema.columns`).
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

## 13. DDL view (0.3.0)

`D` (Shift+d) shows the DDL of a table in a large scrollable overlay. In the table list it is the table under the cursor, in the grid the open table.

**Built from the catalog, not with pg_dump.** PostgreSQL has no `pg_get_tabledef()` (still none in 18), so the statement is assembled in `ddl.go` from several small catalog queries over the existing connection, using the server's own helper functions where they exist: `format_type`, `pg_get_expr`, `pg_get_constraintdef`, `pg_get_indexdef`, `pg_get_triggerdef`, `pg_get_partkeydef`, `pg_get_viewdef`. Reasons: no external program (pg_dump may be missing, or a different major version than the server, which it refuses), works the same on Windows, needs no second login, and the output is focused on one table. The cost is that pgeditor's DDL covers less than pg_dump; this is stated in the header comment of every generated script.

Covered: column types, non-default collations, defaults, identity (`attidentity`), generated columns (`attgenerated`: `s` STORED, `v` VIRTUAL from PostgreSQL 18), NOT NULL; PRIMARY KEY, UNIQUE, CHECK, FOREIGN KEY, EXCLUDE (constraint types `p u c f x`; PostgreSQL 18's `n` NOT NULL constraints are skipped because NOT NULL is written on the column); UNLOGGED; INHERITS; PARTITION BY; a partition as `PARTITION OF parent FOR VALUES …`; storage parameters (`WITH (…)`); indexes; triggers; table and column comments; for a partitioned table a list of its partitions as comments.

Deliberately not covered: owner, grants, row-level security policies, identity sequence options, extended statistics, publications, rules. Owner and grants are environment-specific and usually unwanted when the DDL is copied to another database.

Rules that avoid duplicate or wrong statements:

- Only constraints with `conislocal` are written. Inherited columns (`attislocal = false`) are not repeated on children and partitions.
- Indexes that back a constraint (`pg_constraint.conindid`) are part of the constraint and are skipped.
- Indexes on a partition that were created from the parent's index (`pg_class.relispartition` on the index) are skipped; creating the parent index creates them.
- On a partitioned table `pg_get_indexdef` writes `ON ONLY`, as pg_dump needs it. pgeditor removes `ONLY`, so the statement creates the partition indexes too, which is what a reader expects.
- Internal triggers (`tgisinternal`, for example foreign-key triggers) and, from PostgreSQL 13, triggers cloned onto partitions (`tgparentid <> 0`) are skipped.
- Names are written with `quote_ident` (quoted only where needed), like pg_dump, not with pgx's always-quote.

The generated DDL for the test schema was applied to a fresh schema with `psql -v ON_ERROR_STOP=1` without errors (round-trip test, see section 18).

**Highlighting** is a small per-line tokenizer in `view.go` (`highlightSQL`), not a SQL parser: upper-case words from a fixed keyword list in the accent colour, `'…'` literals in the ok colour, `--` comments muted, double-quoted identifiers untouched. It works because the catalog functions write keywords in upper case and identifiers in lower case. The literal state is carried across lines, so a multi-line comment literal stays coloured when scrolled into the middle. Horizontal scrolling uses `ansi.Cut` on the already styled line, so styles are not broken by the cut.

## 14. Saving the DDL

`w` in the DDL view opens a file-name dialog prefilled with `<system temp dir>/pgeditor-<db>-<schema>.<table>-YYYYMMDD-HHMM.sql` (`os.TempDir()`: `$TMPDIR` or `/tmp` on Unix, `%TEMP%` on Windows). The user can overwrite the name; a leading `~` is expanded. Characters that are invalid in Windows file names, control characters and spaces in the generated part are replaced by `_`, so the same name works on every platform. If the file exists, the dialog asks y/n before overwriting. Saving is a plain `os.WriteFile` with mode 0644 and needs no database command, so it does not take the "one command at a time" guard. The saved absolute path is shown inside the DDL dialog and in the status bar.

Clipboard copy was considered and left out: OSC 52 is not supported everywhere (tmux needs `set-clipboard on`, some terminals disable it), and a file is the more reliable way to hand DDL to psql or an editor.

## 15. Materialized views

Listed together with tables (the overview now reads `pg_class` with `relkind IN ('r','p','m')`, because `information_schema.tables` does not include materialized views) and marked with a muted `mv` tag. The privilege filter mirrors information_schema's rule: owner (`pg_has_role(relowner, 'USAGE')`) or any table or column privilege.

They are **strictly read-only** in pgeditor: Enter/`e`/`a`/`d` are refused with "Materialized view is read-only.", the status bar shows "read-only (materialized view)" and the key hints omit edit keys. PostgreSQL itself refuses DML on them; pgeditor also does not offer `REFRESH MATERIALIZED VIEW` (user decision: keep it read-only; refresh can take long and lock the view).

A materialized view created `WITH NO DATA` (`relispopulated = false`) cannot be selected from; reading it is an error. pgeditor shows "no data" in the table list, skips the row count, and the grid shows a "not populated" note instead of querying it. The DDL ends with `WITH NO DATA` in that case.

## 16. Partitioned tables

Partitioned tables and their partitions are listed separately. A partitioned table has no statistics or storage of its own, so its row estimate and size are the sums over its direct partitions; without this, `reltuples = -1` would trigger an exact `count(*)` over all partitions on every refresh.

## 17. PostgreSQL versions

`server_version_num` is read at connect and kept in `model.server`; the header shows the version (for example "PG 18.7").

- **Below 10: refused** with a clear message. The catalog queries rely on `pg_class.relispartition` and `pg_attribute.attidentity`, which appeared in 10.
- `attgenerated` is only read from 12 (it does not exist before); VIRTUAL generated columns exist from 18.
- `tgparentid` (cloned partition triggers) is only used from 13.
- Tested on 18 only; intended for 12 and newer. The pgx driver itself officially supports the PostgreSQL versions that are still supported upstream (14+ at the time of writing); older servers usually work but are not tested by pgx either. The user decided against setting up test servers for old versions.

Column metadata in `loadTable` now also comes from `pg_attribute` (with `format_type` for display, for example `character varying(50)` instead of `varchar`), and the primary key from `pg_index.indisprimary`, so the grid works for materialized views (which are missing from `information_schema.columns`).

## 18. Testing done for 0.3.0

Against PostgreSQL 18.7, schema `t03` with: a partitioned table (identity, `DEFAULT current_date`, CHECK, FK with `ON DELETE CASCADE`, VIRTUAL generated column, `varchar(50)` default with a quote, composite PK, index, row trigger, table comment, two-line column comment), two partitions (one with `fillfactor`), a table with a `COLLATE "C"` column, an UNLOGGED table, a populated materialized view with a unique index and comment, and one `WITH NO DATA`.

- DDL of every object generated; all of it applied to a new schema with `ON_ERROR_STOP` (round trip) without errors.
- DDL view: scrolling, `G`, horizontal scroll at 80×24, highlighting in dark and light theme, save to `/tmp`, overwrite prompt.
- Materialized views: `mv` tag, read-only refusal, "not populated" grid.
- Cross-compiled for Linux, FreeBSD, Windows (amd64) and macOS (arm64).

# pgeditor

A small, keyboard-driven terminal UI (TUI) for browsing and editing PostgreSQL tables. It is written in Go with [pgx](https://github.com/jackc/pgx), [Bubble Tea](https://github.com/charmbracelet/bubbletea) and [Lip Gloss](https://github.com/charmbracelet/lipgloss) and it uses the same connection settings as `psql`.

Current version: **0.3.0**

![Screenshot](img/pgeditor-0.2.0-screenshot.png)
![Editor](img/pgeditor-0.2.0-edit-dialog.png)

## Features

- Connects like `psql`: `PG*` environment variables, `~/.pgpass`, or a connection string.
- Two-pane layout: table list with live filter on the left, data grid on the right.
- Table overview with row counts, per-table size, and total database size.
- Cursor-driven grid with horizontal and vertical scrolling, zebra striping, right-aligned numbers and dimmed `NULL` values.
- Edit, add, delete and search in overlay dialogs on top of the grid.
- Dark and light themes with automatic detection (`--theme auto|dark|light`), and an ASCII-only mode (`--ascii`).
- Correct alignment with wide characters (East Asian text, emoji), measured in terminal cells.
- Edit any cell, set a cell to `NULL`, add rows, and delete rows (with confirmation).
- Paging (100 rows per page) with correct ordering by primary key.
- Case-insensitive search across all columns, executed in the database (covers all pages).
- Works with any column type by exchanging values as text (numbers, dates, UUIDs, booleans and so on).
- Shows the DDL of a table, partitioned table or materialized view (`D`), with syntax colouring, and saves it to a `.sql` file (`w`).
- Lists materialized views (marked `mv`) and shows their data read-only.

## Requirements

- PostgreSQL 10 or newer is required (older servers are refused at connect). Tested on PostgreSQL 18; intended for 12 and newer.
- A recent Go toolchain to build (developed on FreeBSD; it builds wherever Go and a terminal are available).

## Build

```sh
git clone https://github.com/je3pp/pgeditor.git
cd pgeditor
go mod tidy
go build -o pgeditor
```

The version is read from the `VERSION` file and embedded at build time:

```sh
go build -o pgeditor
./pgeditor --version
```

## Usage

Using `psql`-style environment variables and `~/.pgpass`:

```sh
PGHOST=localhost PGDATABASE=appdb PGUSER=appuser ./pgeditor
```

Using a connection string:

```sh
./pgeditor "host=localhost port=5432 dbname=appdb user=appuser"
./pgeditor "postgres://appuser@localhost:5432/appdb?sslmode=require"
```

Valid `sslmode` values are `disable`, `allow`, `prefer`, `require`, `verify-ca` and `verify-full`. Any other value (for example `none`) is rejected with a connection error.

Options (accepted before or after the connection string):

| Option | Effect |
|---|---|
| `--theme auto\|dark\|light` | Colour theme. Default `auto`, or the value of `PGEDITOR_THEME`. |
| `--ascii` | Draw borders, markers and key hints with ASCII characters only. |
| `--no-zebra` | Start without zebra striping (toggle at runtime with `z`). |
| `-v`, `--version` | Print the version and exit. |
| `-h`, `--help` | Show usage. |

`auto` asks the terminal for its background colour. Inside tmux or screen that query is not possible, so `dark` is used; set `PGEDITOR_THEME=light` in your shell profile if you use a light terminal with tmux.

If no password is given, the underlying driver reads `~/.pgpass` (mode `0600`) just as `psql` does. For a local Unix socket with `trust` authentication, no password is needed at all.

## Key bindings

Press `?` at any time for the full key list.

### Everywhere

| Key | Action |
|---|---|
| Tab / Shift+Tab | Switch focus between the table list and the data grid |
| `D` | Show the DDL (table list: table under the cursor; grid: open table) |
| `t` | Toggle dark / light theme |
| `z` | Toggle zebra striping |
| `?` | Key help |
| `q`, Ctrl+C | Quit |

### Table list

| Key | Action |
|---|---|
| Up / Down, `k` / `j` | Move selection |
| PgUp / PgDn, Home / End, `g` / `G` | Move by page, to first / last |
| Enter, Right, `l` | Open table (focus moves to the grid) |
| `/` | Filter tables by name (live; Enter keeps the filter, Esc clears it) |
| Esc | Clear an active filter |
| `r` | Refresh row counts and sizes |

### Data grid

| Key | Action |
|---|---|
| Arrow keys, `h` `j` `k` `l` | Move the cell cursor |
| `g` / `G` | First / last row of the page |
| Home / End, `0` / `$` | First / last column |
| PgUp / PgDn | Move one screen of rows |
| `>` or `.` | Next page |
| `<` or `,` | Previous page |
| Enter or `e` | Edit the selected cell |
| `a` | Add a row |
| `d` | Delete the selected row (asks for confirmation) |
| `/` | Search all columns |
| `r` | Reload the current page |
| Esc | Clear the active search; if none, return to the table list |

### Dialogs

| Dialog | Keys |
|---|---|
| Edit cell | Enter saves, Ctrl+N saves `NULL`, Esc cancels |
| Add row | Tab / Down next field, Shift+Tab / Up previous field, Ctrl+S or Enter on the last field inserts, Esc cancels |
| Search | Enter applies (empty clears the filter), Esc cancels |
| Delete | `y` confirms, `n` or Esc cancels |
| DDL | Up/Down `j` `k`, PgUp/PgDn, `g` / `G`, Left/Right `h` `l` scroll sideways, `w` saves to a file, Esc / `q` / `D` closes |
| Save DDL | The file name is prefilled with a name in the system temp directory and can be changed; Enter saves, `y` / `n` when the file exists, Esc goes back |

If a save fails (for example invalid input for the column type), the dialog stays open with the database error, so the input is not lost.

## Behavior notes

- **Ordering.** Rows are ordered by the primary key using the real column types, so integer keys sort numerically. Tables without a primary key are ordered by `ctid`.
- **Editing and deleting** require a primary key, because rows are identified by it. Tables without one can be viewed and can receive inserts, but cannot be edited or deleted from.
- **Materialized views** are read-only: they are shown, but cannot be edited, added to or deleted from, and pgeditor does not refresh them. One created `WITH NO DATA` shows a "not populated" note.
- **DDL** is built from the system catalog over the existing connection; pg_dump is not needed. It covers columns, constraints, partitioning, inheritance, storage parameters, indexes, triggers and comments, but not owner, grants, policies or identity sequence options. Use `pg_dump --schema-only -t` when you need those.
- **Partitioned tables** show the sum of their partitions' row estimates and sizes.
- **Generated columns.** `GENERATED ALWAYS` columns are read-only and are skipped in the add-row form.
- **Add-row form.** Empty fields are omitted from the `INSERT`, so the column default (or `NULL`) applies. An empty string therefore cannot be inserted through the form.
- **Search** is a substring match (`ILIKE '%text%'`) against every column cast to text, including columns that are scrolled out of view. Short numeric terms can match unexpected columns, for example fractional seconds in timestamps. The `%` and `_` characters are matched literally.
- **Row counts.** Tables with fewer than 100,000 estimated rows get an exact `count(*)`. Larger tables show a planner estimate prefixed with `~`. A table that cannot be read shows `?`.
- **Sizes** include indexes and TOAST data.
- **Types.** Values are displayed as text and written back as text parameters, and PostgreSQL converts them to the column type. Invalid input is reported in the status line.
- **SQL safety.** Schema, table and column names are quoted with pgx identifier quoting, and all values are sent as bound parameters.
- **Display safety.** Control characters in cell values (including the escape character) are replaced before drawing, so data cannot inject terminal escape sequences. Line breaks are shown as `↵`.
- **One command at a time.** While a database command runs, further commands are refused with "Busy, please wait…", because a single pgx connection cannot run commands concurrently.

## Security notes

- Edits and deletes run immediately against the connected database (each statement is auto-committed). Use a role with only the privileges you need, and consider working on a copy of production data.
- `pg_hba.conf` rules with `trust` authentication allow connections without a password. For anything beyond a local sandbox, use `scram-sha-256`.
- `~/.pgpass` stores passwords in plain text. Keep it at mode `0600`.

## Limitations

- One statement per action; there are no transactions or undo.
- Primary-key matching compares the key as text (`column::text = $n`), which cannot use the primary-key index. This is fine for small and medium tables but slow on very large ones.
- Offset-based paging gets slower deep into very large tables.
- Characters that some terminals draw with a configurable width ("ambiguous width", for example `…` or box-drawing lines when GNOME Terminal is set to "wide") can misalign borders. Keep that setting at "narrow" (the default), or use `--ascii`.
- Binary (`bytea`) and very large values are shown as text and truncated in the grid.

## Project layout

| File | Purpose |
|---|---|
| `main.go` | Types, model, command-line options and start-up |
| `update.go` | Key handling and state changes |
| `view.go` | Layout, panes, status bars and dialogs |
| `theme.go` | Colour palettes, styles and glyph sets |
| `text.go` | Width-safe text helpers and the dialog overlay |
| `database.go` | Connection, table overview, paging, search and write operations |
| `ddl.go` | DDL reconstruction from the catalog, and saving it |
| `DESIGN.md` | UI design decisions and their reasons |
| `LICENSE.md` | BSD 2-Clause license |

## Dependencies

- [github.com/jackc/pgx/v5](https://github.com/jackc/pgx)
- [github.com/charmbracelet/bubbletea](https://github.com/charmbracelet/bubbletea)
- [github.com/charmbracelet/bubbles](https://github.com/charmbracelet/bubbles) (text input)
- [github.com/charmbracelet/lipgloss](https://github.com/charmbracelet/lipgloss)
- [github.com/charmbracelet/x/ansi](https://github.com/charmbracelet/x) (width-aware truncation)

Each dependency has its own license; see the respective projects.

## License

BSD 2-Clause "Simplified" License. See [LICENSE.md](LICENSE.md).

Copyright (c) 2026 Javor.Evstatiev@3pplus.at 

# hud

A terminal dashboard built from shell commands. Each pane runs a command and
shows what it prints: a JSON array becomes a navigable table, anything else is
shown as text. hud knows nothing about the tools it runs. Everything on screen
comes from recipes you write.

This is [`hud.example.toml`](hud.example.toml):

```
Dashboard │ Life
────────────────────────────────────────────────────────────────────────────────────────────
┌─ 1 Sessions ───────────────────────────────┐┌─ 2 Weather ────────────────────────────────┐
│ Attached  Name  Alerts                     ││Weather report: Houston, TX                 │
│ 1         hud                              ││                                            │
│ 0         sesh                             ││     \  /       Partly cloudy               │
└────────────────────────────────────────────┘└────────────────────────────────────────────┘
┌─ 3 Config + Zoxide ─────────┐┌─ 4 Nutiliti/nutiliti ───────┐┌─ 5 joshmedeski/sesh ───────┐
│ Name                        ││ Number  State  Title        ││ Title              State   │
│ second brain                ││ 412     OPEN   Dark mode    ││ Tmuxifier Support  OPEN    │
│ ~/c/hud                     ││                             ││                            │
└─────────────────────────────┘└─────────────────────────────┘└────────────────────────────┘
tab │ j/k │ h/l │ enter │ / │ r/R │ 1-9 │ q                                                ?
```

## Install

From a clone of this repo:

```sh
just build   # installs to $GOPATH/bin/hud
```

## How it works

- **Pages** are tabs. Switch between them with `tab` / `shift+tab`.
- A page's **sections** are rows of panes. Rows stack top to bottom, and
  panes in a row sit side by side. Space is split evenly.
- Every pane is a **recipe**: a command, plus optional instructions for turning
  its output into a table and acting on the selected row.
- Commands run through `sh -c` the first time their page is shown, again when
  you press `r` (focused pane) or `R` (whole page), and every `refresh`
  seconds if that's set.

hud reads `$XDG_CONFIG_HOME/hud/hud.toml` (or `~/.config/hud/hud.toml`).
Use `hud -C path/to/hud.toml` to load a different file.
Use `hud --page "Nutiliti"` (or `-p`) to open on a page by its title.
Add `--no-pages` to hide the page tabs and turn off `tab` / `shift+tab`.

Split a config across files with `import`, a list of paths relative to the
file that imports them (or absolute, or starting with `~/`):

```toml
import = ["recipes.toml", "pages/work.toml"]
```

Imported files can import other files too, and each file loads once. Their
recipes and pages are added before the importing file's own, in the order
listed, and a recipe name defined in two files is an error.

## Settings

Top-level keys change how hud looks. They are optional:

```toml
clock = "24h" # "12h" (default) or "24h"
spinner = "searching" # see Spinners
```

`clock` sets the time format for every pane that shows a time. A file
that imports others wins over them, and a later import wins over an
earlier one.

## Recipes

A recipe is a `[recipe.<name>]` table:

| Field     | Meaning                                                                                   |
| --------- | ----------------------------------------------------------------------------------------- |
| `command` | Shell command to run.                                                                     |
| `columns` | JSON keys to show as table columns. Leave it out and the output is shown as plain text.   |
| `keys`    | Map of key → command to run on the selected row. See [Keys](#keys).                       |
| `refresh` | Reload every N seconds.                                                                   |
| `colors`  | Map of column → color, or column → table of value → color. See [Colors](#colors).         |
| `labels`  | Map of column → header text, replacing the generated title.                               |
| `headers` | Set to `false` to hide the header row.                                                    |
| `fit`     | In a `stack`, shrink the pane to its content and give the rest to the other panes.        |
| `hide_empty` | Hide the pane while its command returns no rows (or no text). The other panes take its space. |
| `where`   | Map of JSON key → value (or list of values). Only rows that match every key are shown.    |
| `days`    | Show rows as a calendar of the next N days that have entries. See [Calendar](#calendar).  |
| `date`    | JSON key holding each row's date, for `days`.                                             |
| `end`     | JSON key holding each row's end date, for `days`.                                         |
| `cache`   | Keep the output on disk and show it right away next time. See [Cache](#cache).            |
| `spinner` | Animation to show while the command runs. See [Spinners](#spinners).                      |

### Keys

Each entry in `keys` binds a key, `enter` included, to a command. A plain
list runs in the background while hud stays open, then the pane reloads.
Add `quit = true` to quit hud first and run the command in your terminal:

```toml
keys.enter = { run = ["sesh", "connect", "{{.Name}}"], quit = true }
keys."ctrl+d" = ["tmux", "kill-session", "-t", "{{.Name}}"]
```

Add `confirm` to ask in a dialog before running. Move between its Yes and No
buttons with `h` / `l`, `←` / `→` or `tab`, and press `enter` to choose. `y` runs
the command right away, and any other key cancels. The pane shows a loading
state until the command finishes:

```toml
keys.x = { run = ["git", "worktree", "remove", "{{.path}}"], confirm = "Delete worktree {{.title}}?" }
```

Add `bust` to delete [cache](#cache) entries by name after the command runs.
Any open pane using one of those entries reloads:

```toml
keys.x = { run = ["git", "worktree", "remove", "{{.path}}"], bust = ["worktrees", "prs"] }
```

If the command fails, its error replaces the rows of the pane that ran it, even
when other panes share the same recipe. Press `enter` or `esc` to dismiss it, or
`y` to copy it to the clipboard.

A key does nothing on a row that is missing a field its templates use, so
`keys.x` above is skipped on rows without a `path`.

To bind several keys to one command, separate them with spaces:
`keys."enter o" = [...]`.

Double-clicking a row runs `keys.doubleclick`, or `keys.enter` when the pane
has no `doubleclick` key.

Commands are lists of arguments, not shell strings. Each argument is a Go
template that gets the selected row, so `{{.Name}}` becomes that row's `Name`
value. A value with spaces stays a single argument, so no quoting is needed.
Built-in keys like `j`, `k`, `/` and `r` can't be rebound.

With `columns` set, the command must print a JSON array of objects. Column
titles are made readable from the keys (`listName` → "List Name",
`start_date` → "Start Date"), or set your own with
`labels = { WindowNames = "Windows" }`. List values are joined with spaces, and line
breaks are collapsed so each row stays on one line.

### Example: git worktrees

```toml
[recipe.sesh-worktrees]
command = "sesh worktree list -r joshmedeski/sesh --json"
columns = ["Title", "State"]
keys.enter = { run = ["sesh", "worktree", "connect", "{{.Number}}", "-r", "joshmedeski/sesh"], quit = true }
keys.o = ["gh", "browse", "{{.Number}}", "-R", "joshmedeski/sesh"]
```

The command prints one object per worktree:

```json
[
  {
    "Number": 89,
    "Path": "~/c/sesh/w/89",
    "Title": "Tmuxifier Support",
    "State": "OPEN"
  }
]
```

The pane shows each object as a row with its `Title` and `State`. Every other
field, such as `Number` and `Path`, is still there for templates. With
"Tmuxifier Support" selected:

- `enter` quits hud and runs `sesh worktree connect 89 -r joshmedeski/sesh`
  in your terminal, which switches you to that worktree's session.
- `o` runs `gh browse 89 -R joshmedeski/sesh` in the background to open
  issue #89 in your browser. hud stays open and reloads the pane.

`?` lists the focused pane's keys and the commands they run.

### Colors

`colors` sets a column's text color. Give a table to color by the cell's value
(exact match), or a single color for every row:

```toml
colors = { State = { OPEN = "green", CLOSED = "red" }, Title = "brightwhite" }
```

A color is an ANSI name (`black` `red` `green` `yellow` `blue` `magenta`
`cyan` `white` `gray`, or `bright` + any of them, like `brightred`), an ANSI
number (`0`–`255`), or a hex code (`#8295AF`, `8295AF`). Add `bold` and
`italic`, separated by spaces: `colors = { when = "gray italic" }`. A color
can also be a template, so a hex code already in the JSON can color its row:

```toml
colors = { title = "{{.color}}" }
```

Values with no matching color are left uncolored.

### Example: reshaping output with `jq`

When the raw JSON isn't what you want to show, reshape it inside `command`:

```toml
[recipe.calendar]
command = '''
ical upcoming --exclude-calendar Birthdays -o json | jq 'map(. as $e | .when = ($e.start_date | fromdateiso8601
  | strflocaltime(if $e.all_day then "%a %b %e" else "%a %b %e %l:%M %p" end)))'
'''
columns = ["when", "title", "calendar", "location"]
refresh = 300

[recipe.reminders]
command = "remindctl show --json | jq 'sort_by(.dueDate // \"~\")'"
columns = ["title", "listName"]
keys.c = ["remindctl", "complete", "{{.id}}"]
keys.o = ["remindctl", "open", "{{.id}}"]
refresh = 300
```

### Calendar

Set `days` and `date` to show rows side by side, one column per day:

```toml
[recipe.upcoming]
command = "ical upcoming --exclude-calendar Birthdays -o json"
days = 3
date = "start_date"
end = "end_date"
columns = ["title"]
```

```
Mon                        Tue                        Fri
Event Title 7:30am         Event title 6pm            Austin trip
Another event title 2pm                               Another event 7pm
```

Each entry shows its `columns` joined by spaces, followed by its start time.
Days without entries are skipped, so `days = 3` shows the next three days that
have something on them, starting today. Columns split the pane's width evenly
and long entries are truncated. `date` accepts RFC 3339 (`2026-10-20T15:30:00Z`)
or a plain date (`2026-10-20`); entries at midnight are treated as all-day and
show no time.

With `end` set, an event happening now is bold, and events that have ended are
gray. Without it, events turn gray once they start.

### Cache

hud starts fresh every time it opens, so slow commands make you wait each
time. Set `cache` to save a command's output to disk. The next time the pane
opens, it shows the saved output right away and only runs the command if the
output has gone stale:

```toml
[recipe.prs]
command = "gh pr list --json number,title,state"
columns = ["number", "title", "state"]
cache = "10m"
```

`cache = "10m"` is short for `cache = { ttl = "10m" }`. The full form takes:

| Field   | Meaning                                                                       |
| ------- | ----------------------------------------------------------------------------- |
| `ttl`   | Run the command again once the saved output is older than this (`90s`, `1h`). |
| `watch` | Files that make the saved output stale when they change. `~/` is expanded.    |
| `name`  | Name of the cache entry, for `bust` and for finding its file.                 |
| `scope` | Set to `"repo"` to keep a separate entry for each git repo.                   |

Commands that read local files can use `watch` instead of a timer. They stay
cached until a file they depend on changes:

```toml
[recipe.sesh]
command = "sesh list --json"
cache = { name = "sesh", watch = ["~/.config/sesh/sesh.toml"] }
```

With both `ttl` and `watch`, whichever goes stale first wins. With neither,
the saved output is used until you press `r` or a key [busts](#keys) it.
While a pane shows saved output, its title shows how old the output is
(`Sessions · 4m`). `r` and `R` always run the command. A failed run leaves
the saved output alone.

An entry is normally shared by every directory you open hud from. If a command's
output depends on the repo you're in, set `scope = "repo"`:

```toml
[recipe.worktrees]
command = "my-worktrees --json"
columns = ["branch", "path"]
keys.x = { run = ["git", "worktree", "remove", "{{.path}}"], bust = ["repo-work"] }
cache = { name = "repo-work", ttl = "5m", scope = "repo" }
```

Each repo gets its own entry, based on the directory hud was opened from. All
worktrees of a repo share one entry, so the command should print the same thing
in each of them. Outside a git repo nothing is saved or read, and the command
runs every time the pane first loads.

`bust` takes the plain `name`. It deletes the current repo's entry, along with
any unscoped entry of that name, and leaves other repos' entries alone.

Each entry is a plain file holding the command's raw output, in
`$XDG_CACHE_HOME/hud/` (or `~/.cache/hud/`). Its name is `name`, or a short
hash of the command when `name` isn't set. With `scope = "repo"`, `@` and a hash
of the repo's git directory are added (`repo-work@1f0c9a7be2d34856`). Its
modification time is when it was saved. You can manage the cache with ordinary tools:

```sh
ls -lt ~/.cache/hud                       # what's cached, newest first
rm ~/.cache/hud/prs                       # bust an entry
touch ~/.cache/hud/prs                    # mark it fresh
gh pr list --json ... > ~/.cache/hud/prs  # warm it from a script or cron job
```

A named entry isn't tied to its command. If you change the command, `rm` the
entry so the old output isn't shown.

### Spinners

Set `spinner` to choose what a pane shows while its command runs. At the top
level it applies to every pane, and a recipe or section can pick its own:

```toml
spinner = "searching"

[recipe.prs]
command = "gh pr list --json number,title,state"
columns = ["number", "title", "state"]
spinner = "connecting"
```

The first load shows the animation and its verb in the pane (`●··· Searching…`).
Later reloads show it in the title, so the rows stay visible. Without `spinner`,
the pane number turns into a small braille spinner.

The names are:
`thinking`, `searching`, `reading`, `writing`, `installing`, `compiling`,
`runningTests`, `retrying`, `thinkingDeeper`, `waitingForYou`, `deploying`,
`planning`, `randomSelection`, `streaming`, `spinningUp`, `undoing`,
`handingOff`, `compacting`, `reviewing`, `connecting`, `findingTheBug`,
`rateLimited`, `delegating`, `callingTools`, `askingToRun`, `clicking`,
`remembering`, `fixingConflicts`, `sleeping`, `spending`, `goingInCircles`,
`doubleChecking`, `listening`, `done`.

They come from [cli-kit](https://github.com/benjilx/cli-kit) by Ben Gordon, under the
[MIT license](dashboard/spinners.LICENSE).

## Pages and sections

A section has a `title`, an optional `recipe` to start from, and any recipe
field to override. This lets several panes share one recipe. When a section
overrides a field:

- `command`, `columns`, `colors`, `labels`, `headers`, `where`, `refresh`,
  `cache` and `spinner` replace the recipe's value.
- `keys` are merged with the recipe's keys. A key set in both uses the
  section's command.
- `fit` and `hide_empty` are on if either the recipe or the section sets them.

```toml
[recipe.sesh]
command = "sesh list --json"
columns = ["Icon", "Name", "Path"]
keys.enter = { run = ["sesh", "connect", "{{.Name}}"], quit = true }
keys."ctrl+d" = ["tmux", "kill-session", "-t", "{{.Name}}"]

[[page]]
title = "Dashboard"
sections = [
  [
    { title = "Sessions", recipe = "sesh", command = "sesh list -t --json", columns = ["Icon", "Attached", "Name"] },
    { title = "Weather", command = "curl -s 'wttr.in?0'", refresh = 300 },
  ],
  [
    { title = "Config + Zoxide", recipe = "sesh", command = "sesh list -c -z -d --json", columns = ["Icon", "Name"] },
    { title = "joshmedeski/sesh", recipe = "sesh-worktrees" },
  ],
]

[[page]]
title = "Life"
sections = [
  [{ title = "Calendars", recipe = "calendar" }],
  [{ title = "Reminders", recipe = "reminders" }],
]
```

The first page has two rows of two panes each. `Sessions` and
`Config + Zoxide` share the `sesh` recipe with different commands and columns.
`Weather` has no recipe and no columns, so its output (colors included) is
shown as-is. The second page stacks two full-width panes.

Panes with the same `command` share one run of it, even across pages. Use
`where` to show a different slice of that output in each pane:

```toml
sections = [[
  { title = "Open", recipe = "nutiliti-worktrees", where = { State = "OPEN" } },
  { title = "Done", recipe = "nutiliti-worktrees", where = { State = ["MERGED", "CLOSED"] } },
]]
```

The command runs once, and `r`, `R`, `refresh` or a `keys` action reloads every
pane that shares it. A pane whose cache has `scope = "repo"` only shares with
other repo-scoped panes. When panes set different `refresh` values, the shortest
one wins.

To stack panes inside one column of a row, give the row a `stack` of sections
instead of a single section:

```toml
[[page]]
title = "Life"
sections = [
  [
    { stack = [{ title = "Calendars", recipe = "calendar" }, { title = "Weather", command = "curl -s 'wttr.in?0'" }] },
    { title = "Reminders", recipe = "reminders" },
  ],
]
```

Calendars and Weather share the left half, one above the other, and Reminders
fills the right half. Panes are numbered row by row, top to bottom within a
stack, and `ctrl+j` / `ctrl+k` move through a stack before leaving it.

Stacked panes split the column evenly. Set `fit = true` on a recipe whose
output is short, and its pane takes only the lines it needs, leaving the rest
to the other panes in the stack.

To show several panes in one slot, give a section `tabs` instead. Each
tab is a normal section with its own recipe:

```toml
sections = [[
  { tabs = [
    { title = "Files", command = "git status --short" },
    { title = "Worktrees", recipe = "sesh-worktrees" },
    { title = "Submodules", command = "git submodule status" },
  ] },
]]
```

The border lists every tab (`2 Files - Worktrees - Submodules`) and
highlights the one showing. `[` / `]` switch to the previous / next tab of
the focused pane. A tab's command runs the first time the tab is shown. Tabs
can sit inside a `stack`, but can't contain a stack or more tabs.

## Keybindings

| Key                                   | Action                            |
| ------------------------------------- | --------------------------------- |
| `tab` / `shift+tab`                   | next / previous page              |
| `j` `k` / `↑` `↓`                     | move within a table               |
| `h` `l` / `←` `→` / `ctrl+h` `ctrl+l` | previous / next pane              |
| `ctrl+j` / `ctrl+k`                   | pane below / above                |
| `1`–`9`                               | jump to pane                      |
| `enter`                               | run the pane's `enter` key        |
| `/`                                   | filter the table (`esc` clears)   |
| `enter` / `esc`, `y`                  | dismiss / copy an action's error  |
| `r`                                   | reload the pane                   |
| `R`                                   | reload every pane on the page     |
| `[` / `]`                             | previous / next tab in the pane   |
| `+` / `-`                             | zoom in / out of the pane         |
| click                                 | focus pane and select row         |
| scroll                                | move within the table under mouse |
| double click                          | run `doubleclick`, else `enter`   |
| `?`                                   | help, including the pane's `keys` |
| `q` / `esc` / `ctrl+c`                | quit                              |

## Contributors

<a href="https://github.com/joshmedeski/hud/graphs/contributors">
  <img src="https://contrib.rocks/image?repo=joshmedeski/hud" />
</a>

## StarMapper

<a href="https://starmapper.bruniaux.com/joshmedeski/hud?utm_source=map-embed&utm_medium=readme&utm_campaign=stargazer-map">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://starmapper.bruniaux.com/api/map-image/joshmedeski/hud?theme=dark" />
    <source media="(prefers-color-scheme: light)" srcset="https://starmapper.bruniaux.com/api/map-image/joshmedeski/hud?theme=light" />
    <img alt="StarMapper" src="https://starmapper.bruniaux.com/api/map-image/joshmedeski/hud" />
  </picture>
</a>

Made with [contrib.rocks](https://contrib.rocks).

## Star History

[![Star History Chart](https://star-history.dera.page/svg?repos=joshmedeski/hud&type=Date)](https://star-history.dera.page/#joshmedeski/hud&Date)

# Herdr Resurrect

Persistence for [Herdr](https://herdr.dev): capture, archive, and env-faithfully restore sessions, workspaces, tabs, panes, and coding agents.

> **Working on this repository?** Read [`AGENTS.md`](AGENTS.md) for architecture, invariants, safety rules, tests, and live-verification guidance. Remote agents should fetch that file explicitly.

## Why

Herdr's native restore can relaunch an agent without the environment and launcher context that selected its provider, model, credentials, or proxy. A pane started through an env-based wrapper may therefore return as the wrong provider or as a dead shell.

Herdr Resurrect captures the resolved foreground process state and restores structured argv, CWD, and environment without needing the original alias, shell function, or launcher configuration.

## What it guarantees

- **Environment-faithful:** preserves stable launch environment, structured argv, CWD, and native session identity without replaying a reconstructed shell command.
- **Additive:** creates or launches only what is missing. Existing live occupants are never closed, replaced, moved, or overwritten.
- **Live-aware:** distinguishes existing topology from actual live agents. Missing agents can reuse positively identified idle shell panes; foreground commands remain untouched.
- **Fail-closed:** stale plans and unavailable live topology block execution.
- **Safe by default:** mutating commands are dry-runs until `--yes`.
- **One implementation:** the CLI and Herdr plugin share the same archive, planner, defaults, and executor.

## Platforms

The plugin supports macOS and Linux. Environment capture uses Darwin's native `kern.procargs2` interface on macOS and the process's exec-time, NUL-delimited `/proc/<pid>/environ` block on Linux. The Go binary cross-builds for Windows, but agent capture and structured restore currently fail closed there because Herdr 0.8.2 exposes neither process environment nor argv-native execution. A future Herdr structured launch API is preferred over process scraping and shell command injection on every platform.

## Install

From this checkout:

```sh
make install
```

This builds `herdr-resurrect`, installs it to `~/.local/bin`, links the checkout as a local Herdr plugin, and installs these bindings once:

- `prefix + Shift-Q` — open the archive and restoration planner
  (`prefix + Shift-R` is unavailable: herdr reserves it for the built-in `reload_config`.)
- `prefix + Alt-Q` — capture and stop the current session

Use `make help` for separate build, check, CLI, plugin, and keybinding targets. `PREFIX`, `BINDIR`, `GO`, `HERDR`, and `HERDR_CONFIG_PATH` are overridable.

## CLI

```text
herdr-resurrect capture  [--session N] [--workspace ID] [--pane ID] [--name TEXT]
herdr-resurrect archive  --session N [--name TEXT] [--force] [--yes]
herdr-resurrect resume   --session N [selectors] [--yes]
herdr-resurrect park     --workspace ID [--session N] [--name TEXT] [--yes]
herdr-resurrect unpark   [selectors] [--session N] [--into N] [--yes]
herdr-resurrect status   [--all]
herdr-resurrect browse

selectors: --workspace ID | --tab ID | --agent NAME
```

`resume` and `unpark` compile the same additive plan used by the TUI. `archive` captures the complete replayable live state before stopping a session.

## Storage

```text
~/.config/herdr/archives/<session>/
  herdr_<timestamp>.json    append-only snapshot, mode 0600
  last -> herdr_<timestamp>.json
```

Snapshots contain live environment values such as API keys, base URLs, and model mappings. Keep them private.

Version 2 manifests may include `capture_scope`. Scoped captures retain the full topology and geometry as context, but only selected panes carry launch payloads and may be restored. Version 1 manifests remain readable.

## Restoration flow

```text
capture live topology and process state
        ↓
compare captured occupants with current live state
        ↓
compile additive workspace/tab/pane operations
        ↓
show the projected before/after topology
        ↓
revalidate live destinations
        ↓
create missing topology or launch into safe idle shells
        ↓
consume a private payload and exec captured argv directly
```

Captured split geometry is pruned to the selected subset. Omitted branches collapse while retained pane ordering, direction, and ratio are preserved. Adding to an already-populated tab is best-effort so existing topology remains unchanged.

## TUI

Launch directly or through Herdr:

```sh
herdr-resurrect browse
herdr plugin pane open --plugin herdr-resurrect --entrypoint browser
```

The browser provides:

- session history and current/archived activity summaries;
- workspace-target selection;
- tab/pane subset inspection;
- collapsed topology preview;
- compiled additive before/after review;
- live capture selection;
- capture-and-stop with exact snapshot reuse and forced recapture.

Navigation is vim-style: `j/k`, `l` or Enter, `h`, `q`, Space, and `p`. At Level 1, the current-session banner identifies the invoking session and workspace; `Shift-R` opens a confirmation before restarting its current agent. That restart replaces the pane rather than asking the agent to quit, so it works for every agent kind rather than only those with a known exit command, and the replacement runs in a new shell that has read your current shell configuration. Footers remain pinned while long views scroll, and cluster every binding into labelled grids that wrap onto more rows on a narrow terminal rather than hiding keys. In the two-column planner the picker and the restoration tree scroll independently: `j/k` move the picker, `J/K` scroll the tree.

## Plugin

The local plugin exposes:

- `herdr-resurrect.open-browser`
- `herdr-resurrect.stop-current`
- `herdr-resurrect.process-info` — read-only JSON from Herdr's native pane process metadata

`process-info` reports the pane, shell PID, foreground process group, and conservatively redacted argv/CWD. It never emits a process environment or raw command line. The popup inherits the invoking session's `HERDR_SOCKET_PATH`. `HERDR_BIN_PATH` is honored by the launcher.

## Brand images

Outside Herdr, terminals supporting kitty graphics can display embedded agent logos. Inside Herdr, the TUI currently falls back to colored glyphs because Herdr does not forward pane graphics. `HERDR_RESURRECT_FORCE_IMAGES=1` is available for testing future forwarding support.

## Development

```sh
make build
make check
gofmt -l .
git diff --check
```

See [`AGENTS.md`](AGENTS.md) before changing planner semantics, restoration behavior, capture identity, or the TUI.

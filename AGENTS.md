# AGENTS.md

## Project

`herdr-resurrect` captures a running [herdr](https://herdr.dev) session and restores it additively while preserving each agent pane's launch environment. The CLI and Herdr plugin share one binary, archive tree, defaults, planner, and execution path.

Snapshots contain live environment values, including credentials. Never print `Pane.Env`, loosen snapshot permissions, or copy secrets into tests or logs.

## Commands

```sh
make build          # ./bin/herdr-resurrect
make check          # go test ./... + go vet ./...
make install        # build, install CLI, link plugin, install keybindings
make help

gofmt -l .          # must be silent before completion
git diff --check
```

`make check` does not run `gofmt`. Focused tests exist in planner, resume, capture, and strategy; green tests do not replace isolated live verification for mutating or interactive behavior.

## Architecture

```text
capture ──► manifest ──► planner (pure) ──► resume (mutating)
                             ▲
                          tui / verbs
```

- `internal/capture`: queries Herdr and the process table; captures topology, geometry, argv, CWD, session identity, and environment.
- `internal/manifest`: versioned snapshots under `~/.config/herdr/archives`.
- `internal/planner`: all selection, live/restorable classification, occupancy, geometry, and compile decisions. It must not call `internal/herdr`.
- `internal/resume`: the only package that mutates a live session.
- `internal/tui`: presentation and input routing only; keep planner semantics out of it.

Planner flow:

1. Selection is `map[paneKey]bool`. Partial tab/workspace toggles select all; full toggles clear.
2. `Analyze` classifies captured occupants as `Restorable` or `Live`.
3. Layout reconstruction builds a binary split tree, prunes omitted leaves, and emits ordered placements. Malformed geometry must fall back without dropping panes.
4. `Compile` emits additive operations with captured identity and live destination IDs.
5. `ApplyCompiled` re-captures live state, rejects stale destinations, then creates or launches only what is absent.

## Non-negotiable invariants

- **Additive only:** never close, replace, move, swap, or overwrite a live occupant.
- Existing idle shell panes may be reused, but foreground commands may not. `planner.ReusableShellPane` is the shared safety predicate.
- **Fail closed:** if live topology cannot be captured or a destination changed, disable or reject execution rather than assuming it is missing.
- Mutating verbs remain dry-run until `--yes`.
- Scoped snapshots retain full topology as context, but only captured panes carry launch payloads and may restore.
- A pane missing from the compiled geometry order receives no operation. Tests must guard against silent pane drops.

## Identity

`Pane.Key` is the planner identity: agent name when available, otherwise pane ID. Pane IDs are stable within a live session but change when topology is recreated. Named agents are therefore the stable cross-capture path; unnamed panes require conservative pane-ID and occupancy checks.

Workspace and tab keys use label-else-ID. Relabeling creates a different logical destination.

Do not treat shared topology as a live occupant. A captured agent whose old pane is now an idle shell is missing and may launch into that shell. A pane running a non-agent foreground command is occupied and must remain untouched.

## Environment replay

Capture takes argv, CWD, occupancy, and agent identity from Herdr's structured APIs. Environment acquisition is isolated by platform: Herdr-provided structured environment wins when available, Darwin uses `kern.procargs2`, and Linux reads the exec-time block from `/proc/<pid>/environ`. Windows capture and structured restore fail closed until Herdr exposes environment and argv-native execution.

- Empty captured environment is faithful by definition; unavailable environment is an error.
- Replay excludes transient Herdr, multiplexer, terminal, process, and stale hook values.
- Any changed replayable value is drift, not only provider-prefixed values.
- Never replay cmux's temporary `NODE_OPTIONS` preload.
- Preserve structured launcher argv and avoid appending duplicate resume fragments.

### Restarting the current pane

`resume.RelaunchCurrentPane` / `RestartCurrentPaneFresh` replace one live agent
pane with an equivalent pane. This is the only path that closes a pane, and it
does not breach the additive invariant: the target is the caller's own pane,
explicitly confirmed.

Herdr exposes no primitive that ends a foreground process in place — the pane
surface offers close, split, and input, and the agent surface offers no stop at
all. Typing an exit command was the previous approach and is not acceptable:
the command differs per agent, depends on that agent's keybindings, and does
nothing at all on a harness that does not implement it. That is what limited
the verb to Claude.

- **Split before closing.** The replacement takes half the original rectangle,
  and closing the original collapses the split so the replacement inherits the
  whole of it. Closing first would take the tab, and possibly the workspace,
  down with the pane's last occupant. Verified live against a sole-pane tab.
- Refuse when `HERDR_PANE_ID` equals the target: closing the pane this process
  runs in kills the restart midway.
- The manifest comes from `CurrentPane`, an in-memory capture of the running
  process, never from an archive.
- The replacement pane's shell is new, so configuration edited since the
  original pane was created takes effect without any shell-invocation trickery.
- Environment merge is fill-only (`launch.Spec.Fill`): the captured process
  environment wins, and the new shell supplies only keys the process never had.
  A launcher function that sets provider variables inline per invocation leaves
  them nowhere but the process, and re-running that function is precisely the
  alias dependency this project avoids. `InheritLaunchPath` is off; the new
  shell already rebuilt `PATH`.

`resume.RestartSupport` is the single predicate for whether a pane can be
restarted; the CLI verb and the TUI confirmation both consult it so they cannot
disagree. Herdr populates `Pane.Agent` only for the kinds it detects and
controls, so a non-empty `Agent` *is* the "herdr-supported agent" test — derive
it that way rather than from a local kind list, which would drift as herdr adds
kinds. `CurrentPane` therefore returns a pane with no agent instead of
rejecting it, so the caller can explain the refusal.

A plugin pane does not receive `HERDR_PANE_ID` for the pane that invoked it.
Herdr passes `HERDR_PLUGIN_CONTEXT_JSON`, whose `focused_pane_id`,
`workspace_id`, and `tab_id` describe the invocation. The browser uses popup
placement, so `invokingPaneID` must read that context first; reading only
`HERDR_PANE_ID` made every keybinding-triggered restart fail with "requires an
invoking Herdr pane". Verify this against a real popup rather than by reading
strings out of the herdr binary: `HERDR_ACTIVE_PANE_ID` exists there but is not
what a popup actually receives.

Say "agent", not "session", in restart copy. Both a herdr session (`work`,
`personal`) and an agent's own conversation are sessions, and the banner means
the latter.

Resuming the native session is agent-specific and must stay fail-safe:

- `strategy.ResumeArgs` holds the per-kind spelling (`--resume`, `--session`,
  a bare `resume` subcommand, `--resume=`). Restart refuses rather than
  silently discarding a conversation when a kind has no known spelling.
- `strategy.SessionOnDisk` decides whether that session actually exists. Herdr
  reports an `agent_session` as soon as it detects an agent, but an agent that
  has never been interacted with has written no transcript, and a stale value
  from a previous occupant can survive in pane metadata. Verified live: a pi
  pane advertised a session path that did not exist, and correctly relaunched
  as bare `pi` with no resume fragment.
- `freshArgv` strips the resume fragment by locating the session identity
  itself rather than matching a flag, so `--fresh` does not depend on that
  per-kind table being complete.
- Claude skips writing a transcript when `CLAUDE_CODE_CHILD_SESSION` is set,
  unless `CLAUDE_CODE_FORCE_SESSION_PERSISTENCE` overrides it. That marker
  describes the source process's parentage, so it must never be replayed: a
  restarted agent that inherited it would leave nothing to resume next time.
  The `CLAUDE_CODE_` prefix in `transientEnv` covers this; do not narrow that
  rule without keeping the marker excluded.
- The blanket prefix was too wide on its own: it also discarded durable user
  tuning such as `CLAUDE_CODE_AUTO_COMPACT_WINDOW` and
  `CLAUDE_CODE_MAX_CONTEXT_TOKENS`, so a session launched with a wider context
  budget came back with the default and behaved unlike the one captured.
  `durableAgentEnv` is an explicit allow-list of configuration keys layered in
  front of the prefix. Extend that list when a new setting is user-chosen and
  outlives the process; leave anything that names the running process, its
  parentage, its socket, or a temp path to the prefix, which stays fail-closed
  for keys nobody has classified yet.

When verifying a restart live, interact with the agent first. Herdr reports an
`agent_session` as soon as it detects an agent, but an untouched agent has
written no transcript, so a restart correctly launches it fresh and proves
nothing about resume. Prompt it once, confirm the transcript file exists, then
restart and assert the reply is still on screen.

## Talking to Herdr

`internal/herdr` shells out to the installed `herdr` CLI; there is no socket client. `Bin()` prefers `HERDR_BIN_PATH`, which the plugin host injects.

Most commands already emit JSON and reject `--json`. Server errors return JSON on stderr with exit 1; usage or unsupported-subcommand errors exit 2 without JSON. Capture's optional `pane layout` enrichment must degrade to `Layout = nil` rather than fail the whole capture.

## Live verification

Never mutate a session you care about. Use the `archlab` scratch session:

```sh
herdr session attach archlab
HERDR_SOCKET_PATH=~/.config/herdr/sessions/archlab/herdr.sock HERDR_ENV=1 go run . status --session archlab
```

When touching restoration, verify:

- dry-run matches execution;
- subset branches collapse without losing selected panes;
- a second pass adds without closing existing panes;
- stale plans reject before mutation;
- idle shells can host missing agents, while foreground commands are preserved;
- only `archlab` changed.

Use named agents across at least two workspaces and a nested split. Explicitly cover unnamed shell identity when changing matching, anchoring, occupancy, or geometry.

## TUI

Direct dependencies are Charm v2 modules: `charm.land/bubbletea/v2`, `charm.land/bubbles/v2`, and `charm.land/lipgloss/v2`. Do not add Charm v1 module paths. `github.com/charmbracelet/x/ansi` and `x/term` remain valid. Models render with `View() tea.View`.

Key precedence is:

```text
ctrl+c → naming input → active list filter → confirmation → mode handler → global handler → list fallback
```

A handled mode key shadows global behavior. Preserve intentional case distinctions such as `r`, `R`, and `C`. `viewPlan` is unreachable legacy and remains explicitly marked.

Navigation is vim-style: `j/k`, `l` or Enter, `h`, `q`, Space, and `p`. Long custom views use the shared Bubbles viewport and a pinned footer. Use `tools/keyecho` to inspect actual key messages instead of guessing.

Two-column views scroll their columns independently. `scrollLines` returns a
block of exactly the height it was asked for, so the columns can be joined
without the divider drifting, and a column passed a negative `cursorLine`
answers only to its own offset. Scrolling the joined block instead made the
planner's picker cursor drag the restoration tree with it, so moving between
targets silently reframed the plan. A decoupled pane needs its own key or it
becomes unreachable: `J`/`K` scroll the planner tree.

Footers cluster their bindings into vertical grids by action — move, select,
capture, restore — via `renderHintGroups`, and narrowing only wraps groups onto
more rows. Never drop a binding to fit; the earlier shortened-below-a-width
footer hid the very key the reader was looking for. Modal prompts offering two
or three keys keep the single-line `renderHints` form. Name the restore path in
full wherever a selection is possible: `R` opens the review and `y` confirms it
one screen later, and naming only `R` left readers with no visible way to
finish.

The footer's height varies with the mode, and `pinFooter` truncates whatever
body it is handed. `viewportHeight` and `syncListHeights` therefore subtract the
live footer height; sizing a body on `WindowSizeMsg` alone loses its last rows
under a taller footer.

Inline logos use kitty graphics outside Herdr. Inside Herdr, fall back to glyphs unless a future host forwards graphics; `HERDR_RESURRECT_FORCE_IMAGES=1` is the test override.

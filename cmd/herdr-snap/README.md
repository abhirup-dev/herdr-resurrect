# herdr-snap

Records what the Herdr desktop app is running so it can be rebuilt later: the start of porting herdr-resurrect to the app. Restore isn't built yet.

Each run reads:

- **Layout:** the app's spaces, tabs and splits, copied as-is from `~/.local/state/herdr-core/default/docs.json`.
- **Terminals:** every terminal's program and folder, from `hc ls`.
- **Agents (shells excluded):** the muxruler preset and your own args, from the `muxruler.preset` and `muxruler.args` labels muxruler sets on the hc terminal. An agent not launched through muxruler gets its full command line instead. Either way, any old `--resume` is dropped.
- **Claude sessions:** each Claude terminal's live session id, from `~/.claude/sessions/<pid>.json`.

It writes `~/.local/state/herdr-snap/snaps/<UTC time>.json` and `latest.json`, but only when something other than the time has changed. It keeps the newest 100 (`--keep`).

```
go install ./cmd/herdr-snap          # puts herdr-snap on PATH (~/go/bin)
herdr-snap                          # one snapshot
cp dev.herdr-snap.plist ~/Library/LaunchAgents/ && launchctl load ~/Library/LaunchAgents/dev.herdr-snap.plist
```

Snapshot shape:

```json
{ "v": 1, "at": "…", "spaces": [ /* docs.json spaces: tabs → root split tree → terminal ids */ ],
  "terminals": { "t7j": { "kind": "claude-code", "cwd": "…", "preset": "claude-hc", "args": ["--model", "opus[1m]"], "session": "uuid" } } }
```

Limits: only Claude has a session id; pi and Codex keep their kind, folder and command line. Remote terminals (`machine/t1`) get no session id.

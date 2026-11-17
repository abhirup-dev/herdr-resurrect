// herdr-snap records what the Herdr app is running, so it can be rebuilt later: the app's
// spaces, tabs and splits (copied as the app stores them) and, per terminal, its program,
// folder and command line, plus the Claude session id. It writes a snapshot only when
// something changed. Meant to run every few minutes from launchd; restore is not built yet.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type Snapshot struct {
	V         int                  `json:"v"`
	At        string               `json:"at"`
	Spaces    json.RawMessage      `json:"spaces"`
	Terminals map[string]*Terminal `json:"terminals"`
}

type Terminal struct {
	Kind    string   `json:"kind"`              // hc's agent name: claude-code, pi, zsh…
	Cwd     string   `json:"cwd"`               //
	Preset  string   `json:"preset,omitempty"`  // muxruler preset it was launched with: relaunch with `muxruler preset`
	Args    []string `json:"args,omitempty"`    // the caller's args to that preset, without an old resume flag
	Argv    []string `json:"argv,omitempty"`    // no preset: the full command line, without an old resume flag
	Session string   `json:"session,omitempty"` // Claude only, for now
}

var shells = map[string]bool{"zsh": true, "bash": true, "fish": true, "sh": true, "nu": true}

func main() {
	home, _ := os.UserHomeDir()
	dir := flag.String("dir", filepath.Join(home, ".local/state/herdr-snap"), "where snapshots go")
	keep := flag.Int("keep", 100, "snapshots to keep")
	flag.Parse()
	if err := run(home, *dir, *keep); err != nil {
		fmt.Fprintln(os.Stderr, "herdr-snap:", err)
		os.Exit(1)
	}
}

func run(home, dir string, keep int) error {
	snap, err := collect(home)
	if err != nil {
		return err
	}
	return save(dir, snap, keep, time.Now())
}

func collect(home string) (*Snapshot, error) {
	docs, err := os.ReadFile(filepath.Join(home, ".local/state/herdr-core/default/docs.json"))
	if err != nil {
		return nil, err
	}
	var d struct {
		App struct {
			Value struct {
				Spaces json.RawMessage `json:"spaces"`
			} `json:"value"`
		} `json:"herdr-app"`
	}
	if err := json.Unmarshal(docs, &d); err != nil {
		return nil, fmt.Errorf("docs.json: %w", err)
	}

	var ls struct {
		Terminals []struct{ Address, Agent, Cwd string } `json:"terminals"`
	}
	if err := hc(&ls, "ls"); err != nil {
		return nil, err
	}

	snap := &Snapshot{V: 1, Spaces: d.App.Value.Spaces, Terminals: map[string]*Terminal{}}
	var wg sync.WaitGroup
	var mu sync.Mutex
	for _, t := range ls.Terminals {
		term := &Terminal{Kind: t.Agent, Cwd: t.Cwd}
		snap.Terminals[t.Address] = term
		if t.Agent == "" || shells[t.Agent] {
			continue
		}
		wg.Add(1)
		go func(addr string, term *Terminal) {
			defer wg.Done()
			var g struct {
				Labels     map[string]string `json:"labels"`
				Foreground *struct {
					Pid  int      `json:"pid"`
					Argv []string `json:"argv"`
					Cwd  string   `json:"cwd"`
				} `json:"foreground"`
			}
			if hc(&g, "get", addr) != nil || g.Foreground == nil {
				return // shortcut: a terminal that vanished mid-snapshot keeps only kind and folder
			}
			mu.Lock()
			defer mu.Unlock()
			if p := g.Labels["muxruler.preset"]; p != "" && sameHarness(p, term.Kind) {
				var args []string
				json.Unmarshal([]byte(g.Labels["muxruler.args"]), &args)
				term.Preset, term.Args = p, stripResume(args)
			} else {
				term.Argv = stripResume(g.Foreground.Argv)
			}
			term.Cwd = g.Foreground.Cwd
			// Remote terminals ("machine/t1") have their session files on that machine.
			if term.Kind == "claude-code" && !strings.Contains(addr, "/") {
				term.Session = claudeSession(home, g.Foreground.Pid)
			}
		}(t.Address, term)
	}
	wg.Wait()
	return snap, nil
}

func hc(out any, args ...string) error {
	b, err := exec.Command("hc", append(args, "--json")...).Output()
	if err != nil {
		return fmt.Errorf("hc %s: %w", strings.Join(args, " "), err)
	}
	return json.Unmarshal(b, out)
}

// Claude keeps the live session id in ~/.claude/sessions/<pid>.json; it follows /clear and /resume.
func claudeSession(home string, pid int) string {
	b, err := os.ReadFile(filepath.Join(home, ".claude/sessions", fmt.Sprintf("%d.json", pid)))
	if err != nil {
		return ""
	}
	var s struct {
		SessionID string `json:"sessionId"`
	}
	json.Unmarshal(b, &s)
	return s.SessionID
}

// The label outlives the agent, so it only counts when the running agent is that preset's harness
// (presets are named <harness>-<mux>; hc calls Claude "claude-code").
func sameHarness(preset, kind string) bool {
	return strings.HasPrefix(preset, strings.TrimSuffix(kind, "-code")+"-")
}

// The session is stored on its own; an old --resume/--session-id in argv would point at a stale one.
func stripResume(argv []string) []string {
	out := []string{}
	for i := 0; i < len(argv); i++ {
		switch a := argv[i]; {
		case a == "--resume" || a == "-r" || a == "--session-id":
			i++
		case a == "--continue" || a == "-c", strings.HasPrefix(a, "--resume="), strings.HasPrefix(a, "--session-id="):
		default:
			out = append(out, a)
		}
	}
	return out
}

// save writes <dir>/<time>.json and latest.json, unless nothing but the time changed.
func save(dir string, snap *Snapshot, keep int, now time.Time) error {
	if prev, err := os.ReadFile(filepath.Join(dir, "latest.json")); err == nil {
		var p Snapshot
		if json.Unmarshal(prev, &p) == nil && bytes.Equal(content(&p), content(snap)) {
			return nil
		}
	}
	snap.At = now.UTC().Format(time.RFC3339)
	out, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return err
	}
	snaps := filepath.Join(dir, "snaps")
	if err := os.MkdirAll(snaps, 0o700); err != nil {
		return err
	}
	name := filepath.Join(snaps, now.UTC().Format("20060102T150405Z")+".json")
	for _, p := range []string{name, filepath.Join(dir, "latest.json")} {
		if err := writeAtomic(p, out); err != nil {
			return err
		}
	}
	return prune(snaps, keep)
}

// content is a snapshot without its time, for comparing two. Marshal compacts the raw layout
// and sorts map keys, so equal content gives equal bytes.
func content(s *Snapshot) []byte {
	b, _ := json.Marshal(struct {
		S json.RawMessage
		T map[string]*Terminal
	}{s.Spaces, s.Terminals})
	return b
}

func writeAtomic(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func prune(dir string, keep int) error {
	names, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil || len(names) <= keep {
		return err
	}
	sort.Strings(names) // names are UTC timestamps, so this is oldest first
	for _, n := range names[:len(names)-keep] {
		os.Remove(n)
	}
	return nil
}

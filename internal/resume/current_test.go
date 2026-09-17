package resume

import (
	"reflect"
	"strings"
	"testing"

	"github.com/abhirup-dev/herdr-resurrect/internal/manifest"
)

func TestSettledAgent(t *testing.T) {
	for state, want := range map[string]bool{
		"idle":    true,
		"done":    true,
		"working": false,
		"blocked": false,
		"unknown": false,
		"":        false,
	} {
		if got := settledAgent(state); got != want {
			t.Errorf("settledAgent(%q) = %t, want %t", state, got, want)
		}
	}
}

// freshArgv locates the session identity rather than matching a per-agent
// resume flag, so a restart does not silently keep resuming when an agent's
// flag spelling is missing from the table.
func TestFreshArgvDropsResumeAcrossAgentSpellings(t *testing.T) {
	for _, tc := range []struct {
		name string
		argv []string
		sid  string
		want []string
	}{
		{
			name: "claude",
			argv: []string{"claude", "--model", "opus[1m]", "--resume", "old-session"},
			sid:  "old-session",
			want: []string{"claude", "--model", "opus[1m]"},
		},
		{
			name: "pi",
			argv: []string{"pi", "--session", "/tmp/pi/session.json", "--yolo"},
			sid:  "/tmp/pi/session.json",
			want: []string{"pi", "--yolo"},
		},
		{
			name: "codex subcommand",
			argv: []string{"codex", "resume", "abc123"},
			sid:  "abc123",
			want: []string{"codex"},
		},
		{
			name: "joined form",
			argv: []string{"omp", "--resume=abc123", "--effort=high"},
			sid:  "abc123",
			want: []string{"omp", "--effort=high"},
		},
		{
			name: "no session leaves argv alone",
			argv: []string{"claude", "--model", "opus"},
			sid:  "",
			want: []string{"claude", "--model", "opus"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := freshArgv(tc.argv, tc.sid); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("freshArgv() = %#v, want %#v", got, tc.want)
			}
		})
	}
}

// A value that merely looks like a flag argument must survive: only the
// captured session identity is a resume fragment.
func TestFreshArgvKeepsUnrelatedArguments(t *testing.T) {
	argv := []string{"claude", "--settings", "/tmp/session-id-settings.json", "--resume", "session-id"}
	want := []string{"claude", "--settings", "/tmp/session-id-settings.json"}
	if got := freshArgv(argv, "session-id"); !reflect.DeepEqual(got, want) {
		t.Fatalf("freshArgv() = %#v, want %#v", got, want)
	}
}

// Restart is only offered for agent kinds herdr itself detects and controls.
// Herdr populates Agent for exactly that set, so the predicate is derived from
// its detection rather than from a local list that would drift.
func TestRestartSupportAcceptsOnlyRecognizedAgents(t *testing.T) {
	for _, tc := range []struct {
		name    string
		pane    manifest.Pane
		wantErr string
	}{
		{name: "claude", pane: manifest.Pane{Agent: "claude", SID: "abc"}},
		{name: "pi", pane: manifest.Pane{Agent: "pi", SID: "/tmp/s.jsonl"}},
		{name: "codex", pane: manifest.Pane{Agent: "codex", SID: "abc"}},
		{name: "agent without a session", pane: manifest.Pane{Agent: "agy"}},
		{
			name:    "idle shell",
			pane:    manifest.Pane{PaneID: "w1:p1"},
			wantErr: "no agent herdr recognizes is running in w1:p1",
		},
		{
			name:    "foreground command",
			pane:    manifest.Pane{PaneID: "w1:p1", Shell: true, Argv: []string{"vim", "notes.md"}},
			wantErr: "not an agent herdr recognizes",
		},
		{
			name:    "recognized agent this tool cannot resume",
			pane:    manifest.Pane{PaneID: "w1:p1", Agent: "cline", SID: "abc"},
			wantErr: "knows no resume flag for cline",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := RestartSupport(tc.pane)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("RestartSupport() = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("RestartSupport() = nil, want %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("RestartSupport() = %q, want it to mention %q", err, tc.wantErr)
			}
		})
	}
}

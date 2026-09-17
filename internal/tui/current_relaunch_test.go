package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/abhirup-dev/herdr-resurrect/internal/activity"
	"github.com/abhirup-dev/herdr-resurrect/internal/manifest"
)

func TestCurrentRelaunchConfirmationExplainsSafety(t *testing.T) {
	idle := &model{currentRelaunch: &manifest.Pane{Key: "p1", Agent: "claude", State: "idle"}}
	if got := ansi.Strip(idle.currentRelaunchConfirmationBody()); !strings.Contains(got, "idle — restart is safe") {
		t.Fatalf("idle confirmation = %q", got)
	}

	working := &model{currentRelaunch: &manifest.Pane{Key: "p1", Agent: "claude", State: "working"}}
	if got := ansi.Strip(working.currentRelaunchConfirmationBody()); !strings.Contains(got, "working — restart will stop it") {
		t.Fatalf("working confirmation = %q", got)
	}
}

// The restart replaces the pane, so the confirmation must say so rather than
// implying the agent merely restarts inside the pane the user is looking at.
func TestCurrentRelaunchConfirmationDisclosesPaneReplacement(t *testing.T) {
	for _, state := range []string{"idle", "working"} {
		m := &model{currentRelaunch: &manifest.Pane{Key: "p1", Agent: "claude", State: state}}
		got := ansi.Strip(m.currentRelaunchConfirmationBody())
		for _, want := range []string{"replaced by a new one", "Scrollback"} {
			if !strings.Contains(got, want) {
				t.Errorf("%s confirmation omitted %q: %q", state, want, got)
			}
		}
	}
}

func TestReviewCurrentRelaunchRequiresInvokingPane(t *testing.T) {
	t.Setenv("HERDR_SOCKET_PATH", "")
	t.Setenv("HERDR_PANE_ID", "")
	m := &model{}
	if cmd := m.reviewCurrentRelaunch(); cmd != nil {
		t.Fatal("missing caller context returned a command")
	}
	if m.note != "current-agent relaunch requires an invoking Herdr pane" {
		t.Fatalf("note = %q", m.note)
	}
}

func TestCurrentSessionBannerIsSeparateFromPicker(t *testing.T) {
	t.Setenv("HERDR_SOCKET_PATH", "/tmp/sessions/personal/herdr.sock")
	t.Setenv("HERDR_WORKSPACE_ID", "w1")
	m := &model{sessions: []sessionRow{{
		name: "personal", running: true, snaps: []string{"one", "two"},
		activity: activity.Summary{LatestFullAt: time.Now()},
	}}}
	got := ansi.Strip(m.currentSessionBanner())
	for _, want := range []string{
		"CURRENT SESSION · personal", "workspace w1", "2 snapshots",
		"[Press Shift-R to restart current agent]",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("banner %q omitted %q", got, want)
		}
	}
}

// "session" is ambiguous in this tool: a herdr session (work, personal) and an
// agent's own conversation are both sessions. The banner means the latter.
func TestCurrentSessionBannerNamesTheAgentNotTheSession(t *testing.T) {
	t.Setenv("HERDR_SOCKET_PATH", "/tmp/sessions/personal/herdr.sock")
	t.Setenv("HERDR_WORKSPACE_ID", "w1")
	m := &model{sessions: []sessionRow{{name: "personal", running: true}}}
	if got := ansi.Strip(m.currentSessionBanner()); strings.Contains(got, "restart current session") {
		t.Fatalf("banner still says %q", got)
	}
}

// A pane herdr does not recognize as an agent must be refused on the
// confirmation itself, not accepted and then failed during execution.
func TestCurrentRelaunchConfirmationRefusesUnsupportedOccupant(t *testing.T) {
	for _, tc := range []struct {
		name string
		pane manifest.Pane
		want string
	}{
		{
			name: "plain shell",
			pane: manifest.Pane{Key: "p1", PaneID: "w1:p1"},
			want: "no agent herdr recognizes",
		},
		{
			name: "foreground command",
			pane: manifest.Pane{Key: "p1", PaneID: "w1:p1", Shell: true, Argv: []string{"vim", "notes.md"}},
			want: "not an agent herdr recognizes",
		},
		{
			name: "agent with no known resume flag",
			pane: manifest.Pane{Key: "p1", PaneID: "w1:p1", Agent: "cline", SID: "abc", State: "idle"},
			want: "knows no resume flag",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &model{currentRelaunch: &tc.pane}
			got := ansi.Strip(m.currentRelaunchConfirmationBody())
			if !strings.Contains(got, "Restart is not available here.") {
				t.Errorf("confirmation did not refuse: %q", got)
			}
			if !strings.Contains(got, tc.want) {
				t.Errorf("confirmation omitted %q: %q", tc.want, got)
			}
			if strings.Contains(got, "restart is safe") {
				t.Errorf("confirmation offered to proceed: %q", got)
			}
		})
	}
}

// Herdr gives a plugin pane its invocation context as JSON, not as
// HERDR_PANE_ID. Reading only the latter made every restart triggered from the
// keybinding fail with "requires an invoking Herdr pane", because the browser
// runs as a popup and popups never receive it.
func TestInvokingPaneIDPrefersThePluginInvocationContext(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  map[string]string
		want string
	}{
		{
			name: "plugin popup",
			env:  map[string]string{"HERDR_PLUGIN_CONTEXT_JSON": `{"workspace_id":"wV","tab_id":"wV:t1","focused_pane_id":"wV:p1"}`},
			want: "wV:p1",
		},
		{
			name: "context wins over a stale pane id",
			env: map[string]string{
				"HERDR_PLUGIN_CONTEXT_JSON": `{"focused_pane_id":"wV:p1"}`,
				"HERDR_PANE_ID":             "wZ:p9",
			},
			want: "wV:p1",
		},
		{
			name: "active spelling",
			env:  map[string]string{"HERDR_ACTIVE_PANE_ID": "wV:p2"},
			want: "wV:p2",
		},
		{
			name: "browse run directly in a pane",
			env:  map[string]string{"HERDR_PANE_ID": "wV:p3"},
			want: "wV:p3",
		},
		{
			name: "malformed context falls through rather than panicking",
			env: map[string]string{
				"HERDR_PLUGIN_CONTEXT_JSON": "not json",
				"HERDR_PANE_ID":             "wV:p4",
			},
			want: "wV:p4",
		},
		{name: "no context at all", env: map[string]string{}, want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, key := range []string{"HERDR_PLUGIN_CONTEXT_JSON", "HERDR_ACTIVE_PANE_ID", "HERDR_PANE_ID"} {
				t.Setenv(key, tc.env[key])
			}
			if got := invokingPaneID(); got != tc.want {
				t.Fatalf("invokingPaneID() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestInvokingWorkspaceIDPrefersThePluginInvocationContext(t *testing.T) {
	t.Setenv("HERDR_PLUGIN_CONTEXT_JSON", `{"workspace_id":"wV","focused_pane_id":"wV:p1"}`)
	t.Setenv("HERDR_ACTIVE_WORKSPACE_ID", "")
	t.Setenv("HERDR_WORKSPACE_ID", "wZ")
	if got := invokingWorkspaceID(); got != "wV" {
		t.Fatalf("invokingWorkspaceID() = %q, want wV", got)
	}
}

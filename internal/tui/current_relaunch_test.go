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
	if got := ansi.Strip(idle.currentRelaunchConfirmationBody()); !strings.Contains(got, "idle — relaunch is safe") {
		t.Fatalf("idle confirmation = %q", got)
	}

	working := &model{currentRelaunch: &manifest.Pane{Key: "p1", Agent: "claude", State: "working"}}
	if got := ansi.Strip(working.currentRelaunchConfirmationBody()); !strings.Contains(got, "working — relaunch will stop it") {
		t.Fatalf("working confirmation = %q", got)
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
		"[Press Shift-R to restart current session]",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("banner %q omitted %q", got, want)
		}
	}
}

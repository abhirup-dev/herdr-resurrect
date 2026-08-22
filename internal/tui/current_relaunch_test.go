package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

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

func TestCurrentSessionTitleIsPinnedLabel(t *testing.T) {
	got := ansi.Strip(sessionItem{row: sessionRow{name: "personal", running: true}, current: true}.Title())
	if !strings.Contains(got, "CURRENT SESSION · personal") {
		t.Fatalf("title = %q", got)
	}
}

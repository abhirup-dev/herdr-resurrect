package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/abhirup-dev/herdr-resurrect/internal/activity"
)

func TestSessionActivityDescriptionOmitsEmptyCurrentActivity(t *testing.T) {
	row := sessionRow{
		running:        true,
		liveAgents:     0,
		liveWorkspaces: 0,
		activity:       activity.Summary{LatestFullAt: time.Now()},
	}
	got := ansi.Strip(sessionActivityDescription(row, 200))
	if strings.Contains(got, "current") {
		t.Fatalf("empty current activity rendered: %q", got)
	}
}

func TestSessionActivityDescriptionShowsPopulatedCurrentActivity(t *testing.T) {
	row := sessionRow{
		running:        true,
		liveAgents:     1,
		liveWorkspaces: 1,
		activity:       activity.Summary{LatestFullAt: time.Now()},
	}
	got := ansi.Strip(sessionActivityDescription(row, 200))
	if !strings.Contains(got, "current 1 agent, 1 space") {
		t.Fatalf("populated current activity missing: %q", got)
	}
}

func TestArchiveSessionNameRejectsPrivateDirectories(t *testing.T) {
	if archiveSessionName(".repair-backups") {
		t.Fatal("private repair directory was treated as a session")
	}
	if !archiveSessionName("personal") {
		t.Fatal("visible session was excluded")
	}
}

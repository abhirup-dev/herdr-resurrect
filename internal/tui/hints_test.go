package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func hintFixture() []hintGroup {
	return []hintGroup{
		{"MOVE", []hintItem{{"j/k", "move target"}, {"h", "back"}, {"r", "refresh"}}},
		{"SELECT", []hintItem{{"space/tab", "select missing"}, {"l", "inspect subset"}, {"backspace", "clear"}}},
		{"CAPTURE", []hintItem{{"c", "capture subset"}, {"C", "capture all"}, {"x", "capture & stop"}}},
		{"RESTORE", restoreHints()},
		{"PLAN TREE", []hintItem{{"J/K", "scroll plan"}}},
	}
}

// Narrowing the terminal must rewrap the grid, never drop a binding: the whole
// point of the clustered footer is that every key stays visible.
func TestRenderHintGroupsKeepsEveryBindingAtEveryWidth(t *testing.T) {
	groups := hintFixture()
	for _, width := range []int{200, 120, 96, 72, 48, 24} {
		rendered := ansi.Strip(renderHintGroups(width, groups...))
		for _, group := range groups {
			if !strings.Contains(rendered, group.Title) {
				t.Fatalf("width %d dropped group %q", width, group.Title)
			}
			for _, item := range group.Items {
				if !strings.Contains(rendered, item.Key) {
					t.Fatalf("width %d dropped key %q", width, item.Key)
				}
				if !strings.Contains(rendered, item.Label) {
					t.Fatalf("width %d dropped label %q", width, item.Label)
				}
			}
		}
	}
}

func TestRenderHintGroupsWrapsIntoMoreRowsAsWidthShrinks(t *testing.T) {
	groups := hintFixture()
	previous := 0
	for _, width := range []int{200, 120, 96, 72, 48} {
		rows := len(strings.Split(renderHintGroups(width, groups...), "\n"))
		if rows < previous {
			t.Fatalf("width %d produced %d rows, fewer than the %d at the wider size", width, rows, previous)
		}
		previous = rows
	}
	if previous <= len(hintFixture()[0].Items) {
		t.Fatalf("narrow layout never wrapped: %d rows", previous)
	}
}

// A group wider than the terminal still has to render. Dropping it would hide
// the very binding a narrow reader is hunting for.
func TestRenderHintGroupsRendersGroupWiderThanTerminal(t *testing.T) {
	rendered := ansi.Strip(renderHintGroups(4, hintGroup{"RESTORE", restoreHints()}))
	if !strings.Contains(rendered, "confirm restore") {
		t.Fatalf("oversized group vanished: %q", rendered)
	}
}

// The restore path spans two screens, so both keys must be named together.
func TestSnapshotsFooterNamesTheRestoreKeys(t *testing.T) {
	m := &model{width: 160, height: 40, mode: viewSnapshots}
	footer := ansi.Strip(m.footer())
	for _, want := range []string{"R", "review plan", "y", "confirm restore"} {
		if !strings.Contains(footer, want) {
			t.Fatalf("snapshots footer omits %q: %q", want, footer)
		}
	}
}

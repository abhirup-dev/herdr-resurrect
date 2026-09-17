package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func numberedLines(count int) []string {
	lines := make([]string, count)
	for index := range lines {
		lines[index] = fmt.Sprintf("line-%02d", index)
	}
	return lines
}

// Columns are joined side by side, so both must render to exactly the height
// they were asked for or the divider and every row beside it drift apart.
func TestScrollLinesReturnsExactHeight(t *testing.T) {
	m := &model{width: 120, height: 40}
	for _, count := range []int{0, 1, 5, 200} {
		for _, height := range []int{1, 4, 12} {
			offset := 0
			got := m.scrollLines(numberedLines(count), -1, 2, height, 40, &offset)
			if len(got) != height {
				t.Fatalf("%d lines at height %d rendered %d rows", count, height, len(got))
			}
		}
	}
}

// The reported bug: moving the picker cursor on the left reframed the plan tree
// on the right. A column given no cursor must answer only to its own offset.
func TestScrollLinesWithoutCursorIgnoresCursorSteering(t *testing.T) {
	m := &model{width: 120, height: 40}
	lines := numberedLines(100)

	treeScroll := 0
	before := m.scrollLines(lines, -1, 1, 10, 40, &treeScroll)
	if treeScroll != 0 {
		t.Fatalf("untouched column scrolled to %d", treeScroll)
	}

	// Drive a separate column hard to the bottom, exactly as a picker cursor
	// would, and confirm it moved nothing shared.
	pickerScroll := 0
	m.scrollLines(lines, 90, 1, 10, 40, &pickerScroll)
	if pickerScroll == 0 {
		t.Fatal("cursor-steered column did not scroll")
	}

	after := m.scrollLines(lines, -1, 1, 10, 40, &treeScroll)
	if treeScroll != 0 || strings.Join(before, "\n") != strings.Join(after, "\n") {
		t.Fatalf("tree column followed the picker: offset %d", treeScroll)
	}
}

func TestScrollLinesHonoursItsOwnOffset(t *testing.T) {
	m := &model{width: 120, height: 40}
	offset := 20
	got := ansi.Strip(strings.Join(m.scrollLines(numberedLines(100), -1, 1, 6, 40, &offset), "\n"))
	if !strings.Contains(got, "line-21") {
		t.Fatalf("independent offset ignored: %q", got)
	}
}

// J/K exist so the decoupled tree stays reachable; j/k must leave it alone.
func TestPlannerTreeScrollKeysAreIndependentOfThePicker(t *testing.T) {
	m := &model{width: 160, height: 40, mode: viewSnapshots, plannerTreeScroll: 3}
	m.handleSnapshotKey(keyPress("j"))
	m.handleSnapshotKey(keyPress("k"))
	if m.plannerTreeScroll != 3 {
		t.Fatalf("picker movement changed the tree offset to %d", m.plannerTreeScroll)
	}
	m.handleSnapshotKey(keyPress("J"))
	if m.plannerTreeScroll != 4 {
		t.Fatalf("J did not scroll the tree: %d", m.plannerTreeScroll)
	}
	m.handleSnapshotKey(keyPress("K"))
	m.handleSnapshotKey(keyPress("K"))
	m.handleSnapshotKey(keyPress("K"))
	m.handleSnapshotKey(keyPress("K"))
	if m.plannerTreeScroll != 0 {
		t.Fatalf("K scrolled past the top: %d", m.plannerTreeScroll)
	}
}

// keyPress builds the single-rune key messages these handlers match on.
func keyPress(key string) tea.KeyPressMsg {
	code := []rune(key)[0]
	return tea.KeyPressMsg{Code: code, Text: key}
}

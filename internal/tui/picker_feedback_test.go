package tui

import (
	"testing"

	"github.com/abhirup-dev/herdr-resurrect/internal/manifest"
)

func allLivePickerModel() *model {
	workspace := manifest.Workspace{ID: "w1", Label: "work", Tabs: []manifest.Tab{
		{ID: "w1:t1", Label: "agents", Panes: []manifest.Pane{
			{Key: "reviewer", PaneID: "w1:p1", Agent: "pi", Name: "reviewer"},
		}},
		{ID: "w1:t2", Label: "shells", Panes: []manifest.Pane{
			{Key: "w1:p2", PaneID: "w1:p2"},
		}},
	}}
	snapshot := &manifest.Snapshot{Workspaces: []manifest.Workspace{workspace}}
	target := workspaceTarget{key: "work", workspace: workspace, snapshot: snapshot}
	return &model{
		mode:          viewSnapshots,
		width:         120,
		height:        40,
		targets:       []workspaceTarget{target},
		workspacePlan: map[string]workspaceSelection{},
		live:          snapshot,
	}
}

func TestEnteringAllLiveInspectorExplainsWhyNothingIsSelectable(t *testing.T) {
	m := allLivePickerModel()
	m.handleSnapshotKey(keyPress("l"))

	if m.mode != viewInspect {
		t.Fatalf("mode = %v, want inspect", m.mode)
	}
	if m.inspectCursor != -1 {
		t.Fatalf("inspect cursor = %d, want no focusable node", m.inspectCursor)
	}
	const want = "Nothing to resurrect — all captured panes are already live."
	if m.note != want {
		t.Fatalf("note = %q, want %q", m.note, want)
	}
}

func TestNothingToResurrectExplanationIsRed(t *testing.T) {
	if got, want := renderNote(nothingToResurrectNote), styBad.Render(nothingToResurrectNote); got != want {
		t.Fatalf("rendered note = %q, want red error style %q", got, want)
	}
}

func TestInspectorSelectsEveryMissingPaneWithAllKey(t *testing.T) {
	m := allLivePickerModel()
	m.live = &manifest.Snapshot{}
	m.mode = viewInspect
	m.inspectTarget = m.targets[0]
	m.inspectCursor = firstFocusableNode(inspectNodes(m.inspectTarget, m.live))

	m.handleInspectKey(keyPress("a"))

	selection := m.workspacePlan[m.inspectTarget.key]
	if selected, total, live := selectedPaneCount(selection, m.live); selected != 2 || total != 2 || live != 0 {
		t.Fatalf("selected/total/live = %d/%d/%d, want 2/2/0", selected, total, live)
	}
}

func TestAllLiveInspectorRepeatsExplanationForInertKeys(t *testing.T) {
	for _, key := range []string{"j", "k", " ", "a"} {
		t.Run(key, func(t *testing.T) {
			m := allLivePickerModel()
			m.handleSnapshotKey(keyPress("l"))
			m.note = ""

			m.handleInspectKey(keyPress(key))

			const want = "Nothing to resurrect — all captured panes are already live."
			if m.note != want {
				t.Fatalf("note after %q = %q, want %q", key, m.note, want)
			}
		})
	}
}

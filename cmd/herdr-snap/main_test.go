package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestStripResume(t *testing.T) {
	got := stripResume([]string{"claude", "--model", "opus", "--resume", "abc", "-c", "--session-id=x", "--effort", "medium"})
	want := []string{"claude", "--model", "opus", "--effort", "medium"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestSaveSkipsUnchangedAndPrunes(t *testing.T) {
	dir := t.TempDir()
	snap := func(sess string) *Snapshot {
		return &Snapshot{V: 1, Spaces: json.RawMessage(`[{"id":"sp1"}]`),
			Terminals: map[string]*Terminal{"t1": {Kind: "claude-code", Cwd: "/x", Session: sess}}}
	}
	t0 := time.Date(2026, 11, 6, 10, 0, 0, 0, time.UTC)
	count := func() int { n, _ := filepath.Glob(filepath.Join(dir, "snaps", "*.json")); return len(n) }

	save(dir, snap("a"), 2, t0)
	save(dir, snap("a"), 2, t0.Add(time.Minute)) // unchanged: no new file
	if count() != 1 {
		t.Fatalf("unchanged snapshot written: %d files", count())
	}
	save(dir, snap("b"), 2, t0.Add(2*time.Minute))
	save(dir, snap("c"), 2, t0.Add(3*time.Minute))
	if count() != 2 {
		t.Fatalf("prune: %d files", count())
	}
	b, _ := os.ReadFile(filepath.Join(dir, "latest.json"))
	var latest Snapshot
	json.Unmarshal(b, &latest)
	if latest.Terminals["t1"].Session != "c" {
		t.Fatalf("latest is %q", latest.Terminals["t1"].Session)
	}
}

func TestSameHarness(t *testing.T) {
	for _, c := range []struct {
		preset, kind string
		want         bool
	}{{"claude-hc", "claude-code", true}, {"pi-herdr", "pi", true}, {"codex-hc", "claude-code", false}, {"pi-hc", "pix", false}} {
		if sameHarness(c.preset, c.kind) != c.want {
			t.Errorf("sameHarness(%q, %q) != %v", c.preset, c.kind, c.want)
		}
	}
}

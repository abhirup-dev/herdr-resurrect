package resume

import (
	"reflect"
	"testing"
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

func TestFreshClaudeArgvDropsOnlyResumeArguments(t *testing.T) {
	got := freshClaudeArgv([]string{"claude", "--model", "opus", "--resume", "old-session", "--effort=high", "--resume=other"})
	want := []string{"claude", "--model", "opus", "--effort=high"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("freshClaudeArgv() = %#v, want %#v", got, want)
	}
}

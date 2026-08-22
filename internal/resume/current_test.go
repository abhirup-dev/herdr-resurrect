package resume

import "testing"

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

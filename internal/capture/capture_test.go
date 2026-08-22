package capture

import (
	"reflect"
	"testing"
)

func TestForegroundFallbackMatchesExactExecutableKind(t *testing.T) {
	info := processInfo{ForegroundProcesses: []foregroundProcess{
		{Pid: 10, Argv: []string{"/usr/local/bin/pip"}},
		{Pid: 11, Argv: []string{"/opt/tools/pi"}},
	}}
	got := foreground(&info, "pi")
	if got == nil || got.Pid != 11 {
		t.Fatalf("foreground() = %#v, want pid 11", got)
	}
}

func TestForegroundFallbackRejectsAmbiguousAgentProcesses(t *testing.T) {
	info := processInfo{ForegroundProcesses: []foregroundProcess{
		{Pid: 10, Argv: []string{"/usr/local/bin/claude"}},
		{Pid: 11, Argv: []string{"/opt/tools/claude"}},
	}}
	if got := foreground(&info, "claude"); got != nil {
		t.Fatalf("foreground() chose ambiguous process %#v", got)
	}
}

func TestForegroundPrefersRecognizedAgentOverWrapperLeader(t *testing.T) {
	info := processInfo{
		ForegroundProcessGroupID: 20,
		ForegroundProcesses: []foregroundProcess{
			{Pid: 20, Argv: []string{"/usr/bin/env"}},
			{Pid: 21, Argv: []string{"/usr/local/bin/claude"}},
		},
	}
	got := foreground(&info, "claude")
	if got == nil || got.Pid != 21 {
		t.Fatalf("foreground() = %#v, want recognized agent", got)
	}
	got = foreground(&info, "")
	if got == nil || got.Pid != 20 {
		t.Fatalf("foreground() = %#v, want non-agent process-group leader", got)
	}
}

func TestStructuredArgvUsesNativeResolvedExecutable(t *testing.T) {
	got := structuredArgv([]string{"claude", "--model", "sonnet"}, "/opt/bin/claude")
	want := []string{"/opt/bin/claude", "--model", "sonnet"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("structuredArgv() = %#v, want %#v", got, want)
	}
}

package capture

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestRedactedArgvRemovesSensitiveValues(t *testing.T) {
	argv := []string{
		"agent", "--api-key=dummy-value", "--token", "dummy-value",
		"--header", "Authorization: Bearer dummy-value", "Authorization: Bearer dummy-value",
		"--settings", "safe.json", "HEADER=Authorization: Bearer dummy-value",
	}
	got := redactedArgv(argv)
	want := []string{
		"agent", "--api-key=<redacted>", "--token", "<redacted>",
		"--header", "<redacted>", "<redacted>",
		"--settings", "safe.json", "HEADER=<redacted>",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("redactedArgv() = %#v, want %#v", got, want)
	}
}

func TestRedactedArgv0RemovesSensitiveValues(t *testing.T) {
	if got := redactedArgv0("node --token dummy-value"); got != "<redacted>" {
		t.Fatalf("redactedArgv0() = %q", got)
	}
	if got := redactedArgv0("node"); got != "node" {
		t.Fatalf("redactedArgv0() = %q", got)
	}
}

func TestObservePaneUsesNativeMetadataWithoutEnvironment(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "herdr")
	script := `#!/bin/sh
printf '%s' '{"result":{"process_info":{"pane_id":"w1:p2","shell_pid":100,"foreground_process_group_id":200,"foreground_processes":[{"pid":200,"name":"node","argv":["node","--token","dummy-value"],"argv0":"node","cmdline":"node --token dummy-value","cwd":"/work","env":{"API_TOKEN":"dummy-value"}}]}}}'
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERDR_BIN_PATH", bin)
	t.Setenv("HERDR_ENV", "1")

	got, err := ObservePane("personal", "w1:p2")
	if err != nil {
		t.Fatal(err)
	}
	want := ProcessObservation{
		SchemaVersion:            1,
		Source:                   "herdr.pane.process_info",
		PaneID:                   "w1:p2",
		ShellPID:                 100,
		ForegroundProcessGroupID: 200,
		ForegroundProcesses: []ObservedProcess{{
			PID: 200, Name: "node", Argv: []string{"node", "--token", "<redacted>"}, Argv0: "node", Cwd: "/work",
		}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ObservePane() = %#v, want %#v", got, want)
	}
}

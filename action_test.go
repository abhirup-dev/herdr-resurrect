package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestActionProcessInfoEmitsSafeStructuredJSON(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "herdr")
	script := `#!/bin/sh
printf '%s' '{"result":{"process_info":{"pane_id":"w1:p2","shell_pid":100,"foreground_process_group_id":200,"foreground_processes":[{"pid":200,"name":"node","argv":["node","--api-key=dummy-value"],"argv0":"node","cmdline":"node --api-key=dummy-value","cwd":"/work","env":{"API_TOKEN":"dummy-value"}}]}}}'
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERDR_BIN_PATH", bin)
	t.Setenv("HERDR_ENV", "1")
	t.Setenv("HERDR_PANE_ID", "w1:p2")

	previous := os.Stdout
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = writer
	code := actionProcessInfo(nil)
	_ = writer.Close()
	os.Stdout = previous
	output, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if code != 0 {
		t.Fatalf("actionProcessInfo() = %d", code)
	}
	if strings.Contains(string(output), "dummy-value") || strings.Contains(string(output), "cmdline") || strings.Contains(string(output), "env") {
		t.Fatalf("process info action exposed sensitive process data: %s", output)
	}
	var got map[string]any
	if err := json.Unmarshal(output, &got); err != nil {
		t.Fatalf("action output is not JSON: %v", err)
	}
	if got["source"] != "herdr.pane.process_info" || got["pane_id"] != "w1:p2" {
		t.Fatalf("action observation = %#v", got)
	}
}

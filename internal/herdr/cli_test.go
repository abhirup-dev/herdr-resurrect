package herdr

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunRedactsEnvironmentValuesFromErrors(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "herdr")
	secret := "test-secret-with-spaces"
	script := "#!/bin/sh\nprintf 'server repeated: %s\\n' \"$4\" >&2\nexit 1\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERDR_BIN_PATH", bin)

	_, err := Run("pane", "split", "--env", "API_TOKEN="+secret)
	if err == nil {
		t.Fatal("Run succeeded")
	}
	message := err.Error()
	if strings.Contains(message, secret) {
		t.Fatalf("error exposed environment value: %s", message)
	}
	if !strings.Contains(message, "API_TOKEN=<redacted>") {
		t.Fatalf("error omitted redacted environment marker: %s", message)
	}
}

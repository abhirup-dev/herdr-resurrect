package resume

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsureServerUsesStructuredAttachPayload(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "herdr")
	state := filepath.Join(dir, "server-up")
	logPath := filepath.Join(dir, "pane-run")
	script := `#!/bin/sh
case " $* " in
  *" workspace list "*)
    [ -f "$FAKE_SERVER_STATE" ] || exit 1
    printf '{"result":{}}'
    ;;
  *" pane split "*) printf '{"result":{"pane":{"pane_id":"boot-pane"}}}' ;;
  *" pane run "*)
    printf '%s\n' "$*" >"$FAKE_SERVER_LOG"
    : >"$FAKE_SERVER_STATE"
    printf '{"result":{}}'
    ;;
  *) printf '{"result":{}}' ;;
esac
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERDR_BIN_PATH", bin)
	t.Setenv("HERDR_ENV", "1")
	t.Setenv("FAKE_SERVER_STATE", state)
	t.Setenv("FAKE_SERVER_LOG", logPath)

	session := "test; printf injected"
	if err := EnsureServer(session); err != nil {
		t.Fatal(err)
	}
	logged, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	command := string(logged)
	if !strings.Contains(command, "__launch-payload") {
		t.Fatalf("attach did not use structured payload: %s", command)
	}
	if strings.Contains(command, session) || strings.Contains(command, "printf injected") {
		t.Fatalf("session name reached shell command: %s", command)
	}
	var payloadPath string
	for _, field := range strings.Fields(command) {
		field = strings.Trim(field, "'")
		if strings.HasSuffix(field, "/payload.json") {
			payloadPath = field
			break
		}
	}
	if payloadPath == "" {
		t.Fatalf("attach command omitted payload path: %s", command)
	}
	if _, err := os.Stat(payloadPath); err != nil {
		t.Fatalf("attach payload disappeared before the boot shell could consume it: %v", err)
	}
	defer os.RemoveAll(filepath.Dir(payloadPath))
}

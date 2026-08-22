//go:build darwin || linux

package launch

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestExecuteUsesStructuredArgvEnvironmentAndCwd(t *testing.T) {
	if path := os.Getenv("HERDR_RESURRECT_PAYLOAD_HELPER"); path != "" {
		if err := Execute(path); err != nil {
			_, _ = os.Stderr.WriteString(err.Error())
			os.Exit(1)
		}
		return
	}

	dir := t.TempDir()
	cwd := t.TempDir()
	output := filepath.Join(t.TempDir(), "result")
	payloadPath := filepath.Join(dir, "payload.json")
	payload := Payload{
		Version: payloadVersion,
		Argv: []string{
			"sh", "-c", `printf '%s\n%s\n' "$HERDR_TEST_VALUE" "$PWD" >"$HERDR_TEST_OUTPUT"`,
		},
		Cwd: cwd,
		Env: map[string]string{
			"HERDR_TEST_VALUE":  "alpha beta\nline two",
			"HERDR_TEST_OUTPUT": output,
			"PATH":              "/captured/path/that-no-longer-exists",
		},
		LaunchPath: os.Getenv("PATH"),
	}
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(payloadPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(os.Args[0], "-test.run=TestExecuteUsesStructuredArgvEnvironmentAndCwd")
	command.Env = []string{
		"HERDR_RESURRECT_PAYLOAD_HELPER=" + payloadPath,
		"PATH=/destination/path/that-no-longer-exists",
	}
	if combined, err := command.CombinedOutput(); err != nil {
		t.Fatalf("helper: %v: %s", err, combined)
	}
	result, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	resolvedCwd, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(result), "\n"), "\n")
	if len(lines) != 3 || lines[0] != "alpha beta" || lines[1] != "line two" || lines[2] != resolvedCwd {
		t.Fatalf("helper output = %q", result)
	}
	if _, err := os.Stat(payloadPath); !os.IsNotExist(err) {
		t.Fatalf("payload was not removed: %v", err)
	}
}

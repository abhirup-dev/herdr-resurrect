// Package herdr is a thin client over the herdr CLI. The entire CLI is the
// plugin API; prefer HERDR_BIN_PATH (injected by the herdr plugin host) so
// the same code works when invoked as a plugin action or as a plain CLI.
package herdr

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Bin returns the herdr binary path to invoke.
func Bin() string {
	if p := os.Getenv("HERDR_BIN_PATH"); p != "" {
		return p
	}
	return "herdr"
}

// SessionScope returns argv that targets the named session ("" = default
// selection via env/socket). --session outranks HERDR_SOCKET_PATH.
func SessionScope(session string) []string {
	if session == "" {
		return nil
	}
	return []string{"--session", session}
}

// Run executes a herdr command and returns its stdout. Server errors come
// back as JSON on stderr with exit 1; syntax errors exit 2 with no JSON.
func Run(args ...string) ([]byte, error) {
	cmd := exec.Command(Bin(), args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("herdr %v: %w (stderr: %s)", redactedArgs(args), err, redactedOutput(stderr.String(), args))
	}
	return stdout.Bytes(), nil
}

func redactedArgs(args []string) []string {
	redacted := append([]string(nil), args...)
	for i := 0; i < len(redacted); i++ {
		if redacted[i] == "--env" && i+1 < len(redacted) {
			key, _, ok := strings.Cut(redacted[i+1], "=")
			if ok {
				redacted[i+1] = key + "=<redacted>"
			}
			i++
			continue
		}
		if strings.HasPrefix(redacted[i], "--env=") {
			key, _, ok := strings.Cut(strings.TrimPrefix(redacted[i], "--env="), "=")
			if ok {
				redacted[i] = "--env=" + key + "=<redacted>"
			}
		}
	}
	return redacted
}

func redactedOutput(output string, args []string) string {
	for i := 0; i < len(args); i++ {
		var assignment string
		switch {
		case args[i] == "--env" && i+1 < len(args):
			assignment = args[i+1]
			i++
		case strings.HasPrefix(args[i], "--env="):
			assignment = strings.TrimPrefix(args[i], "--env=")
		}
		_, value, ok := strings.Cut(assignment, "=")
		if ok && value != "" {
			output = strings.ReplaceAll(output, value, "<redacted>")
		}
	}
	return output
}

// RunRawInto executes a herdr command and decodes its stdout directly into
// v. Use for the few commands that emit bare JSON instead of the
// id/result envelope: `session list --json`, `api schema`, `plugin list`.
func RunRawInto(v any, args ...string) error {
	out, err := Run(args...)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(out, v); err != nil {
		return fmt.Errorf("herdr %v: decode: %w", redactedArgs(args), err)
	}
	return nil
}

// RunInto executes a herdr command and decodes its `result` object into v.
func RunInto(v any, args ...string) error {
	out, err := Run(args...)
	if err != nil {
		return err
	}
	var env struct {
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(out, &env); err != nil {
		return fmt.Errorf("herdr %v: decode: %w", redactedArgs(args), err)
	}
	if err := json.Unmarshal(env.Result, v); err != nil {
		return fmt.Errorf("herdr %v: result decode: %w", redactedArgs(args), err)
	}
	return nil
}

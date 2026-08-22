//go:build darwin || linux

package launch

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

func shellCommand(binary, payload string) (string, error) {
	return posixQuote(binary) + " __launch-payload " + posixQuote(payload), nil
}

func posixQuote(value string) string {
	if value != "" && strings.IndexFunc(value, func(r rune) bool {
		return !strings.ContainsRune("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_@%+=:,./-", r)
	}) < 0 {
		return value
	}
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}

func validatePrivateFile(mode os.FileMode) error {
	if mode.Perm()&0o077 != 0 {
		return fmt.Errorf("launch payload is not private")
	}
	return nil
}

func execute(argv, environment []string, fallbackExecutable string) error {
	path, err := exec.LookPath(argv[0])
	if err != nil && fallbackExecutable != "" {
		path, err = filepath.Abs(fallbackExecutable)
	}
	if err != nil {
		return fmt.Errorf("resolve launch executable: %w", err)
	}
	return syscall.Exec(path, argv, environment)
}

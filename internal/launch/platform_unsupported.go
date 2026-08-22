//go:build !darwin && !linux && !windows

package launch

import (
	"fmt"
	"os"
	"runtime"
)

func shellCommand(binary, payload string) (string, error) {
	return "", fmt.Errorf("structured launch is unsupported on %s", runtime.GOOS)
}

func validatePrivateFile(os.FileMode) error {
	return nil
}

func execute(_, _ []string, _ string) error {
	return fmt.Errorf("structured launch is unsupported on %s", runtime.GOOS)
}

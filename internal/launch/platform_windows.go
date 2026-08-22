//go:build windows

package launch

import (
	"fmt"
	"os"
)

func shellCommand(_, _ string) (string, error) {
	return "", fmt.Errorf("structured launch is unavailable on Windows until Herdr exposes argv-native execution")
}

func validatePrivateFile(os.FileMode) error {
	return nil
}

func execute(_, _ []string, _ string) error {
	return fmt.Errorf("structured launch is unavailable on Windows until Herdr exposes argv-native execution")
}

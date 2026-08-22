//go:build linux

package capture

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

func processEnv(pid int) (map[string]string, error) {
	if pid <= 0 {
		return nil, fmt.Errorf("%w: invalid process ID", errProcessEnvUnavailable)
	}
	data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "environ"))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errProcessEnvUnavailable, err)
	}
	return parseNULenv(data)
}

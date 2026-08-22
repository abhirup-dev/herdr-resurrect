//go:build !darwin && !linux && !windows

package capture

import (
	"fmt"
	"runtime"
)

func processEnv(pid int) (map[string]string, error) {
	return nil, fmt.Errorf("%w on %s for process %d", errProcessEnvUnavailable, runtime.GOOS, pid)
}

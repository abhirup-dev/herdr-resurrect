//go:build windows

package capture

import "fmt"

func processEnv(pid int) (map[string]string, error) {
	return nil, fmt.Errorf("%w on Windows for process %d; Herdr must expose a structured environment API", errProcessEnvUnavailable, pid)
}

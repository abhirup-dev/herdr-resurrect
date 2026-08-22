//go:build darwin

package capture

import (
	"bytes"
	"encoding/binary"
	"fmt"

	"golang.org/x/sys/unix"
)

const maxProcessArgs = 4096

func processEnv(pid int) (map[string]string, error) {
	if pid <= 0 {
		return nil, fmt.Errorf("%w: invalid process ID", errProcessEnvUnavailable)
	}
	data, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errProcessEnvUnavailable, err)
	}
	envBlock, err := procargs2Environment(data)
	if err != nil {
		return nil, err
	}
	return parseNULenv(envBlock)
}

func procargs2Environment(data []byte) ([]byte, error) {
	if len(data) < 4 {
		return nil, fmt.Errorf("%w: truncated argument count", errProcessEnvUnavailable)
	}
	argc := int(binary.LittleEndian.Uint32(data[:4]))
	if argc < 0 || argc > maxProcessArgs {
		return nil, fmt.Errorf("%w: invalid argument count", errProcessEnvUnavailable)
	}
	data = data[4:]

	execEnd := bytes.IndexByte(data, 0)
	if execEnd < 0 {
		return nil, fmt.Errorf("%w: unterminated executable path", errProcessEnvUnavailable)
	}
	pos := execEnd + 1
	for pos < len(data) && data[pos] == 0 {
		pos++
	}
	for range argc {
		if pos >= len(data) {
			return nil, fmt.Errorf("%w: truncated argument vector", errProcessEnvUnavailable)
		}
		end := bytes.IndexByte(data[pos:], 0)
		if end < 0 {
			return nil, fmt.Errorf("%w: unterminated argument", errProcessEnvUnavailable)
		}
		pos += end + 1
	}

	envStart := pos
	for pos < len(data) {
		end := bytes.IndexByte(data[pos:], 0)
		if end < 0 {
			return nil, fmt.Errorf("%w: unterminated environment", errProcessEnvUnavailable)
		}
		if end == 0 {
			return data[envStart : pos+1], nil
		}
		pos += end + 1
	}
	return nil, fmt.Errorf("%w: missing environment terminator", errProcessEnvUnavailable)
}

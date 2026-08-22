package capture

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

var errProcessEnvUnavailable = errors.New("process environment unavailable")

func parseNULenv(data []byte) (map[string]string, error) {
	env := map[string]string{}
	for len(data) > 0 {
		end := bytes.IndexByte(data, 0)
		if end < 0 {
			return nil, fmt.Errorf("%w: unterminated entry", errProcessEnvUnavailable)
		}
		if end == 0 {
			if len(bytes.Trim(data, "\x00")) != 0 {
				return nil, fmt.Errorf("%w: embedded empty entry", errProcessEnvUnavailable)
			}
			break
		}
		entry := data[:end]
		if !utf8.Valid(entry) {
			return nil, fmt.Errorf("%w: non-UTF-8 entry", errProcessEnvUnavailable)
		}
		key, value, ok := strings.Cut(string(entry), "=")
		if !ok || key == "" {
			return nil, fmt.Errorf("%w: malformed entry", errProcessEnvUnavailable)
		}
		if _, exists := env[key]; exists {
			return nil, fmt.Errorf("%w: duplicate key %q", errProcessEnvUnavailable, key)
		}
		env[key] = value
		data = data[end+1:]
	}
	return env, nil
}

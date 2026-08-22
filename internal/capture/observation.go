package capture

import (
	"fmt"
	"strings"

	"github.com/abhirup-dev/herdr-resurrect/internal/herdr"
)

// ProcessObservation is the environment-free portion of Herdr's native pane
// process metadata. It is safe to display or write as diagnostic JSON.
type ProcessObservation struct {
	SchemaVersion            int               `json:"schema_version"`
	Source                   string            `json:"source"`
	PaneID                   string            `json:"pane_id"`
	ShellPID                 int               `json:"shell_pid"`
	ForegroundProcessGroupID int               `json:"foreground_process_group_id"`
	ForegroundProcesses      []ObservedProcess `json:"foreground_processes"`
}

// ObservedProcess deliberately excludes Cmdline and Env. Either can contain
// credentials; structured argv is redacted conservatively before display.
type ObservedProcess struct {
	PID   int      `json:"pid"`
	Name  string   `json:"name,omitempty"`
	Argv  []string `json:"argv,omitempty"`
	Argv0 string   `json:"argv0,omitempty"`
	Cwd   string   `json:"cwd,omitempty"`
}

// ObservePane reads Herdr's structured process metadata without inspecting a
// process environment or invoking a shell.
func ObservePane(session, paneID string) (ProcessObservation, error) {
	if paneID == "" {
		return ProcessObservation{}, fmt.Errorf("process observation needs a pane ID")
	}
	var result struct {
		ProcessInfo processInfo `json:"process_info"`
	}
	args := append(herdr.SessionScope(session), "pane", "process-info", "--pane", paneID)
	if err := herdr.RunInto(&result, args...); err != nil {
		return ProcessObservation{}, err
	}
	observation := ProcessObservation{
		SchemaVersion:            1,
		Source:                   "herdr.pane.process_info",
		PaneID:                   firstNonEmpty(result.ProcessInfo.PaneID, paneID),
		ShellPID:                 result.ProcessInfo.ShellPid,
		ForegroundProcessGroupID: result.ProcessInfo.ForegroundProcessGroupID,
		ForegroundProcesses:      make([]ObservedProcess, 0, len(result.ProcessInfo.ForegroundProcesses)),
	}
	for _, process := range result.ProcessInfo.ForegroundProcesses {
		observation.ForegroundProcesses = append(observation.ForegroundProcesses, ObservedProcess{
			PID:   process.Pid,
			Name:  process.Name,
			Argv:  redactedArgv(process.Argv),
			Argv0: redactedArgv0(process.Argv0),
			Cwd:   process.Cwd,
		})
	}
	return observation, nil
}

func redactedArgv0(argv0 string) string {
	if sensitiveArgument(argv0) || sensitiveValue(argv0) {
		return "<redacted>"
	}
	return argv0
}

func redactedArgv(argv []string) []string {
	result := append([]string(nil), argv...)
	for i, arg := range result {
		key, value, hasValue := strings.Cut(arg, "=")
		if sensitiveArgument(key) {
			if hasValue {
				result[i] = key + "=<redacted>"
			} else if strings.HasPrefix(key, "-") && i+1 < len(result) {
				result[i+1] = "<redacted>"
			} else {
				result[i] = "<redacted>"
			}
			continue
		}
		if headerArgument(key) && i+1 < len(result) && sensitiveValue(result[i+1]) {
			result[i+1] = "<redacted>"
			continue
		}
		if sensitiveValue(arg) || (hasValue && sensitiveAssignment(key, value)) {
			if hasValue {
				result[i] = key + "=<redacted>"
			} else {
				result[i] = "<redacted>"
			}
		}
	}
	return result
}

func sensitiveArgument(value string) bool {
	value = strings.TrimLeft(strings.ToUpper(value), "-")
	return strings.Contains(value, "TOKEN") || strings.Contains(value, "SECRET") ||
		strings.Contains(value, "PASSWORD") || strings.Contains(value, "API-KEY") ||
		strings.Contains(value, "API_KEY") || strings.Contains(value, "AUTHORIZATION") ||
		strings.Contains(value, "CREDENTIAL")
}

func headerArgument(value string) bool {
	switch strings.TrimLeft(strings.ToUpper(value), "-") {
	case "H", "HEADER", "HEADERS":
		return true
	default:
		return false
	}
}

func sensitiveValue(value string) bool {
	value = strings.ToUpper(strings.TrimSpace(value))
	return strings.HasPrefix(value, "AUTHORIZATION:") || strings.HasPrefix(value, "BEARER ")
}

func sensitiveAssignment(key, value string) bool {
	return sensitiveArgument(key) || strings.Contains(strings.ToUpper(value), "AUTHORIZATION:")
}

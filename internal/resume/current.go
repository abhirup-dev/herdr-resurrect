package resume

import (
	"fmt"
	"strings"
	"time"

	"github.com/abhirup-dev/herdr-resurrect/internal/capture"
	"github.com/abhirup-dev/herdr-resurrect/internal/herdr"
	"github.com/abhirup-dev/herdr-resurrect/internal/manifest"
)

const currentPaneExitAttempts = 15

// CurrentPane captures the launch state of a live agent in one pane. It is
// deliberately in-memory: a current-agent relaunch must not create an archive
// merely to restart the caller's own agent.
func CurrentPane(session, paneID string) (manifest.Pane, error) {
	snapshot, err := capture.Session(capture.Options{Session: session, PaneIDs: []string{paneID}})
	if err != nil {
		return manifest.Pane{}, err
	}
	for _, workspace := range snapshot.Workspaces {
		for _, tab := range workspace.Tabs {
			for _, pane := range tab.Panes {
				if pane.PaneID == paneID {
					if pane.Agent == "" {
						return manifest.Pane{}, fmt.Errorf("pane %s has no recognized agent", paneID)
					}
					return pane, nil
				}
			}
		}
	}
	return manifest.Pane{}, fmt.Errorf("pane %s disappeared during capture", paneID)
}

// RelaunchCurrentPane exits a confirmed Claude agent and launches a fresh
// process into the same pane from a new structured capture. It is intentionally
// limited to Claude until every supported agent has a native, non-destructive
// exit command.
func RelaunchCurrentPane(session, paneID string, expected manifest.Pane) error {
	return relaunchCurrentPane(session, paneID, expected, false)
}

// RestartCurrentPaneFresh starts a new Claude session in the same pane while
// retaining the current agent's non-resume launch arguments and CWD.
func RestartCurrentPaneFresh(session, paneID string, expected manifest.Pane) error {
	return relaunchCurrentPane(session, paneID, expected, true)
}

func relaunchCurrentPane(session, paneID string, expected manifest.Pane, fresh bool) error {
	current, err := CurrentPane(session, paneID)
	if err != nil {
		return err
	}
	if current.Agent != expected.Agent || current.SID != expected.SID {
		return fmt.Errorf("current agent changed; review before relaunching")
	}
	if settledAgent(expected.State) && !settledAgent(current.State) {
		return fmt.Errorf("current agent became %s; review before relaunching", current.State)
	}
	if current.Agent != "claude" {
		return fmt.Errorf("current-agent relaunch supports Claude only; %s has no safe exit command", current.Agent)
	}
	if fresh {
		current.SID = ""
		current.Argv = freshClaudeArgv(current.Argv)
	}
	if _, err := herdr.Run(append(herdr.SessionScope(session), "pane", "send-text", paneID, "/exit")...); err != nil {
		return fmt.Errorf("request agent exit: %w", err)
	}
	if _, err := herdr.Run(append(herdr.SessionScope(session), "pane", "send-keys", paneID, "enter")...); err != nil {
		return fmt.Errorf("confirm agent exit: %w", err)
	}
	if err := waitForIdleShell(session, paneID); err != nil {
		return err
	}
	if err := launchInPane(session, paneID, current, current.Cwd); err != nil {
		return fmt.Errorf("relaunch current agent: %w", err)
	}
	return nil
}

func settledAgent(state string) bool {
	return state == "idle" || state == "done"
}

func freshClaudeArgv(argv []string) []string {
	result := make([]string, 0, len(argv))
	for i := 0; i < len(argv); i++ {
		switch argv[i] {
		case "--resume":
			i++
			continue
		default:
			if strings.HasPrefix(argv[i], "--resume=") {
				continue
			}
			result = append(result, argv[i])
		}
	}
	return result
}

func waitForIdleShell(session, paneID string) error {
	for range currentPaneExitAttempts {
		var result struct {
			ProcessInfo struct {
				ForegroundProcessGroupID int `json:"foreground_process_group_id"`
				ShellPID                 int `json:"shell_pid"`
			} `json:"process_info"`
		}
		if err := herdr.RunInto(&result, append(herdr.SessionScope(session), "pane", "process-info", "--pane", paneID)...); err == nil &&
			result.ProcessInfo.ShellPID > 0 && result.ProcessInfo.ForegroundProcessGroupID == result.ProcessInfo.ShellPID {
			return nil
		}
		time.Sleep(time.Second)
	}
	return fmt.Errorf("agent did not return to an idle shell in %s within %ds", paneID, currentPaneExitAttempts)
}

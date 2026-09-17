package resume

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/abhirup-dev/herdr-resurrect/internal/capture"
	"github.com/abhirup-dev/herdr-resurrect/internal/herdr"
	"github.com/abhirup-dev/herdr-resurrect/internal/launch"
	"github.com/abhirup-dev/herdr-resurrect/internal/manifest"
	"github.com/abhirup-dev/herdr-resurrect/internal/strategy"
)

const paneCloseAttempts = 15

// CurrentPane captures the launch state of one pane. It is deliberately
// in-memory: restarting the caller's own agent must not create an archive.
//
// A pane with no agent is returned rather than rejected, so callers can
// explain why it cannot be restarted. Use RestartSupport to decide.
func CurrentPane(session, paneID string) (manifest.Pane, error) {
	snapshot, err := capture.Session(capture.Options{Session: session, PaneIDs: []string{paneID}})
	if err != nil {
		return manifest.Pane{}, err
	}
	for _, workspace := range snapshot.Workspaces {
		for _, tab := range workspace.Tabs {
			for _, pane := range tab.Panes {
				if pane.PaneID == paneID {
					return pane, nil
				}
			}
		}
	}
	return manifest.Pane{}, fmt.Errorf("pane %s disappeared during capture", paneID)
}

// RestartSupport reports why a pane cannot be restarted, or nil when it can.
// The CLI and the TUI confirmation share it so they never disagree.
//
// Herdr populates Agent only for the agent kinds it can detect and control,
// so a non-empty Agent is exactly the "herdr-supported agent" test. Deriving
// it this way rather than from a local list means the two cannot drift apart
// as herdr adds kinds.
func RestartSupport(pane manifest.Pane) error {
	if pane.Agent == "" {
		if pane.Shell && len(pane.Argv) > 0 {
			return fmt.Errorf("%s is running %s, not an agent herdr recognizes",
				pane.PaneID, strategy.Describe(pane.Argv))
		}
		return fmt.Errorf("no agent herdr recognizes is running in %s", pane.PaneID)
	}
	if pane.SID != "" {
		if _, ok := strategy.ResumeArgs(pane.Agent, pane.SID); !ok {
			return fmt.Errorf("herdr-resurrect knows no resume flag for %s, so a restart would lose this session",
				pane.Agent)
		}
	}
	return nil
}

// RelaunchCurrentPane replaces one live agent pane with an equivalent pane
// running the same agent, resumed into the same native session.
func RelaunchCurrentPane(session, paneID string, expected manifest.Pane) error {
	return relaunchCurrentPane(session, paneID, expected, false)
}

// RestartCurrentPaneFresh starts a new native session in the replacement pane
// while retaining the current agent's other launch arguments and CWD.
func RestartCurrentPaneFresh(session, paneID string, expected manifest.Pane) error {
	return relaunchCurrentPane(session, paneID, expected, true)
}

// relaunchCurrentPane recreates the pane rather than asking the agent to quit.
//
// Herdr exposes no primitive that ends a foreground process in place: the pane
// surface offers close, split, and input, and the agent surface offers no stop
// at all. Typing an exit command is therefore the only in-place option, and it
// is a poor one — the command differs per agent, depends on that agent's
// current keybindings, and silently does nothing when a harness does not
// implement it. Splitting a replacement pane and closing the original needs no
// cooperation from whatever is running, so it works for every agent kind.
//
// Splitting before closing is deliberate. The replacement takes half of the
// original rectangle, and closing the original collapses the split so the
// replacement inherits the whole of it. Closing first would risk taking the
// tab, and the workspace, down with the pane's last occupant.
func relaunchCurrentPane(session, paneID string, expected manifest.Pane, fresh bool) error {
	current, err := CurrentPane(session, paneID)
	if err != nil {
		return err
	}
	if current.Agent == "" {
		return RestartSupport(current)
	}
	if current.Agent != expected.Agent || current.SID != expected.SID {
		return fmt.Errorf("current agent changed; review before relaunching")
	}
	if settledAgent(expected.State) && !settledAgent(current.State) {
		return fmt.Errorf("current agent became %s; review before relaunching", current.State)
	}
	// Closing the pane this process runs in would kill the restart midway and
	// leave nothing to launch the replacement.
	if host := os.Getenv("HERDR_PANE_ID"); host != "" && host == paneID {
		return fmt.Errorf("cannot restart pane %s from inside itself", paneID)
	}
	if fresh {
		current.Argv = freshArgv(current.Argv, current.SID)
		current.SID = ""
	} else if err := RestartSupport(current); err != nil {
		return err
	}
	return recreatePane(session, paneID, current)
}

func recreatePane(session, paneID string, pane manifest.Pane) error {
	focused, err := paneFocused(session, paneID)
	if err != nil {
		return err
	}
	replacement, err := splitReplacement(session, paneID, pane.Cwd)
	if err != nil {
		return fmt.Errorf("create replacement pane: %w", err)
	}
	if _, err := herdr.Run(append(herdr.SessionScope(session), "pane", "close", paneID)...); err != nil {
		// Leaving the replacement behind would silently double the pane.
		_, _ = herdr.Run(append(herdr.SessionScope(session), "pane", "close", replacement)...)
		return fmt.Errorf("close %s: %w", paneID, err)
	}
	if err := waitForPaneGone(session, paneID); err != nil {
		return err
	}
	if err := launchAgent(session, replacement, pane); err != nil {
		return fmt.Errorf("relaunch current agent: %w", err)
	}
	if focused {
		_, _ = herdr.Run(append(herdr.SessionScope(session), "pane", "focus", "--pane", replacement)...)
	}
	return nil
}

// splitReplacement creates the pane that will inherit the original's
// rectangle. Direction is immaterial because the original is closed
// immediately afterwards and the split collapses into a single pane.
func splitReplacement(session, paneID, cwd string) (string, error) {
	args := append(herdr.SessionScope(session),
		"pane", "split", "--pane", paneID, "--direction", "right", "--no-focus")
	if cwd != "" {
		args = append(args, "--cwd", cwd)
	}
	var result struct {
		Pane struct {
			PaneID string `json:"pane_id"`
		} `json:"pane"`
	}
	if err := herdr.RunInto(&result, args...); err != nil {
		return "", err
	}
	if result.Pane.PaneID == "" {
		return "", fmt.Errorf("herdr returned no replacement pane")
	}
	return result.Pane.PaneID, nil
}

// launchAgent starts the agent in a pane herdr has just created, so the shell
// there is new and has read the current shell configuration.
func launchAgent(session, paneID string, pane manifest.Pane) error {
	plan := PanePlan{
		Manifest: pane,
		Action:   Resurrect,
		Fresh:    !strategy.SessionOnDisk(pane.Agent, pane.SID, pane.Env),
	}
	argv, err := strategy.LaunchArgv(pane.Argv, pane.Cmdline, pane.Agent, resumeArgsFor(plan))
	if err != nil {
		return err
	}
	prepared, err := launch.PrepareSpec(launch.Spec{
		Argv: argv,
		Cwd:  pane.Cwd,
		Env:  strategy.ReplayEnv(pane.Env),
		// The captured process environment is authoritative for everything it
		// carried: a launcher function that sets provider variables inline per
		// invocation leaves them nowhere else, and re-running that function is
		// exactly the alias dependency this project avoids. The new pane's
		// shell supplies only keys the process never had, so configuration
		// edited since the original pane was created takes effect.
		Fill: true,
		// That shell has already built PATH from current configuration.
		InheritLaunchPath: false,
	})
	if err != nil {
		return fmt.Errorf("prepare launch: %w", err)
	}
	if _, err := herdr.Run(append(herdr.SessionScope(session),
		"pane", "run", paneID, prepared.Command)...); err != nil {
		prepared.Cleanup()
		return fmt.Errorf("run: %w", err)
	}
	if err := waitForAgent(session, paneID); err != nil {
		return err
	}
	return attachName(session, paneID, pane.Name)
}

func paneFocused(session, paneID string) (bool, error) {
	var result struct {
		Pane struct {
			Focused bool `json:"focused"`
		} `json:"pane"`
	}
	if err := herdr.RunInto(&result, append(herdr.SessionScope(session), "pane", "get", paneID)...); err != nil {
		return false, fmt.Errorf("read pane %s: %w", paneID, err)
	}
	return result.Pane.Focused, nil
}

func waitForPaneGone(session, paneID string) error {
	for range paneCloseAttempts {
		if _, err := herdr.Run(append(herdr.SessionScope(session), "pane", "get", paneID)...); err != nil {
			return nil
		}
		time.Sleep(time.Second)
	}
	return fmt.Errorf("pane %s did not close within %ds", paneID, paneCloseAttempts)
}

func settledAgent(state string) bool {
	return state == "idle" || state == "done"
}

// freshArgv drops the resume fragment from captured argv without knowing the
// agent's flag spelling, by locating the session identity itself. Kinds differ
// (--resume, --session, --resume=, a bare resume subcommand) and a restart must
// not depend on that table staying complete.
func freshArgv(argv []string, sid string) []string {
	if sid == "" {
		return argv
	}
	result := make([]string, 0, len(argv))
	for _, arg := range argv {
		if arg == sid {
			if n := len(result); n > 0 && introducesResume(result[n-1]) {
				result = result[:n-1]
			}
			continue
		}
		if strings.HasPrefix(arg, "-") && strings.HasSuffix(arg, "="+sid) {
			continue
		}
		result = append(result, arg)
	}
	return result
}

func introducesResume(arg string) bool {
	switch arg {
	case "--resume", "--session", "--continue", "-r", "resume":
		return true
	}
	return false
}

package strategy

import (
	"reflect"
	"testing"
)

func TestReplayEnvDropsRuntimePathsAndCredentials(t *testing.T) {
	captured := map[string]string{
		"ANTHROPIC_BASE_URL":               "https://api.z.ai/api/anthropic",
		"ANTHROPIC_MODEL":                  "glm-5.3",
		"ANTHROPIC_AUTH_TOKEN":             "dummy-auth-token",
		"ANTHROPIC_API_KEY":                "dummy-api-key",
		"HUGGINGFACE_TOKEN":                "dummy-token",
		"GOOGLE_APPLICATION_CREDENTIALS":   "/source-user/credential.json",
		"PATH":                             "/source/runtime/bin",
		"CMUX_SURFACE_ID":                  "source-surface",
		"HERDR_PANE_ID":                    "w1:p1",
		"CLAUDECODE":                       "1",
		"CLAUDE_PID":                       "12345",
		"CLAUDE_CODE_REMOTE_SETTINGS_PATH": "/tmp/stale-managed-settings.json",
		"NODE_OPTIONS":                     "--require /var/folders/test/T/cmux-claude-node-options/restore-node-options.cjs",
	}

	got := ReplayEnv(captured)
	for key, want := range map[string]string{
		"ANTHROPIC_BASE_URL": captured["ANTHROPIC_BASE_URL"],
		"ANTHROPIC_MODEL":    captured["ANTHROPIC_MODEL"],
	} {
		if got[key] != want {
			t.Errorf("ReplayEnv()[%q] = %q, want %q", key, got[key], want)
		}
	}
	for _, key := range []string{
		"ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_API_KEY", "HUGGINGFACE_TOKEN",
		"GOOGLE_APPLICATION_CREDENTIALS", "PATH", "CMUX_SURFACE_ID", "HERDR_PANE_ID",
		"CLAUDECODE", "CLAUDE_PID", "CLAUDE_CODE_REMOTE_SETTINGS_PATH", "NODE_OPTIONS",
	} {
		if _, ok := got[key]; ok {
			t.Errorf("ReplayEnv() unexpectedly retained %q", key)
		}
	}
}

func TestReplayEnvKeepsUserNodeOptions(t *testing.T) {
	captured := map[string]string{"NODE_OPTIONS": "--max-old-space-size=4096"}
	if got := ReplayEnv(captured)["NODE_OPTIONS"]; got != captured["NODE_OPTIONS"] {
		t.Fatalf("ReplayEnv() NODE_OPTIONS = %q, want ordinary user setting preserved", got)
	}
}

func TestTransientEnvIsCaseInsensitiveOnWindows(t *testing.T) {
	for _, key := range []string{"herdr_socket_path", "Herdr_Pane_Id", "launchinstanceid"} {
		if !transientEnv(key, true) {
			t.Fatalf("transientEnv(%q, true) = false", key)
		}
		if transientEnv(key, false) {
			t.Fatalf("transientEnv(%q, false) = true", key)
		}
	}
}

func TestLaunchCmdlinePreservesResolvedLauncherArguments(t *testing.T) {
	for _, tc := range []struct {
		name string
		argv []string
		want string
	}{
		{
			name: "native opus one million",
			argv: []string{"claude", "--model", "opus[1m]", "--effort", "medium"},
			want: "claude --model 'opus[1m]' --effort medium --resume session-id",
		},
		{
			name: "spaces and quotes",
			argv: []string{"claude", "--settings", "agent's local settings.json"},
			want: "claude --settings 'agent'\"'\"'s local settings.json' --resume session-id",
		},
		{
			name: "GLM mapped through opus alias",
			argv: []string{"claude", "--enable-auto-mode", "--model", "opus", "--effort", "high"},
			want: "claude --enable-auto-mode --model opus --effort high --resume session-id",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := LaunchCmdline(tc.argv, "", "claude", []string{"--resume", "session-id"}); got != tc.want {
				t.Errorf("LaunchCmdline() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestLaunchArgvDoesNotConfuseSessionIDSubstrings(t *testing.T) {
	got, err := LaunchArgv(
		[]string{"claude", "--settings", "/tmp/session-id-settings.json"},
		"",
		"claude",
		[]string{"--resume", "session-id"},
	)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"claude", "--settings", "/tmp/session-id-settings.json", "--resume", "session-id"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("LaunchArgv() = %#v, want %#v", got, want)
	}
}

func TestLaunchArgvFallsBackToCanonicalKindWithoutParsingCmdline(t *testing.T) {
	got, err := LaunchArgv(nil, "", "claude", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []string{"claude"}) {
		t.Fatalf("LaunchArgv() = %#v", got)
	}
}

func TestLaunchArgvRejectsDisplayCmdlineWithoutStructuredArgv(t *testing.T) {
	_, err := LaunchArgv(nil, `claude --settings "agent settings.json"`, "claude", nil)
	if err == nil {
		t.Fatal("LaunchArgv accepted display command text")
	}
}

func TestProviderLabelNeverDisplaysURLCredentials(t *testing.T) {
	got := ProviderLabel("claude", map[string]string{
		"ANTHROPIC_BASE_URL": "https://user:password@proxy.example:8443/api",
	})
	if got != "proxy.example" {
		t.Fatalf("ProviderLabel() = %q, want proxy.example", got)
	}
}

// CLAUDE_CODE_CHILD_SESSION marks a Claude process as a child whose transcript
// is deliberately not persisted. It describes the source process's parentage,
// which a restarted agent does not inherit, and replaying it would produce a
// session that cannot be resumed next time. The broad CLAUDE_CODE_ prefix
// covers it today; this pins the guarantee against a narrowing of that rule.
func TestReplayEnvDropsTheChildSessionMarker(t *testing.T) {
	for _, key := range []string{
		"CLAUDE_CODE_CHILD_SESSION",
		"CLAUDE_CODE_FORCE_SESSION_PERSISTENCE",
		"CLAUDE_CODE_ENTRYPOINT",
	} {
		if !TransientEnv(key) {
			t.Errorf("TransientEnv(%q) = false; a restart would inherit source-process session state", key)
		}
		if _, ok := ReplayEnv(map[string]string{key: "1"})[key]; ok {
			t.Errorf("ReplayEnv retained %q", key)
		}
	}
}

func TestReplayEnvKeepsDurableAgentTuning(t *testing.T) {
	captured := map[string]string{
		"CLAUDE_CODE_AUTO_COMPACT_WINDOW":      "500000",
		"CLAUDE_CODE_MAX_CONTEXT_TOKENS":       "500000",
		"CLAUDE_CODE_MAX_OUTPUT_TOKENS":        "64000",
		"CLAUDE_CODE_SUBAGENT_MODEL":           "claude-sonnet-5",
		"CLAUDE_CODE_DISABLE_ARTIFACT":         "1",
		"CLAUDE_CODE_DISABLE_WORKFLOWS":        "1",
		"CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS": "1",
	}
	got := ReplayEnv(captured)
	for key, want := range captured {
		if got[key] != want {
			t.Errorf("ReplayEnv()[%q] = %q, want %q preserved across restore", key, got[key], want)
		}
	}
}

func TestReplayEnvStillDropsProcessScopedClaudeCodeState(t *testing.T) {
	captured := map[string]string{
		"CLAUDE_CODE_CHILD_SESSION":        "1",
		"CLAUDE_CODE_SESSION_ID":           "6014dc2b-cdcc-4d90-93e9-1d16562ee4ca",
		"CLAUDE_CODE_ENTRYPOINT":           "cli",
		"CLAUDE_CODE_EXECPATH":             "/opt/homebrew/bin/claude",
		"CLAUDE_CODE_MESSAGING_SOCKET":     "/var/folders/x/T/claude-messaging.sock",
		"CLAUDE_CODE_MESSAGING_TOKEN":      "dummy-token",
		"CLAUDE_CODE_REMOTE_SETTINGS_PATH": "/tmp/stale-managed-settings.json",
		"CLAUDE_CODE_SOME_FUTURE_MARKER":   "unknown",
	}
	got := ReplayEnv(captured)
	for key := range captured {
		if _, ok := got[key]; ok {
			t.Errorf("ReplayEnv() replayed process-scoped %q", key)
		}
	}
}

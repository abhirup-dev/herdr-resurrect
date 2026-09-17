// Package strategy maps captured agent kinds to their native resume argv,
// resurrect-style. "~" (skip) and "->" (remap) conventions can grow here
// later; for now the table mirrors herdr's documented resume commands.
package strategy

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"charm.land/lipgloss/v2"
)

// SessionOnDisk reports whether the captured native session still exists on
// disk. A conversation with zero turns is never persisted, so its sid is
// dead regardless of provider: relaunching with --resume would just crash
// the agent back to a shell.
func SessionOnDisk(kind, sid string, env map[string]string) bool {
	if sid == "" {
		return false
	}
	home, _ := os.UserHomeDir()
	switch kind {
	case "claude", "grok":
		cfg := env["CLAUDE_CONFIG_DIR"]
		if cfg == "" {
			cfg = filepath.Join(home, ".claude")
		}
		m, _ := filepath.Glob(filepath.Join(cfg, "projects", "*", sid+".jsonl"))
		return len(m) > 0
	case "codex":
		m, _ := filepath.Glob(filepath.Join(home, ".codex", "sessions", "*", "*", "*", "*"+sid+"*"))
		return len(m) > 0
	case "pi":
		_, err := os.Stat(sid)
		return err == nil
	default:
		return true // assume resumable; verify report will say otherwise
	}
}

// ResumeArgs returns the argv tail that resumes an agent of the given kind
// with the captured native session id. ok=false means unknown kind: the
// relaunch keeps argv verbatim and the verify report flags it.
func ResumeArgs(kind, sid string) ([]string, bool) {
	if sid == "" {
		return nil, false
	}
	switch kind {
	case "claude", "grok":
		return []string{"--resume", sid}, true
	case "codex":
		return []string{"resume", sid}, true
	case "pi":
		return []string{"--session", sid}, true
	case "omp":
		return []string{"--resume=" + sid}, true
	case "copilot":
		return []string{"--resume=" + sid}, true
	case "kimi":
		return []string{"--session", sid}, true
	default:
		return nil, false
	}
}

// ProviderVar reports whether a var is provider-defining and a value change
// must force a pane replacement. Absent-vs-present is handled separately.
var providerPrefixes = []string{"ANTHROPIC_", "OPENAI_", "ZAI_", "GEMINI_", "DEEPC_", "KCLAUDE_", "REPLICATE_", "CODEX_"}
var providerSuffixes = []string{"_BASE_URL", "_AUTH_TOKEN", "_API_KEY", "_MODEL"}

func ProviderVar(k string) bool {
	for _, p := range providerPrefixes {
		if strings.HasPrefix(k, p) {
			return true
		}
	}
	for _, s := range providerSuffixes {
		if strings.HasSuffix(k, s) {
			return true
		}
	}
	return false
}

// CredentialEnv reports whether a value authenticates a user or service.
// Credential values are intentionally never replayed from an archive: the
// destination user's current authentication must decide access.
func CredentialEnv(key string) bool {
	key = strings.ToUpper(key)
	for _, suffix := range []string{
		"_API_KEY", "_AUTH_TOKEN", "_ACCESS_TOKEN", "_REFRESH_TOKEN", "_TOKEN",
		"_SECRET", "_PASSWORD", "_CREDENTIAL", "_CREDENTIALS", "_PRIVATE_KEY",
		"_ACCESS_KEY_ID", "_SECRET_ACCESS_KEY",
	} {
		if strings.HasSuffix(key, suffix) {
			return true
		}
	}
	return key == "GOOGLE_APPLICATION_CREDENTIALS"
}

// TransientEnv lists vars that differ per pane incarnation by design and are
// never evidence of provider loss: herdr re-injects HERDR_* fresh, shells
// churn their session keys, and macOS adds per-process system vars.
func TransientEnv(key string) bool {
	return transientEnv(key, runtime.GOOS == "windows")
}

// durableAgentEnv lists CLAUDE_CODE_* values that configure the agent rather
// than describing the process that happened to be running it. The blanket
// CLAUDE_CODE_ prefix in transientEnv is deliberately fail-closed so markers
// such as CLAUDE_CODE_CHILD_SESSION and the per-process messaging socket can
// never cross a restore. User tuning is different: an operator who launched a
// session with a wider auto-compact window or context budget loses that
// setting silently if it is not replayed, and the restored agent then behaves
// unlike the one that was captured.
func durableAgentEnv(key string, caseInsensitive bool) bool {
	if caseInsensitive {
		key = strings.ToUpper(key)
	}
	switch key {
	case "CLAUDE_CODE_AUTO_COMPACT_WINDOW",
		"CLAUDE_CODE_MAX_CONTEXT_TOKENS",
		"CLAUDE_CODE_MAX_OUTPUT_TOKENS",
		"CLAUDE_CODE_SUBAGENT_MODEL",
		"CLAUDE_CODE_DISABLE_ARTIFACT",
		"CLAUDE_CODE_DISABLE_WORKFLOWS",
		"CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS":
		return true
	}
	return false
}

func transientEnv(key string, caseInsensitive bool) bool {
	if durableAgentEnv(key, caseInsensitive) {
		return false
	}
	for _, prefix := range []string{
		"HERDR_", "CMUX_", "CLAUDE_CODE_", "SSH_", "LC_", "XPC", "STARSHIP_", "ATUIN_", "__CF", "__MISE", "_ZO", "OSLog",
	} {
		candidate, expected := key, prefix
		if caseInsensitive {
			candidate, expected = strings.ToUpper(candidate), strings.ToUpper(expected)
		}
		if strings.HasPrefix(candidate, expected) {
			return true
		}
	}
	for _, transient := range []string{
		"CLAUDECODE", "CLAUDE_PID", "SHLVL", "PWD", "OLDPWD", "_", "LINES", "COLUMNS", "TERM", "TERM_PROGRAM", "TERM_PROGRAM_VERSION", "TERM_SESSION_ID", "TMPDIR", "DISPLAY", "SSH_AUTH_SOCK", "COMMAND_MODE", "LaunchInstanceID", "OSLogRateLimit", "MISE_SHELL", "GHOSTTY_SURFACE_ID",
	} {
		candidate, expected := key, transient
		if caseInsensitive {
			candidate, expected = strings.ToUpper(candidate), strings.ToUpper(expected)
		}
		if candidate == expected {
			return true
		}
	}
	return false
}

// ReplayTransientEnv reports environment inherited from a terminal or agent
// runtime rather than user/provider configuration. It must not cross a
// restoration boundary: those values refer to the source process or machine.
func ReplayTransientEnv(key, value string) bool {
	if TransientEnv(key) || CredentialEnv(key) {
		return true
	}
	if runtime.GOOS == "windows" {
		key = strings.ToUpper(key)
	}
	if key == "PATH" {
		return true
	}
	// cmux injects a temporary Node preload into Claude processes to support
	// its own hooks. The file is removed with the source session; replaying
	// the stale --require makes every later Node hook crash before it runs.
	return key == "NODE_OPTIONS" && (strings.Contains(value, "cmux-claude-node-options") ||
		strings.Contains(value, "restore-node-options.cjs"))
}

// ReplayEnv filters a captured env block down to what should be blindly
// replayed into a new pane. HERDR_* is dropped: herdr injects fresh values.
func ReplayEnv(env map[string]string) map[string]string {
	out := make(map[string]string, len(env))
	for k, v := range env {
		if ReplayTransientEnv(k, v) {
			continue
		}
		out[k] = v
	}
	return out
}

// RelaunchCmdline composes the shell command for pane run. If argv already
// carries the resume fragment (the pane was captured while resuming), the
// fragment is not appended twice.
// LaunchArgv returns a structured executable argument vector. It never parses
// display-oriented command text, because doing so would lose quoting and empty
// arguments. Snapshots with command text but no argv fail closed; snapshots with
// neither can still use the canonical agent kind as a legacy fresh-launch fallback.
func LaunchArgv(argv []string, cmdline, kind string, resumeArgs []string) ([]string, error) {
	parts := append([]string(nil), argv...)
	if len(parts) == 0 && cmdline != "" {
		return nil, fmt.Errorf("captured process has command text but no structured argv; recapture before restoring")
	}
	if len(parts) == 0 && kind != "" {
		parts = []string{kind}
	}
	if len(parts) == 0 {
		return nil, fmt.Errorf("captured process has no structured argv")
	}
	if len(resumeArgs) > 0 && !containsResumeIdentity(parts, resumeArgs[len(resumeArgs)-1]) {
		parts = append(parts, resumeArgs...)
	}
	return parts, nil
}

func containsResumeIdentity(argv []string, identity string) bool {
	for _, arg := range argv {
		if arg == identity || strings.HasSuffix(arg, "="+identity) {
			return true
		}
	}
	return false
}

func RelaunchCmdline(argv []string, resumeArgs []string) string {
	parts, err := LaunchArgv(argv, "", "", resumeArgs)
	if err != nil {
		return ""
	}
	for index, part := range parts {
		parts[index] = ShellQuote(part)
	}
	return strings.Join(parts, " ")
}

// ShellQuote preserves argv boundaries when Herdr runs the restored command
// through an interactive shell. In particular, model aliases such as opus[1m]
// must not be treated as zsh glob patterns.
func ShellQuote(arg string) string {
	if arg != "" && strings.IndexFunc(arg, func(r rune) bool {
		return !strings.ContainsRune("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_@%+=:,./-", r)
	}) < 0 {
		return arg
	}
	return "'" + strings.ReplaceAll(arg, "'", "'\"'\"'") + "'"
}

// LaunchCmdline is RelaunchCmdline with fallbacks for processes whose argv
// is hidden from the process table (pi reports argv0 only): try herdr's
// cmdline, then the detected agent kind as the bare command.
func LaunchCmdline(argv []string, cmdline, kind string, resumeArgs []string) string {
	parts, err := LaunchArgv(argv, cmdline, kind, resumeArgs)
	if err != nil {
		return ""
	}
	for index, part := range parts {
		parts[index] = ShellQuote(part)
	}
	return strings.Join(parts, " ")
}

// Describe renders argv for one-line plans.
func Describe(argv []string) string {
	if len(argv) == 0 {
		return "(none)"
	}
	return fmt.Sprintf("%s…", strings.Join(argv[:min(3, len(argv))], " "))
}

// ProviderLabel derives a short human label ("z.ai", "local proxy",
// "anthropic") from a captured env block — the base URL the agent actually
// talked to, not any launcher knowledge.
func ProviderLabel(kind string, env map[string]string) string {
	// kind-specific only for known kinds: a codex pane inherits the user's
	// shell vars (ANTHROPIC_*, KCLAUDE_*…) but only its own base URL
	// describes it. Unknown kinds fall back to any provider-looking var.
	var keys []string
	switch kind {
	case "claude", "grok":
		keys = []string{"ANTHROPIC_BASE_URL"}
	case "codex":
		keys = []string{"OPENAI_BASE_URL", "OPENAI_API_BASE"}
	default:
		keys = []string{"ANTHROPIC_BASE_URL", "OPENAI_BASE_URL", "KCLAUDE_BASE_URL", "DEEPC_BASE_URL", "ZAI_BASE_URL"}
	}
	for _, key := range keys {
		raw := env[key]
		if raw == "" {
			continue
		}
		host := providerHost(raw)
		if host == "" {
			return kind
		}
		switch {
		case strings.HasPrefix(host, "127.0.0.1"), caseLocal(host):
			return "local proxy"
		case strings.Contains(host, "z.ai"):
			return "z.ai"
		case strings.Contains(host, "anthropic.com"):
			return "anthropic"
		default:
			return host
		}
	}
	return kind
}

func providerHost(raw string) string {
	candidate := raw
	if !strings.Contains(candidate, "://") {
		candidate = "//" + candidate
	}
	parsed, err := url.Parse(candidate)
	if err != nil {
		return ""
	}
	return parsed.Hostname()
}

func caseLocal(h string) bool { return strings.HasPrefix(h, "localhost") }

// GlyphFor returns a one-rune icon for an agent kind. Preference order:
// the agent's own terminal title (agents self-brand: claude sets "✳ Claude
// Code", pi sets "π - pi" — captured in the manifest), then a curated brand
// map, then a neutral dot.
func GlyphFor(kind, title string) string {
	if title != "" {
		if r := []rune(title)[0]; r > 0x7E { // agents self-brand their title's first rune
			return string(r)
		}
	}
	if g, ok := kindGlyphs[kind]; ok {
		return g
	}
	return "●"
}

var kindGlyphs = map[string]string{
	"claude":      "✳",
	"codex":       "∞",
	"pi":          "π",
	"grok":        "✕",
	"kimi":        "☾",
	"copilot":     "🪁",
	"cursor":      "▮",
	"droid":       "🤖",
	"devin":       "🧠",
	"opencode":    "⌨",
	"kilo":        "⚖",
	"qodercli":    "⌘",
	"antigravity": "🚀",
	"omp":         "◆",
	"shell":       "·",
}

// ColorFor is a brand-ish accent per kind, for styling glyphs.
func ColorFor(kind string) string {
	if c, ok := kindColors[kind]; ok {
		return c
	}
	return "8"
}

var kindColors = map[string]string{
	"claude":      "#D97757",
	"codex":       "#10A37F",
	"pi":          "#C678DD",
	"grok":        "#E5E7EB",
	"kimi":        "#7C7CE0",
	"copilot":     "#8957E5",
	"cursor":      "#38BDF8",
	"droid":       "#22D3EE",
	"devin":       "#6EE7B7",
	"opencode":    "#F59E0B",
	"kilo":        "#94A3B8",
	"qodercli":    "#38BDF8",
	"antigravity": "#F472B6",
	"omp":         "#A78BFA",
	"shell":       "8",
}

// GlyphStyled renders the glyph in the kind's brand color.
func GlyphStyled(kind, title string) string {
	return lipgloss.NewStyle().Foreground(lipgloss.Color(ColorFor(kind))).Render(GlyphFor(kind, title))
}

// TranscriptSize returns the on-disk size of an agent's native transcript,
// so snapshots can show what a restore actually carries back.
func TranscriptSize(kind, sid string, env map[string]string) int64 {
	if sid == "" {
		return 0
	}
	home, _ := os.UserHomeDir()
	var matches []string
	switch kind {
	case "claude", "grok":
		cfg := env["CLAUDE_CONFIG_DIR"]
		if cfg == "" {
			cfg = filepath.Join(home, ".claude")
		}
		matches, _ = filepath.Glob(filepath.Join(cfg, "projects", "*", sid+".jsonl"))
	case "codex":
		matches, _ = filepath.Glob(filepath.Join(home, ".codex", "sessions", "*", "*", "*", "*"+sid+"*"))
	case "pi":
		if fi, err := os.Stat(sid); err == nil {
			return fi.Size()
		}
	}
	var total int64
	for _, m := range matches {
		if fi, err := os.Stat(m); err == nil {
			total += fi.Size()
		}
	}
	return total
}

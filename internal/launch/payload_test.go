package launch

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestPrepareKeepsArgumentsAndEnvironmentOutOfCommand(t *testing.T) {
	secret := "dummy secret with spaces\nand a newline"
	prepared, err := Prepare(
		[]string{"claude", "--settings", "agent's settings.json"},
		t.TempDir(),
		map[string]string{
			"API_TOKEN":           secret,
			"BASH_FUNC_wrapper%%": "() {  command claude \"$@\"\n}",
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	defer prepared.Cleanup()
	if strings.Contains(prepared.Command, secret) || strings.Contains(prepared.Command, "agent's settings.json") {
		t.Fatalf("command exposed launch payload: %q", prepared.Command)
	}
	payload, _, err := readPayload(filepath.Join(prepared.dir, "payload.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got := payload.Env["API_TOKEN"]; got != secret {
		t.Fatalf("payload environment = %q", got)
	}
	if payload.LaunchPath != os.Getenv("PATH") {
		t.Fatal("payload did not retain the fresh launcher PATH")
	}
	if !reflect.DeepEqual(payload.Argv, []string{"claude", "--settings", "agent's settings.json"}) {
		t.Fatalf("payload argv = %#v", payload.Argv)
	}
}

func TestMergeEnvironmentPreservesDestinationPath(t *testing.T) {
	base := mergeLaunchPath(
		[]string{"PATH=/destination/bin", "KEEP=base", "REMOVE=gone", "REPLACE=old"},
		"/launcher/bin:/destination/bin",
	)
	got := mergeEnvironment(
		base,
		map[string]string{"PATH": "/captured/bin", "REPLACE": "new", "SPACE": "alpha beta"},
		[]string{"REMOVE"},
		false,
	)
	want := []string{"KEEP=base", "PATH=/destination/bin:/launcher/bin", "REPLACE=new", "SPACE=alpha beta"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("mergeEnvironment() = %#v, want %#v", got, want)
	}
}

func TestReadPayloadRejectsPublicOrUnknownData(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "payload.json")
	data := []byte(`{"version":1,"argv":["claude"],"cwd":"` + strings.ReplaceAll(dir, `\`, `\\`) + `","env":{},"unknown":true}`)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readPayload(path); err == nil {
		t.Fatal("readPayload accepted an invalid payload")
	}
}

// A hot restart runs inside a shell that just re-read the user's
// configuration. Values that shell defines must win, so an edited .zshrc
// takes effect; values it does not define must still be replayed, because a
// launcher function that exports provider variables inline per invocation
// leaves them nowhere but the captured process.
func TestMergeEnvironmentFillOnlySupplementsTheDestinationShell(t *testing.T) {
	base := []string{
		"PATH=/fresh/bin",
		"EDITOR=nvim",
		"CLAUDE_CODE_DISABLE_ARTIFACT=1",
	}
	captured := map[string]string{
		"PATH":                         "/stale/bin",
		"EDITOR":                       "vim",
		"CLAUDE_CODE_DISABLE_ARTIFACT": "0",
		"ANTHROPIC_BASE_URL":           "https://api.z.ai/api/anthropic",
		"ANTHROPIC_AUTH_TOKEN":         "dummy-token",
	}
	got := mergeEnvironment(base, captured, nil, true)
	want := []string{
		"ANTHROPIC_AUTH_TOKEN=dummy-token",
		"ANTHROPIC_BASE_URL=https://api.z.ai/api/anthropic",
		"CLAUDE_CODE_DISABLE_ARTIFACT=1",
		"EDITOR=nvim",
		"PATH=/fresh/bin",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("mergeEnvironment(fill) = %#v, want %#v", got, want)
	}
}

func TestPrepareSpecCanWithholdTheLauncherPath(t *testing.T) {
	t.Setenv("PATH", "/launcher/bin")
	dir := t.TempDir()
	for _, tc := range []struct {
		name    string
		inherit bool
		want    string
	}{
		{name: "archive restore inherits", inherit: true, want: "/launcher/bin"},
		{name: "hot restart does not", inherit: false, want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prepared, err := PrepareSpec(Spec{
				Argv: []string{"claude"}, Cwd: dir, InheritLaunchPath: tc.inherit,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer prepared.Cleanup()
			payload, _, err := readPayload(payloadPath(t, prepared))
			if err != nil {
				t.Fatal(err)
			}
			if payload.LaunchPath != tc.want {
				t.Fatalf("LaunchPath = %q, want %q", payload.LaunchPath, tc.want)
			}
		})
	}
}

func payloadPath(t *testing.T, prepared *Prepared) string {
	t.Helper()
	return filepath.Join(prepared.dir, "payload.json")
}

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

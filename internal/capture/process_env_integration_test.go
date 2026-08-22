//go:build darwin || linux

package capture

import (
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"testing"
	"time"
)

func TestProcessEnvReadsExactChildEnvironment(t *testing.T) {
	if os.Getenv("HERDR_RESURRECT_ENV_HELPER") == "1" {
		time.Sleep(30 * time.Second)
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=TestProcessEnvReadsExactChildEnvironment")
	cmd.Env = []string{
		"HERDR_RESURRECT_ENV_HELPER=1",
		"SPACE=alpha beta",
		"MULTI=line1\nline2",
		"EMPTY=",
		"EQUALS=a=b=c",
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}()

	got, err := processEnv(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"HERDR_RESURRECT_ENV_HELPER": "1",
		"SPACE":                      "alpha beta",
		"MULTI":                      "line1\nline2",
		"EMPTY":                      "",
		"EQUALS":                     "a=b=c",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("environment mismatch: got %#v, want %#v", got, want)
	}
}

func TestLinuxProcessEnvIsExecTimeEnvironment(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux procfs semantics")
	}
	if os.Getenv("HERDR_RESURRECT_ENV_MUTATION_HELPER") == "1" {
		if err := os.Setenv("MUTATED_AFTER_EXEC", "after"); err != nil {
			os.Exit(2)
		}
		time.Sleep(30 * time.Second)
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=TestLinuxProcessEnvIsExecTimeEnvironment")
	cmd.Env = []string{
		"HERDR_RESURRECT_ENV_MUTATION_HELPER=1",
		"MUTATED_AFTER_EXEC=before",
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}()
	time.Sleep(50 * time.Millisecond)
	got, err := processEnv(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	if got["MUTATED_AFTER_EXEC"] != "before" {
		t.Fatalf("process environment = %q, want exec-time value", got["MUTATED_AFTER_EXEC"])
	}
}

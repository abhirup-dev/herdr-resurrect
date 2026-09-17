package launch

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

const (
	payloadVersion = 1
	maxPayloadSize = 4 << 20
)

type Payload struct {
	Version    int               `json:"version"`
	Argv       []string          `json:"argv"`
	Cwd        string            `json:"cwd"`
	Env        map[string]string `json:"env"`
	LaunchPath string            `json:"launch_path,omitempty"`
	Unset      []string          `json:"unset,omitempty"`
	// Fill replays Env only for keys the destination shell does not already
	// define. A hot restart deliberately runs inside a freshly configured
	// shell, so that shell's values must win; the archived environment may
	// only supply what the shell cannot produce on its own, such as the
	// provider variables a launcher function sets inline per invocation.
	Fill bool `json:"fill,omitempty"`
}

// Spec describes one launch. Prepare covers the archive-driven default;
// PrepareSpec exposes the flags a hot restart needs.
type Spec struct {
	Argv  []string
	Cwd   string
	Env   map[string]string
	Unset []string
	// Fill mirrors Payload.Fill.
	Fill bool
	// InheritLaunchPath merges this process's PATH into the destination
	// PATH. A restored agent needs it because a foreground agent's PATH is
	// often only its launcher runtime. A hot restart must not: the new
	// shell just built the authoritative PATH from current configuration.
	InheritLaunchPath bool
}

type Prepared struct {
	Command string
	dir     string
}

func Prepare(argv []string, cwd string, env map[string]string, unset ...string) (*Prepared, error) {
	return PrepareSpec(Spec{
		Argv: argv, Cwd: cwd, Env: env, Unset: unset, InheritLaunchPath: true,
	})
}

func PrepareSpec(spec Spec) (*Prepared, error) {
	launchPath := ""
	if spec.InheritLaunchPath {
		launchPath = os.Getenv("PATH")
	}
	payload := Payload{
		Version:    payloadVersion,
		Argv:       append([]string(nil), spec.Argv...),
		Cwd:        spec.Cwd,
		Env:        cloneEnv(spec.Env),
		LaunchPath: launchPath,
		Unset:      append([]string(nil), spec.Unset...),
		Fill:       spec.Fill,
	}
	if err := validate(payload); err != nil {
		return nil, err
	}
	binary, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("resolve launcher executable: %w", err)
	}
	binary, err = filepath.Abs(binary)
	if err != nil {
		return nil, fmt.Errorf("resolve launcher executable: %w", err)
	}
	dir, err := os.MkdirTemp("", "herdr-resurrect-launch-")
	if err != nil {
		return nil, fmt.Errorf("create private launch directory: %w", err)
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	file, err := os.OpenFile(filepath.Join(dir, "payload.json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		cleanup()
		return nil, fmt.Errorf("create launch payload: %w", err)
	}
	encoder := json.NewEncoder(file)
	if err := encoder.Encode(payload); err != nil {
		_ = file.Close()
		cleanup()
		return nil, fmt.Errorf("write launch payload: %w", err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		cleanup()
		return nil, fmt.Errorf("sync launch payload: %w", err)
	}
	if err := file.Close(); err != nil {
		cleanup()
		return nil, fmt.Errorf("close launch payload: %w", err)
	}
	command, err := shellCommand(binary, filepath.Join(dir, "payload.json"))
	if err != nil {
		cleanup()
		return nil, err
	}
	return &Prepared{Command: command, dir: dir}, nil
}

func (prepared *Prepared) Cleanup() {
	if prepared != nil && prepared.dir != "" {
		_ = os.RemoveAll(prepared.dir)
	}
}

func Execute(path string) error {
	payload, dir, err := readPayload(path)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove launch payload: %w", err)
	}
	_ = os.Remove(dir)

	// A foreground agent's PATH is frequently only its launcher runtime,
	// rather than the caller's usable command search path. Prefer the
	// destination shell, then supplement it with the fresh launcher PATH;
	// never revive the archived PATH.
	fallbackExecutable, _ := exec.LookPath(payload.Argv[0])
	base := mergeLaunchPath(os.Environ(), payload.LaunchPath)
	environment := mergeEnvironment(base, payload.Env, payload.Unset, payload.Fill)
	if err := replaceEnvironment(environment); err != nil {
		return err
	}
	if err := os.Chdir(payload.Cwd); err != nil {
		return fmt.Errorf("enter launch directory: %w", err)
	}
	return execute(payload.Argv, environment, fallbackExecutable)
}

func readPayload(path string) (Payload, string, error) {
	var payload Payload
	absolute, err := filepath.Abs(path)
	if err != nil {
		return payload, "", fmt.Errorf("resolve launch payload: %w", err)
	}
	file, err := os.Open(absolute)
	if err != nil {
		return payload, "", fmt.Errorf("open launch payload: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return payload, "", fmt.Errorf("inspect launch payload: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() > maxPayloadSize {
		return payload, "", fmt.Errorf("invalid launch payload file")
	}
	if err := validatePrivateFile(info.Mode()); err != nil {
		return payload, "", err
	}
	decoder := json.NewDecoder(bufio.NewReader(io.LimitReader(file, maxPayloadSize+1)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return payload, "", fmt.Errorf("decode launch payload: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return payload, "", fmt.Errorf("decode launch payload: trailing data")
	}
	if err := validate(payload); err != nil {
		return payload, "", err
	}
	return payload, filepath.Dir(absolute), nil
}

func validate(payload Payload) error {
	if payload.Version != payloadVersion {
		return fmt.Errorf("unsupported launch payload version %d", payload.Version)
	}
	if len(payload.Argv) == 0 || payload.Argv[0] == "" {
		return fmt.Errorf("launch payload has no executable")
	}
	for _, arg := range payload.Argv {
		if strings.ContainsRune(arg, 0) {
			return fmt.Errorf("launch payload argument contains NUL")
		}
	}
	if payload.Cwd == "" || strings.ContainsRune(payload.Cwd, 0) {
		return fmt.Errorf("launch payload has invalid working directory")
	}
	info, err := os.Stat(payload.Cwd)
	if err != nil {
		return fmt.Errorf("inspect launch directory: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("launch working directory is not a directory")
	}
	if strings.ContainsRune(payload.LaunchPath, 0) {
		return fmt.Errorf("launch payload has invalid launcher path")
	}
	for key, value := range payload.Env {
		if invalidEnvironmentKey(key) || strings.ContainsRune(value, 0) {
			return fmt.Errorf("launch payload has invalid environment entry")
		}
	}
	for _, key := range payload.Unset {
		if invalidEnvironmentKey(key) {
			return fmt.Errorf("launch payload has invalid environment removal")
		}
	}
	return nil
}

func invalidEnvironmentKey(key string) bool {
	return key == "" || strings.ContainsAny(key, "=\x00")
}

func cloneEnv(env map[string]string) map[string]string {
	copy := make(map[string]string, len(env))
	for key, value := range env {
		copy[key] = value
	}
	return copy
}

func mergeEnvironment(base []string, overlay map[string]string, unset []string, fill bool) []string {
	values := map[string]string{}
	spellings := map[string]string{}
	for _, entry := range base {
		key, value, ok := strings.Cut(entry, "=")
		if !ok || key == "" {
			continue
		}
		normalized := environmentKey(key)
		values[normalized] = value
		spellings[normalized] = key
	}
	for _, key := range unset {
		normalized := environmentKey(key)
		delete(values, normalized)
		delete(spellings, normalized)
	}
	for key, value := range overlay {
		normalized := environmentKey(key)
		if normalized == environmentKey("PATH") {
			continue
		}
		if _, defined := values[normalized]; fill && defined {
			continue
		}
		values[normalized] = value
		spellings[normalized] = key
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result := make([]string, 0, len(keys))
	for _, key := range keys {
		result = append(result, spellings[key]+"="+values[key])
	}
	return result
}

func environmentKey(key string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(key)
	}
	return key
}

func mergeLaunchPath(base []string, launchPath string) []string {
	result := append([]string(nil), base...)
	if launchPath == "" {
		return result
	}
	for i, entry := range result {
		key, value, ok := strings.Cut(entry, "=")
		if !ok || environmentKey(key) != environmentKey("PATH") {
			continue
		}
		result[i] = key + "=" + mergePathList(value, launchPath)
		return result
	}
	return append(result, "PATH="+mergePathList("", launchPath))
}

func mergePathList(destination, launcher string) string {
	seen := map[string]bool{}
	var entries []string
	for _, path := range append(filepath.SplitList(destination), filepath.SplitList(launcher)...) {
		if path == "" || seen[path] {
			continue
		}
		seen[path] = true
		entries = append(entries, path)
	}
	return strings.Join(entries, string(os.PathListSeparator))
}

func replaceEnvironment(environment []string) error {
	os.Clearenv()
	for _, entry := range environment {
		key, value, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		if err := os.Setenv(key, value); err != nil {
			return fmt.Errorf("set launch environment: %w", err)
		}
	}
	return nil
}

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/abhirup-dev/herdr-resurrect/internal/capture"
)

// action is the plugin entrypoint dispatched from herdr-plugin.toml
// [[actions]]. The host injects HERDR_PLUGIN_* env vars; HERDR_PLUGIN_CONTEXT_JSON
// carries invocation context.
func action(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: herdr-resurrect action <id>")
		return 2
	}
	switch args[0] {
	case "ping":
		return actionPing()
	case "process-info":
		return actionProcessInfo(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "unknown action %q\n", args[0])
		return 2
	}
}

func actionPing() int {
	keys := make([]string, 0)
	for _, kv := range os.Environ() {
		k := kv
		if i := strings.IndexByte(kv, '='); i >= 0 {
			k = kv[:i]
		}
		if strings.HasPrefix(k, "HERDR_") || strings.HasPrefix(k, "HERDR_PLUGIN_") {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	fmt.Println("herdr-resurrect pong")
	if ctx := os.Getenv("HERDR_PLUGIN_CONTEXT_JSON"); ctx != "" {
		var pretty map[string]any
		if err := json.Unmarshal([]byte(ctx), &pretty); err == nil {
			if b, err := json.MarshalIndent(pretty, "", "  "); err == nil {
				ctx = string(b)
			}
		}
		fmt.Printf("context: %s\n", ctx)
	}
	for _, k := range keys {
		fmt.Printf("%s=%s\n", k, os.Getenv(k))
	}
	return 0
}

func actionProcessInfo(args []string) int {
	paneID := os.Getenv("HERDR_PANE_ID")
	session := ""
	for len(args) > 0 {
		switch args[0] {
		case "--pane":
			if len(args) < 2 || args[1] == "" {
				fmt.Fprintln(os.Stderr, "process-info: --pane needs an ID")
				return 2
			}
			paneID = args[1]
			args = args[2:]
		case "--session":
			if len(args) < 2 || args[1] == "" {
				fmt.Fprintln(os.Stderr, "process-info: --session needs a name")
				return 2
			}
			session = args[1]
			args = args[2:]
		default:
			fmt.Fprintf(os.Stderr, "process-info: unknown option %q\n", args[0])
			return 2
		}
	}
	if paneID == "" {
		fmt.Fprintln(os.Stderr, "process-info: no invoking pane; pass --pane ID")
		return 2
	}
	observation, err := capture.ObservePane(session, paneID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "process-info: %v\n", err)
		return 1
	}
	if err := json.NewEncoder(os.Stdout).Encode(observation); err != nil {
		fmt.Fprintf(os.Stderr, "process-info: encode: %v\n", err)
		return 1
	}
	return 0
}

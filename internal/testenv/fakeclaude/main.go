// Command fakeclaude stands in for the Claude Code executable in tests.
// It never contacts any service and never reads a real configuration.
//
// Behavior is controlled with environment variables:
//
//	FAKE_CLAUDE_LOGGED_IN         "false" reports no session (default "true")
//	FAKE_CLAUDE_CONFIG_DIRECTORY  overrides the reported configDirectory
//	FAKE_CLAUDE_EXIT              exit with this code after writing nothing
//	FAKE_CLAUDE_LOG               append one JSON line per invocation to this file
//	FAKE_CLAUDE_SPAWN_CHILD       "true" makes __wait start a child that sleeps
//	FAKE_CLAUDE_IGNORE_SIGNALS    "true" makes __wait ignore interrupts
//	FAKE_CLAUDE_VERSION           overrides the reported version
//	FAKE_CLAUDE_MESSAGE           last message of a session
//	FAKE_CLAUDE_SESSION_EXIT      exit code of a session
//	FAKE_CLAUDE_SCRIPT            JSON list with the input of more hooks
//
// With --settings it plays a whole session: it runs the SessionStart hooks,
// the UserPromptSubmit ones if there is a first message, those of
// FAKE_CLAUDE_SCRIPT, the Stop hooks with the last message, and exits.
//
// Besides the Claude Code arguments it supports two for process tests:
//
//	__wait <dir>   writes <dir>/ready, then waits for an interrupt or
//	               SIGTERM, writes <dir>/signal and exits 0
//	__sleep        sleeps for a minute
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Invocation is one recorded call. testenv decodes the same shape.
type Invocation struct {
	Args               []string `json:"args"`
	ClaudeConfigDirSet bool     `json:"claude_config_dir_set"`
	ClaudeConfigDir    string   `json:"claude_config_dir"`
	// Inherited are the names of the ANTHROPIC_* and CLAUDE* variables.
	Inherited []string `json:"inherited"`
	Dir       string   `json:"dir"`
	Settings  string   `json:"settings,omitempty"` // content of the --settings file
	Context   string   `json:"context,omitempty"`  // what the SessionStart hooks printed
	Hooks     []string `json:"hooks,omitempty"`    // what each later hook printed, with its exit code if not 0
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	configDir, configDirSet := os.LookupEnv("CLAUDE_CONFIG_DIR")
	inv := Invocation{Args: args, ClaudeConfigDirSet: configDirSet, ClaudeConfigDir: configDir}
	inv.Dir, _ = os.Getwd()
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, "ANTHROPIC_") || strings.HasPrefix(name, "CLAUDE") {
			inv.Inherited = append(inv.Inherited, name)
		}
	}
	if i := slices.Index(args, "--settings"); i >= 0 && i+1 < len(args) {
		return session(inv, args[i+1])
	}
	if err := record(inv); err != nil {
		fmt.Fprintf(os.Stderr, "fakeclaude: %v\n", err)
		return 3
	}
	if v := os.Getenv("FAKE_CLAUDE_EXIT"); v != "" {
		code, err := strconv.Atoi(v)
		if err != nil {
			fmt.Fprintf(os.Stderr, "fakeclaude: FAKE_CLAUDE_EXIT=%q is not a number\n", v)
			return 3
		}
		return code
	}

	switch {
	case len(args) == 1 && args[0] == "--version":
		v := os.Getenv("FAKE_CLAUDE_VERSION")
		if v == "" {
			v = "2.1.354"
		}
		fmt.Println(v + " (Claude Code)")
		return 0
	case len(args) == 2 && args[0] == "__wait":
		return wait(args[1])
	case len(args) == 1 && args[0] == "__sleep":
		time.Sleep(time.Minute)
		return 0
	case len(args) >= 2 && args[0] == "auth" && args[1] == "status":
		return authStatus(configDir, configDirSet)
	default:
		fmt.Fprintf(os.Stderr, "fakeclaude: unsupported arguments %q\n", args)
		return 2
	}
}

func session(inv Invocation, file string) int {
	data, err := os.ReadFile(file)
	if err != nil {
		fmt.Fprintf(os.Stderr, "fakeclaude: %v\n", err)
		return 3
	}
	inv.Settings = string(data)
	inv.Context = runHooks(data, "SessionStart", map[string]any{"hook_event_name": "SessionStart", "source": "startup"})
	var script []map[string]any
	if i := slices.Index(inv.Args, "--"); i >= 0 {
		script = append(script, map[string]any{"hook_event_name": "UserPromptSubmit", "prompt": inv.Args[i+1]})
	}
	if text := os.Getenv("FAKE_CLAUDE_SCRIPT"); text != "" {
		var more []map[string]any
		if err := json.Unmarshal([]byte(text), &more); err != nil {
			fmt.Fprintf(os.Stderr, "fakeclaude: FAKE_CLAUDE_SCRIPT: %v\n", err)
			return 3
		}
		script = append(script, more...)
	}
	for _, input := range script {
		event, _ := input["hook_event_name"].(string)
		inv.Hooks = append(inv.Hooks, runHooks(data, event, input))
	}
	if err := record(inv); err != nil {
		fmt.Fprintf(os.Stderr, "fakeclaude: %v\n", err)
		return 3
	}
	runHooks(data, "Stop", map[string]any{"hook_event_name": "Stop", "last_assistant_message": os.Getenv("FAKE_CLAUDE_MESSAGE")})
	code, _ := strconv.Atoi(os.Getenv("FAKE_CLAUDE_SESSION_EXIT"))
	return code
}

func runHooks(settings []byte, event string, input map[string]any) string {
	var s struct {
		Hooks map[string][]struct {
			Matcher string
			Hooks   []struct {
				Command string
				Args    []string
			}
		}
	}
	_ = json.Unmarshal(settings, &s)
	in, _ := json.Marshal(input)
	out := ""
	tool, _ := input["tool_name"].(string)
	for _, group := range s.Hooks[event] {
		if group.Matcher != "" && !slices.Contains(strings.Split(group.Matcher, "|"), tool) {
			continue
		}
		for _, h := range group.Hooks {
			cmd := exec.Command(h.Command, h.Args...)
			cmd.Stdin, cmd.Stderr = bytes.NewReader(in), os.Stderr
			b, err := cmd.Output()
			out += string(b)
			if err != nil {
				fmt.Fprintf(os.Stderr, "fakeclaude: %s hook: %v\n", event, err)
				out += err.Error()
			}
		}
	}
	return out
}

func authStatus(configDir string, configDirSet bool) int {
	dir := os.Getenv("FAKE_CLAUDE_CONFIG_DIRECTORY")
	if dir == "" && configDirSet {
		dir = configDir
	}
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			fmt.Fprintf(os.Stderr, "fakeclaude: %v\n", err)
			return 3
		}
		dir = filepath.Join(home, ".claude")
	}
	status := struct {
		LoggedIn        bool   `json:"loggedIn"`
		ConfigDirectory string `json:"configDirectory"`
	}{
		LoggedIn:        os.Getenv("FAKE_CLAUDE_LOGGED_IN") != "false",
		ConfigDirectory: dir,
	}
	if err := json.NewEncoder(os.Stdout).Encode(status); err != nil {
		fmt.Fprintf(os.Stderr, "fakeclaude: %v\n", err)
		return 3
	}
	return 0
}

func record(inv Invocation) error {
	path := os.Getenv("FAKE_CLAUDE_LOG")
	if path == "" {
		return nil
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open log: %w", err)
	}
	defer f.Close()
	return json.NewEncoder(f).Encode(inv)
}

// wait is a long-running Claude for the process tests.
func wait(dir string) int {
	sig := make(chan os.Signal, 1)
	if os.Getenv("FAKE_CLAUDE_IGNORE_SIGNALS") == "true" {
		signal.Ignore(os.Interrupt, syscall.SIGTERM)
	} else {
		signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	}
	if os.Getenv("FAKE_CLAUDE_SPAWN_CHILD") == "true" {
		self, err := os.Executable()
		if err != nil {
			fmt.Fprintf(os.Stderr, "fakeclaude: %v\n", err)
			return 3
		}
		child := exec.Command(self, "__sleep")
		if err := child.Start(); err != nil {
			fmt.Fprintf(os.Stderr, "fakeclaude: start child: %v\n", err)
			return 3
		}
		if err := writeFile(filepath.Join(dir, "child.pid"), strconv.Itoa(child.Process.Pid)); err != nil {
			return 3
		}
	}
	if err := writeFile(filepath.Join(dir, "ready"), strconv.Itoa(os.Getpid())); err != nil {
		return 3
	}
	select {
	case <-sig:
		if err := writeFile(filepath.Join(dir, "signal"), "received"); err != nil {
			return 3
		}
		return 0
	case <-time.After(time.Minute):
		return 4
	}
}

// writeFile writes atomically, so a reader never sees half a file.
func writeFile(path, data string) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(data), 0o600); err == nil {
		if err = os.Rename(tmp, path); err == nil {
			return nil
		}
	}
	fmt.Fprintf(os.Stderr, "fakeclaude: cannot write %s\n", path)
	return errors.New("write failed")
}

// Command fakeclaude stands in for the Claude Code executable in tests.
// It never contacts any service and never reads a real configuration.
//
// Behavior is controlled with environment variables:
//
//	FAKE_CLAUDE_LOGGED_IN         "false" reports no session (default "true")
//	FAKE_CLAUDE_CONFIG_DIRECTORY  overrides the reported configDirectory
//	FAKE_CLAUDE_EXIT              exit with this code after writing nothing
//	FAKE_CLAUDE_LOG               append one JSON line per invocation to this file
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

// Invocation is one recorded call. testenv decodes the same shape.
type Invocation struct {
	Args               []string `json:"args"`
	ClaudeConfigDirSet bool     `json:"claude_config_dir_set"`
	ClaudeConfigDir    string   `json:"claude_config_dir"`
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	configDir, configDirSet := os.LookupEnv("CLAUDE_CONFIG_DIR")
	if err := record(Invocation{Args: args, ClaudeConfigDirSet: configDirSet, ClaudeConfigDir: configDir}); err != nil {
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
		fmt.Println("2.1.354 (Claude Code)")
		return 0
	case len(args) >= 2 && args[0] == "auth" && args[1] == "status":
		return authStatus(configDir, configDirSet)
	default:
		fmt.Fprintf(os.Stderr, "fakeclaude: unsupported arguments %q\n", args)
		return 2
	}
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

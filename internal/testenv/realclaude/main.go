// Command realclaude runs the real Claude Code against the simulated model of
// testenv. client-ai removes ANTHROPIC_* from the environment of a session, so
// the server cannot be chosen from the test: this program sits in between, and
// the product needs no way to do it.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

func main() {
	env := []string{"ANTHROPIC_BASE_URL=" + os.Getenv("CLIENT_AI_TEST_MODEL"), "ANTHROPIC_API_KEY=simulated",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_AUTOUPDATER=1"}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "ANTHROPIC_") {
			env = append(env, kv)
		}
	}
	cmd := exec.Command(os.Getenv("CLIENT_AI_REAL_CLAUDE"), os.Args[1:]...)
	cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = env, os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		os.Exit(exit.ExitCode())
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "realclaude:", err)
		os.Exit(3)
	}
}

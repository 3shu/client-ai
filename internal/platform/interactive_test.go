package platform

import (
	"fmt"
	"os"
	"os/exec"
	"testing"

	"github.com/3shu/client-ai/internal/testenv"
)

// The tests need a client-ai to signal, so the test binary plays its part.
func init() {
	if len(os.Args) > 2 && os.Args[1] == "__interactive" {
		code, err := RunInteractive(exec.Command(os.Args[2], os.Args[3:]...))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(99)
		}
		os.Exit(code)
	}
}

func TestRunInteractiveExitCode(t *testing.T) {
	for _, want := range []int{0, 7} {
		t.Setenv("FAKE_CLAUDE_EXIT", fmt.Sprint(want))
		if code, err := RunInteractive(exec.Command(testenv.FakeClaude())); err != nil || code != want {
			t.Errorf("exit = %d, %v; want %d", code, err, want)
		}
	}
	if _, err := RunInteractive(exec.Command(testenv.FakeClaude() + "-missing")); err == nil {
		t.Error("no error for a missing program")
	}
}

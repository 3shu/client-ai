package platform

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/3shu/client-ai/internal/testenv"
)

// startFake starts the fake Claude in __wait mode and waits until it is
// ready. It returns the process and the directory it writes to.
func startFake(t *testing.T, env ...string) (*Process, string) {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.Command(testenv.FakeClaude(), "__wait", dir)
	cmd.Env = append(os.Environ(), env...)
	p, err := Start(cmd)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = p.Terminate(0) })
	waitFor(t, filepath.Join(dir, "ready"))
	return p, dir
}

func waitFor(t *testing.T, file string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(file); err == nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s did not appear", file)
}

func TestTerminateGraceful(t *testing.T) {
	p, dir := startFake(t)
	if err := p.Terminate(10 * time.Second); err != nil {
		t.Fatalf("Terminate: %v", err)
	}
	_, err := os.Stat(filepath.Join(dir, "signal"))
	switch {
	case err == nil:
	case runtime.GOOS == "windows":
		// CTRL_BREAK needs a console; without one Terminate ends the job.
		t.Logf("the child did not see CTRL_BREAK (no console?): %v", err)
	default:
		t.Errorf("the child exited without receiving the signal: %v", err)
	}
}

func TestTerminateKillsAfterGrace(t *testing.T) {
	p, _ := startFake(t, "FAKE_CLAUDE_IGNORE_SIGNALS=true")
	start := time.Now()
	if err := p.Terminate(300 * time.Millisecond); err != nil {
		t.Fatalf("Terminate: %v", err)
	}
	if d := time.Since(start); d > 15*time.Second {
		t.Errorf("Terminate took %v", d)
	}
	select {
	case <-p.Done():
	default:
		t.Error("Terminate returned before the child exited")
	}
}

func TestTerminateEndsDescendants(t *testing.T) {
	for _, ignore := range []bool{false, true} {
		t.Run("ignore signals "+strconv.FormatBool(ignore), func(t *testing.T) {
			env := []string{"FAKE_CLAUDE_SPAWN_CHILD=true"}
			if ignore {
				env = append(env, "FAKE_CLAUDE_IGNORE_SIGNALS=true")
			}
			p, dir := startFake(t, env...)
			data, err := os.ReadFile(filepath.Join(dir, "child.pid"))
			if err != nil {
				t.Fatal(err)
			}
			child, err := strconv.Atoi(strings.TrimSpace(string(data)))
			if err != nil {
				t.Fatal(err)
			}
			if !processAlive(child) {
				t.Fatalf("child %d is not running before Terminate", child)
			}
			if err := p.Terminate(300 * time.Millisecond); err != nil {
				t.Fatalf("Terminate: %v", err)
			}
			deadline := time.Now().Add(10 * time.Second)
			for processAlive(child) {
				if time.Now().After(deadline) {
					t.Fatalf("child %d still running after Terminate", child)
				}
				time.Sleep(50 * time.Millisecond)
			}
		})
	}
}

func TestStartTwice(t *testing.T) {
	cmd := exec.Command(testenv.FakeClaude(), "--version")
	p, err := Start(cmd)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if _, err := Start(cmd); err == nil {
		t.Error("Start accepted a command that was already started")
	}
}

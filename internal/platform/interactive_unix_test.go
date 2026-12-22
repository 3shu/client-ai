//go:build !windows

package platform

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/3shu/client-ai/internal/testenv"
)

func startInteractive(t *testing.T) (*exec.Cmd, string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cmd := exec.Command(self, "__interactive", testenv.FakeClaude(), "__wait", dir)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // plays the terminal's foreground group
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
	waitFor(t, filepath.Join(dir, "ready"))
	return cmd, dir
}

func TestInteractiveSurvivesInterrupt(t *testing.T) {
	cmd, dir := startInteractive(t)
	// Only client-ai gets it: it must neither exit nor pass it on.
	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if !processAlive(cmd.Process.Pid) {
		t.Fatal("client-ai exited with Ctrl+C")
	}
	if _, err := os.Stat(filepath.Join(dir, "signal")); err == nil {
		t.Fatal("client-ai passed Ctrl+C on; the child would get it twice")
	}
	// As the terminal does: to the whole group, which includes the child.
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("exit after the child handled Ctrl+C: %v", err)
	}
	waitFor(t, filepath.Join(dir, "signal"))
}

func TestInteractiveForwardsTerminate(t *testing.T) {
	cmd, dir := startInteractive(t)
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("exit: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "signal")); err != nil {
		t.Errorf("the child did not get the signal: %v", err)
	}
}

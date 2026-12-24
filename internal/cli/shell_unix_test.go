//go:build !windows

package cli

import (
	"context"
	"io"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Closing the window of the terminal ends the session like any other way out:
// recorded, and without its private files.
func TestShellHangup(t *testing.T) {
	_, paths := startHome(t)
	t.Chdir(repoDir(t, paths, "api"))
	d := terminal("")
	keyboard, in := io.Pipe()
	defer in.Close()
	d.In = keyboard
	var out screenText
	ended := make(chan error, 1)
	go func() { ended <- runShell(context.Background(), d, &out, &out) }()
	go io.WriteString(in, "hello shell\r")
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if text, err := lastSummary(paths, "acme", "api", 0, false); err == nil && strings.Contains(text, "hello shell") {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("the message did not arrive\n%q", out.String())
		}
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ended:
	case <-time.After(20 * time.Second):
		t.Fatal("it did not end")
	}
	if got := query(t, paths, "SELECT count(*) FROM sessions WHERE ended_at IS NOT NULL"); got != "1" {
		t.Errorf("%s ended sessions", got)
	}
	if left, _ := os.ReadDir(sessionsDir(paths)); len(left) != 0 {
		t.Errorf("files left: %v", left)
	}
}

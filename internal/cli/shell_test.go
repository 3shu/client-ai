package cli

import (
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/3shu/client-ai/internal/testenv"
)

// The whole path: what is written on the screen reaches Claude in a session
// that is recorded and leaves no files.
func TestShell(t *testing.T) {
	_, paths := startHome(t)
	t.Chdir(repoDir(t, paths, "api"))
	testenv.ResetInvocations(t)
	d := terminal("")
	keyboard, in := io.Pipe()
	d.In = keyboard
	ended := make(chan result, 1)
	go func() { ended <- runCLI(t, d, "shell") }()
	io.WriteString(in, "hello shell\r")
	timeout := time.After(20 * time.Second)
	for {
		if text, err := lastSummary(paths, "acme", "api", 0, false); err == nil && strings.Contains(text, "hello shell") {
			break
		}
		select {
		case res := <-ended:
			t.Fatalf("it ended: %+v", res)
		case <-timeout:
			t.Fatal("the message did not arrive")
		case <-time.After(20 * time.Millisecond):
		}
	}
	io.WriteString(in, "/exit\r")
	select {
	case res := <-ended:
		if res.code != 0 || !strings.Contains(res.out, "Subagentes ninguno") {
			t.Fatalf("%+v", res)
		}
	case <-timeout:
		t.Fatal("it did not close")
	}
	if got := query(t, paths, "SELECT count(*) FROM sessions WHERE ended_at IS NOT NULL AND exit_code = 0"); got != "1" {
		t.Errorf("%s ended sessions", got)
	}
	if inv := sessionsOf(testenv.Invocations(t)); len(inv) != 1 {
		t.Errorf("%d processes", len(inv))
	}
	if left, _ := os.ReadDir(sessionsDir(paths)); len(left) != 0 {
		t.Errorf("files left: %v", left)
	}
}

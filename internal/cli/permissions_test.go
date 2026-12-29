package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/3shu/client-ai/internal/claude"
)

// What was approved for good is not asked in the next session of the same
// repository, and is asked in any other.
func TestApprovedCommands(t *testing.T) {
	_, paths := startHome(t)
	ctx := context.Background()
	// session opens one in a repository and asks for a command. It returns the
	// request that reaches the person, or nil if it was approved without them.
	session := func(repo, command string, remember bool) *claude.Request {
		t.Helper()
		t.Chdir(repoDir(t, paths, repo))
		var out bytes.Buffer
		s, err := prepareSession(ctx, terminal(""), &out, &out, startOptions{shell: true})
		if err != nil {
			t.Fatalf("%v\n%s", err, out.String())
		}
		defer s.close()
		asking, stop := context.WithCancel(ctx)
		defer stop()
		requests := s.asks(asking)
		answered := make(chan string, 1)
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "ask",
			"arguments": map[string]any{"tool_name": "Bash", "input": map[string]string{"command": command, "description": time.Now().String()}}}})
		for _, server := range s.asker.Config().Servers {
			req, err := http.NewRequest("POST", server.URL, bytes.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", server.Headers["Authorization"])
			go func() {
				if res, err := http.DefaultClient.Do(req); err == nil {
					data, _ := io.ReadAll(res.Body)
					res.Body.Close()
					answered <- string(data)
				}
			}()
		}
		select {
		case r := <-requests:
			if remember {
				if err := s.store.Approve(ctx, s.project.Scope(), s.project.ID, r.Approval(), time.Now()); err != nil {
					t.Fatal(err)
				}
			}
			r.Deny()
			<-answered
			return r
		case got := <-answered:
			if !strings.Contains(got, `\"behavior\":\"allow\"`) {
				t.Fatalf("answer = %s", got)
			}
			return nil
		case <-time.After(20 * time.Second):
			t.Fatal("nothing arrived")
			return nil
		}
	}
	if session("mine", "go test ./...", false) == nil || session("mine", "go test ./...", true) == nil {
		t.Fatal("approved before the person said so")
	}
	if session("mine", "go test ./...", false) != nil {
		t.Error("asked again in the next session")
	}
	if session("mine", "go test ./... -v", false) == nil {
		t.Error("another command was approved")
	}
	if session("api", "go test ./...", false) == nil {
		t.Error("the approval reached another repository")
	}

	t.Chdir(repoDir(t, paths, "mine"))
	if res := runCLI(t, Deps{}, "permissions"); res.code != 0 || res.out != "go test ./...\n" {
		t.Errorf("exit %d: %q %s", res.code, res.out, res.err)
	}
	if res := runCLI(t, Deps{}, "permissions", "clear"); res.code == 0 {
		t.Error("cleared without a terminal")
	}
	if res := runCLI(t, terminal(""), "permissions", "clear"); res.code != 0 {
		t.Errorf("exit %d: %s", res.code, res.err)
	}
	if session("mine", "go test ./...", true) == nil {
		t.Error("not asked after clearing")
	}
	// Another repository may take the identifier.
	if res := runCLI(t, terminal("s\n"), "rmp", "mine"); res.code != 0 {
		t.Fatal(res.err)
	}
	if n := query(t, paths, "SELECT count(*) FROM approvals"); n != "0" {
		t.Errorf("%s approvals after removing the project", n)
	}
}

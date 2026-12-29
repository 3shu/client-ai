package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/3shu/client-ai/internal/testenv"
)

func TestStartCleansLeftovers(t *testing.T) {
	_, paths := startHome(t)
	dir := repoDir(t, paths, "mine")
	if res, _ := startIn(t, terminal(""), dir); res.code != 0 {
		t.Fatal(res.err)
	}
	dead := exec.Command(testenv.FakeClaude(), "--version")
	if err := dead.Run(); err != nil {
		t.Fatal(err)
	}
	for id, pid := range map[string]int{"dead": dead.Process.Pid, "alive": os.Getpid()} {
		execSQL(t, paths, `INSERT INTO sessions (id, project_id, scope, instance, model, policy_hash, started_at) SELECT '`+id+`', project_id, scope, instance, model, policy_hash, started_at FROM sessions LIMIT 1`)
		base := filepath.Join(sessionsDir(paths), id)
		writeFile(t, base+"-state.json", `{"pid":`+strconv.Itoa(pid)+`}`)
		writeFile(t, base+".json", "{}")
		writeFile(t, base+"-mcp.json", "{}")
		writeFile(t, filepath.Join(base+"-plugin", "x"), "x")
	}
	if res, _ := startIn(t, terminal(""), dir); res.code != 0 {
		t.Fatal(res.err)
	}
	left, err := os.ReadDir(sessionsDir(paths))
	if err != nil || len(left) != 4 {
		t.Errorf("left %v, %v", left, err)
	}
	for _, f := range left {
		if !strings.HasPrefix(f.Name(), "alive") {
			t.Errorf("%s was not deleted", f.Name())
		}
	}
	if got := query(t, paths, `SELECT group_concat(id || ' ' || coalesce(exit_code, 'open'), ',') FROM (SELECT * FROM sessions WHERE id IN ('dead', 'alive') ORDER BY id)`); got != "alive open,dead -1" {
		t.Errorf("records = %s", got)
	}
}

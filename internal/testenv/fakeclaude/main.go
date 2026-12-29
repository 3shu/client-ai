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
//	FAKE_CLAUDE_KEEP_PLUGIN       copy the --plugin-dir of a session to this folder
//	FAKE_CLAUDE_REVIEW            answer of a review; see review
//
// With --settings it plays a whole session: it runs the SessionStart hooks,
// the UserPromptSubmit ones if there is a first message, those of
// FAKE_CLAUDE_SCRIPT, the Stop hooks with the last message, and exits.
//
// With --input-format too, it holds a stream-json conversation; see converse.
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
	"io"
	"net/http"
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
	Request   string   `json:"request,omitempty"`  // what a review received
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
	if slices.Contains(inv.Args, "--json-schema") {
		return review(inv)
	}
	if to, i := os.Getenv("FAKE_CLAUDE_KEEP_PLUGIN"), slices.Index(inv.Args, "--plugin-dir"); to != "" && i >= 0 {
		if err := os.CopyFS(to, os.DirFS(inv.Args[i+1])); err != nil {
			fmt.Fprintf(os.Stderr, "fakeclaude: %v\n", err)
			return 3
		}
	}
	stream, source := slices.Contains(inv.Args, "--input-format"), "startup"
	if slices.Contains(inv.Args, "--resume") {
		source = "resume"
	}
	inv.Context = runHooks(data, "SessionStart", map[string]any{"hook_event_name": "SessionStart", "source": source})
	if stream {
		if err := record(inv); err != nil {
			fmt.Fprintf(os.Stderr, "fakeclaude: %v\n", err)
			return 3
		}
		return converse(inv.Args, data)
	}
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

// review answers with FAKE_CLAUDE_REVIEW, by default without findings. Some
// values have a meaning:
//
//	hang     nothing until a signal
//	broken   an answer without the data of the schema
//	crash    writes to stderr and exits 3
//	edit     changes the code and finds nothing
func review(inv Invocation) int {
	request, err := io.ReadAll(os.Stdin)
	inv.Request = string(request)
	if err = errors.Join(err, record(inv)); err != nil {
		fmt.Fprintf(os.Stderr, "fakeclaude: %v\n", err)
		return 3
	}
	answer := os.Getenv("FAKE_CLAUDE_REVIEW")
	switch answer {
	case "hang":
		time.Sleep(time.Minute)
	case "broken":
		fmt.Println(`{"type":"result","is_error":false,"result":"all good"}`)
		return 0
	case "crash":
		fmt.Fprintln(os.Stderr, "it broke")
		return 3
	case "edit":
		if err := os.WriteFile("edited.txt", []byte("x"), 0o600); err != nil {
			return 3
		}
		answer = ""
	}
	if answer == "" {
		answer = `{"findings":[],"earlier":[]}`
	}
	fmt.Printf(`{"type":"result","is_error":false,"result":"","structured_output":%s,"modelUsage":{"claude-sonnet-5-6":{"inputTokens":10,"outputTokens":5,"cacheReadInputTokens":1,"cacheCreationInputTokens":2}}}`+"\n", answer)
	return 0
}

// converse answers each message of stdin with the lines Claude Code 2.1.357
// writes. Some messages have a meaning:
//
//	hang     nothing is written, not even init, until a signal
//	wait     half an answer, and then nothing until a signal
//	crash    writes to stderr and exits 3 in the middle of the answer
//	noise    unknown and broken lines around the answer
//	tool     uses a tool, and a subagent speaks
//	later    another turn follows without a message
//	ask      asks for permission to use a tool, and says if it was given
//	fail     the turn ends with an error
func converse(args []string, settings []byte) int {
	id := ""
	for _, flag := range []string{"--session-id", "--resume"} {
		if i := slices.Index(args, flag); i >= 0 && i+1 < len(args) {
			id = args[i+1]
		}
	}
	say := func(line string) { fmt.Println(strings.ReplaceAll(line, "$ID", id)) }
	begin := func() {
		say(`{"type":"system","subtype":"init","session_id":"$ID","model":"claude-sonnet-5-6","tools":["Bash"]}`)
	}
	half := func(text string) {
		say(`{"type":"stream_event","event":{"type":"message_start","message":{"usage":{"input_tokens":1200,"cache_creation_input_tokens":300,"cache_read_input_tokens":500,"output_tokens":1}}},"session_id":"$ID","parent_tool_use_id":null}`)
		say(fmt.Sprintf(`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":%q}},"session_id":"$ID","parent_tool_use_id":null}`, text))
	}
	answer := func(text string) {
		half("echo: ")
		say(fmt.Sprintf(`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":%q}},"session_id":"$ID","parent_tool_use_id":null}`, text))
		say(fmt.Sprintf(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":%q}]},"parent_tool_use_id":null,"session_id":"$ID"}`, "echo: "+text))
		say(`{"type":"stream_event","event":{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":7}},"session_id":"$ID","parent_tool_use_id":null}`)
		runHooks(settings, "Stop", map[string]any{"hook_event_name": "Stop", "last_assistant_message": text})
		say(fmt.Sprintf(`{"type":"result","subtype":"success","is_error":false,"result":%q,"session_id":"$ID","total_cost_usd":0.5,"modelUsage":{"claude-haiku-5-5":{"contextWindow":1},"claude-sonnet-5-6":{"contextWindow":200000}}}`, "echo: "+text))
	}
	forever := func() { time.Sleep(time.Minute) }

	in := json.NewDecoder(os.Stdin)
	for {
		var msg struct {
			Type    string
			Message struct{ Role, Content string }
		}
		if err := in.Decode(&msg); err != nil {
			return 0
		}
		text := msg.Message.Content
		if msg.Type != "user" || msg.Message.Role != "user" {
			fmt.Fprintf(os.Stderr, "fakeclaude: bad message %+v\n", msg)
			return 3
		}
		if text == "hang" {
			fmt.Fprintln(os.Stderr, "hanging")
			forever()
		}
		begin()
		runHooks(settings, "UserPromptSubmit", map[string]any{"hook_event_name": "UserPromptSubmit", "prompt": text})
		switch text {
		case "wait":
			half("half")
			forever()
		case "crash":
			half("half")
			fmt.Fprintln(os.Stderr, "it broke")
			return 3
		case "noise":
			say(`not json`)
			say(``)
			say(`{"type":"new_thing","message":"a string","model":{"now":"an object"}}`)
			say(`{"type":"system","subtype":"status","status":"requesting","session_id":"$ID"}`)
			say(`{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"hm"},{"type":"new_block"}]},"parent_tool_use_id":null}`)
			say(`{"type":"new_thing","padding":"` + strings.Repeat("x", 1<<20) + `"}`)
		case "tool":
			say(`{"type":"assistant","message":{"content":[{"type":"text","text":"I run it"},{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"go test"}}]},"parent_tool_use_id":null}`)
			say(`{"type":"stream_event","event":{"type":"message_start","message":{"usage":{"input_tokens":9999999}}},"parent_tool_use_id":"t0"}`)
			say(`{"type":"assistant","message":{"content":[{"type":"text","text":"from below"}]},"parent_tool_use_id":"t0"}`)
			say(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","is_error":true,"content":"no"}]},"parent_tool_use_id":null}`)
			say(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t2","content":[{"type":"text","text":"yes"}]}]},"parent_tool_use_id":null}`)
		case "ask":
			say(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"docker ps"}}]},"parent_tool_use_id":null}`)
			decision, err := askPermission(args)
			if err != nil {
				fmt.Fprintf(os.Stderr, "fakeclaude: %v\n", err)
				return 3
			}
			say(fmt.Sprintf(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","is_error":%t,"content":"done"}]},"parent_tool_use_id":null}`, decision != "allow"))
		case "fail":
			say(`{"type":"result","subtype":"error_during_execution","is_error":true,"errors":["one","two"],"session_id":"$ID"}`)
			continue
		}
		answer(text)
		if text == "later" {
			begin()
			answer("on my own")
		}
	}
}

// askPermission calls the tool of --permission-prompt-tool, on the server that
// --mcp-config gives, and returns its behavior.
func askPermission(args []string) (string, error) {
	value := func(flag string) string {
		if i := slices.Index(args, flag); i >= 0 && i+1 < len(args) {
			return args[i+1]
		}
		return ""
	}
	var config struct {
		Servers map[string]struct {
			URL     string
			Headers map[string]string
		} `json:"mcpServers"`
	}
	data, err := os.ReadFile(value("--mcp-config"))
	if err == nil {
		err = json.Unmarshal(data, &config)
	}
	if err != nil {
		return "", err
	}
	server, tool, _ := strings.Cut(strings.TrimPrefix(value("--permission-prompt-tool"), "mcp__"), "__")
	req, err := http.NewRequest("POST", config.Servers[server].URL, strings.NewReader(fmt.Sprintf(
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":{"tool_name":"Bash","input":{"command":"docker ps"},"tool_use_id":"t1"}}}`, tool)))
	if err != nil {
		return "", err
	}
	for k, v := range config.Servers[server].Headers {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	var out struct {
		Result struct{ Content []struct{ Text string } }
	}
	var decision struct{ Behavior string }
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return "", err
	}
	if len(out.Result.Content) != 1 {
		return "", errors.New("the permission tool did not answer")
	}
	err = json.Unmarshal([]byte(out.Result.Content[0].Text), &decision)
	return decision.Behavior, err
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

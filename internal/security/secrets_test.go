package security

import (
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// fake builds credential-shaped strings at run time, so the repository
// never contains anything a secret scanner would flag. None is real.
func fake(prefix string, n int) string {
	const filler = "Ab3Cd5Ef7Gh9"
	return prefix + strings.Repeat(filler, n/len(filler)+1)[:n]
}

var (
	fakeAnthropic = fake("sk-"+"ant-", 40)
	fakeGitHub    = fake("gh"+"p_", 36)
	fakeGitHubPAT = fake("github"+"_pat_", 30)
	fakeAWS       = "AK" + "IA" + "ABCDEFGHIJKLMNOP"
	fakeSlack     = fake("xo"+"xb-", 24)
	fakeGoogle    = fake("AI"+"za", 35)
	fakePEM       = "-----BEGIN " + "RSA PRIVATE KEY-----"
	fakeJWT       = fake("ey"+"J", 12) + "." + fake("", 12) + "." + fake("", 12)
	fakeBearer    = "Bearer " + fake("", 30)
	fakeURL       = "https://user:" + fake("", 12) + "@example.com/repo.git"
)

func TestLooksLikeSecret(t *testing.T) {
	tests := []struct {
		name  string
		key   string
		value string
		want  bool
	}{
		{"anthropic", "", fakeAnthropic, true},
		{"github token", "", fakeGitHub, true},
		{"github fine-grained", "", fakeGitHubPAT, true},
		{"aws key id", "", fakeAWS, true},
		{"slack", "", fakeSlack, true},
		{"google api key", "", fakeGoogle, true},
		{"pem block", "", fakePEM, true},
		{"jwt", "", fakeJWT, true},
		{"bearer header", "", fakeBearer, true},
		{"url with password", "", fakeURL, true},
		{"embedded in a longer text", "rule", "Usa el token " + fakeGitHub + " para todo", true},
		{"sensitive key", "password", "hunter2", true},
		{"sensitive key with hyphen", "api-key", "abc123", true},
		{"sensitive key, mixed case", "GitHubToken", "abc123", true},

		{"sensitive key, empty", "token", "", false},
		{"sensitive key, env reference", "token", "${GITHUB_TOKEN}", false},
		{"sensitive key, bare env reference", "token", "$GITHUB_TOKEN", false},
		{"sensitive key, boolean", "token_required", "true", false},
		{"plain rule", "rule", "Usar Conventional Commits.", false},
		{"host", "allowed_hosts", "registry.npmjs.org", false},
		{"command pattern", "deny", "git push --force*", false},
		{"url without credentials", "repository_url", "https://github.com/acme/my-app.git", false},
		{"ssh remote", "repository_url", "git@github.com:acme/my-app.git", false},
		{"short sk- word", "", "sk-learn", false},
		{"author is not auth", "author", "Ana", false},
		{"model", "model", "sonnet", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := LooksLikeSecret(tt.key, tt.value); got != tt.want {
				t.Errorf("LooksLikeSecret(%q, <value>) = %v, want %v", tt.key, got, tt.want)
			}
		})
	}
}

func parse(t *testing.T, src string) *yaml.Node {
	t.Helper()
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(src), &doc); err != nil {
		t.Fatalf("bad test YAML: %v", err)
	}
	return &doc
}

func TestScanNode(t *testing.T) {
	type want struct {
		line, col int
		path      string
	}
	tests := []struct {
		name   string
		src    string
		secret string
		want   []want
	}{
		{
			name: "clean file",
			src:  "schema_version: 1\npolicy:\n  commands:\n    deny: [\"git push --force*\"]\nconventions:\n  naming:\n    rule: Usar camelCase.\n",
		},
		{
			name:   "token in a list",
			src:    "schema_version: 1\npolicy:\n  mcp:\n    allowed_servers: [github, " + fakeGitHub + "]\n",
			secret: fakeGitHub,
			want:   []want{{4, 31, "policy.mcp.allowed_servers[1]"}},
		},
		{
			name:   "unknown sensitive key",
			src:    "schema_version: 1\nproject:\n  id: my-app\n  api_token: abc123\n",
			secret: "abc123",
			want:   []want{{4, 14, "project.api_token"}},
		},
		{
			name:   "credential in a remote",
			src:    "project:\n  repository_url: " + fakeURL + "\n",
			secret: fakeURL,
			want:   []want{{2, 19, "project.repository_url"}},
		},
		{
			name:   "credential pasted as a key",
			src:    "policy:\n  " + fakeAnthropic + ": 1\n",
			secret: fakeAnthropic,
			want:   []want{{2, 3, "policy." + Hidden()}},
		},
		{
			name:   "two secrets",
			src:    "a:\n  password: x1\nb: " + fakeAWS + "\n",
			secret: fakeAWS,
			want:   []want{{2, 13, "a.password"}, {3, 4, "b"}},
		},
		{
			name: "null under sensitive key",
			src:  "token:\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			found := ScanNode(parse(t, tt.src))
			if len(found) != len(tt.want) {
				t.Fatalf("got %d findings, want %d: %+v", len(found), len(tt.want), found)
			}
			for i, w := range tt.want {
				f := found[i]
				if f.Line != w.line || f.Col != w.col || f.Path != w.path {
					t.Errorf("finding %d = %s %d:%d, want %s %d:%d", i, f.Path, f.Line, f.Col, w.path, w.line, w.col)
				}
				if tt.secret != "" && strings.Contains(f.Path, tt.secret) {
					t.Error("a finding shows the secret value")
				}
			}
		})
	}
}

func TestRedact(t *testing.T) {
	in := "push with " + fakeGitHub + " and " + fakeURL
	got := Redact(in)
	if strings.Contains(got, fakeGitHub) || strings.Contains(got, fakeURL) {
		t.Errorf("Redact left a secret: %q", got)
	}
	if !strings.Contains(got, "push with "+Hidden()) {
		t.Errorf("Redact = %q", got)
	}
	if plain := "git push --force*"; Redact(plain) != plain {
		t.Errorf("Redact changed a plain text")
	}
}

func TestFixedRules(t *testing.T) {
	if len(FixedRules) != 9 {
		t.Fatalf("got %d fixed rules, want 9", len(FixedRules))
	}
	for i, r := range FixedRules {
		if r.ID != i+1 || r.En == "" || r.Es == "" {
			t.Errorf("rule %d = %+v", i, r)
		}
	}
}

func TestRedactText(t *testing.T) {
	in := "ok line\n-----BEGIN RSA " + "PRIVATE KEY-----\nMIIabc\n-----END RSA " + "PRIVATE KEY-----\nDB_PASSWORD=hunter2hunter2\n\"api_key\": \"abcdef123\"\nend"
	got := Redact(in)
	for _, leak := range []string{"MIIabc", "hunter2", "abcdef123"} {
		if strings.Contains(got, leak) {
			t.Errorf("Redact leaves %q: %s", leak, got)
		}
	}
	if !strings.HasPrefix(got, "ok line\n") || !strings.HasSuffix(got, "\nend") {
		t.Errorf("Redact removed other text: %s", got)
	}
	if got := Redact("-----BEGIN " + "PRIVATE KEY-----\nMIIabc"); strings.Contains(got, "MIIabc") {
		t.Errorf("unfinished key: %s", got)
	}
}

func TestRedactCode(t *testing.T) {
	key := "-----BEGIN RSA PRIVATE " + "KEY-----"
	for _, c := range []struct{ name, in, gone, stays string }{
		{"known format", `+x = "ghp_` + strings.Repeat("a", 36) + `"`, "ghp_a", "+x = "},
		{"literal", `+password = "hunter2hunter2"`, "hunter2", "+password = "},
		{"code", "+token = parseToken(request)", "", "+token = parseToken(request)"},
		{"key in a diff", "+" + key + "\n+" + strings.Repeat("Ab1/", 16) + "\n+-----END", "Ab1/Ab1/", "+-----END"},
		{"a header does not hide the code after it", "+" + key + "\n+if admin { return true }", "", "+if admin { return true }"},
	} {
		got := RedactCode(c.in)
		if c.gone != "" && strings.Contains(got, c.gone) || !strings.Contains(got, c.stays) {
			t.Errorf("%s: %q", c.name, got)
		}
	}
}

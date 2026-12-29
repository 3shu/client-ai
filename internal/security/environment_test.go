package security

import "testing"

func TestCredentialVariable(t *testing.T) {
	for _, tt := range []struct {
		name, value string
		want        bool
	}{
		{"GITHUB_TOKEN", "x", true}, {"NPM_TOKEN", "x", true}, {"DB_PASSWORD", "x", true}, {"AWS_ACCESS_KEY_ID", "x", true}, {"AWS_SECRET_ACCESS_KEY", "x", true},
		{"github_token", "x", true}, {"MYSQL_PWD", "x", true}, {"DB_PASS", "x", true}, {"npm_config__auth", "x", true},
		{"SSH_AUTH_SOCK", "/tmp/agent", true}, {"KUBECONFIG", "/home/me/kube", true}, {"DOCKER_HOST", "tcp://host", true}, {"GOOGLE_APPLICATION_CREDENTIALS", "/x.json", true},
		{"GIT_CONFIG_COUNT", "1", true}, {"GIT_CONFIG_KEY_0", "http.extraHeader", true}, {"GIT_CONFIG_VALUE_0", "x", true},
		{"DATABASE_URL", "postgres://me:hunter22@host/db", true}, {"OTHER", "ghp_" + "abcdefghijklmnopqrstuvwxyz0123456789", true},
		{"PATH", "/bin", false}, {"PWD", "/home/me", false}, {"OLDPWD", "/home/me", false}, {"HOME", "/home/me", false}, {"LANG", "es", false},
		{"DATABASE_URL", "postgres://host/db", false}, {"GITHUB_TOKEN", "", false}, {"TOKENIZERS_PARALLELISM", "false", false},
		{"HTTPS_PROXY", "http://me:hunter22@proxy:8080", false}, {"https_proxy", "http://me:hunter22@proxy:8080", false}, {"GIT_AUTHOR_NAME", "me", false},
	} {
		if got := CredentialVariable(tt.name, tt.value); got != tt.want {
			t.Errorf("CredentialVariable(%s) = %v", tt.name, got)
		}
	}
}

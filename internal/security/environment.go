package security

import (
	"slices"
	"strings"
)

var (
	// credentialVariables lead to credentials although neither their name nor
	// their value looks like one: they hold a path, an address or a program.
	credentialVariables = []string{"SSH_AUTH_SOCK", "SSH_ASKPASS", "GIT_ASKPASS", "SUDO_ASKPASS", "DOCKER_HOST", "DOCKER_CONFIG", "DOCKER_AUTH_CONFIG",
		"KUBECONFIG", "GOOGLE_APPLICATION_CREDENTIALS", "PGPASSFILE", "NETRC",
		// Git reads them as a set, and one may be an authorization header.
		"GIT_CONFIG_COUNT", "GIT_CONFIG_PARAMETERS"}
	credentialPrefixes = []string{"GIT_CONFIG_KEY_", "GIT_CONFIG_VALUE_"}
	credentialSuffixes = []string{"_PASS", "_PWD", "_PAT", "_AUTH"}

	// Claude Code may have no network without them, even if they hold a
	// password.
	proxyVariables = []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY"}
)

// CredentialVariable reports whether an environment variable holds a
// credential of the host, or leads to one.
func CredentialVariable(name, value string) bool {
	name = strings.ToUpper(name)
	has := func(f func(s, part string) bool, parts []string) bool {
		return slices.ContainsFunc(parts, func(p string) bool { return f(name, p) })
	}
	switch {
	case value == "" || slices.Contains(proxyVariables, name):
		return false
	case slices.Contains(credentialVariables, name), has(strings.HasPrefix, credentialPrefixes), has(strings.HasSuffix, credentialSuffixes):
		return true
	}
	return LooksLikeSecret(name, value)
}

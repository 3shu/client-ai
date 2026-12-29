// Package security holds the basic security controls of week 1: secret
// detection in configuration files (CFG-007) and the fixed product rules.
// Hardening arrives in week 10.
package security

import (
	"fmt"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/3shu/client-ai/internal/i18n"
)

// Hidden is what replaces a value that must not be shown.
func Hidden() string { return i18n.T("(hidden value)", "(valor oculto)") }

// secretValue matches well-known credential formats. The patterns favor
// catching a pasted credential over avoiding false positives.
var secretValue = []*regexp.Regexp{
	regexp.MustCompile(`sk-ant-[A-Za-z0-9_-]{20,}`),                                       // Anthropic
	regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}`),                                         // OpenAI-style
	regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{36,}`),                                    // GitHub token
	regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{22,}`),                                  // GitHub fine-grained token
	regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`),                                   // AWS access key id
	regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{10,}`),                                  // Slack
	regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}`),                                         // Google API key
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`),                              // PEM private key
	regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`), // JWT
	regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]{20,}`),                          // Authorization header
	regexp.MustCompile(`\b[a-zA-Z][a-zA-Z0-9+.-]*://[^/\s:@]+:[^/\s@]+@`),                 // URL with user:password
}

// pemBlock is a whole private key, even if its end is missing: secretValue
// only recognizes the first line.
var pemBlock = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(?:-----END [A-Z ]*PRIVATE KEY-----|\z)`)

// assignment is a secret given by the name of its key, as in .env files,
// JSON or YAML.
var assignment = regexp.MustCompile(`(?i)([\w-]*(?:password|passwd|passphrase|secret|token|api[_-]?key|access[_-]?key|private[_-]?key)[\w-]*["']?\s*[=:]\s*["']?)[^\s"']{6,}`)

// secretKeyParts are fragments of key names that usually hold a secret.
var secretKeyParts = []string{
	"password", "passwd", "passphrase", "secret", "token", "api_key", "apikey",
	"private_key", "privatekey", "access_key", "credential", "authorization",
	"client_secret", "session_key", "cookie",
}

// envReference matches a value that only names an environment variable.
var envReference = regexp.MustCompile(`^\$\{?[A-Za-z_][A-Za-z0-9_]*\}?$`)

// LooksLikeSecret reports whether value, stored under key, seems to be a
// credential: either the value has a known credential format, or the key
// name suggests a secret and the value is not empty, a boolean or a mere
// environment variable reference. key may be empty.
func LooksLikeSecret(key, value string) bool {
	for _, re := range secretValue {
		if re.MatchString(value) {
			return true
		}
	}
	v := strings.TrimSpace(value)
	if v == "" || v == "true" || v == "false" || envReference.MatchString(v) {
		return false
	}
	return sensitiveKey(key)
}

func sensitiveKey(key string) bool {
	k := strings.ToLower(strings.ReplaceAll(key, "-", "_"))
	for _, part := range secretKeyParts {
		if strings.Contains(k, part) {
			return true
		}
	}
	return false
}

// Redact replaces every known credential format in s with Hidden. It is
// meant for text that will be shown or logged.
func Redact(s string) string {
	s = pemBlock.ReplaceAllString(s, Hidden())
	s = assignment.ReplaceAllString(s, "${1}"+Hidden())
	for _, re := range secretValue {
		s = re.ReplaceAllString(s, Hidden())
	}
	return s
}

var (
	// keyBody is a private key with its lines of base64, also inside a diff or
	// a literal. Unlike pemBlock it ends with them: a header alone must not
	// hide the code that follows.
	keyBody = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----(?:(?:\r?\n[+\- ]?|\\n)[A-Za-z0-9+/=]{16,})*`)
	// literal is an assignment of a quoted value. The ones of code, such as
	// token = parse(request), are not secrets.
	literal = regexp.MustCompile(`(?i)([\w-]*(?:password|passwd|passphrase|secret|token|api[_-]?key|access[_-]?key|private[_-]?key)[\w-]*["']?\s*(?::=|[=:])\s*["'])[^\s"']{6,}`)
)

// RedactCode is Redact for code that someone has to review: it hides less, so
// that the code can still be judged.
func RedactCode(s string) string {
	s = keyBody.ReplaceAllString(s, Hidden())
	s = literal.ReplaceAllString(s, "${1}"+Hidden())
	for _, re := range secretValue {
		s = re.ReplaceAllString(s, Hidden())
	}
	return s
}

// Finding is a value that looks like a secret. Path names the key, with
// the value never included; Line and Col are 1-based.
type Finding struct {
	Path string
	Line int
	Col  int
}

// ScanNode returns every value under root that looks like a secret.
// core.LoadYAML turns each finding into a CFG-007 diagnostic.
func ScanNode(root *yaml.Node) []Finding {
	var out []Finding
	scan(root, "", "", &out)
	return out
}

func scan(n *yaml.Node, path, key string, out *[]Finding) {
	if n == nil {
		return
	}
	switch n.Kind {
	case yaml.DocumentNode:
		for _, c := range n.Content {
			scan(c, path, key, out)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			if LooksLikeSecret("", k.Value) {
				// A credential pasted as a key: do not repeat it in the path.
				*out = append(*out, Finding{Path: join(path, Hidden()), Line: k.Line, Col: k.Column})
				continue
			}
			scan(v, join(path, k.Value), k.Value, out)
		}
	case yaml.SequenceNode:
		for i, item := range n.Content {
			scan(item, fmt.Sprintf("%s[%d]", path, i), key, out)
		}
	case yaml.ScalarNode:
		if n.Tag != "!!null" && LooksLikeSecret(key, n.Value) {
			*out = append(*out, Finding{Path: path, Line: n.Line, Col: n.Column})
		}
	}
}

func join(prefix, key string) string {
	if prefix == "" {
		return key
	}
	return prefix + "." + key
}

package core

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/3shu/client-ai/internal/i18n"
)

// Severity tells whether a diagnostic stops the session.
type Severity int

const (
	// SeverityError stops the session (CFG-*, POL-*, ID-*).
	SeverityError Severity = iota
	// SeverityWarning is shown but does not stop the session (AVI-*).
	SeverityWarning
)

func (s Severity) label() string {
	if s == SeverityWarning {
		return i18n.T("WARNING", "AVISO")
	}
	return "ERROR"
}

// Diagnostic codes from docs/politicas.md, "Errores y avisos de validación".
const (
	CodeUnreadable    = "CFG-001" // the YAML cannot be read
	CodeUnknownKey    = "CFG-002" // unknown key
	CodeInvalidValue  = "CFG-003" // type, value or null not allowed
	CodeWrongPlace    = "CFG-004" // key in a layer or file that does not admit it
	CodeDuplicate     = "CFG-005" // repeated key or identifier
	CodeSchemaVersion = "CFG-006" // schema_version missing or unsupported
	CodeSecret        = "CFG-007" // the file seems to contain a secret
	CodeMissingField  = "CFG-008" // a required field is missing

	CodeUnknownOrganization = "POL-101" // the project's organization does not exist
	CodeNoModelAllowed      = "POL-102" // no model remains authorized
	CodeBadException        = "POL-103" // incomplete exception, foreign project or against a fixed rule

	CodeRemoteMismatch  = "ID-201" // the remote does not match the registry and there is no confirmation
	CodeNotRegistered   = "ID-202" // unregistered repository
	CodePersonalOrgRepo = "ID-203" // personal project with an organization's remote
	CodeMixedScopes     = "ID-204" // the task mixes scopes

	CodeLimitDiscarded      = "AVI-301" // a layer tried to widen a limit
	CodePreferenceAdjusted  = "AVI-302" // a preference was adjusted to the policy
	CodeExceptionExpired    = "AVI-303" // an exception has expired
	CodeConventionDiscarded = "AVI-304" // a locked convention discarded another
	CodeRepoSettingsWider   = "AVI-305" // the repository's Claude Code settings are wider than the policy
	CodeRoleUnused          = "AVI-306" // models_by_role names a role without effect
)

// Diagnostic is one problem found in a configuration file. Line and Col
// are 1-based; 0 means unknown. Msg and Hint are shown to the user.
type Diagnostic struct {
	Code     string
	Severity Severity
	File     string
	Line     int
	Col      int
	Msg      string
	Hint     string
}

// Location returns "file", "file:line" or "file:line:col", replacing the
// home directory with "~" when home is not empty.
func (d Diagnostic) Location(home string) string {
	loc := displayPath(d.File, home)
	if d.Line > 0 {
		loc += fmt.Sprintf(":%d", d.Line)
		if d.Col > 0 {
			loc += fmt.Sprintf(":%d", d.Col)
		}
	}
	return loc
}

// Format renders the diagnostic as in docs/politicas.md:
//
//	ERROR CFG-002  ~/.client-ai/projects/project-a.yaml:10:5
//	  Clave desconocida: policy.limits.max_paralel_agents
//	  ¿Quisiste decir max_parallel_agents?
func (d Diagnostic) Format(home string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s  %s\n  %s\n", d.Severity.label(), d.Code, d.Location(home), d.Msg)
	if d.Hint != "" {
		fmt.Fprintf(&b, "  %s\n", d.Hint)
	}
	return b.String()
}

func (d Diagnostic) String() string { return d.Format("") }

// Diagnostics is a list of problems. It implements error so a loader can
// return every problem at once.
type Diagnostics []Diagnostic

// HasErrors reports whether any diagnostic stops the session.
func (ds Diagnostics) HasErrors() bool {
	for _, d := range ds {
		if d.Severity == SeverityError {
			return true
		}
	}
	return false
}

// Format renders every diagnostic, separated by blank lines.
func (ds Diagnostics) Format(home string) string {
	parts := make([]string, len(ds))
	for i, d := range ds {
		parts[i] = d.Format(home)
	}
	return strings.Join(parts, "\n")
}

func (ds Diagnostics) Error() string { return strings.TrimRight(ds.Format(""), "\n") }

func displayPath(path, home string) string {
	if home == "" || path == "" {
		return path
	}
	rel, err := filepath.Rel(home, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return path
	}
	if rel == "." {
		return "~"
	}
	return "~" + string(filepath.Separator) + rel
}

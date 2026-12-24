// Package core holds startup concerns shared by every command: the layout
// of ~/.client-ai, YAML loading with positions, diagnostics and config.yaml.
package core

import (
	"fmt"
	"path/filepath"
	"regexp"

	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/platform"
)

// RootDirName is the name of the client-ai directory inside the home directory.
const RootDirName = ".client-ai"

// OrganizationFiles are the four files that together form an organization layer.
var OrganizationFiles = []string{"policy", "security", "models", "workflows"}

var idPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// ValidateID checks an identifier used as a file or folder name: lowercase
// letters, digits and single hyphens between them. Rejecting everything
// else also prevents path traversal.
func ValidateID(id string) error {
	if !idPattern.MatchString(id) {
		return fmt.Errorf(i18n.T("invalid identifier %q: use lowercase letters, digits and hyphens, for example my-app", "identificador no válido %q: usa minúsculas, números y guiones, por ejemplo my-app"), id)
	}
	return nil
}

// Paths is the layout of ~/.client-ai. Every path it returns lies inside Root.
type Paths struct {
	Root string
}

// DefaultPaths returns the layout under the user's home directory.
func DefaultPaths() (Paths, error) {
	home, err := platform.HomeDir()
	if err != nil {
		return Paths{}, err
	}
	return NewPaths(filepath.Join(home, RootDirName))
}

// NewPaths returns the layout under root, which must be absolute.
func NewPaths(root string) (Paths, error) {
	if !filepath.IsAbs(root) {
		return Paths{}, fmt.Errorf(i18n.T("client-ai directory %q must be an absolute path", "el directorio de client-ai %q debe ser una ruta absoluta"), root)
	}
	return Paths{Root: filepath.Clean(root)}, nil
}

func (p Paths) ConfigFile() string       { return filepath.Join(p.Root, "config.yaml") }
func (p Paths) ProfilesDir() string      { return filepath.Join(p.Root, "profiles") }
func (p Paths) OrganizationsDir() string { return filepath.Join(p.Root, "organizations") }
func (p Paths) ProjectsDir() string      { return filepath.Join(p.Root, "projects") }
func (p Paths) SkillsDir() string        { return filepath.Join(p.Root, "skills") }
func (p Paths) MemoryDir() string        { return filepath.Join(p.Root, "memory") }
func (p Paths) WorkDir() string          { return filepath.Join(p.Root, "work") }
func (p Paths) DataDir() string          { return filepath.Join(p.Root, "data") }
func (p Paths) Database() string         { return filepath.Join(p.DataDir(), "client-ai.db") }
func (p Paths) BackupsDir() string       { return filepath.Join(p.DataDir(), "backups") }
func (p Paths) LogsDir() string          { return filepath.Join(p.Root, "logs") }
func (p Paths) CacheDir() string         { return filepath.Join(p.Root, "cache") }

// Dirs lists the directories `init` creates, parents first.
func (p Paths) Dirs() []string {
	return []string{
		p.Root,
		p.ProfilesDir(),
		p.OrganizationsDir(),
		p.ProjectsDir(),
		p.SkillsDir(),
		p.MemoryDir(),
		p.WorkDir(),
		p.DataDir(),
		p.BackupsDir(),
		p.LogsDir(),
		p.CacheDir(),
	}
}

// ProfileFile returns profiles/<id>.yaml.
func (p Paths) ProfileFile(id string) (string, error) {
	if err := ValidateID(id); err != nil {
		return "", err
	}
	return filepath.Join(p.ProfilesDir(), id+".yaml"), nil
}

// OrganizationDir returns organizations/<id>.
func (p Paths) OrganizationDir(id string) (string, error) {
	if err := ValidateID(id); err != nil {
		return "", err
	}
	return filepath.Join(p.OrganizationsDir(), id), nil
}

// OrganizationFile returns organizations/<id>/<name>.yaml, where name is
// one of OrganizationFiles.
func (p Paths) OrganizationFile(id, name string) (string, error) {
	dir, err := p.OrganizationDir(id)
	if err != nil {
		return "", err
	}
	for _, n := range OrganizationFiles {
		if n == name {
			return filepath.Join(dir, name+".yaml"), nil
		}
	}
	return "", fmt.Errorf(i18n.T("unknown organization file %q: use one of %v", "archivo de organización desconocido %q: usa uno de %v"), name, OrganizationFiles)
}

// ProjectFile returns projects/<id>.yaml.
func (p Paths) ProjectFile(id string) (string, error) {
	if err := ValidateID(id); err != nil {
		return "", err
	}
	return filepath.Join(p.ProjectsDir(), id+".yaml"), nil
}

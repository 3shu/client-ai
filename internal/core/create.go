package core

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/platform"
)

// CreateLayout creates the directories of ~/.client-ai that are missing,
// with SecureDirPerm, and returns the ones it created. It never changes an
// existing directory, not even its permissions: doctor reports those.
func (p Paths) CreateLayout() ([]string, error) {
	var created []string
	for _, dir := range p.Dirs() {
		info, err := os.Stat(dir)
		switch {
		case err == nil && info.IsDir():
			continue
		case err == nil:
			return created, fmt.Errorf(i18n.T("%s exists but is not a folder; move it or delete it and run client-ai init again",
				"%s existe pero no es una carpeta; muévelo o bórralo y vuelve a ejecutar client-ai init"), dir)
		case !errors.Is(err, fs.ErrNotExist):
			return created, fmt.Errorf(i18n.T("%s cannot be checked: %w", "no se puede comprobar %s: %w"), dir, err)
		}
		// Mkdir, not MkdirAll: Dirs lists parents first, and the parent of
		// Root (the home directory) must already exist.
		if err := platform.MkdirPrivate(dir); err != nil {
			return created, fmt.Errorf(i18n.T("%s could not be created: %w", "no se pudo crear %s: %w"), dir, err)
		}
		created = append(created, dir)
	}
	return created, nil
}

// CreateFile writes data to path with SecureFilePerm only if path does not
// exist. It reports false, without error, when the file was already there.
// It never overwrites, and it removes a file it could not finish writing.
func CreateFile(path string, data []byte) (bool, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, platform.SecureFilePerm)
	if errors.Is(err, fs.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf(i18n.T("%s could not be created: %w", "no se pudo crear %s: %w"), path, err)
	}
	_, werr := f.Write(data)
	cerr := f.Close()
	if werr != nil || cerr != nil {
		os.Remove(path)
		return false, fmt.Errorf(i18n.T("%s could not be written: %w", "no se pudo escribir %s: %w"), path, errors.Join(werr, cerr))
	}
	return true, nil
}

// ReplaceFile leaves in path the old content or the new one, never half of it.
// The file is private, like all the ones of client-ai.
func ReplaceFile(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*") // 0600
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
		return fmt.Errorf(i18n.T("%s could not be written: %w", "no se pudo escribir %s: %w"), path, err)
	}
	return nil
}

// EncodeYAML renders v with two-space indentation, as every client-ai file.
func EncodeYAML(v any) ([]byte, error) {
	var buf strings.Builder
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return []byte(buf.String()), nil
}

// NewConfig is what `init` writes to config.yaml.
type NewConfig struct {
	Language  string            // "" leaves the default
	Instances []ClaudeInstance  // written in this order
	Scopes    map[string]string // scope -> instance name
}

type fileInstance struct {
	Executable string `yaml:"executable"`
	ConfigDir  string `yaml:"config_dir,omitempty"`
}

// RenderConfig returns the text of a new config.yaml: schema_version, the
// claude block and logs.retention_days with its default.
func RenderConfig(c NewConfig) ([]byte, error) {
	instances := &yaml.Node{Kind: yaml.MappingNode}
	for _, inst := range c.Instances {
		var v yaml.Node
		if err := v.Encode(fileInstance{Executable: inst.Executable, ConfigDir: inst.ConfigDir}); err != nil {
			return nil, err
		}
		instances.Content = append(instances.Content, str(inst.Name), &v)
	}
	// personal first, then organizations in alphabetical order.
	scopes := &yaml.Node{Kind: yaml.MappingNode}
	if name, ok := c.Scopes[PersonalScope]; ok {
		scopes.Content = append(scopes.Content, str(PersonalScope), str(name))
	}
	var orgs []string
	for s := range c.Scopes {
		if s != PersonalScope {
			orgs = append(orgs, s)
		}
	}
	sort.Strings(orgs)
	for _, s := range orgs {
		scopes.Content = append(scopes.Content, str(s), str(c.Scopes[s]))
	}
	doc := &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{
		str("schema_version"), {Kind: yaml.ScalarNode, Tag: "!!int", Value: fmt.Sprint(SchemaVersion)},
		str("claude"), {Kind: yaml.MappingNode, Content: []*yaml.Node{
			str("instances"), instances,
			str("scopes"), scopes,
		}},
		str("logs"), {Kind: yaml.MappingNode, Content: []*yaml.Node{
			str("retention_days"), {Kind: yaml.ScalarNode, Tag: "!!int", Value: fmt.Sprint(DefaultLogRetentionDays)},
		}},
	}}
	if c.Language != "" {
		doc.Content = append(doc.Content, str("language"), str(c.Language))
	}
	return EncodeYAML(doc)
}

// NewProfile is what the first questions decide for a profile.
type NewProfile struct {
	Execute string   // "" leaves the default
	Dirs    []string // caches of the tools, open to the commands
	Hosts   []string
}

// RenderProfile returns the text of a new profile. Without choices the layer
// exists but adds nothing until the user writes preferences or policy in it.
func RenderProfile(scope string, p NewProfile) ([]byte, error) {
	text := []byte(fmt.Sprintf(`schema_version: %d
# Profile %s: preferences and limits of this scope.
# Example:
# preferences:
#   language: es  # en by default
`, SchemaVersion, scope))
	policy := map[string]any{}
	if p.Execute != "" {
		policy["permissions"] = map[string]string{"execute": p.Execute}
	}
	if len(p.Dirs) > 0 {
		policy["workspace"] = map[string][]string{"additional_directories": p.Dirs}
	}
	if len(p.Hosts) > 0 {
		policy["network"] = map[string][]string{"allowed_hosts": p.Hosts}
	}
	if len(policy) == 0 {
		return text, nil
	}
	block, err := EncodeYAML(map[string]any{"policy": policy})
	return append(text, block...), err
}

func str(s string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s} }

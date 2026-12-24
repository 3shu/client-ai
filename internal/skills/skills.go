// Package skills holds the procedures a session can load: a small catalog
// inside the binary and the ones a person adds for each scope. Claude Code
// receives them as a private plugin that lasts as long as the session.
package skills

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/platform"
	"github.com/3shu/client-ai/internal/security"
)

//go:embed catalog
var catalogFiles embed.FS

const (
	fileName       = "SKILL.md"
	maxSize        = 32 << 10
	maxName        = 64
	maxDescription = 1024
)

// Skill is one procedure. Text is the whole file.
type Skill struct {
	Name string
	Text []byte
}

// Problem is something in the folder of a scope that is not loaded.
type Problem struct {
	Path string
	Err  error
}

// Catalog returns the skills of the binary, in order.
func Catalog() []Skill {
	entries, err := catalogFiles.ReadDir("catalog")
	if err != nil {
		panic(err) // the tests check the embedded files
	}
	var out []Skill
	for _, e := range entries {
		text, err := catalogFiles.ReadFile("catalog/" + e.Name() + "/" + fileName)
		if err != nil {
			panic(err)
		}
		out = append(out, Skill{e.Name(), text})
	}
	return out
}

// OfScope reads the skills in dir, the folder of one scope, which may not
// exist. The ones that are not valid are problems and the rest still load.
func OfScope(dir string) (out []Skill, problems []Problem) {
	problem := func(path string, err error) { problems = append(problems, Problem{path, err}) }
	info, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err == nil && !info.IsDir() {
		err = errors.New(i18n.T("it is not a folder; links are not followed", "no es una carpeta; no se siguen enlaces"))
	}
	var entries []os.DirEntry
	if err == nil {
		entries, err = os.ReadDir(dir)
	}
	if err != nil {
		problem(dir, err)
		return nil, problems
	}
	taken := map[string]bool{}
	for _, s := range Catalog() {
		taken[s.Name] = true
	}
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		if strings.HasPrefix(e.Name(), ".") { // .DS_Store, .git
			continue
		}
		if !e.IsDir() {
			problem(path, errors.New(i18n.T("a skill is a folder with a SKILL.md; links are not followed", "una skill es una carpeta con un SKILL.md; no se siguen enlaces")))
			continue
		}
		if taken[e.Name()] {
			problem(path, errors.New(i18n.T("that name is of the catalog of client-ai: choose another one", "ese nombre es del catálogo de client-ai: elige otro")))
			continue
		}
		text, err := read(filepath.Join(path, fileName))
		if err == nil {
			err = check(e.Name(), text)
		}
		if err != nil {
			problem(filepath.Join(path, fileName), err)
			continue
		}
		out = append(out, Skill{e.Name(), text})
		if inside, err := os.ReadDir(path); err != nil || len(inside) > 1 {
			problem(path, errors.New(i18n.T("only its SKILL.md is loaded; the other files are ignored", "solo se carga su SKILL.md; los demás archivos se ignoran")))
		}
	}
	return out, problems
}

func read(file string) ([]byte, error) {
	info, err := os.Lstat(file)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New(i18n.T("it is not a regular file; links are not followed", "no es un archivo normal; no se siguen enlaces"))
	}
	if info.Size() > maxSize {
		return nil, fmt.Errorf(i18n.T("it is larger than %d KB", "ocupa más de %d KB"), maxSize>>10)
	}
	return os.ReadFile(file)
}

// check accepts only a name, a description and text. Claude Code gives other
// keys the power to grant permissions, add hooks or run programs, and runs the
// commands between !` and ` when the skill is loaded.
func check(name string, text []byte) error {
	if err := core.ValidateID(name); err != nil {
		return err
	}
	if len(name) > maxName {
		return fmt.Errorf(i18n.T("the name is longer than %d characters", "el nombre tiene más de %d caracteres"), maxName)
	}
	if len(text) > maxSize {
		return fmt.Errorf(i18n.T("it is larger than %d KB", "ocupa más de %d KB"), maxSize>>10)
	}
	normal := strings.ReplaceAll(string(text), "\r\n", "\n")
	header, ok := strings.CutPrefix(normal, "---\n")
	header, body, found := strings.Cut(header, "\n---\n")
	if !ok || !found {
		return errors.New(i18n.T("it must begin with a header between two lines ---, with name and description", "debe empezar por una cabecera entre dos líneas ---, con name y description"))
	}
	var h struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
	}
	dec := yaml.NewDecoder(bytes.NewReader([]byte(header)))
	dec.KnownFields(true)
	if err := dec.Decode(&h); err != nil {
		return fmt.Errorf(i18n.T("the header only admits name and description: %w", "la cabecera solo admite name y description: %w"), err)
	}
	switch {
	case h.Name != name:
		return fmt.Errorf(i18n.T("name must be %q, like its folder", "name debe ser %q, como su carpeta"), name)
	case strings.TrimSpace(h.Description) == "" || len(h.Description) > maxDescription:
		return fmt.Errorf(i18n.T("description is required, with up to %d bytes", "description es obligatoria, con un máximo de %d bytes"), maxDescription)
	case strings.TrimSpace(body) == "":
		return errors.New(i18n.T("it has no text after the header", "no tiene texto después de la cabecera"))
	case strings.Contains(body, "!`") || strings.Contains(body, "```!"):
		return errors.New(i18n.T("it contains a command that would run when it is loaded (!`…`)", "contiene un comando que se ejecutaría al cargarla (!`…`)"))
	case security.LooksLikeSecret("", normal):
		return errors.New(i18n.T("it seems to contain a secret", "parece contener un secreto"))
	}
	return nil
}

// WritePlugin creates dir, which must not exist, as a plugin with the skills.
func WritePlugin(dir string, list []Skill) error {
	manifest, err := json.Marshal(map[string]string{"name": "client-ai", "version": "1.0.0", "description": "Skills of client-ai for this session"})
	if err != nil {
		return err
	}
	if err := platform.MkdirPrivate(dir); err != nil {
		return err
	}
	files := map[string][]byte{filepath.Join(".claude-plugin", "plugin.json"): manifest}
	for _, s := range list {
		files[filepath.Join("skills", s.Name, fileName)] = s.Text
	}
	for name, data := range files {
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			return err
		}
		if created, err := core.CreateFile(file, data); err != nil || !created {
			return errors.Join(err, fmt.Errorf(i18n.T("%s could not be created", "no se pudo crear %s"), file))
		}
	}
	return nil
}

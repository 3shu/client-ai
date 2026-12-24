package project

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/i18n"
)

// Values of project.artifacts. Empty means that nobody has answered yet.
const (
	ArtifactsRepository = "repository" // the documents of the tasks are versioned
	ArtifactsLocal      = "local"      // same place, ignored by Git
)

// SetArtifacts adds project.artifacts to a project file as one more line and
// keeps the rest byte by byte. A file it cannot edit with certainty stays as
// it is, and the error says what to write by hand.
func SetArtifacts(file, value string) error {
	line := 0
	fail := func(why string) error {
		at := file
		if line > 0 {
			at = fmt.Sprintf("%s:%d", file, line)
		}
		return fmt.Errorf(i18n.T("the answer could not be saved in %s: %s.\n  Add \"artifacts: %s\" by hand inside project",
			"no se pudo guardar la respuesta en %s: %s.\n  Añade a mano «artifacts: %s» dentro de project"), at, why, value)
	}
	target, err := filepath.EvalSymlinks(file) // replacing it must not undo a link
	if err != nil {
		return fail(err.Error())
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return fail(err.Error())
	}
	root, project := projectNode(data)
	if project == nil {
		return fail(i18n.T("the file has no project block that can be read", "el archivo no tiene un bloque project que se pueda leer"))
	}
	line = project.Line
	if k, v := core.MappingValue(project, "artifacts"); k != nil {
		if v.Value == value {
			return nil
		}
		line = k.Line
		return fail(i18n.T("it already has another value in project.artifacts", "ya tiene otro valor en project.artifacts"))
	}
	key, id := core.MappingValue(project, "id")
	if key == nil || project.Style&yaml.FlowStyle != 0 || id.Kind != yaml.ScalarNode {
		return fail(i18n.T("a line cannot be added safely", "no se puede añadir una línea con seguridad"))
	}
	lines := bytes.SplitAfter(data, []byte("\n"))
	if id.Line > len(lines) {
		return fail(i18n.T("a line cannot be added safely", "no se puede añadir una línea con seguridad"))
	}
	eol := "\n"
	if bytes.Contains(data, []byte("\r\n")) {
		eol = "\r\n"
	}
	added := strings.Repeat(" ", project.Column-1) + "artifacts: " + value
	before := bytes.Join(lines[:id.Line], nil)
	if bytes.HasSuffix(before, []byte("\n")) {
		added += eol
	} else {
		added = eol + added
	}
	edited := append(append(before, added...), bytes.Join(lines[id.Line:], nil)...)

	// The result must say the same as before, plus the new key.
	newRoot, newProject := projectNode(edited)
	if k, v := core.MappingValue(newProject, "artifacts"); k == nil || v.Value != value {
		return fail(i18n.T("a line cannot be added safely", "no se puede añadir una línea con seguridad"))
	}
	for i := 0; i+1 < len(newProject.Content); i += 2 {
		if newProject.Content[i].Value == "artifacts" {
			newProject.Content = append(newProject.Content[:i:i], newProject.Content[i+2:]...)
			break
		}
	}
	if !core.SameYAML(root, newRoot) {
		return fail(i18n.T("a line cannot be added safely", "no se puede añadir una línea con seguridad"))
	}
	if err := core.ReplaceFile(target, edited); err != nil {
		return fail(err.Error())
	}
	return nil
}

// projectNode returns the document and its project mapping, or nils.
func projectNode(data []byte) (root, project *yaml.Node) {
	var doc yaml.Node
	if yaml.Unmarshal(data, &doc) != nil || len(doc.Content) == 0 {
		return nil, nil
	}
	_, project = core.MappingValue(doc.Content[0], "project")
	if project == nil || project.Kind != yaml.MappingNode {
		return nil, nil
	}
	return doc.Content[0], project
}

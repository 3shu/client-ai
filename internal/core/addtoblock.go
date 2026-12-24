package core

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/3shu/client-ai/internal/i18n"
)

// AddToBlock adds a text to a first-level block of a YAML file, creating the
// block if it is missing, and keeps the rest byte by byte. A file it cannot
// edit with certainty stays as it is.
func AddToBlock(file, block, name, value string) error {
	unsafe := errors.New(i18n.T("a line cannot be added safely", "no se puede añadir una línea con seguridad"))
	target, err := filepath.EvalSymlinks(file) // replacing it must not undo a link
	if err != nil {
		return err
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return err
	}
	parse := func(data []byte) *yaml.Node {
		var doc yaml.Node
		if yaml.Unmarshal(data, &doc) != nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
			return nil
		}
		return doc.Content[0]
	}
	root := parse(data)
	if root == nil {
		return unsafe
	}
	entry, err := yaml.Marshal(map[string]string{name: value}) // quoted if YAML needs it
	if err != nil {
		return err
	}
	line := strings.TrimSpace(string(entry))
	eol := "\n"
	if bytes.Contains(data, []byte("\r\n")) {
		eol = "\r\n"
	}
	var edited []byte
	key, content := MappingValue(root, block)
	if key == nil {
		edited = bytes.Clone(data)
		if !bytes.HasSuffix(data, []byte("\n")) {
			edited = append(edited, eol...)
		}
		edited = append(edited, block+":"+eol+"  "+line+eol...)
	} else {
		if k, v := MappingValue(content, name); k != nil {
			if v.Value == value {
				return nil
			}
			return errors.New(i18n.T("it already has another value", "ya tiene otro valor"))
		}
		if content.Kind != yaml.MappingNode || content.Style&yaml.FlowStyle != 0 || len(content.Content) == 0 {
			return unsafe
		}
		first := content.Content[0]
		lines := bytes.SplitAfter(data, []byte("\n"))
		edited = append(edited, bytes.Join(lines[:first.Line-1], nil)...)
		edited = append(edited, strings.Repeat(" ", first.Column-1)+line+eol...)
		edited = append(edited, bytes.Join(lines[first.Line-1:], nil)...)
	}

	// The result must say the same as before, plus the new key.
	want, got := parse(data), parse(edited)
	var added yaml.Node
	if err := added.Encode(map[string]string{name: value}); err != nil {
		return err
	}
	if key == nil {
		want.Content = append(want.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: block}, &added)
	} else {
		_, p := MappingValue(want, block)
		p.Content = append(added.Content, p.Content...)
	}
	if got == nil || !SameYAML(want, got) {
		return unsafe
	}
	return ReplaceFile(target, edited)
}

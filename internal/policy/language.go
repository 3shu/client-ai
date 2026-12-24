package policy

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/i18n"
)

// SetLanguage adds preferences.language to an existing profile and keeps the
// rest byte by byte. A file it cannot edit with certainty stays as it is, and
// the error says what to write by hand.
func SetLanguage(file, lang string) error {
	err := setLanguage(file, lang)
	if err != nil {
		return fmt.Errorf(i18n.T("the language could not be saved in %s: %w.\n  Add «language: %s» by hand inside preferences",
			"no se pudo guardar el idioma en %s: %w.\n  Añade a mano «language: %s» dentro de preferences"), file, err, lang)
	}
	return nil
}

func setLanguage(file, lang string) error {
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
	eol := "\n"
	if bytes.Contains(data, []byte("\r\n")) {
		eol = "\r\n"
	}
	var edited []byte
	key, prefs := core.MappingValue(root, BlockPreferences)
	if key == nil {
		edited = bytes.Clone(data)
		if !bytes.HasSuffix(data, []byte("\n")) {
			edited = append(edited, eol...)
		}
		edited = append(edited, BlockPreferences+":"+eol+"  language: "+lang+eol...)
	} else {
		if k, v := core.MappingValue(prefs, "language"); k != nil {
			if v.Value == lang {
				return nil
			}
			return errors.New(i18n.T("it already has another value", "ya tiene otro valor"))
		}
		if prefs.Kind != yaml.MappingNode || prefs.Style&yaml.FlowStyle != 0 || len(prefs.Content) == 0 {
			return unsafe
		}
		first := prefs.Content[0]
		lines := bytes.SplitAfter(data, []byte("\n"))
		edited = append(edited, bytes.Join(lines[:first.Line-1], nil)...)
		edited = append(edited, strings.Repeat(" ", first.Column-1)+"language: "+lang+eol...)
		edited = append(edited, bytes.Join(lines[first.Line-1:], nil)...)
	}

	// The result must say the same as before, plus the new key.
	want, got := parse(data), parse(edited)
	var added yaml.Node
	if err := added.Encode(map[string]string{"language": lang}); err != nil {
		return err
	}
	if key == nil {
		want.Content = append(want.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: BlockPreferences}, &added)
	} else {
		_, p := core.MappingValue(want, BlockPreferences)
		p.Content = append(added.Content, p.Content...)
	}
	if got == nil || !core.SameYAML(want, got) {
		return unsafe
	}
	return core.ReplaceFile(target, edited)
}

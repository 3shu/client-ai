package policy

import (
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Value is what one layer says about one key, and where it says it.
type Value struct {
	Layer  Layer
	Data   any // []string, int, bool or string
	Locked bool
	File   string // absolute path; for the task, a label
	Line   int
	Col    int
	Note   string // shown next to the source in the explanation
}

// Values is one layer: its values by "block.path". A key that is not in
// Items is absent, which is different from an empty list.
type Values struct {
	Layer Layer
	Items map[string]Value
}

// NewValues returns an empty layer.
func NewValues(l Layer) *Values { return &Values{Layer: l, Items: map[string]Value{}} }

// Add reads the policy, preferences and conventions blocks of a file that
// ValidateBlock already accepted. The files of an organization are added
// one by one to the same layer.
func (v *Values) Add(file string, root *yaml.Node) {
	for i := 0; i+1 < len(root.Content); i += 2 {
		switch block, n := root.Content[i].Value, root.Content[i+1]; block {
		case BlockPolicy, BlockPreferences:
			v.walk(file, block, "", n)
		case BlockConventions:
			for j := 0; j+1 < len(n.Content); j += 2 {
				x := Value{Layer: v.Layer, File: file, Line: n.Content[j].Line, Col: n.Content[j].Column}
				fields := n.Content[j+1]
				for f := 0; f+1 < len(fields.Content); f += 2 {
					switch fields.Content[f].Value {
					case "rule":
						x.Data = fields.Content[f+1].Value
					case "locked":
						x.Locked = boolOf(fields.Content[f+1])
					}
				}
				v.Items[BlockConventions+"."+n.Content[j].Value] = x
			}
		}
	}
}

func (v *Values) walk(file, block, prefix string, n *yaml.Node) {
	for i := 0; i+1 < len(n.Content); i += 2 {
		path, val := joinKey(prefix, n.Content[i].Value), n.Content[i+1]
		if k, ok := Lookup(block, path); ok {
			v.Items[block+"."+path] = Value{Layer: v.Layer, Data: decode(k, val), File: file, Line: val.Line, Col: val.Column}
		} else {
			v.walk(file, block, path, val)
		}
	}
}

func boolOf(n *yaml.Node) bool { return strings.EqualFold(n.Value, "true") }

// decode converts a validated node. Lists lose their repetitions, and enum
// lists take the order of the schema.
func decode(k Key, n *yaml.Node) any {
	switch k.Kind {
	case KindInt:
		i, _ := strconv.Atoi(n.Value)
		return i
	case KindBool:
		return boolOf(n)
	case KindEnumList, KindTextList, KindHostList, KindDirList:
		var items []string
		for _, item := range n.Content {
			items = append(items, item.Value)
		}
		return normalize(k, items)
	}
	return n.Value
}

// normalize returns a new list without repetitions: enum lists in schema
// order, host lists in lowercase without hosts another pattern covers, and
// folders without a final separator.
func normalize(k Key, items []string) []string {
	out := []string{}
	for _, s := range items {
		if k.Kind == KindHostList {
			s = strings.ToLower(s)
		}
		if k.Kind == KindDirList {
			s = strings.TrimRight(s, `/\`)
		}
		if !contains(out, s) {
			out = append(out, s)
		}
	}
	switch k.Kind {
	case KindEnumList:
		sort.Slice(out, func(i, j int) bool { return rank(k, out[i]) < rank(k, out[j]) })
	case KindHostList:
		reduced := []string{}
		for _, h := range out {
			covered := false
			for _, p := range out {
				covered = covered || (p != h && hostCovers(p, h))
			}
			if !covered {
				reduced = append(reduced, h)
			}
		}
		return reduced
	}
	return out
}

// rank is the position of s in the ordered values of k.
func rank(k Key, s string) int {
	for i, v := range k.Values {
		if v == s {
			return i
		}
	}
	return -1
}

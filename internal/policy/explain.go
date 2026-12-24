package policy

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/3shu/client-ai/internal/i18n"
)

// Show renders a value for the user.
func Show(v any) string {
	if list, ok := v.([]string); ok && len(list) == 0 {
		return i18n.T("none", "ninguno")
	}
	return Plain(v)
}

// Plain renders a value for Claude, always in English.
func Plain(v any) string {
	if list, ok := v.([]string); ok {
		if len(list) == 0 {
			return "none"
		}
		return strings.Join(list, ", ")
	}
	return fmt.Sprint(v)
}

// Source says where a value comes from: a path relative to ~/.client-ai,
// or the product.
func (e *Effective) Source(v Value) string {
	s := source(e.root, v)
	if v.Note != "" {
		s += " (" + v.Note + ")"
	}
	return s
}

func source(root string, v Value) string {
	if v.Layer == LayerProduct {
		return i18n.T("initial value of the product", "valor inicial del producto")
	}
	if rel, err := filepath.Rel(root, v.File); err == nil && filepath.IsLocal(rel) {
		return filepath.ToSlash(rel)
	}
	return v.File
}

type row struct {
	label string
	value Value
}

// Explain renders why a key has its value, as in docs/politicas.md,
// "Explicación que ve el usuario".
func (e *Effective) Explain(r Resolved) string {
	name, origin := r.Key.full(), i18n.T("Origin:", "Origen:")
	if r.Key.Block == BlockPreferences {
		origin = i18n.T("Requested:", "Pedido:")
		if r.Key.Path == "model" {
			name = i18n.T("Model", "Modelo")
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %s\n\n", name, Show(r.Value))

	var rows, limits []row
	for _, v := range r.Origins {
		rows = append(rows, row{origin, v})
	}
	for _, v := range r.Discarded {
		rows = append(rows, row{i18n.T("Discarded:", "Descartado:"), v})
	}
	for _, v := range r.Limits {
		limits = append(limits, row{i18n.T("Limit:", "Límite:"), v})
	}
	e.rows(&b, rows)
	e.rows(&b, limits)
	if r.Adjustment != "" {
		fmt.Fprintf(&b, "  %-12s%s\n", i18n.T("Adjustment:", "Ajuste:"), r.Adjustment)
	}
	return b.String()
}

// rows prints a group with its sources aligned.
func (e *Effective) rows(b *strings.Builder, rows []row) {
	width := 0
	for _, r := range rows {
		width = max(width, utf8.RuneCountInString(Show(r.value.Data)))
	}
	for _, r := range rows {
		fmt.Fprintf(b, "  %-12s%-*s%s\n", r.label, width+4, Show(r.value.Data), e.Source(r.value))
	}
}

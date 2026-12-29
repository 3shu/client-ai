package cli

import (
	"context"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/policy"
	"github.com/3shu/client-ai/internal/project"
)

// loadEffective identifies a repository, by id or by the folder dir, and
// resolves its policy from the files of its scope only. The policy is nil
// when the diagnostics have errors. confirm, if not nil, may accept an ID-201
// and no other error.
func loadEffective(ctx context.Context, d Deps, st *state, id, dir string, task *policy.Values, confirm func(core.Diagnostic) bool) (project.Project, *policy.Effective, core.Diagnostics, error) {
	p, diags, err := identify(ctx, d, st, id, dir, confirm)
	if err != nil || diags.HasErrors() {
		return p, nil, diags, err
	}
	eff, diags, err := resolvePolicy(d, st, p, task)
	return p, eff, diags, err
}

// resolvePolicy returns the policy of a project already identified.
func resolvePolicy(d Deps, st *state, p project.Project, task *policy.Values) (*policy.Effective, core.Diagnostics, error) {
	file, err := st.paths.ProfileFile(p.Scope())
	if err != nil {
		return nil, nil, err
	}
	var diags core.Diagnostics
	in := policy.Input{Root: st.paths.Root, Project: p.ID, Scope: p.Scope(), Now: d.now(), Task: task}
	if in.Profile, diags = policy.LoadProfile(file); diags.HasErrors() {
		return nil, diags, nil
	}
	in.Repository = policy.NewValues(policy.LayerProject)
	in.Repository.Add(p.File, p.Root)
	if org, ok := st.org(p.Organization); ok {
		in.Organization = policy.NewValues(policy.LayerOrganization)
		for name, root := range org.Files {
			file, err := st.paths.OrganizationFile(org.ID, name)
			if err != nil {
				return nil, nil, err
			}
			in.Organization.Add(file, root)
		}
		in.Exceptions = org.Exceptions
	}
	eff, diags := policy.Resolve(in)
	return eff, diags, nil
}

// identify returns the project of a repository. confirm is that of
// loadEffective; a problem it accepts is not returned.
func identify(ctx context.Context, d Deps, st *state, id, dir string, confirm func(core.Diagnostic) bool) (project.Project, core.Diagnostics, error) {
	// Without every organization's remote patterns, one of its
	// repositories could pass as personal.
	if st.orgDiags.HasErrors() {
		return project.Project{}, st.orgDiags, nil
	}
	p, diags, err := st.registry.Identify(ctx, d.git(), st.remotePatterns(), id, dir)
	if err == nil && p.ID != "" {
		st.speak(p)
	}
	if err == nil && confirm != nil && len(diags) == 1 && diags[0].Code == core.CodeRemoteMismatch && confirm(diags[0]) {
		diags = nil
	}
	return p, diags, err
}

// languageOf is the language the file of a project chooses, or "".
func languageOf(p project.Project) string {
	if p.Root == nil {
		return ""
	}
	values := policy.NewValues(policy.LayerProject)
	values.Add(p.File, p.Root)
	lang, _ := values.Items["preferences.language"].Data.(string)
	return lang
}

// speak changes to the language of a project or, if it has none, of its scope.
// If the profile cannot be read, the one of config.yaml stays.
func (st *state) speak(p project.Project) {
	if lang := languageOf(p); lang != "" {
		i18n.Set(lang)
		return
	}
	file, err := st.paths.ProfileFile(p.Scope())
	if err != nil {
		return
	}
	if profile, diags := policy.LoadProfile(file); !diags.HasErrors() {
		lang, _ := profile.Items["preferences.language"].Data.(string)
		i18n.Set(lang)
	}
}

func (d Deps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

// printEffective shows every value with its origin.
func printEffective(out io.Writer, st *state, p project.Project, eff *policy.Effective, warnings core.Diagnostics) {
	fmt.Fprintf(out, i18n.T("Project  %s (%s)\nPath     %s\nHash     %s\n", "Proyecto  %s (%s)\nRuta      %s\nHash      %s\n"), p.ID, p.Scope(), st.display(p.Path), eff.Hash)
	block := ""
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	for _, r := range eff.Items {
		if r.Key.Block != block {
			w.Flush()
			block = r.Key.Block
			fmt.Fprintf(out, "\n%s\n", block)
		}
		var sources []string
		for _, o := range r.Origins {
			if s := eff.Source(o); !contains(sources, s) {
				sources = append(sources, s)
			}
		}
		adjusted := ""
		if r.Adjustment != "" {
			adjusted = i18n.T(" (adjusted to the policy)", " (ajustado a la política)")
		}
		fmt.Fprintf(w, "  %s\t%s\t%s%s\n", r.Key.Path, policy.Show(r.Value), strings.Join(sources, ", "), adjusted)
	}
	w.Flush()
	fmt.Fprint(out, i18n.T("\nFixed rules\n", "\nReglas fijas\n"))
	for _, r := range eff.Rules {
		fmt.Fprintf(out, "  %d. %s\n", r.ID, r.Text())
	}
	if len(warnings) > 0 {
		fmt.Fprintf(out, i18n.T("\nWarnings\n\n%s", "\nAvisos\n\n%s"), warnings.Format(st.home))
	}
}

// explainKey shows one key. name may leave out the block.
func explainKey(out io.Writer, eff *policy.Effective, name string) error {
	for _, prefix := range []string{"", policy.BlockPolicy + ".", policy.BlockPreferences + ".", policy.BlockConventions + "."} {
		if r, ok := eff.Get(prefix + name); ok {
			fmt.Fprint(out, eff.Explain(r))
			return nil
		}
	}
	short := strings.TrimPrefix(name, policy.BlockPreferences+".")
	if _, ok := policy.Lookup(policy.BlockPreferences, short); ok {
		fmt.Fprintf(out, i18n.T("%s.%s: no effect. %s\n", "%s.%s: sin efecto. %s\n"), policy.BlockPreferences, short, policy.UnusedRoleHint())
		return nil
	}
	var known []string
	for _, k := range policy.Schema() {
		known = append(known, k.Path)
	}
	for _, r := range eff.Items {
		if r.Key.Block == policy.BlockConventions {
			known = append(known, r.Key.Path)
		}
	}
	hint := i18n.T("See all of them with client-ai config show.", "Consulta todas con client-ai config show.")
	if s := core.Suggest(name, known); s != "" {
		hint = i18n.T("Did you mean ", "¿Quisiste decir ") + s + "?"
	}
	return fmt.Errorf(i18n.T("unknown key: %s. %s", "clave desconocida: %s. %s"), name, hint)
}

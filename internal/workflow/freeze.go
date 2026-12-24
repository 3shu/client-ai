package workflow

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/security"
)

// Change is what a task did to the code, fixed at one moment.
type Change struct {
	Tree  string // the fingerprint
	Diff  string // without the files below and without known secrets
	Files int    // all of them, also the ones below

	// Paths whose content is not in Diff.
	Secret   []string
	Binary   []string
	TooLarge []string // the review of this change is partial
}

// Base returns the commit ref names, which must be HEAD or come before it.
func Base(ctx context.Context, root, ref string) (string, error) {
	commit, err := git(ctx, root, nil, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	if err == nil {
		_, err = git(ctx, root, nil, "merge-base", "--is-ancestor", commit, "HEAD")
	}
	if err != nil {
		return "", fmt.Errorf(i18n.T("%q is not a commit that comes before the current one", "%q no es un commit anterior al actual"), ref)
	}
	return commit, nil
}

// Freeze returns the change from base, a commit, to the current code with
// everything pending. An empty base means that there was no commit yet. secret
// are the patterns of the files whose content is not shown, and limit is the
// maximum of Diff in bytes.
func Freeze(ctx context.Context, root, base string, secret []string, limit int) (c Change, err error) {
	if base == "" {
		if base, err = git(ctx, root, nil, "hash-object", "-t", "tree", "--stdin"); err != nil { // the empty tree
			return c, err
		}
	}
	err = withTree(ctx, root, func(tree string, env []string) error {
		c.Tree = tree
		diff := func(specs []string, options ...string) (string, error) {
			// diff-tree ignores the preferences of the user. --text because
			// .gitattributes could declare that the code is binary.
			args := append([]string{"diff-tree", "-r", "--no-renames", "--no-ext-diff", "--no-textconv", "--no-color", "--text"}, options...)
			args = append(append(args, base, tree, "--"), specs...)
			return git(ctx, root, env, append(args, ":(exclude)"+clientDir)...)
		}
		paths := func(specs []string) ([]string, error) {
			out, err := diff(specs, "--name-only", "-z")
			return strings.FieldsFunc(out, func(r rune) bool { return r == 0 }), err
		}
		all, err := paths([]string{"."})
		if err != nil || len(all) == 0 {
			return err
		}
		c.Files = len(all)
		if len(secret) > 0 {
			var specs []string
			for _, s := range secret {
				specs = append(specs, ":(glob,icase)"+s)
			}
			if c.Secret, err = paths(specs); err != nil {
				return err
			}
		}
		text, err := diff([]string{"."}, "-p")
		if err != nil {
			return err
		}
		// Every line of content begins with a sign, so this only cuts between files.
		patches := strings.Split("\n"+text, "\ndiff --git ")[1:]
		if len(patches) != len(all) {
			return fmt.Errorf(i18n.T("the diff has %d files and %d were expected", "el diff tiene %d archivos y se esperaban %d"), len(patches), len(all))
		}
		size := 0
		for i, p := range patches {
			switch {
			case slices.Contains(c.Secret, all[i]):
				p = ""
			case strings.ContainsRune(p, 0):
				c.Binary = append(c.Binary, all[i])
				p = ""
			default:
				p = "diff --git " + security.RedactCode(strings.ToValidUTF8(p, "\uFFFD")) + "\n"
			}
			patches[i] = p
			size += len(p)
		}
		for size > limit {
			largest := 0
			for i, p := range patches {
				if len(p) > len(patches[largest]) {
					largest = i
				}
			}
			size -= len(patches[largest])
			patches[largest] = ""
			c.TooLarge = append(c.TooLarge, all[largest])
		}
		c.Diff = strings.Join(patches, "")
		return nil
	})
	return c, err
}

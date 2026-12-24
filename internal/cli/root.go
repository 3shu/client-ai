// Package cli wires the client-ai commands. It holds no business logic:
// each command delegates to the internal package that owns the behavior.
package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"time"

	"github.com/spf13/cobra"

	"github.com/3shu/client-ai/internal/claude"
	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/platform"
	"github.com/3shu/client-ai/internal/project"
)

// version is set at build time with -ldflags "-X github.com/3shu/client-ai/internal/cli.version=...".
var version string

// Version reports the build version: the ldflags value, else the module
// version recorded by `go install`, else "dev".
func Version() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}

// Deps are the collaborators the commands use. Tests replace them.
type Deps struct {
	Out io.Writer
	Err io.Writer
	// In is read only when Interactive is true, to ask for missing values.
	In          io.Reader
	Interactive bool
	// Screen is true when Out is a terminal, where the shell can be drawn.
	Screen bool
	// Paths returns the layout of ~/.client-ai; nil means core.DefaultPaths.
	Paths func() (core.Paths, error)
	// Git answers questions about repositories; nil means project.ExecGit.
	Git project.Git
	// Prober checks Claude Code instances; nil means claude.ExecProber.
	Prober claude.Prober
	// Sandbox reports the sandbox support; nil means platform.Sandbox.
	Sandbox func() platform.SandboxInfo
	// Now is the current time, for the exceptions; nil means time.Now.
	Now func() time.Time
}

func (d Deps) sandbox() platform.SandboxInfo {
	if d.Sandbox != nil {
		return d.Sandbox()
	}
	return platform.Sandbox()
}

func (d Deps) git() project.Git {
	if d.Git != nil {
		return d.Git
	}
	return project.ExecGit{}
}

func (d Deps) prober() claude.Prober {
	if d.Prober != nil {
		return d.Prober
	}
	return claude.ExecProber{}
}

func (d Deps) paths() (core.Paths, error) {
	if d.Paths != nil {
		return d.Paths()
	}
	return core.DefaultPaths()
}

// speak uses the language of config.yaml, until a command knows its scope.
func (d Deps) speak() {
	lang := i18n.English
	if paths, err := d.paths(); err == nil {
		if cfg, _ := core.LoadConfig(paths.ConfigFile()); cfg != nil {
			lang = cfg.Language
		}
	}
	i18n.Set(lang)
}

// NewRootCmd builds the command tree.
func NewRootCmd(d Deps) *cobra.Command {
	d.speak() // before the texts of the commands are chosen
	root := &cobra.Command{
		Use:   "client-ai",
		Short: i18n.T("Prepare, limit and record Claude Code sessions", "Prepara, limita y registra sesiones de Claude Code"),
		Long: i18n.T("client-ai prepares, limits and records Claude Code sessions over several repositories.\n\n",
			"client-ai prepara, limita y registra sesiones de Claude Code sobre varios repositorios.\n\n") +
			i18n.T("Without arguments, in a terminal, it opens the shell.", "Sin argumentos, en una terminal, abre el shell."),
		Version:       Version(),
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if d.Interactive && d.Screen {
				return runShell(cmd.Context(), d, cmd.OutOrStdout(), cmd.ErrOrStderr())
			}
			return cmd.Help()
		},
	}
	root.SetOut(d.Out)
	root.SetErr(d.Err)
	root.AddCommand(newInitCmd(d), newProjectCmd(d), newRmpCmd(d), newConfigCmd(d), newDoctorCmd(d), newStartCmd(d), newMemoryCmd(d), newPermissionsCmd(d), newWorkflowCmd(d), newReviewCmd(d), newHookCmd(d))
	return root
}

// Execute runs the CLI with the process arguments and returns the exit code.
func Execute() int {
	return run(Deps{Out: os.Stdout, Err: os.Stderr, In: os.Stdin, Interactive: isTerminal(os.Stdin), Screen: isTerminal(os.Stdout)}, os.Args[1:])
}

// isTerminal reports whether f is an interactive terminal. The null device
// is a character device too, so the mode of the file is not enough.
func isTerminal(f *os.File) bool { return platform.IsTerminal(f) }

// exitError ends the command with a given exit code.
type exitError struct {
	code int
	msg  string // printed to stderr as is
}

func (e exitError) Error() string { return fmt.Sprintf("exit %d: %s", e.code, e.msg) }

func run(d Deps, args []string) int {
	root := NewRootCmd(d)
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		var exit exitError
		if errors.As(err, &exit) {
			if exit.msg != "" {
				fmt.Fprintln(d.Err, exit.msg)
			}
			return exit.code
		}
		if !errors.Is(err, errReported) {
			fmt.Fprintf(d.Err, "Error: %v\n", err)
		}
		return 1
	}
	return 0
}

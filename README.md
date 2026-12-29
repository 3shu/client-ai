# client-ai

A local CLI, written in Go, that prepares, limits and records [Claude Code](https://claude.com/claude-code) sessions across several repositories. It does not replace Claude Code, and it is not another agent.

When you run `client-ai start` inside a repository, the tool:

1. identifies the scope it belongs to (personal or an organization);
2. works out the effective policy;
3. opens that scope's Claude Code instance with that configuration;
4. on exit, saves a summary for the next session.

## Status

In development, with no published version yet. Weeks 1 to 9 and its own shell are closed. The review of a task still has to be tried in a real session, and tasks on a real work instance. Still to come: security, and integration and pilot.

## Principles

- **Isolated scopes.** Each scope uses its own Claude Code instance. If it fails, the session does not open; another one is never used. Data, memories and credentials do not pass from one scope to another.
- **Deny by default.** Only what the policy says is allowed, and for restrictions the strictest one wins.
- **No effect on your configuration.** `client-ai` does not modify `~/.claude` or the directory of any instance.
- **No `bypassPermissions`.**

## Requirements

- Go 1.25 or later, to install it.
- Git.
- Claude Code 2.1.354 or later, logged in on each instance.
- For the Claude Code sandbox:

| System | Sandbox |
| --- | --- |
| macOS | Nothing to install |
| Linux and WSL2 | Requires `bwrap` and `socat` |
| Native Windows | Not available; every command asks for approval |

## Installation

From a copy of the repository:

```bash
go install ./cmd/client-ai
```

The binary goes to `$(go env GOPATH)/bin`, which must be in your `PATH`.

## Getting started

The examples use a fictional organization, `acme`.

```bash
# 1. Create ~/.client-ai and register the Claude Code instances
client-ai init --org acme \
  --org-remote 'github.com/acme/*' \
  --work-config-dir /Users/me/.claude-work

# 2. Check the system, the configuration and each instance
client-ai doctor

# 3. Register repositories; the scope is always explicit
client-ai project add ~/src/my-app --personal
client-ai project add ~/work/api --org acme

# 4. Open a session
cd ~/src/my-app
client-ai start
```

You can also just run `client-ai`, without arguments, inside a repository: it asks for whatever is left to configure or register and opens its own shell, with Claude Code underneath. If the input or the output is not a terminal, it shows the help.

For a repository that is not registered, it asks whether it is personal or work and, for work, its name. The name of a registered organization uses its own Claude Code instance; any other name uses the personal one and is only a label.

Each new repository then chooses its own language and, if it uses the personal instance, whether its commands run without asking and which tool caches they can write. The answers are saved in `projects/<id>.yaml` and are not shared with other repositories. In an organization, its policy decides about the commands. `project add` does not ask: a repository registered that way follows the profile of its scope.

When Claude asks to run a command, `y` approves it for good in that repository, also in later sessions, and `o` only once. Only the exact command is approved, and a command that seems to contain a secret is never remembered. `start` does not use these approvals.

Without an organization, `client-ai init` is enough.

`--work-config-dir` is the `CLAUDE_CONFIG_DIR` of the work instance; `claude auth status` shows it as `configDirectory`. If you open that instance with a shell alias, `client-ai` cannot see it: give the absolute path.

`init` never overwrites. If `config.yaml` already exists and you add an organization, assign its instance by hand; `init` tells you what is missing.

## Commands

| Command | What it does |
| --- | --- |
| (none) | Opens the shell, after asking for whatever is left to configure |
| `init` | Creates `~/.client-ai` and registers the instances |
| `doctor` | Checks the system, the configuration and the instances. Read-only |
| `project add <path> (--org <id> \| --personal)` | Registers a repository |
| `project list`, `project info <id>` | Shows the registered projects |
| `rmp <id>` | Removes a project from `client-ai`, not its repository |
| `config validate` | Checks every file and shows every problem |
| `config show [project]` | Shows the effective policy and where each value comes from |
| `start` | Opens Claude Code with the repository's policy |
| `memory add`, `search`, `consolidate`, `remove` | Manages the project's memory |
| `permissions`, `permissions clear` | Shows or forgets the commands approved for good in the project |
| `workflow list`, `verify`, `drop` | Manages the project's tasks |
| `review <n>` | Reviews the change of a task in a separate, read-only session |

`client-ai <command> --help` shows the options of each one.

## Tasks

```bash
client-ai start --task "Migrate the sessions table"    # creates a task
client-ai workflow list                                # open tasks
client-ai start --resume 3                             # resumes task 3
client-ai workflow verify 3                            # tests it, reviews it and offers to close it
client-ai review 3                                     # only the review
```

- The task's risk chooses the model, unless you use `--model`, and limits the subagents.
- The task's text must not contain secrets: other processes on the computer can see it while the session lasts.
- A task is closed only with current evidence, obtained by a person. `verify` runs `project.test_command` without a shell and **outside the sandbox, with your permissions**. If the project does not define it, it asks what you checked.
- Each task's document is saved in `.client-ai/work/`, inside the repository. The first time, you are asked whether to version it with Git.

### Review

Before a task is closed, another Claude Code session reviews its change, in the instance of the same scope. It can only read the repository, and it does not load the repository's settings, hooks, agents or skills. It uses your account, and it asks before starting.

| Risk of the task | Required to close it |
| --- | --- |
| Low | Tests |
| Medium, or no clear signals | Tests and a Reviewer |
| High or critical | Tests, a Reviewer, a Security Reviewer and your approval |

- `quality.review_minimum` can ask for more, never for less.
- High and medium findings have to be corrected or accepted with a reason. Low ones are only shown.
- If the code changes, the review no longer counts.
- The change begins at the commit where the task was created. Use `--base <commit>` after a rebase, or for tasks created before reviews existed.
- Files that may hold secrets are sent by name only. A change of more than 400 KB is reviewed in part, and you have to accept it.

## Skills

Sessions receive seven skills: testing, refactoring, documentation, API design, database design, secure code and dependency audit. Claude loads one only when the task needs it.

You can add your own in `~/.client-ai/skills/<personal or the organization>/<name>/SKILL.md`. Each scope receives only its own. The header admits only `name`, equal to the folder, and `description`. `client-ai doctor` shows the ones that are not valid.

## Memory

Claude proposes rules, decisions and architecture notes, and a person approves them with `client-ai memory consolidate`. Only what is approved reaches later sessions of the same project. Claude Code's automatic memory is turned off in these sessions.

## Configuration

Everything lives in `~/.client-ai/`:

```
config.yaml              Claude Code instances and the scope of each one
profiles/<id>.yaml       preferences and policy per scope
organizations/<id>/      the organization's policy, security, models and workflows
projects/<id>.yaml       registered projects (source of truth)
skills/<scope>/          skills you add for each scope
data/client-ai.db        SQLite: copy of projects, sessions, memory, tasks, reviews, approved commands and audit log
```

The effective policy combines product, profile, organization, repository and task. The schema, the merge rules and the error codes are in [`docs/politicas.md`](docs/politicas.md) (in Spanish).

## Current limitations

- No MCP server is loaded, even if the policy allows it. The only exception is the shell's own local server, used for permissions and questions.
- The shell and `start` need an interactive terminal.
- Memory search compares words, not meanings.
- Work without a task is not reviewed, and `client-ai` does not block commits.
- Credentials exported in the terminal, such as `GITHUB_TOKEN` or `SSH_AUTH_SOCK`, are not passed to the session. The agent cannot use `gh` or private packages with them; do it outside.
- Inside a session, commands cannot write in `.claude/` or in the folder of the repository's Git hooks, so a `git checkout` that changes them fails.
- The hooks of a repository run outside the sandbox, with your permissions. `client-ai` warns about them; review them.
- Native Windows has no sandbox. Each command asks, and one that you approve can do whatever you can.
- On Ubuntu, AppArmor may stop the sandbox or make every command fail; on 26.04 it does so by default ([issue](https://github.com/anthropics/claude-code/issues/105194)). Nothing runs outside the sandbox, but the session cannot run commands. `doctor` warns about it.

## Development

```bash
gofmt -l .
go vet ./...
go test ./...
```

The tests use a temporary HOME and a fake Claude executable: they do not touch your real configuration. CI runs the tests on macOS (Intel), Linux and Windows, and builds for `amd64` and `arm64`.

The evasion tests are the exception: they attack a real Claude Code with a simulated model and a temporary HOME, without an account. CI runs them on the three systems. To run them here, give the path of the executable:

```bash
CLIENT_AI_REAL_CLAUDE=/path/to/claude go test -run '^TestEvasion' ./internal/cli
```

```
cmd/client-ai/   entry point
internal/        one package per module
docs/            specification, policies and weekly plans
```

Differences between systems stay in `internal/platform`.

## Documentation

These documents are in Spanish.

- [Specification](docs/especificacion.md)
- [Policies and layered configuration](docs/politicas.md)
- [Project context and decisions](context.md)

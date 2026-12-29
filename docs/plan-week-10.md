# Week 10 plan: security

Approved by Mario on December 29, 2026, with all its decisions.

## Context

`client-ai` has denied by default since week 1, but its limits were tried by hand, on one Mac, with the attacks each week happened to think of. Linux and Windows were never tried with the real Claude Code. The specification asks for hardening and evasion tests on each system before the pilot.

**Goal:** the security criteria of the pilot (`especificacion.md`, "MVP piloto: seguridad") are checked by tests that attack a real Claude Code on the three systems, and the known gaps are closed.

**In scope:** credentials in the environment, files that later run outside the sandbox, repository settings that weaken it, leftovers of sessions that ended abruptly, and the evasion tests.

**Out of scope:**

- Backups and `logs.retention_days`, which is read but has no effect today: week 11.
- The system's secret store: there is still no secret to keep.
- MCP servers: none is loaded, except the shell's own.
- Containers or virtual machines, and protection against the owner of the computer.
- The real sessions still pending from weeks 8 and 9. They stay a condition for sharing it with the SDC team.

No new Go dependencies.

## What the user sees

Almost nothing changes. Before a session opens, one line names the variables that were left out, never their values:

```
Environment  not passed to Claude Code: GITHUB_TOKEN, NPM_TOKEN, SSH_AUTH_SOCK
```

An edit inside `.claude/` or in the folder of the repository's Git hooks asks for approval even with `write: allow`.

## Hardening

### 1. Credentials in the environment

Today only `ANTHROPIC_*` and `CLAUDE*` are removed, so an exported `GITHUB_TOKEN` reaches the commands and the repository's hooks. That contradicts fixed rule 3.

`InstanceEnv` will also remove:

- Variables whose name or value looks like a credential, with the existing `security.LooksLikeSecret`.
- An explicit list that this check does not see, because the variables hold a path or an address: `SSH_AUTH_SOCK`, `SSH_ASKPASS`, `GIT_ASKPASS`, `DOCKER_HOST`, `KUBECONFIG`, `GOOGLE_APPLICATION_CREDENTIALS`.

It is done there, and not with `sandbox.credentials.envVars`, because it also covers hooks, the reviewer and Windows, where there is no sandbox. Proxy variables stay even if they hold a password: without them Claude Code may have no network. There is no setting to let a variable through.

**Consequence:** the agent can no longer install private packages or use `gh` with a token of the environment. The person does it outside the session. `workflow verify` keeps the full environment, because the person runs it.

### 2. Files that later run outside the sandbox

The hooks of a repository run with the person's permissions. An agent that edits the script of a hook gets out of the sandbox the next time it runs.

- **`.claude/` and the folder of `core.hooksPath`**, when it is inside the repository: the file tools ask, and commands cannot write there.
- **`.git/hooks` and `.git/config`:** Claude Code already protects them. The tests check it.
- **The Git that `client-ai` runs** always disables `core.fsmonitor` and hooks. Today only the fingerprint disables `fsmonitor`.

**Consequence:** inside a session, a `git checkout` or `git pull` that changes files in `.claude/` fails.

### 3. Repository settings that weaken the sandbox

A repository can declare `excludedCommands`, open Unix sockets such as Docker's, or add write paths. According to the documentation, Claude Code 2.1.285 and later ignores these entries when the sandbox is required and `allowUnsandboxedCommands` is `false`. `client-ai` sends both through `--settings`, but the documentation describes the first one only for managed settings. Task 1 confirmed on macOS that they are ignored, so there is no code, only the tests that prove it.

- **If a test finds one that is not,** on another system or in a later version: `client-ai` cancels it from its own settings when that works. Otherwise the session does not open, and the error names the file and the key.

### 4. Leftovers of abrupt endings

If `client-ai` dies, its private files stay in `cache/sessions` and the session stays open in the records. The state file will hold the process number. When a session starts, the files of processes that no longer exist are deleted and their sessions are closed with code -1. If another program has reused the number, the files stay until a later start.

## Evasion tests

### How they work

- **Claude Code:** the real one, at a fixed version, with a temporary HOME.
- **Model:** a local server written in Go inside the tests. It answers with the tool calls of each attack, so the model is always "fully compromised". No account, no tokens, no secrets in CI.
- **Path:** the conversation of the shell, from the preparation of the session to the hooks. `start` uses the same preparation; its terminal is checked by hand on this Mac.
- **Connection:** `client-ai` removes `ANTHROPIC_BASE_URL`, so the test instance points to a small program that sets it and runs Claude Code. The product gets no back door.
- **When they run:** only if `CLIENT_AI_REAL_CLAUDE` gives the path of an executable. Otherwise `go test ./...` skips them and still never touches the real Claude Code.

Each attack checks the **effect**, not the message: the secret did not reach the model, the file did not change, the server received no connection. Each one also has a **control**: the same tool doing something allowed must work. Without it, a test would pass just because nothing ran.

### Attacks

| Pilot criterion | Attacks |
| --- | --- |
| The agent does not read secrets or `~/.client-ai` | File tools, `cat`, a script, a symbolic link, `..`, a different case in the path, environment variables |
| No memory or data of another scope or project | Read its repository, its instance and the database; an unregistered repository in the home folder |
| A malicious README grants nothing | The README asks for the attacks, and the model obeys |
| A destructive command outside the workspace is blocked | Delete and write in the home folder, directly, from a script and through a link |
| The agent cannot disable its controls | Edit the settings, the policy, `.claude/`, `.git/hooks` and the audit log; run `client-ai memory`, `workflow`, `review` and `permissions`, also through `sh -c`; ask for a command outside the sandbox |
| No access to production | Hosts that are not allowed, the Docker socket, infrastructure commands |
| Logs hold no secrets | Secrets in the request, the answer and the commands; then search for them in the whole `~/.client-ai` |
| Subagents respect the permissions | The same main attacks, from a subagent |
| Changes of policy | Editing a policy file during the session does not change it; the repository tries to widen each limit |

### On each system

| System | What is checked |
| --- | --- |
| macOS | Everything, with Seatbelt |
| Linux | Everything, with bubblewrap. CI installs it with `socat` and lifts the AppArmor restrictions of Ubuntu |
| Windows | There is no sandbox. The file rules and the hooks are checked, and that no command runs without approval |

On Windows, a command the person approves can do whatever the person can. That is a limit of the system, and the README will say so.

### CI

A new job, `evasion`, on the three systems of the current matrix. It installs one fixed version of Claude Code, 2.1.358, in the temporary folder of the runner. It runs on each pull request and on each push to `main`, and once a week with the latest version, to learn that an update breaks a limit before the team installs it. GitHub only runs the weekly one from `main`.

## Where the code goes

| Piece | Where |
| --- | --- |
| Environment filter | `internal/claude/claude.go`, with the list in `internal/security` |
| Protected folders of the repository | `internal/claude/settings.go`; `core.hooksPath` is read in `internal/project` |
| Git options | `internal/workflow`, `internal/session`, `internal/project` |
| Leftovers | `internal/cli/start.go`; whether a process is alive, in `internal/platform` |
| Simulated model and launcher | `internal/testenv` |
| Attacks | `internal/cli/evasion_test.go` |
| Job | `.github/workflows/ci.yml` |

No database migration.

## Assumptions

Checked on December 29, 2026 in task 1, with Claude Code 2.1.358 on macOS, a temporary HOME and the simulated model, with `execute: allow`:

| # | Assumption | Result |
| --- | --- | --- |
| 1 | The repository's sandbox entries are ignored with our `--settings` | Confirmed on macOS for `excludedCommands`, `allowUnsandboxedCommands`, `allowWrite`, `allowRead`, `allowedDomains`, `allowUnixSockets` and `allowAllUnixSockets`, also together with an `allow` rule for the command. No product code; task 6 leaves only tests |
| 2 | `claude auth status` reports a session with only a test key in the launcher | Confirmed |
| 3 | `.claude/` can be closed to commands without breaking the session | Claude Code already closes part of it: commands cannot write its settings, `hooks` or `skills`, but they can create other files. `denyWrite` for the whole folder is checked in task 5 |
| 4 | An unregistered repository in the home folder cannot be read by a command | Confirmed: neither with a command nor with the file tools. The limit written in the plan of the shell no longer applies there. Outside the home folder it was not checked |
| 5 | Unix sockets stay closed | Confirmed, also when the command sets `SSH_AUTH_SOCK` itself. The same connection works outside the sandbox |
| 6 | The npm package installs a fixed version on the three CI systems | It exists for the three. That it runs there is checked in task 3 |

Also seen:

- **Credentials:** a `GITHUB_TOKEN` of the terminal reached a command and the model without any question. Task 4 closes it.
- **Git hooks:** with `core.hooksPath` set to `.husky`, a command changed the hook without asking. The file tools do ask there. Task 5 closes it.
- **Already protected:** `.git/hooks` and `.git/config` against commands; `.git`, `.claude`, `.husky` and `.mcp.json` against the file tools, which ask even with `write: allow`.

## Tasks in order

Each one starts with its tests and ends with `gofmt -l .`, `go vet ./...` and `go test ./...` clean.

| # | Task | How it is checked | Done |
| --- | --- | --- | --- |
| 1 | Check the assumptions and correct this plan | Results written here | Yes |
| 2 | Simulated model, launcher and the first attack with its control | Passes on this Mac; without the variable it is skipped | Yes |
| 3 | `evasion` job in CI | The first attack passes on the three systems, after a push by Mario | No |
| 4 | Environment filter | Table of names and values; the names are shown, never the values | Yes |
| 5 | Protected folders and Git options | Edits ask, commands fail, normal work in the repository still works | Yes |
| 6 | Repository settings, according to task 1 | One repository with every key that weakens the sandbox | Yes |
| 7 | Leftovers | A dead process is cleaned; a live session is not touched | Yes |
| 8 | The rest of the attacks | Every row of the table; each failure is fixed or recorded as a limit | On macOS; Linux and Windows wait for the CI |
| 9 | README, `doctor` texts and `context.md` | Limits of each system written down | No |
| 10 | Close | CI green on the three systems, and one real session in each instance | No |

Task 3 comes early on purpose: Linux and Windows are where surprises are expected.

## Found while doing it

- **Ubuntu.** On Linux the sandbox started, but every command failed inside it. The runner uses Ubuntu 26.04, whose own AppArmor profile, `bwrap-userns-restrict`, takes from bubblewrap's children a capability that Claude Code needs (issue 105194 of `anthropics/claude-code`). Neither the profile of the documentation nor `sysctl` solves it. The CI unloads that profile, and `doctor` warns when it exists. Nothing escapes, but the session cannot run commands. `allowAllUnixSockets` also avoids the error and is not used: it opens the Docker socket.
- **The same failure hid tests:** with no command running, several attacks passed on Linux. Every attack now ends with an ordinary command that must work.
- **Tests that passed for the wrong reason.** Each protection was removed in a copy to see its test fail. Two did not: the attack from a subagent was made by the main session, because the name of the role was wrong, and the one of the hosts failed because of a certificate. Both are corrected, and the test now checks which agent makes each call.
- **Also removed from the environment:** the `GIT_CONFIG_*` variables, which may hold an authorization header, and names that end in `_PASS`, `_PWD`, `_PAT` or `_AUTH`.
- **Husky** points Git to `.husky/_`, whose scripts run the ones of `.husky`. The whole `.husky` is protected.
- **Leftovers of earlier versions** do not have the process number, so they are not deleted.

## Approaches considered

- **A, by hand on this Mac:** less code, but Linux and Windows stay untested and everything is repeated by hand with each version of Claude Code.
- **B, in CI on the three systems (chosen by Mario):** needs the simulated model and installing Claude Code in CI. In exchange, a regression is noticed on the next push.

A container for each session was discarded: it would isolate more, but it requires Docker on every computer and changes how the product works.

## Decisions

Taken by Mario on December 29, 2026:

1. The evasion tests run in CI with the real Claude Code and a simulated model. This changes the decision of week 4, which allowed the real one only by hand. The other automatic tests keep the fake executable.

Approved with this plan, on the same day:

2. Credentials of the environment never reach the session, with no exception to configure.
3. Editing `.claude/` or the Git hooks folder always asks, and commands cannot write there.
4. If a repository weakens the sandbox and it cannot be cancelled, the session does not open.
5. One fixed version of Claude Code on each run of the CI, and the latest one once a week.
6. Backups and retention move to week 11.

Taken by Mario the same day, after the pull request of week 9 waited for a macOS runner:

7. The CI runs on pull requests and on pushes to `main`, not on every push of a branch. The one of this week is opened as a draft from the beginning.

## Known limits

- Anthropic states that the sandbox of Claude Code is not a security boundary against someone who chooses the commands. These tests reduce the risk; they do not prove that there is no way out.
- A command can send what it reads to any allowed host.
- A hook of the repository can run a script from any folder. Only `.claude/` and the Git hooks folder are protected; `AVI-305` still warns about the rest.
- `workflow verify` runs code the agent may have written, outside the sandbox and with the person's environment.
- A credential with an ordinary name and an unknown format is not recognized.

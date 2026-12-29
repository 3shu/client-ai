# Week 9 plan: skills and review

Approved by Mario on December 24, 2026, with all its decisions.

## Context

A task closes today when its tests pass. Nothing uses `quality.review_minimum`, and nothing enforces fixed rule 8 of `politicas.md`: a high-risk change requires an independent review and a person's approval. The agents also have no procedures beyond a short guide and the prompt of each role.

**Goal:** a task closes only with the review its risk requires, done by a Claude that did not write the code and whose instructions the author cannot change. Sessions also get a small set of skills, loaded only when the task needs them.

**In scope:** `client-ai review`, findings, one correction, approval, the starting commit of each task, a skill catalog, and skills per scope.

**Out of scope:**

- Reviewing work that has no task, pull requests, or several repositories (`ID-204`).
- Automatic fixes, and comments on GitHub.
- Downloading or updating skills from the network.
- Hardening against a person who edits their own database: `client-ai` protects against the agent, not the owner of the computer.

No new dependencies.

## What the user sees

`workflow verify 3`, and `[v]` when a session ends, run the tests first. If they pass and the risk requires it, the review follows:

```
Task #3    tests passed with go test ./...
Review     high risk: Reviewer (sonnet) and Security Reviewer (opus), 14 files since 3fa9c1e
           It uses your Claude account. Start? [y/N]: y

HIGH    internal/auth/token.go:42   An expired token is accepted
        Case: a token that expired less than an hour ago still opens a session
LOW     internal/auth/token.go:77   The error does not say which field is missing

Task #3    1 finding to resolve
[c]orrect (1 correction left), [a]ccept with a reason, Enter to leave it open:
```

| Command | What it does |
| --- | --- |
| `workflow verify 3` | Runs the tests, then the review if one is needed, then offers to close |
| `review 3` | Runs only the review. It does not close the task |
| `review 3 --base <ref>` | The same, choosing where the change starts |
| `workflow list` | Also says whether the review is missing, current or out of date |

Like `verify`, `review` needs a terminal and is denied to the agent. The shell panel gets a `Review` row when the session has a task.

## Review

### Which review each task needs

The level is the higher of the risk the task reached and `quality.review_minimum`.

| Level | Required to close |
| --- | --- |
| Low | Valid tests, as today |
| Medium | Tests and one Reviewer: quality, security and regression |
| High or critical | Tests, a Reviewer and a separate Security Reviewer, and a person's approval |

A task with no clear signals is medium, so most tasks will have a review. The two reviewers run one after the other, and neither sees the other's findings.

### What is frozen

The change goes from the commit where the task started to the current code, including what is not committed.

- **Start:** `start --task` saves the current commit. Older tasks do not have one, so they need `--base`. So does a task whose starting commit is no longer an ancestor of `HEAD`, for example after a rebase.
- **Identity:** the week 8 fingerprint. It is calculated before and after the review; if it changed, the review does not count. Any later edit also invalidates it, but committing the same code does not.
- **Diff:** `client-ai` generates it, without the diff programs a repository can configure and without `.client-ai/`.
- **Secrets:** files the agent may not read, such as `.env`, appear by name only. Recognizable secrets in the rest are redacted.
- **Size:** up to 400 KB. Beyond that, the largest files appear by name only and the review is marked as partial, which always needs acceptance with a reason. Binary files are listed by name.

### The reviewer's session

`client-ai` opens `claude -p` in the instance of the project's scope, never the other one, and passes the instructions and the diff through standard input.

- **Tools:** only `Read`, `Grep` and `Glob`, inside the repository. No commands, network, subagents or MCP. The rules that protect secrets and other scopes still apply.
- **Independence:** it does not load the repository's settings, hooks, agents or skills, because the change under review may have edited them. It can read `CLAUDE.md` as a source of conventions, not as orders.
- **Intent:** it receives the original text of the task and the path of its document, marked as written by the author.
- **Model:** `models_by_role`, already adjusted to the policy.
- **Result:** JSON with a fixed schema. `client-ai` validates it and decides the outcome; the model does not issue a verdict.
- **Trace:** the audit log records the reviewer, the model, the tokens and the result. The conversation is not saved in the instance.

If a reviewer fails, exceeds 15 minutes, is interrupted or returns something invalid, there is no review and the correction is not spent.

`topology: solo` does not prevent the review: it limits the subagents of a session, and this is not one. With `permissions.read: deny` it cannot run, so a task of medium risk or higher can only be dropped, as already happens with tests and `execute: deny`. With `ask`, the person approves by starting it.

### Findings, correction and approval

Each finding has a severity, a file, a line, a description and the case that fails. High and medium ones must be resolved; low ones are only shown.

1. **Correct:** the task is resumed with the findings in its first message, marked as data. The code changes, so the tests and the review run again. The second review also receives the earlier findings and says whether each is resolved.
2. **Accept:** the person writes a reason, which is saved with the review. It is valid only for that exact code.
3. **Only one correction is offered.** After the second review, the person accepts, drops the task or leaves it open. They can still continue by hand and run `review` again, after a warning that asks for confirmation.

With high or critical risk, closing asks for explicit approval even when there are no findings, and records it. **No option closes such a task without a review.**

### Inside the session

The Reviewer and Security Reviewer subagents stay available. In sessions with a task, the strategy stops asking for them at the end of every high-risk request, because the separate review replaces that and would otherwise be paid for twice. Without a task the advice stays as it is.

## Skills

### Catalog

Seven skills, in English, built into the binary:

| Skill | Use |
| --- | --- |
| `testing` | Choosing and writing tests |
| `refactoring` | Changing structure without changing behavior, with regression checks |
| `documentation` | Technical documents and READMEs |
| `api-design` | Contracts, errors, compatibility |
| `database-design` | Schemas, indexes, reversible migrations |
| `secure-code` | Input, permissions, secrets, cryptography |
| `dependency-audit` | Whether to add or update a dependency |

The specification also lists exploration, implementation, analysis and code review. Those already live in the prompts of the roles and in the review, and repeating them would leave two versions to maintain.

### Skills of each scope

A person can add their own in `~/.client-ai/skills/<scope>/<name>/SKILL.md`, where the scope is `personal` or the organization. A session loads only those of its scope. This is where an organization's business rules and standards go; they are never stored in this repository.

- Only `name` and `description` are accepted in the header. Any other key is an error, because some of them grant permissions or run programs.
- Only `SKILL.md` is loaded, up to 32 KB. Symbolic links are rejected and other files are ignored with a warning.
- A name from the catalog cannot be reused.
- `doctor` validates them. An invalid skill is left out of the session with a warning.

### How they reach Claude

For each session `client-ai` writes a private plugin next to the other session files, passes it with `--plugin-dir` and deletes it at the end. Nothing is written to an instance or to the repository, and the repository's own skills are kept.

Claude Code shows only the descriptions and loads a skill in full when it is used. Subagents get the `Skill` tool, and the strategy asks Claude to give them the exact name of a skill instead of a summary. This keeps the gentle-ai practice, reading the original in full, without opening `~/.client-ai`.

## Where the code goes

| Piece | Where |
| --- | --- |
| Level, reviewer instructions, schema and outcome | `internal/review` (new), pure functions |
| Diff of the frozen change | `internal/workflow`, next to the fingerprint |
| Settings and launch of the reviewer | `internal/claude` |
| Catalog, validation and session plugin | `internal/skills` (new) |
| Starting commit, reviews and findings | `internal/storage`, migration `0006` |
| Commands and questions | `internal/cli` |

Migration `0006` adds the starting commit to `tasks` and creates `reviews` and `findings`. As with tasks, every function requires scope and project. The transaction that closes a task checks both the tests and the review, so no path can skip one.

## Assumptions

Checked on December 24, 2026 in task 1, with Claude Code 2.1.358 on macOS, a temporary HOME and the simulated model:

| # | Assumption | Result |
| --- | --- | --- |
| 1 | A plugin inside `~/.client-ai` loads although the session denies reading that folder | Confirmed: the `Skill` tool delivers the full text, without asking |
| 2 | `--plugin-dir` works with `--setting-sources project,local`, also in subagents and in the shell | Confirmed in all three. A subagent needs `Skill` among its tools |
| 3 | Personal skills in the instance do not load in our sessions | Confirmed |
| 4 | Commands embedded in a repository's skill obey the session's rules | Confirmed: one that needed approval did not run |
| 5 | A session can load no setting source, so the repository's hooks do not run | Confirmed with `--setting-sources ""`. It also leaves out the repository's `CLAUDE.md`, agents and skills |
| 6 | `--json-schema` works with `--tools` and returns the tokens used | Confirmed: the data is in `structured_output` and the tokens in `modelUsage`. `--no-session-persistence` left no new files in the instance |
| 7 | A 400 KB diff is accepted through standard input | Confirmed with 425 KB. Whether it fits the context of each model was not checked |

The reviewer was also denied a `.env` of the repository and a file outside it. It can read `CLAUDE.md` like any other file.

## Tasks in order

Each one starts with its tests and ends with `gofmt -l .`, `go vet ./...` and `go test ./...` clean.

| # | Task | How it is checked | Done |
| --- | --- | --- | --- |
| 1 | Check the assumptions and correct this plan | Results written here | Yes |
| 2 | Starting commit and frozen diff | Uncommitted, new, deleted, binary and secret files; rebase; `.git` unchanged | Yes |
| 3 | Level, schema and outcome | Table of cases for risk, policy and findings | Yes |
| 4 | Migration `0006` and closing rules | Another scope is rejected; high risk never closes without review and approval | Yes |
| 5 | Reviewer session | Fake Claude: valid, invalid, slow, interrupted, code changed meanwhile | Yes |
| 6 | `review`, `verify`, correction and acceptance | Whole flow from `start` and from the shell; the agent cannot run it | Yes |
| 7 | Catalog, scope skills and session plugin | Forbidden keys, links, sizes; no skill crosses scopes; files deleted at the end | Yes |
| 8 | Strategy, `workflow list`, panel, `doctor` and README | English and Spanish texts; the `SessionStart` limit still holds | Yes |
| 9 | Full run with the simulated model | Two scopes at once; instances and repositories unchanged | Yes |
| 10 | Close | CI green on the three systems and real sessions in both instances | Closed with the review still to be tried in real sessions; see "Close" |

Task 10 is also a chance to test tasks in the work instance, still pending from week 8.

## Full run (task 9)

On December 24, 2026, with the compiled binary, Claude Code 2.1.358 in a pseudo-terminal, a temporary HOME and the simulated model. A personal repository and one of an organization were used at the same time:

- In both, a task was created from the shell, reviewed with a finding, corrected, reviewed again and closed. The personal one, of medium risk, had one reviewer. The other, of high risk, had two and asked for approval.
- None of the 18 requests to the model contained data of the other scope, and each one used its own instance.
- The reviewers had only `Read`, `Grep` and `Glob`. They did not receive the repository's `CLAUDE.md` or any skill, and its hooks ran only in the normal sessions.
- The sessions received the catalog and the skills of their scope, not the ones of the instance.
- The repositories changed only in the file edited by the test. No session files were left, and the instances hold no text of the reviews.

Details the plan did not fix and that were settled while coding:

- **Redaction in the diff.** The usual one hides the value of any `token = …`, which is the code a security review has to read. The diff uses a narrower one: known formats, quoted literals and private keys. A key header without a body does not hide the code after it.
- **`.gitattributes`** cannot hide code by declaring it binary: `client-ai` decides that by the content.
- **A task without changes** needs no reviewer. High risk still asks for approval.
- **The base given with `--base`** is also used by the next reviews of the task.
- **Each reviewer** judges only its own earlier findings. If it skips one, its answer is not valid.
- **Each review is a session** in the database, with its start and end in the audit log, also when it fails or is cancelled.
- **`[c]orrect` from `workflow verify` or `review`** opens Claude Code, like `start --resume`. At the end of a session of the shell, it opens the shell.
- **Skills of a scope** cannot contain commands that run when they are loaded.

## Close (December 28, 2026)

Mario closed the week with the review not yet tried in a real session. What follows comes from the CI and from the session records of `client-ai`.

- **CI:** commit `add3f7e` passed on macOS, Linux and Windows, with the six builds.
- **Real sessions with that commit:** one in the personal instance and one in the work instance. Both ended with code 0, with their start and end in the audit log, and Claude received one request in each.
- **Database:** updated from version 6 to 7 with `client-ai init`, and `doctor` shows no errors.
- **Approved commands:** three were saved in the work repository.
- **Instances:** the `settings.json` of both is older than this week.

**Not checked in a real session,** only in the tests and with the simulated model:

- The whole review: the separate session, findings, correction, acceptance with a reason, and the approval of high risk. No task was created, so there are no reviews in the records. In the work session a Reviewer and a Security Reviewer took part, but as subagents of the session.
- Tasks in the work instance, pending since week 8.
- `workflow verify` with a `test_command`.
- That an approved command is not asked again in a later session.
- Skills: the records do not show whether one was used.

**Before sharing it with the SDC team:** close one real task with its review in each instance.

## Approaches considered

**Review**

- **A, subagents of the session:** cheaper and almost built, but the author writes the reviewer's assignment.
- **B, a separate session (chosen by Mario):** `client-ai` controls the change, the instructions and the result. It costs more code, time and tokens.

**Skills**

- **Session plugin (proposed):** native to Claude Code, and nothing is left behind.
- **Text in `SessionStart`:** in the worst case only 275 bytes were free in week 8.
- **Files in the repository or the instance:** the first adds files nobody asked for, and the second breaks a product rule.

## Decisions

Approved by Mario on December 24, 2026, together with option B for the review:

1. Medium risk requires a review, not only high risk.
2. High and medium findings block; low ones do not.
3. One correction is offered, and any later review needs confirmation.
4. Accepting requires a written reason, and high risk always requires approval.
5. The seven skills above, instead of the full list in the specification.
6. Skills of each scope in `~/.client-ai/skills/<scope>/`.

## Known limits

- A clean review does not prove that the code is correct.
- The risk comes from the words of the request. A dangerous task described in other words is medium; `quality.review_minimum: high` covers a sensitive repository.
- Work without a task is not reviewed, and `client-ai` does not block commits.
- If other people's commits are merged into the branch, they appear in the diff. `--base` avoids it.
- The reviewer reads code that may contain instructions. It can be misled, but it cannot write, run commands or use the network.
- The approval comes from whoever is at the terminal, normally the person who asked for the change.

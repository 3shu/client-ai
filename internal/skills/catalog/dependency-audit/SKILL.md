---
name: dependency-audit
description: Decide whether to add, update or remove a dependency, and check the ones in use. Use before touching a manifest or a lock file.
---
# Dependency audit

## Before adding one

1. Say what it does for you. Look first in the standard library, the platform and what is already installed.
2. If a few clear lines are enough, write them. Exception: cryptography, parsers of complex formats and time zones.
3. Check the exact name against its official page. Similar names are used to deceive.
4. Look at its licence, maintenance, open security problems, what it brings with it and whether it runs scripts when it is installed.
5. Follow the rules of the repository about who approves it.

## Before updating one

- Read the notes between both versions, not only the last one.
- Update one at a time, or one group that goes together, and run the tests.
- Review the lock file: nothing should change that you cannot explain.

## Reviewing the ones in use

Use the tools of the ecosystem if they are available, and say so if they are not. For each problem: whether the vulnerable part is used, how it would be reached, and which version corrects it.

Do not install, download or run anything that the session does not allow. Do not claim that a version is safe or recent without checking it.

End with a recommendation for each one: add, update, replace, remove or leave, with its reason.

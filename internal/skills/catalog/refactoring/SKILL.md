---
name: refactoring
description: Change the structure of code without changing what it does. Use for renames, extractions, moving code or removing duplication.
---
# Refactoring

1. State the goal in one sentence: what becomes easier afterwards. If you cannot, do not do it.
2. Find every use before touching anything: callers, tests, configuration, documentation, generated code and names built from strings.
3. Run the tests. If the code you will change has none, first write tests that record what it does today, including behavior that looks odd.
4. Work in small steps and run the tests after each one. Each step leaves the code working.
5. Keep behavior changes out. If you find a bug, report it separately.

## Regression check

Compare before and after:

- Public names, signatures, exit codes, messages and file formats.
- Errors: the same conditions still fail, and in the same way.
- Order of effects: writes, locks, transactions, events.
- Performance, when the code runs in a loop or over large data.

Prefer deleting to adding. Do not introduce an abstraction for a single use.

End with what moved where, how you checked that the behavior is the same, and what you left out.

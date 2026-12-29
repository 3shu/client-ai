---
name: testing
description: Choose and write tests. Use when adding behavior, fixing a bug or covering code that has no tests.
---
# Testing

1. Read the existing tests first. Use the same framework, names, helpers and folders.
2. List the rules the change must meet, one per line. Each rule gets at least one test.
3. Write the test before the code and run it. It must fail for the reason you expect; a test that never failed proves nothing.
4. Test through the public behavior, not through private details that a refactoring would change.
5. Choose the cheapest level that can fail for the right reason: a pure function before a process, a process before a network.

## Cases to consider

- Empty, one, many, and the exact limit and one past it.
- Invalid input, and what the user sees.
- Failure halfway: what is left behind, and what happens on a second attempt.
- Time, order and concurrency. Pass a clock instead of sleeping.
- For a bug: the exact input that caused it.

## Do not

- Weaken, skip or delete a test so that it passes. If a test is wrong, explain why before changing it.
- Mock what you are testing, or assert only that a mock was called.
- Use real credentials, accounts or personal data.

End with the command you ran and its result. Say which rules have no test and why.

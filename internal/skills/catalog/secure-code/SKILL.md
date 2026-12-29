---
name: secure-code
description: Write code that handles untrusted input, permissions, secrets or cryptography. Use for login, sessions, uploads, payments and personal data.
---
# Secure code

1. Mark where data enters and who controls it: requests, files, environment, other services, stored data and names of files.
2. Mark what is valuable: accounts, money, personal data, credentials and the ability to run something.
3. For each path between them, say what stops an attacker. If nothing does, that is the work.

## Input

- Validate at the edge against what is allowed, not against a list of what is forbidden.
- Use parameters for queries, separate arguments for processes and the escaping of the destination for output.
- Resolve paths, including links, and check that they stay inside the folder.
- Limit size, time and depth.

## Permissions

- Deny by default. Check on the server, for each object and each action.
- A failure while checking is a denial.

## Secrets

- Never in code, logs, errors, tests, addresses or command arguments.
- If you find one, do not repeat it: give its location and say that it must be revoked. Deleting it from the file does not remove it from the history.

## Cryptography

- Use the standard library or the one of the repository. Do not invent.
- Passwords need a slow function made for them. Random values need a cryptographic source.
- Do not disable certificate checks.

Write a test for each attack you stop. End with the risks that remain.

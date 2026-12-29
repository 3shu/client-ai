---
name: api-design
description: Design or change a contract that other code depends on, such as an HTTP endpoint, an event, a library or a command.
---
# API design

1. Find who uses it, or will, and write the calls they would like to make before the implementation.
2. Follow the conventions already in the repository for names, errors, pagination, versions and dates.
3. Write the contract: inputs with their limits, outputs, errors, and what is guaranteed.

## Decide explicitly

- **Errors:** which ones exist, how a caller tells them apart, and which can be retried.
- **Repetition:** what happens if the same request arrives twice.
- **Size:** limits for lists and bodies, and how to get the rest.
- **Access:** who may call it and over which data. Check it on the server for each object, not only for each endpoint.
- **Absence:** the difference between missing, empty and null.

## Compatibility

Adding an optional field is usually safe. Removing, renaming, making something required, narrowing a type or changing a default breaks callers. If it must break, propose how both versions coexist and when the old one ends.

Do not expose internal identifiers, database structure or error traces without need.

End with the contract, an example of success and one of failure, and the decisions a person must confirm.

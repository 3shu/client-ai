---
name: database-design
description: Design tables, indexes, queries and migrations. Use before changing a schema or moving stored data.
---
# Database design

1. Read the current schema, its migrations and the queries that use it.
2. Write the questions the data must answer and how often. They decide the keys and indexes.
3. Put the rules in the database when it can enforce them: types, not null, unique, foreign keys and checks.

## Migrations

- Never edit one that was already applied. Add a new one.
- Assume that the old and the new code run at the same time. Separate adding, filling, switching and removing.
- Think about the size: which locks it takes, for how long, and whether it can run in parts.
- Say how to go back. If data is lost, it cannot be undone: ask for a person's decision and a verified backup first.
- Test it on a copy with realistic data, including rows that break the new rule.

## Queries

- Parameters always, never text joined with values.
- Every index costs on each write: tie it to a query.
- Keep in one transaction what must happen together, and nothing slow inside it.

Never run a migration or a deletion against shared or production data.

End with the schema, the migration, how to revert it and the queries you checked.

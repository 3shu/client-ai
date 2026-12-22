-- Sessions and the audit log. Every row carries its scope: 'personal' or the
-- organization id. There is no foreign key to projects: that table is a copy
-- of the YAML files, and the history must outlive a project.

CREATE TABLE sessions (
    id          TEXT NOT NULL PRIMARY KEY CHECK (id <> ''),
    project_id  TEXT NOT NULL CHECK (project_id <> ''),
    scope       TEXT NOT NULL CHECK (scope <> ''),
    instance    TEXT NOT NULL CHECK (instance <> ''),
    model       TEXT NOT NULL CHECK (model <> ''),
    policy_hash TEXT NOT NULL CHECK (policy_hash <> ''),
    started_at  TEXT NOT NULL,
    ended_at    TEXT,
    exit_code   INTEGER
) STRICT;

CREATE INDEX sessions_project ON sessions (scope, project_id, started_at);

CREATE TABLE audit_events (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    at         TEXT NOT NULL,
    session_id TEXT NOT NULL REFERENCES sessions (id) ON DELETE RESTRICT,
    project_id TEXT NOT NULL CHECK (project_id <> ''),
    scope      TEXT NOT NULL CHECK (scope <> ''),
    kind       TEXT NOT NULL CHECK (kind <> ''),
    detail     TEXT NOT NULL CHECK (json_valid(detail))
) STRICT;

CREATE INDEX audit_events_session ON audit_events (session_id);

-- The audit log only grows.
CREATE TRIGGER audit_events_no_update BEFORE UPDATE ON audit_events
BEGIN
    SELECT RAISE(ABORT, 'audit_events only accepts new rows');
END;

CREATE TRIGGER audit_events_no_delete BEFORE DELETE ON audit_events
BEGIN
    SELECT RAISE(ABORT, 'audit_events only accepts new rows');
END;

-- INSERT OR REPLACE deletes the old row without firing the trigger above.
CREATE TRIGGER audit_events_no_replace BEFORE INSERT ON audit_events
WHEN EXISTS (SELECT 1 FROM audit_events WHERE id = NEW.id)
BEGIN
    SELECT RAISE(ABORT, 'audit_events only accepts new rows');
END;

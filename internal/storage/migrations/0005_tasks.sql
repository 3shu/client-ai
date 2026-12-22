-- Tasks. start --task creates one and a person closes or drops it. There is
-- no foreign key to projects: see 0002.

CREATE TABLE tasks (
    id         INTEGER PRIMARY KEY AUTOINCREMENT, -- a number is never used again
    scope      TEXT NOT NULL CHECK (scope <> ''),
    project_id TEXT NOT NULL CHECK (project_id <> ''),
    text       TEXT NOT NULL CHECK (text <> ''),
    state      TEXT NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'closed', 'dropped')),
    profile    INTEGER NOT NULL DEFAULT 0,        -- the highest it reached
    branch     TEXT NOT NULL DEFAULT '',          -- of its last session; '' is a detached HEAD
    document   TEXT NOT NULL DEFAULT '',          -- relative to the repository; '' if it cannot have one
    created_at TEXT NOT NULL,
    used_at    TEXT NOT NULL,                     -- its last session
    ended_at   TEXT
) STRICT;

CREATE UNIQUE INDEX tasks_document ON tasks (scope, project_id, document) WHERE document <> '';

CREATE TRIGGER tasks_stay BEFORE UPDATE OF scope, project_id ON tasks
BEGIN
    SELECT RAISE(ABORT, 'tasks: a task cannot change its project or scope');
END;

-- What a person checked. The output is never stored.
CREATE TABLE task_checks (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    task_id     INTEGER NOT NULL REFERENCES tasks (id) ON DELETE RESTRICT,
    kind        TEXT NOT NULL CHECK (kind IN ('command', 'manual')),
    text        TEXT NOT NULL CHECK (text <> ''), -- the command, or what the person wrote
    exit_code   INTEGER NOT NULL,
    duration_ms INTEGER NOT NULL,
    head        TEXT NOT NULL,                    -- commit; '' in a repository without any
    tree        TEXT NOT NULL,                    -- fingerprint of the code; '' if it changed meanwhile
    created_at  TEXT NOT NULL
) STRICT;

CREATE INDEX task_checks_task ON task_checks (task_id);

ALTER TABLE sessions ADD COLUMN task_id INTEGER REFERENCES tasks (id) ON DELETE RESTRICT;

CREATE TRIGGER sessions_own_task BEFORE INSERT ON sessions
WHEN NEW.task_id IS NOT NULL AND NOT EXISTS (
    SELECT 1 FROM tasks WHERE id = NEW.task_id AND scope = NEW.scope AND project_id = NEW.project_id)
BEGIN
    SELECT RAISE(ABORT, 'sessions: the task is of another project or scope');
END;

CREATE TRIGGER sessions_own_task_update BEFORE UPDATE OF task_id, scope, project_id ON sessions
WHEN NEW.task_id IS NOT NULL AND NOT EXISTS (
    SELECT 1 FROM tasks WHERE id = NEW.task_id AND scope = NEW.scope AND project_id = NEW.project_id)
BEGIN
    SELECT RAISE(ABORT, 'sessions: the task is of another project or scope');
END;

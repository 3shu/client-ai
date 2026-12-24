-- The review of a task before it is closed, and where its change begins.

ALTER TABLE tasks ADD COLUMN base TEXT; -- commit; '' without any yet, NULL in the tasks of before
ALTER TABLE tasks ADD COLUMN approved_at TEXT; -- a person approved a change of high risk

CREATE TABLE reviews (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    task_id     INTEGER NOT NULL REFERENCES tasks (id) ON DELETE RESTRICT,
    level       INTEGER NOT NULL CHECK (level IN (1, 2)), -- 1: a reviewer; 2: also one of security
    base        TEXT NOT NULL,
    tree        TEXT NOT NULL CHECK (tree <> ''),         -- fingerprint of the code
    partial     INTEGER NOT NULL CHECK (partial IN (0, 1)),
    accepted    TEXT NOT NULL DEFAULT '',                 -- why a person accepts it as it is
    accepted_at TEXT,
    created_at  TEXT NOT NULL
) STRICT;

CREATE INDEX reviews_task ON reviews (task_id);

CREATE TABLE findings (
    id        INTEGER PRIMARY KEY AUTOINCREMENT,
    review_id INTEGER NOT NULL REFERENCES reviews (id) ON DELETE RESTRICT,
    role      TEXT NOT NULL,
    severity  TEXT NOT NULL CHECK (severity IN ('high', 'medium', 'low')),
    file      TEXT NOT NULL,
    line      INTEGER NOT NULL,
    text      TEXT NOT NULL CHECK (text <> ''),
    example   TEXT NOT NULL -- the case that fails
) STRICT;

CREATE INDEX findings_review ON findings (review_id);

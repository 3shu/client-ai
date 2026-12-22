-- Subagents. The current request and its profile live in the session. A
-- request starts with each message of the user, unless the session shares
-- one budget among all of them (see ShareBudget).

ALTER TABLE sessions ADD COLUMN profile INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sessions ADD COLUMN request INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sessions ADD COLUMN shared_budget INTEGER NOT NULL DEFAULT 0;

-- One row per launch or resume. Instructions and answers are never stored.
CREATE TABLE agent_runs (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id      TEXT NOT NULL REFERENCES sessions (id) ON DELETE RESTRICT,
    project_id      TEXT NOT NULL CHECK (project_id <> ''),
    scope           TEXT NOT NULL CHECK (scope <> ''),
    request         INTEGER NOT NULL,
    tool_use_id     TEXT NOT NULL CHECK (tool_use_id <> ''),
    agent_id        TEXT,                        -- NULL until Claude Code gives it
    agent           TEXT NOT NULL CHECK (agent <> ''),
    requested_model TEXT NOT NULL DEFAULT '',    -- '' is the one of the agent
    model           TEXT NOT NULL DEFAULT '',    -- the one it started with
    escalated       INTEGER NOT NULL DEFAULT 0,
    reason          TEXT NOT NULL DEFAULT '',
    outcome         TEXT CHECK (outcome IN ('failed', 'interrupted')),
    started_at      TEXT NOT NULL,
    UNIQUE (session_id, tool_use_id)
) STRICT;

CREATE INDEX agent_runs_agent ON agent_runs (session_id, agent_id);

-- The end of each subagent. It is a table of its own because the end may
-- arrive before agent_runs knows the agent_id. NULL tokens are unknown.
CREATE TABLE agent_ends (
    session_id    TEXT NOT NULL REFERENCES sessions (id) ON DELETE RESTRICT,
    project_id    TEXT NOT NULL CHECK (project_id <> ''),
    scope         TEXT NOT NULL CHECK (scope <> ''),
    agent_id      TEXT NOT NULL CHECK (agent_id <> ''),
    model         TEXT NOT NULL DEFAULT '',
    ended_at      TEXT,                          -- NULL again while it is resumed
    input_tokens  INTEGER,
    output_tokens INTEGER,
    PRIMARY KEY (session_id, agent_id)
) STRICT;

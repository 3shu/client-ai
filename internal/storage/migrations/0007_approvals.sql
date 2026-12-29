-- The commands a person approved for good in a repository. They are exact, and
-- they go away with the project: another repository may take its identifier.

CREATE TABLE approvals (
    scope      TEXT NOT NULL CHECK (scope <> ''),
    project_id TEXT NOT NULL CHECK (project_id <> ''),
    command    TEXT NOT NULL CHECK (json_valid(command)), -- the tool and its input
    created_at TEXT NOT NULL,
    PRIMARY KEY (scope, project_id, command)
) STRICT;

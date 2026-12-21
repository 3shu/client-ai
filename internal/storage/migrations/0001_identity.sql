-- Identity tables: organizations, projects and their dependencies.
-- The YAML files under ~/.client-ai are the source of truth; these rows are
-- a copy for queries and foreign keys. A NULL organization_id means the
-- personal scope, never global access.

CREATE TABLE organizations (
    id   TEXT NOT NULL PRIMARY KEY CHECK (id <> '' AND id <> 'personal'),
    name TEXT NOT NULL DEFAULT ''
) STRICT;

CREATE TABLE projects (
    id              TEXT NOT NULL PRIMARY KEY CHECK (id <> ''),
    organization_id TEXT REFERENCES organizations (id) ON DELETE RESTRICT,
    path            TEXT NOT NULL UNIQUE CHECK (path <> ''),
    remote          TEXT NOT NULL DEFAULT ''
) STRICT;

CREATE INDEX projects_organization ON projects (organization_id);

CREATE TABLE project_dependencies (
    project_id TEXT NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    depends_on TEXT NOT NULL REFERENCES projects (id) ON DELETE RESTRICT,
    PRIMARY KEY (project_id, depends_on),
    CHECK (project_id <> depends_on)
) STRICT;

CREATE INDEX project_dependencies_target ON project_dependencies (depends_on);

-- A project may only depend on projects of its own scope. A missing
-- project is left to the foreign key, which reports it more clearly.
CREATE TRIGGER project_dependencies_same_scope
BEFORE INSERT ON project_dependencies
WHEN EXISTS (SELECT 1 FROM projects WHERE id = NEW.depends_on)
     AND (SELECT organization_id FROM projects WHERE id = NEW.project_id)
     IS NOT (SELECT organization_id FROM projects WHERE id = NEW.depends_on)
BEGIN
    SELECT RAISE(ABORT, 'project_dependencies: both projects must belong to the same scope');
END;

-- Moving a project to another scope must not leave cross-scope dependencies.
CREATE TRIGGER projects_scope_change
BEFORE UPDATE OF organization_id ON projects
WHEN NEW.organization_id IS NOT OLD.organization_id
     AND EXISTS (SELECT 1 FROM project_dependencies
                 WHERE project_id = NEW.id OR depends_on = NEW.id)
BEGIN
    SELECT RAISE(ABORT, 'projects: cannot change the scope of a project with dependencies');
END;

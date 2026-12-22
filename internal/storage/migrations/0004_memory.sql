-- Memories. Claude proposes candidates and a person confirms them; only the
-- confirmed ones reach other sessions of the same project and scope. There
-- is no foreign key to projects: see 0002.

CREATE TABLE memory_entries (
    id         INTEGER PRIMARY KEY AUTOINCREMENT, -- a removed number is never used again
    scope      TEXT NOT NULL CHECK (scope <> ''),
    project_id TEXT NOT NULL CHECK (project_id <> ''),
    kind       TEXT NOT NULL CHECK (kind IN ('regla', 'decision', 'arquitectura')),
    text       TEXT NOT NULL CHECK (text <> ''),
    key        TEXT NOT NULL,                      -- the text without case or accents, to find repeated ones
    state      TEXT NOT NULL CHECK (state IN ('candidate', 'confirmed', 'rejected', 'replaced')),
    origin     TEXT NOT NULL CHECK (origin IN ('claude', 'person')),
    session_id TEXT REFERENCES sessions (id) ON DELETE RESTRICT,
    replaces   INTEGER REFERENCES memory_entries (id) ON DELETE SET NULL,
    created_at TEXT NOT NULL,
    decided_at TEXT
) STRICT;

-- A text that was rejected is not asked again; one that was replaced may
-- come back.
CREATE UNIQUE INDEX memory_entries_key ON memory_entries (scope, project_id, key) WHERE state <> 'replaced';
CREATE INDEX memory_entries_replaces ON memory_entries (replaces);

CREATE TRIGGER memory_entries_replaces_own BEFORE INSERT ON memory_entries
WHEN NEW.replaces IS NOT NULL AND NOT EXISTS (
    SELECT 1 FROM memory_entries WHERE id = NEW.replaces AND scope = NEW.scope AND project_id = NEW.project_id)
BEGIN
    SELECT RAISE(ABORT, 'memory_entries: a memory can only replace one of its project and scope');
END;

CREATE TRIGGER memory_entries_replaces_own_update BEFORE UPDATE OF replaces ON memory_entries
WHEN NEW.replaces IS NOT NULL AND NOT EXISTS (
    SELECT 1 FROM memory_entries WHERE id = NEW.replaces AND scope = NEW.scope AND project_id = NEW.project_id)
BEGIN
    SELECT RAISE(ABORT, 'memory_entries: a memory can only replace one of its project and scope');
END;

CREATE TRIGGER memory_entries_stay BEFORE UPDATE OF scope, project_id ON memory_entries
BEGIN
    SELECT RAISE(ABORT, 'memory_entries: a memory cannot change its project or scope');
END;

CREATE VIRTUAL TABLE memory_fts USING fts5 (text, content = 'memory_entries', content_rowid = 'id', tokenize = 'unicode61 remove_diacritics 2');

CREATE TRIGGER memory_fts_insert AFTER INSERT ON memory_entries
BEGIN
    INSERT INTO memory_fts (rowid, text) VALUES (NEW.id, NEW.text);
END;

CREATE TRIGGER memory_fts_delete AFTER DELETE ON memory_entries
BEGIN
    INSERT INTO memory_fts (memory_fts, rowid, text) VALUES ('delete', OLD.id, OLD.text);
END;

CREATE TRIGGER memory_fts_update AFTER UPDATE OF text ON memory_entries
BEGIN
    INSERT INTO memory_fts (memory_fts, rowid, text) VALUES ('delete', OLD.id, OLD.text);
    INSERT INTO memory_fts (rowid, text) VALUES (NEW.id, NEW.text);
END;

CREATE TABLE IF NOT EXISTS profiles (
    id               INTEGER PRIMARY KEY,
    name             TEXT     NOT NULL,
    years_experience INTEGER  NOT NULL,
    minutes_per_day  INTEGER  NOT NULL,
    goal_kind        TEXT     NOT NULL,
    goal_template    TEXT     NOT NULL DEFAULT '',
    goal_description TEXT     NOT NULL DEFAULT '',
    created_at       DATETIME NOT NULL,
    updated_at       DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS profile_skills (
    profile_id INTEGER NOT NULL REFERENCES profiles (id) ON DELETE CASCADE,
    skill      TEXT    NOT NULL,
    level      INTEGER NOT NULL CHECK (level BETWEEN 1 AND 5),
    years      REAL    NOT NULL DEFAULT 0,
    PRIMARY KEY (profile_id, skill)
);

CREATE TABLE IF NOT EXISTS gap_edits (
    profile_id INTEGER NOT NULL REFERENCES profiles (id) ON DELETE CASCADE,
    skill      TEXT    NOT NULL,
    action     TEXT    NOT NULL CHECK (action IN ('add', 'remove')),
    level      INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (profile_id, skill)
);

CREATE TABLE IF NOT EXISTS project_skills (
    profile_id INTEGER NOT NULL REFERENCES profiles (id) ON DELETE CASCADE,
    skill      TEXT    NOT NULL,
    level      INTEGER NOT NULL,
    reason     TEXT    NOT NULL DEFAULT '',
    PRIMARY KEY (profile_id, skill)
);

CREATE TABLE IF NOT EXISTS step_progress (
    profile_id INTEGER  NOT NULL REFERENCES profiles (id) ON DELETE CASCADE,
    step_id    TEXT     NOT NULL,
    status     TEXT     NOT NULL CHECK (status IN ('todo', 'done', 'skipped')),
    minutes    INTEGER  NOT NULL DEFAULT 0,
    updated_at DATETIME NOT NULL,
    PRIMARY KEY (profile_id, step_id)
);

CREATE TABLE IF NOT EXISTS agent_advice (
    profile_id INTEGER PRIMARY KEY REFERENCES profiles (id) ON DELETE CASCADE,
    body       TEXT    NOT NULL
);

CREATE TABLE IF NOT EXISTS plan_changes (
    id         INTEGER PRIMARY KEY,
    profile_id INTEGER  NOT NULL REFERENCES profiles (id) ON DELETE CASCADE,
    body       TEXT     NOT NULL,
    created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS agent_events (
    id          INTEGER PRIMARY KEY,
    profile_id  INTEGER  NOT NULL REFERENCES profiles (id) ON DELETE CASCADE,
    op          TEXT     NOT NULL,
    source      TEXT     NOT NULL,
    reason      TEXT     NOT NULL DEFAULT '',
    duration_ms INTEGER  NOT NULL,
    created_at  DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS debates (
    id             INTEGER PRIMARY KEY,
    profile_id     INTEGER  NOT NULL REFERENCES profiles (id) ON DELETE CASCADE,
    message        TEXT     NOT NULL,
    stance         TEXT     NOT NULL,
    reply          TEXT     NOT NULL,
    proposed_order TEXT     NOT NULL DEFAULT '[]',
    source         TEXT     NOT NULL,
    reason         TEXT     NOT NULL DEFAULT '',
    applied        INTEGER  NOT NULL DEFAULT 0,
    created_at     DATETIME NOT NULL
);

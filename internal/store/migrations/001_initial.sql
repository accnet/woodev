-- WooDev SQLite Schema v1 (aligned with docs/architecture/data-model.md)

CREATE TABLE IF NOT EXISTS settings (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS runtimes (
    id              TEXT PRIMARY KEY,
    php_version     TEXT NOT NULL,
    profile         TEXT NOT NULL DEFAULT 'standard',
    image_tag       TEXT NOT NULL,
    dockerfile_hash TEXT NOT NULL,
    is_default      INTEGER NOT NULL DEFAULT 0,
    config_json     TEXT NOT NULL DEFAULT '{}',
    status          TEXT NOT NULL DEFAULT 'pending',
    created_at      TEXT NOT NULL,
    updated_at      TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS sites (
    id             TEXT PRIMARY KEY,
    slug           TEXT NOT NULL UNIQUE,
    name           TEXT NOT NULL,
    domain         TEXT NOT NULL UNIQUE,
    kind           TEXT NOT NULL DEFAULT 'wp',
    runtime_id     TEXT NOT NULL REFERENCES runtimes(id) ON DELETE RESTRICT,
    uid            INTEGER NOT NULL UNIQUE,
    db_name        TEXT NOT NULL UNIQUE,
    db_user        TEXT NOT NULL UNIQUE,
    redis_db       INTEGER NOT NULL UNIQUE,
    enabled        INTEGER NOT NULL DEFAULT 1,
    https_enabled  INTEGER NOT NULL DEFAULT 0,
    xdebug_enabled INTEGER NOT NULL DEFAULT 0,
    redis_enabled  INTEGER NOT NULL DEFAULT 0,
    wp_version     TEXT NOT NULL DEFAULT '',
    wp_env_type    TEXT NOT NULL DEFAULT 'local',
    lifecycle      TEXT NOT NULL DEFAULT 'provisioning',
    last_error     TEXT NOT NULL DEFAULT '',
    created_at     TEXT NOT NULL,
    updated_at     TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS site_secrets (
    site_id    TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
    kind       TEXT NOT NULL,
    value      TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (site_id, kind)
);

CREATE TABLE IF NOT EXISTS allocations (
    kind         TEXT NOT NULL,
    value        INTEGER NOT NULL,
    owner_type   TEXT NOT NULL,
    owner_id     TEXT NOT NULL,
    state        TEXT NOT NULL DEFAULT 'active',
    allocated_at TEXT NOT NULL,
    PRIMARY KEY (kind, value)
);

CREATE TABLE IF NOT EXISTS mounts (
    id          TEXT PRIMARY KEY,
    host_path   TEXT NOT NULL UNIQUE,
    kind        TEXT NOT NULL,
    mode        TEXT NOT NULL DEFAULT 'ro',
    acl_applied INTEGER NOT NULL DEFAULT 0,
    created_at  TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS site_mounts (
    site_id    TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
    mount_id   TEXT NOT NULL REFERENCES mounts(id) ON DELETE RESTRICT,
    target_rel TEXT NOT NULL,
    PRIMARY KEY (site_id, mount_id),
    UNIQUE (site_id, target_rel)
);

CREATE TABLE IF NOT EXISTS jobs (
    id            TEXT PRIMARY KEY,
    type          TEXT NOT NULL,
    target_type   TEXT NOT NULL DEFAULT '',
    target_id     TEXT NOT NULL DEFAULT '',
    status        TEXT NOT NULL,
    locks_json    TEXT NOT NULL DEFAULT '[]',
    params_json   TEXT NOT NULL DEFAULT '{}',
    progress_pct  INTEGER NOT NULL DEFAULT 0,
    error_code    TEXT NOT NULL DEFAULT '',
    error_message TEXT NOT NULL DEFAULT '',
    created_at    TEXT NOT NULL,
    started_at    TEXT NOT NULL DEFAULT '',
    finished_at   TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_jobs_status ON jobs(status);
CREATE INDEX IF NOT EXISTS idx_jobs_created_at ON jobs(created_at DESC);

CREATE TABLE IF NOT EXISTS job_steps (
    job_id        TEXT NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
    seq           INTEGER NOT NULL,
    name          TEXT NOT NULL,
    weight        INTEGER NOT NULL DEFAULT 1,
    resumable     INTEGER NOT NULL DEFAULT 1,
    status        TEXT NOT NULL DEFAULT 'pending',
    output        TEXT NOT NULL DEFAULT '',
    error_message TEXT NOT NULL DEFAULT '',
    started_at    TEXT NOT NULL DEFAULT '',
    finished_at   TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (job_id, seq)
);

CREATE TABLE IF NOT EXISTS activity (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    job_id      TEXT REFERENCES jobs(id) ON DELETE SET NULL,
    actor       TEXT NOT NULL DEFAULT 'daemon',
    action      TEXT NOT NULL,
    target_type TEXT NOT NULL DEFAULT '',
    target_id   TEXT NOT NULL DEFAULT '',
    level       TEXT NOT NULL DEFAULT 'info',
    summary     TEXT NOT NULL,
    created_at  TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_activity_created_at ON activity(created_at DESC);

CREATE TABLE IF NOT EXISTS backups (
    id            TEXT PRIMARY KEY,
    site_id       TEXT REFERENCES sites(id) ON DELETE SET NULL,
    site_slug     TEXT NOT NULL,
    kind          TEXT NOT NULL,
    file_path     TEXT NOT NULL,
    size_bytes    INTEGER NOT NULL DEFAULT 0,
    sha256        TEXT NOT NULL DEFAULT '',
    manifest_json TEXT NOT NULL DEFAULT '{}',
    verified      INTEGER NOT NULL DEFAULT 0,
    created_at    TEXT NOT NULL
);

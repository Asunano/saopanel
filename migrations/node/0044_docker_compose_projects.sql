-- P11: one row per Compose project the panel stores. The default project dir is
-- derived from <root>/docker/compose/<project>, but a user may choose another
-- absolute directory. Persisting the mapping is what lets file, list, up, down,
-- logs and backup find the project after an agent restart; guessing the default
-- would silently edit the wrong file.
--
-- source is 'default' or 'custom'. created_at is unix seconds. A project name is
-- the primary key (NormalizeProject bounds it before it reaches this table) and
-- two projects may not share a directory.
CREATE TABLE IF NOT EXISTS sp_docker_compose_projects (
    project     TEXT PRIMARY KEY,
    project_dir TEXT NOT NULL,
    source      TEXT NOT NULL DEFAULT 'default',
    created_at  INTEGER NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_sp_docker_compose_projects_dir
    ON sp_docker_compose_projects(project_dir);

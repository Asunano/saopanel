-- 0034_metrics_alerts: durable host metric history and threshold alerts.
--
-- Samples are 60s points retained for seven days. Network values are
-- bytes/second; memory and disk keep both numerator and denominator so the UI
-- can render a percentage without guessing. Alert and notification rows are
-- deliberately independent of a live rule so history survives deletion.

CREATE TABLE IF NOT EXISTS sp_metrics_samples (
    node_id       TEXT    NOT NULL,
    ts            INTEGER NOT NULL,
    cpu           REAL    NOT NULL DEFAULT 0,
    mem_used_kb   INTEGER NOT NULL DEFAULT 0,
    mem_total_kb  INTEGER NOT NULL DEFAULT 0,
    disk_used_kb  INTEGER NOT NULL DEFAULT 0,
    disk_total_kb INTEGER NOT NULL DEFAULT 0,
    load1         REAL    NOT NULL DEFAULT 0,
    load5         REAL    NOT NULL DEFAULT 0,
    load15        REAL    NOT NULL DEFAULT 0,
    net_rx        REAL    NOT NULL DEFAULT 0,
    net_tx        REAL    NOT NULL DEFAULT 0,
    PRIMARY KEY (node_id, ts)
) WITHOUT ROWID;

CREATE INDEX IF NOT EXISTS sp_metrics_samples_ts
    ON sp_metrics_samples(ts);

CREATE TABLE IF NOT EXISTS sp_alert_rules (
    id           TEXT    PRIMARY KEY,
    name         TEXT    NOT NULL,
    node_id      TEXT    NOT NULL DEFAULT '',
    metric       TEXT    NOT NULL,
    operator     TEXT    NOT NULL,
    threshold    REAL    NOT NULL,
    duration_sec INTEGER NOT NULL DEFAULT 0,
    severity     TEXT    NOT NULL DEFAULT 'warning',
    channel_ids  TEXT    NOT NULL DEFAULT '[]',
    enabled      INTEGER NOT NULL DEFAULT 1,
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS sp_alert_rules_enabled
    ON sp_alert_rules(enabled, name);

CREATE TABLE IF NOT EXISTS sp_alert_events (
    id              TEXT    PRIMARY KEY,
    rule_id         TEXT    NOT NULL,
    rule_name       TEXT    NOT NULL,
    node_id         TEXT    NOT NULL,
    metric          TEXT    NOT NULL,
    operator        TEXT    NOT NULL,
    threshold       REAL    NOT NULL DEFAULT 0,
    value           REAL    NOT NULL DEFAULT 0,
    severity        TEXT    NOT NULL DEFAULT 'warning',
    status          TEXT    NOT NULL DEFAULT 'firing',
    message         TEXT    NOT NULL DEFAULT '',
    started_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL,
    acknowledged_at INTEGER NOT NULL DEFAULT 0,
    closed_at       INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS sp_alert_events_status
    ON sp_alert_events(status, started_at DESC);

CREATE INDEX IF NOT EXISTS sp_alert_events_rule_node
    ON sp_alert_events(rule_id, node_id, status);

CREATE TABLE IF NOT EXISTS sp_notification_channels (
    id         TEXT    PRIMARY KEY,
    name       TEXT    NOT NULL,
    kind       TEXT    NOT NULL DEFAULT 'webhook',
    url        TEXT    NOT NULL,
    enabled    INTEGER NOT NULL DEFAULT 1,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

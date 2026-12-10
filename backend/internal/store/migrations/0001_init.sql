CREATE TABLE incidents (
    id                bigserial PRIMARY KEY,
    alert_fingerprint text        NOT NULL,
    alertname         text        NOT NULL,
    service_name      text        NOT NULL DEFAULT '',
    severity          text        NOT NULL DEFAULT '',
    title             text        NOT NULL,
    labels            jsonb       NOT NULL DEFAULT '{}',
    status            text        NOT NULL DEFAULT 'open' CHECK (status IN ('open','mitigated','resolved')),
    phase             text        NOT NULL DEFAULT 'detect' CHECK (phase IN ('detect','diagnose','mitigate','review')),
    alert_starts_at   timestamptz NOT NULL,
    opened_at         timestamptz NOT NULL DEFAULT now(),
    impact_start      timestamptz,
    diagnosed_at      timestamptz,
    mitigated_at      timestamptz,
    resolved_at       timestamptz,
    root_cause        text        NOT NULL DEFAULT '',
    root_cause_by     text        NOT NULL DEFAULT ''
);
-- At most one unresolved incident per alert.
CREATE UNIQUE INDEX incidents_open_alert ON incidents (alert_fingerprint) WHERE status <> 'resolved';

CREATE TABLE timeline_events (
    id          bigserial PRIMARY KEY,
    incident_id bigint      NOT NULL REFERENCES incidents(id),
    at          timestamptz NOT NULL DEFAULT now(),
    kind        text        NOT NULL,
    actor       text        NOT NULL DEFAULT '',
    summary     text        NOT NULL,
    data        jsonb       NOT NULL DEFAULT '{}'
);
CREATE INDEX timeline_events_incident ON timeline_events (incident_id, at);

CREATE TABLE incident_roles (
    incident_id bigint      NOT NULL REFERENCES incidents(id),
    role        text        NOT NULL CHECK (role IN ('incident_commander','responder','communications')),
    holder      text        NOT NULL,
    assigned_at timestamptz NOT NULL DEFAULT now(),
    assigned_by text        NOT NULL DEFAULT '',
    PRIMARY KEY (incident_id, role)
);

CREATE TABLE audit_log (
    id           bigserial PRIMARY KEY,
    at           timestamptz NOT NULL,
    actor        text        NOT NULL,
    action       text        NOT NULL,
    target       text        NOT NULL,
    params       jsonb       NOT NULL DEFAULT '{}',
    effect       text        NOT NULL DEFAULT '',
    blast_radius text        NOT NULL DEFAULT '',
    outcome      text        NOT NULL CHECK (outcome IN ('requested','succeeded','failed')),
    error        text        NOT NULL DEFAULT '',
    incident_id  bigint      REFERENCES incidents(id),
    prev_hash    text        NOT NULL,
    hash         text        NOT NULL UNIQUE
);

-- The audit log is append-only: reject UPDATE, DELETE and TRUNCATE.
CREATE FUNCTION audit_log_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'audit_log is append-only (% rejected)', TG_OP;
END;
$$;
CREATE TRIGGER audit_log_no_update BEFORE UPDATE OR DELETE ON audit_log
    FOR EACH ROW EXECUTE FUNCTION audit_log_append_only();
CREATE TRIGGER audit_log_no_truncate BEFORE TRUNCATE ON audit_log
    FOR EACH STATEMENT EXECUTE FUNCTION audit_log_append_only();

CREATE TABLE changes (
    id           bigserial PRIMARY KEY,
    at           timestamptz NOT NULL,
    kind         text        NOT NULL,
    service_name text        NOT NULL DEFAULT '',
    summary      text        NOT NULL,
    source       text        NOT NULL DEFAULT '',
    data         jsonb       NOT NULL DEFAULT '{}'
);
CREATE INDEX changes_at ON changes (at);

CREATE TABLE reviews (
    incident_id bigint      PRIMARY KEY REFERENCES incidents(id),
    markdown    text        NOT NULL,
    updated_at  timestamptz NOT NULL DEFAULT now(),
    updated_by  text        NOT NULL DEFAULT ''
);

CREATE TABLE study_sessions (
    id            bigserial PRIMARY KEY,
    participant   text        NOT NULL,
    scenario      text        NOT NULL,
    tool          text        NOT NULL CHECK (tool IN ('pagerlane','grafana')),
    task_position int         NOT NULL,
    incident_id   bigint      REFERENCES incidents(id),
    created_at    timestamptz NOT NULL DEFAULT now(),
    started_at    timestamptz,
    submitted_at  timestamptz,
    answer        text        NOT NULL DEFAULT '',
    duration_ms   bigint
);

-- One save is one revision. Sensitive fields are represented only by their names.
CREATE TABLE IF NOT EXISTS panel_setting_revisions (
    id BIGSERIAL PRIMARY KEY,
    actor TEXT NOT NULL,
    changed_at BIGINT NOT NULL,
    restored_from BIGINT,
    fields TEXT NOT NULL,
    snapshot TEXT NOT NULL,
    changes TEXT NOT NULL
);

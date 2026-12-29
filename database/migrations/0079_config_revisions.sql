-- Keep Xray JSON separate from the public audit feed. Never store general settings.
CREATE TABLE IF NOT EXISTS config_revisions (
    id BIGSERIAL PRIMARY KEY,
    profile_id INTEGER REFERENCES xray_core_config_profiles(id) ON DELETE CASCADE,
    changed_at BIGINT NOT NULL,
    actor TEXT NOT NULL,
    restored_from BIGINT,
    previous TEXT NOT NULL,
    replacement TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS config_revisions_target ON config_revisions (profile_id, id DESC);

CREATE OR REPLACE FUNCTION sharx_record_config_revision() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    target INTEGER;
    prior TEXT;
    next_config TEXT;
BEGIN
    IF TG_TABLE_NAME = 'settings' THEN
        -- The installation creates a placeholder before seeding the actual template.
        IF btrim(OLD.value) IN ('', '{}') THEN RETURN NEW; END IF;
        prior := OLD.value;
        next_config := NEW.value;
    ELSE
        target := NEW.id;
        prior := OLD.config_json;
        next_config := NEW.config_json;
    END IF;
    IF prior IS NULL OR next_config IS NULL OR prior = next_config THEN RETURN NEW; END IF;
    INSERT INTO config_revisions(profile_id, changed_at, actor, restored_from, previous, replacement)
    VALUES (target, (EXTRACT(EPOCH FROM clock_timestamp()) * 1000)::BIGINT,
        COALESCE(NULLIF(current_setting('sharx.change_actor', true), ''), 'system'),
        NULLIF(current_setting('sharx.restored_from', true), '')::BIGINT, prior, next_config);
    DELETE FROM config_revisions WHERE id IN (
        SELECT id FROM config_revisions WHERE profile_id IS NOT DISTINCT FROM target
        ORDER BY id DESC OFFSET 30
    );
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS sharx_profile_revision ON xray_core_config_profiles;
CREATE TRIGGER sharx_profile_revision AFTER UPDATE OF config_json ON xray_core_config_profiles
FOR EACH ROW WHEN (OLD.config_json IS DISTINCT FROM NEW.config_json)
EXECUTE FUNCTION sharx_record_config_revision();
DROP TRIGGER IF EXISTS sharx_template_revision ON settings;
CREATE TRIGGER sharx_template_revision AFTER UPDATE OF value ON settings
FOR EACH ROW WHEN (OLD.key = 'xrayTemplateConfig' AND NEW.key = 'xrayTemplateConfig' AND OLD.value IS DISTINCT FROM NEW.value)
EXECUTE FUNCTION sharx_record_config_revision();

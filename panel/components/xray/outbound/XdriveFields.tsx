"use client";

import { CoreVersionHint } from "@/components/xray/outbound/CoreVersionHint";
import { Field, FieldGrid, JsonArea, NumberField, SelectField, TextField, type Tr } from "@/components/xray/configurator/fields";
import { getPath, setPath, strAt, type Path, type Rec } from "@/lib/jsonPath";
import {
  XDRIVE_NUMERIC_FIELDS,
  XDRIVE_SERVICES,
  XDRIVE_TEMPLATE_EXAMPLE,
  defaultXdriveSettings,
  describeXdriveIssue,
  validateXdriveSettings,
  type XdriveService,
} from "@/lib/xrayXdrive";

const DRIVE_SECRET_LABELS = ["ClientID", "ClientSecret", "RefreshToken"];

/** `streamSettings.xdriveSettings` for network "xdrive" (Xray >= 26.9.30). */
export function XdriveFields({
  settings,
  readOnly,
  tr,
  onChange,
}: {
  settings: Rec;
  readOnly: boolean;
  tr: Tr;
  onChange: (value: Rec) => void;
}) {
  const set = (path: Path, value: unknown) => onChange(setPath(settings, path, value));
  const service = strAt(settings, ["service"], "Google Drive");
  const secrets = Array.isArray(settings.secrets) ? settings.secrets.map((s) => (typeof s === "string" ? s : "")) : [];
  const secretLabels = service === "s3" ? ["AccessKeyID", "SecretAccessKey", "SessionToken (optional)"] : DRIVE_SECRET_LABELS;
  const issues = validateXdriveSettings(settings);

  const changeService = (next: string) => {
    const d = defaultXdriveSettings(next as XdriveService);
    const driveAlias = [service, next].every(s => s === "Google Drive" || s === "google-drive");
    onChange({ ...settings, service: next, secrets: driveAlias ? settings.secrets : d.secrets, template: d.template, s3: d.s3 });
  };

  return (
    <div className="space-y-3">
      <CoreVersionHint feature={service === "s3" ? "xdriveS3" : service === "google-drive" || settings.xmux ? "xdriveXmux" : "xdrive"} tr={tr} />
      <FieldGrid>
        <Field label="service" hint={tr("xdService", "Storage backend that carries the traffic.")}>
          <SelectField
            value={service}
            disabled={readOnly}
            onChange={changeService}
            options={XDRIVE_SERVICES.map((v) => ({ value: v }))}
          />
        </Field>
        <Field label="remoteFolder" hint={tr("xdFolder", "Folder on the storage; client and server must use the same one.")}>
          <TextField mono value={strAt(settings, ["remoteFolder"])} disabled={readOnly} placeholder="xray" onChange={(v) => set(["remoteFolder"], v)} />
        </Field>
      </FieldGrid>

      {service === "Google Drive" || service === "google-drive" || service === "s3" ? (
        <FieldGrid>
          {secretLabels.map((label, i) => (
            <Field key={label} label={`secrets[${i}] — ${label}`} wide={i === 2}>
              <TextField
                mono
                value={secrets[i] ?? ""}
                disabled={readOnly}
                onChange={(v) => {
                  const next = secretLabels.map((_, n) => secrets[n] ?? "");
                  next[i] = v;
                  if (service === "s3" && !next[2]) next.pop();
                  set(["secrets"], next);
                }}
              />
            </Field>
          ))}
        </FieldGrid>
      ) : null}

      {service === "s3" && (
        <FieldGrid>
          {["endpoint", "region", "bucket"].map((key) => (
            <Field label={key} key={key}>
              <TextField mono value={strAt(settings, ["s3", key])} disabled={readOnly} onChange={(v) => set(["s3", key], v)} />
            </Field>
          ))}
          <Field label="pathStyle">
            <SelectField value={String(getPath(settings, ["s3", "pathStyle"]) ?? true)} disabled={readOnly}
              options={[{ value: "true" }, { value: "false" }]} onChange={(v) => set(["s3", "pathStyle"], v === "true")} />
          </Field>
        </FieldGrid>
      )}

      {service === "template" ? (
        <Field
          label="template"
          wide
          hint={tr("xdTemplate", "put / get / delete / list operations plus auth (none, static, basic, oauth2). URLs may use {folder}, {name}, {secret0}…")}
        >
          <JsonArea objectOnly value={getPath(settings, ["template"]) ?? XDRIVE_TEMPLATE_EXAMPLE} disabled={readOnly} rows={12} onCommit={(v) => set(["template"], v)} />
        </Field>
      ) : null}

      <details>
        <summary className="cursor-pointer text-xs font-medium text-[var(--accent)]">{tr("xdTuning", "Tuning (optional, 0 = default)")}</summary>
        <div className="mt-2">
          <FieldGrid>
            {XDRIVE_NUMERIC_FIELDS.map(({ key, def }) => (
              <Field key={key} label={key} hint={`${tr("xdDefault", "Default")}: ${def}`}>
                <NumberField value={getPath(settings, [key])} min={0} disabled={readOnly} onChange={(v) => set([key], v)} />
              </Field>
            ))}
            <Field label="xmux" wide>
              <JsonArea objectOnly value={settings.xmux} disabled={readOnly} placeholder='{"maxConnections": 4}' onCommit={(v) => set(["xmux"], v)} />
            </Field>
          </FieldGrid>
        </div>
      </details>

      {issues.length > 0 ? (
        <ul className="space-y-0.5 text-[11px] text-amber-400">
          {issues.map((i, k) => (
            <li key={k}>{describeXdriveIssue(i)}</li>
          ))}
        </ul>
      ) : null}
    </div>
  );
}

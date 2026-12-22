"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { ChevronDown } from "lucide-react";
import {
  normalizeScope,
  sameScope,
  scopeLabel,
  toggleScope,
  type RelayInboundOption,
} from "./model";

const COMMIT_DELAY_MS = 450;

/** Multi-select relay inbound scope with a debounced commit (empty = all inbounds). */
export function MeshRelayScopeSelect({
  scope,
  available,
  allLabel,
  ariaLabel,
  className = "",
  disabled = false,
  onCommit,
}: {
  scope?: number[] | null;
  available: RelayInboundOption[];
  allLabel: string;
  ariaLabel: string;
  className?: string;
  disabled?: boolean;
  onCommit: (scope: number[]) => Promise<boolean | void> | boolean | void;
}) {
  const rootRef = useRef<HTMLDivElement>(null);
  const scopeRef = useRef(scope);
  scopeRef.current = scope;
  const onCommitRef = useRef(onCommit);
  onCommitRef.current = onCommit;

  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState<number[]>(() => normalizeScope(scope));
  const draftRef = useRef(draft);
  draftRef.current = draft;
  const dirtyRef = useRef(false);
  const savingRef = useRef(false);
  const [saving, setSaving] = useState(false);
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  // Follow server state unless there are uncommitted local edits.
  useEffect(() => {
    if (dirtyRef.current || savingRef.current || open) return;
    setDraft(normalizeScope(scope));
  }, [scope, open]);

  const commit = useCallback(async (next: number[]) => {
    if (timerRef.current) {
      clearTimeout(timerRef.current);
      timerRef.current = null;
    }
    dirtyRef.current = false;
    const target = normalizeScope(next);
    if (sameScope(target, scopeRef.current)) {
      setDraft(normalizeScope(scopeRef.current));
      return;
    }
    savingRef.current = true;
    setSaving(true);
    try {
      const ok = await onCommitRef.current(target);
      if (ok === false) setDraft(normalizeScope(scopeRef.current));
      else setDraft(target);
    } catch {
      setDraft(normalizeScope(scopeRef.current));
    } finally {
      savingRef.current = false;
      setSaving(false);
    }
  }, []);

  const close = useCallback(() => {
    setOpen(false);
    if (timerRef.current) {
      clearTimeout(timerRef.current);
      timerRef.current = null;
    }
    if (dirtyRef.current) void commit(draftRef.current);
  }, [commit]);

  const schedule = (next: number[]) => {
    const target = normalizeScope(next);
    setDraft(target);
    draftRef.current = target;
    dirtyRef.current = true;
    if (timerRef.current) clearTimeout(timerRef.current);
    timerRef.current = setTimeout(() => {
      timerRef.current = null;
      void commit(target);
    }, COMMIT_DELAY_MS);
  };

  const pickAll = () => {
    setOpen(false);
    void commit([]);
  };

  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (rootRef.current && !rootRef.current.contains(e.target as Node))
        close();
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") close();
    };
    document.addEventListener("mousedown", onDown, true);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDown, true);
      document.removeEventListener("keydown", onKey);
    };
  }, [open, close]);

  useEffect(
    () => () => {
      if (timerRef.current) {
        clearTimeout(timerRef.current);
        timerRef.current = null;
        if (dirtyRef.current) {
          dirtyRef.current = false;
          void onCommitRef.current(normalizeScope(draftRef.current));
        }
      }
    },
    [],
  );

  const blocked = disabled || saving;
  const optionClass = (selected: boolean) =>
    `flex w-full items-center rounded-lg border px-2.5 py-2 text-left text-sm transition-colors disabled:cursor-not-allowed disabled:opacity-60 ${
      selected
        ? "border-[var(--accent)] bg-[color-mix(in_oklab,var(--accent)_12%,transparent)] text-[var(--fg)] ring-1 ring-[var(--accent)]"
        : "border-transparent text-[var(--fg-muted)] hover:border-[var(--border)] hover:bg-[color-mix(in_oklab,var(--fg)_6%,transparent)] hover:text-[var(--fg)]"
    }`;

  return (
    <div ref={rootRef} className={`relative ${className}`}>
      <button
        type="button"
        aria-label={ariaLabel}
        aria-haspopup="listbox"
        aria-expanded={open}
        disabled={blocked}
        onClick={() => (open ? close() : setOpen(true))}
        className="relative flex h-10 w-full min-w-0 items-center rounded-xl border border-[var(--border)] bg-[var(--bg-elevated)] pl-3 pr-8 text-left text-sm text-[var(--fg)] shadow-sm outline-none transition-colors hover:border-[var(--border-strong)] focus:border-[var(--accent)] focus:ring-1 focus:ring-[var(--accent)] disabled:cursor-not-allowed disabled:opacity-60"
      >
        <span className="truncate">{scopeLabel(draft, allLabel)}</span>
        <ChevronDown
          className="pointer-events-none absolute right-2.5 top-1/2 size-4 -translate-y-1/2 text-[var(--fg-subtle)]"
          aria-hidden
        />
      </button>
      {open && (
        <div
          role="listbox"
          aria-multiselectable="true"
          aria-label={ariaLabel}
          className="absolute right-0 top-full z-50 mt-1 max-h-80 w-72 overflow-y-auto rounded-xl border border-[var(--border-strong)] bg-[var(--bg-elevated)] p-1.5 shadow-xl"
        >
          <button
            type="button"
            role="option"
            aria-selected={draft.length === 0}
            disabled={blocked}
            onClick={pickAll}
            className={optionClass(draft.length === 0)}
          >
            <span className="truncate">{allLabel}</span>
          </button>
          {available.map((ib) => {
            const selected = draft.includes(ib.id);
            return (
              <button
                key={ib.id}
                type="button"
                role="option"
                aria-selected={selected}
                disabled={blocked}
                onClick={() => schedule(toggleScope(draftRef.current, ib.id))}
                className={optionClass(selected)}
              >
                <span className="truncate">
                  {`${ib.remark || `#${ib.id}`} · ${ib.protocol} :${ib.port}`}
                </span>
              </button>
            );
          })}
        </div>
      )}
    </div>
  );
}

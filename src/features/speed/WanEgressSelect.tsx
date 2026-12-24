import { tr } from "../../i18n/index.ts";
import React, { useEffect, useRef, useState } from "react";
import {
  IconCheck as Check,
  IconChevronsUpDown as ChevronsUpDown,
} from "../../components/v5/KubaiIcons";
import type { WanLinkInfo } from "../../types/network";

export function WanEgressSelect({
  wanLinks,
  value,
  onChange,
  disabled,
  icon,
}: {
  wanLinks: WanLinkInfo[];
  value: string;
  onChange: (wanId: string) => void;
  disabled?: boolean;
  icon: React.ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const rootRef = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);

  const selected = wanLinks.find((w) => w.id === value) ?? wanLinks[0];
  const selectedTitle = selected ? `${selected.id} ${selected.label}` : tr("公网宽带");
  const selectedSub = selected ? `${selected.ipv4 || selected.iface} (${tr("直连")})` : "PPPoE";

  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (!rootRef.current?.contains(e.target as Node)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      setOpen(false);
      triggerRef.current?.focus();
    };
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onKey);
    };
  }, [open]);

  if (!selected) return null;

  return (
    <div ref={rootRef} className="relative w-full">
      <button
        ref={triggerRef}
        type="button"
        disabled={disabled}
        aria-label={tr("选择测速 WAN 出口，当前 {0}", selectedTitle)}
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
        className="group flex min-h-12 w-full min-w-0 items-center gap-3 rounded-[var(--u5-r-ctrl)] text-left transition focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--u5-blue)]/40 disabled:opacity-50 sm:ml-auto sm:w-fit sm:max-w-full sm:flex-row-reverse sm:text-right"
      >
        <span
          className={`flex h-10 w-10 shrink-0 items-center justify-center rounded-full border bg-[var(--u5-surface)] text-[var(--u5-ink-2)] transition ${
            open
              ? "border-[var(--u5-blue)] shadow-[0_0_0_3px_var(--u5-blue-soft)]"
              : "border-[var(--u5-border)] group-hover:border-[var(--u5-blue)]/55"
          }`}
        >
          {icon}
        </span>
        <span className="min-w-0 flex-1">
          <span className="flex min-w-0 items-center gap-1 text-[length:var(--u5-fs-md)] font-medium sm:justify-end">
            <span
              className={`truncate transition-colors ${
                open ? "text-[var(--u5-blue)]" : "text-[var(--u5-ink)] group-hover:text-[var(--u5-blue)]"
              }`}
            >
              {selectedTitle}
            </span>
            <ChevronsUpDown
              size={13}
              className={`shrink-0 transition-colors ${
                open ? "text-[var(--u5-blue)]" : "text-[var(--u5-ink-3)] group-hover:text-[var(--u5-blue)]"
              }`}
            />
          </span>
          <span className="u5-mono mt-0.5 block truncate text-[length:var(--u5-fs-sm)] text-[var(--u5-ink-3)]">
            {selectedSub}
          </span>
        </span>
      </button>

      {open && (
        <div
          role="group"
          aria-label={tr("WAN 测速出口")}
          className="absolute inset-x-0 top-full z-50 mt-2.5 flex min-w-[236px] flex-col overflow-hidden rounded-[var(--u5-r-panel)] border border-[var(--u5-hairline)] bg-[var(--u5-surface)] p-1.5 shadow-[var(--u5-shadow-modal)] sm:left-auto sm:right-0 sm:w-[256px]"
        >
          {wanLinks.map((wl) => {
            const active = wl.id === selected.id;
            return (
              <button
                key={wl.id}
                type="button"
                aria-pressed={active}
                onClick={() => {
                  onChange(wl.id);
                  setOpen(false);
                  triggerRef.current?.focus();
                }}
                className={`flex min-h-11 w-full items-center gap-2.5 rounded-[var(--u5-r-sm)] px-2.5 py-1.5 text-left transition ${
                  active ? "bg-[var(--u5-blue-soft)]" : "hover:bg-[var(--u5-hover)]"
                }`}
              >
                <span
                  aria-hidden="true"
                  className={`h-2 w-2 shrink-0 rounded-full ${
                    wl.online ? "bg-[var(--u5-ok)]" : "bg-[var(--u5-ink-3)] opacity-50"
                  }`}
                />
                <span className="min-w-0 flex-1">
                  <span className={`block truncate text-[length:var(--u5-fs-base)] font-medium ${active ? "text-[var(--u5-blue)]" : "text-[var(--u5-ink)]"}`}>
                    {wl.id} {wl.label}
                  </span>
                  <span className="u5-mono block truncate text-[length:var(--u5-fs-xs)] text-[var(--u5-ink-3)]">
                    {wl.ipv4 || wl.iface}
                  </span>
                </span>
                {active && <Check size={14} className="shrink-0 text-[var(--u5-blue)]" />}
              </button>
            );
          })}
        </div>
      )}
    </div>
  );
}

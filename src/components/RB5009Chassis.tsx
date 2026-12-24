import { useState } from "react";
import type { EthernetPort } from "../types/network";
import { tr } from "../i18n/index.ts";

export function isRB5009Router(model?: string, ports?: readonly { id: string }[]): boolean {
  if (model && model.toLowerCase().includes("rb5009")) return true;
  if (!ports) return false;
  return ports.length > 6 || ports.some((p) => /^(ether|sfp)/i.test(p.id));
}

function orderRB5009Ports(ports: EthernetPort[]): EthernetPort[] {
  const rank = (id: string) => {
    const up = id.toUpperCase();
    if (up.startsWith("SFP")) return 0;
    if (up.startsWith("ETHER")) {
      const n = Number.parseInt(up.slice(5), 10);
      if (Number.isFinite(n)) return n;
    }
    return 99;
  };
  return [...ports].sort((a, b) => rank(a.id) - rank(b.id));
}

function shortPortLabel(id: string): string {
  const up = id.toUpperCase();
  if (up.startsWith("SFP")) return "SFP+";
  if (up.startsWith("ETHER")) return `E${up.slice(5)}`;
  return up;
}

function portTone(port: EthernetPort): string {
  if (port.status === "up-2.5g") return "var(--u5-blue)";
  if (port.status === "up-1g") return "var(--u5-ok)";
  return "var(--u5-ink-3)";
}

export function RB5009MiniHero({ ports }: { ports: EthernetPort[] }) {
  const ordered = orderRB5009Ports(ports);
  return (
    <div className="flex w-full flex-col items-center gap-2">
      <img
        src="/rb5009-iso.png"
        alt="MikroTik RB5009UPr+S+IN"
        className="max-h-[96px] w-auto object-contain drop-shadow-sm"
      />
      {ordered.length > 0 && (
        <div
          className="flex items-center justify-center gap-1.5"
          aria-label={tr("RB5009 前面板网口")}
        >
          {ordered.map((port) => {
            const isUp = port.status !== "down";
            const isSfp = port.id.toUpperCase().startsWith("SFP");
            return (
              <span
                key={port.id}
                title={`${port.label || port.id}: ${isUp ? `${port.speedMbps || ""}M` : tr("断开")}`}
                className={`rounded-full transition-opacity ${isSfp ? "h-2 w-3" : "h-2 w-2"}`}
                style={{
                  backgroundColor: portTone(port),
                  opacity: isUp ? 1 : 0.3,
                }}
              />
            );
          })}
        </div>
      )}
    </div>
  );
}

export function RB5009Chassis({
  ports,
  activeId,
  tempC,
  powerW,
  onSelect,
}: {
  ports: EthernetPort[];
  activeId?: string;
  tempC?: number;
  powerW?: number;
  onSelect: (id: string) => void;
}) {
  const [view, setView] = useState<"front" | "iso">("front");
  const ordered = orderRB5009Ports(ports);

  return (
    <div
      className="flex w-full max-w-[720px] flex-col gap-3 rounded-[var(--u5-r-panel)] border border-[var(--u5-hairline)] bg-[var(--u5-subtle)] p-4"
      role="group"
      aria-label={tr("RB5009 前面板网口")}
    >
      <div className="flex flex-wrap items-center justify-between gap-2 text-[length:var(--u5-fs-xs)]">
        <span className="u5-mono font-semibold tracking-wider text-[var(--u5-ink-2)]">
          MIKROTIK RB5009UPr+S+IN
        </span>
        <div className="flex items-center gap-3">
          <span className="u5-mono flex items-center gap-3 text-[var(--u5-ink-3)]">
            {typeof tempC === "number" && <span>{tempC}°C</span>}
            {typeof powerW === "number" && <span>PoE {powerW.toFixed(1)}W</span>}
          </span>
          <button
            type="button"
            onClick={() => setView((v) => (v === "front" ? "iso" : "front"))}
            className="rounded-[var(--u5-r-ctrl)] border border-[var(--u5-hairline)] bg-[var(--u5-surface)] px-2 py-0.5 text-[length:var(--u5-fs-xs)] font-medium text-[var(--u5-ink-2)] hover:text-[var(--u5-blue)]"
          >
            {view === "front" ? tr("3D 视角") : tr("前面板")}
          </button>
        </div>
      </div>

      <div className="flex w-full items-center justify-center py-1">
        <img
          src={view === "front" ? "/rb5009-front.png" : "/rb5009-iso.png"}
          alt="MikroTik RB5009UPr+S+IN"
          className={
            view === "front"
              ? "max-h-[150px] w-full max-w-[660px] object-contain drop-shadow-sm"
              : "max-h-[190px] w-full max-w-[520px] object-contain drop-shadow-sm"
          }
        />
      </div>

      <div className="grid grid-cols-3 gap-2 sm:grid-cols-5 lg:grid-cols-9">
        {ordered.map((port) => {
          const isSelected = activeId?.toUpperCase() === port.id.toUpperCase();
          const isUp = port.status !== "down";
          const isSfp = port.id.toUpperCase().startsWith("SFP");
          const speedLabel = !isUp
            ? tr("断开")
            : port.speedMbps >= 10000
              ? "10G"
              : port.speedMbps >= 2500
                ? "2.5G"
                : port.speedMbps >= 1000
                  ? "1G"
                  : port.speedMbps > 0
                    ? `${port.speedMbps}M`
                    : "UP";

          return (
            <button
              key={port.id}
              type="button"
              onClick={() => onSelect(port.id)}
              aria-pressed={isSelected}
              aria-label={`${port.id} ${speedLabel}`}
              className={`flex flex-col items-center gap-1 rounded-[var(--u5-r-ctrl)] border px-1.5 py-2 text-center transition ${
                isSelected
                  ? "border-[var(--u5-blue)] bg-[var(--u5-selected)]"
                  : "border-[var(--u5-hairline)] bg-[var(--u5-surface)] hover:bg-[var(--u5-hover)]"
              }`}
            >
              <div className="flex w-full items-center justify-between px-0.5">
                <span className="u5-mono text-[length:var(--u5-fs-xs)] font-semibold text-[var(--u5-ink-2)]">
                  {shortPortLabel(port.id)}
                </span>
                <span
                  className="h-2 w-2 rounded-full"
                  style={{ backgroundColor: portTone(port), opacity: isUp ? 1 : 0.35 }}
                />
              </div>

              <svg
                viewBox={isSfp ? "0 0 36 24" : "0 0 30 24"}
                className={isSfp ? "h-5 w-8" : "h-5 w-7"}
                aria-hidden="true"
              >
                <rect
                  x="1"
                  y="1"
                  width={isSfp ? "34" : "28"}
                  height="22"
                  rx="2"
                  fill="none"
                  stroke={isUp ? portTone(port) : "var(--u5-ink-3)"}
                  strokeWidth="1.6"
                />
                {isSfp ? (
                  <rect
                    x="5"
                    y="6"
                    width="26"
                    height="12"
                    rx="1"
                    fill={isUp ? portTone(port) : "var(--u5-ink-3)"}
                    fillOpacity={isUp ? 0.25 : 0.12}
                  />
                ) : (
                  <>
                    <rect
                      x="5"
                      y="5"
                      width="20"
                      height="11"
                      rx="1"
                      fill={isUp ? portTone(port) : "var(--u5-ink-3)"}
                      fillOpacity={isUp ? 0.2 : 0.1}
                    />
                    <rect x="10" y="16" width="10" height="4" rx="0.5" fill="var(--u5-ink-3)" fillOpacity={0.5} />
                  </>
                )}
              </svg>

              <div className="flex flex-col items-center leading-tight">
                <span className="u5-mono text-[length:var(--u5-fs-xs)] font-medium text-[var(--u5-ink)]">
                  {speedLabel}
                </span>
                <span className="u5-mono text-[length:var(--u5-fs-xs)] text-[var(--u5-ink-3)]">
                  {port.role}
                </span>
              </div>
            </button>
          );
        })}
      </div>
    </div>
  );
}

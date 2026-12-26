import { tr } from "../i18n/index.ts";
/**
 * Canonical formatting helpers for HomeLab Console.
 * Unmeasured / missing / non-finite / negative values ALWAYS render as "—", never fabricated "0".
 */

const DASH = "—";

export function isValidNum(v: number | undefined | null): v is number {
  return typeof v === "number" && Number.isFinite(v);
}

/**
 * Formats a byte count into B / KB / MB / GB / TB.
 * Returns "—" for undefined, null, NaN, Infinity, or negative inputs.
 */
export function fmtBytes(bytes: number | undefined | null): string {
  if (!isValidNum(bytes) || bytes < 0) return DASH;
  if (bytes === 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let value = bytes;
  let idx = 0;
  while (value >= 1024 && idx < units.length - 1) {
    value /= 1024;
    idx += 1;
  }
  if (idx === 0) return `${Math.round(value)} B`;
  if (value >= 100) return `${value.toFixed(0)} ${units[idx]}`;
  return `${value.toFixed(1)} ${units[idx]}`;
}

export function fmtBytesCompact(bytes: number | undefined | null): string {
  if (!isValidNum(bytes) || bytes < 0) return DASH;
  if (bytes === 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let value = bytes;
  let idx = 0;
  while (value >= 1024 && idx < units.length - 1) {
    value /= 1024;
    idx += 1;
  }
  if (idx === 0) return `${Math.round(value)} B`;
  return `${value >= 100 ? value.toFixed(0) : value.toFixed(1)} ${units[idx]}`;
}

export function fmtDiskRate(mbs: number | undefined | null): string {
  if (!isValidNum(mbs) || mbs < 0) return DASH;
  return `${fmtBytes(mbs * 1024 * 1024)}/s`;
}

export function fmtMbps(v: number | undefined | null): string {
  if (!isValidNum(v) || v < 0) return DASH;
  if (v === 0) return "0 Kbps";
  if (v >= 1000) return `${(v / 1000).toFixed(2)} Gbps`;
  if (v >= 100) return `${v.toFixed(0)} Mbps`;
  if (v >= 10) return `${v.toFixed(1)} Mbps`;
  if (v >= 1) return `${v.toFixed(2)} Mbps`;
  const kbps = v * 1000;
  if (kbps >= 10) return `${kbps.toFixed(0)} Kbps`;
  return `${kbps.toFixed(1)} Kbps`;
}

export function fmtCompactRate(v: number | undefined | null): string {
  if (!isValidNum(v) || v < 0) return DASH;
  if (v === 0) return "0";
  if (v >= 1000) return `${(v / 1000).toFixed(1)}G`;
  if (v >= 100) return `${v.toFixed(0)}M`;
  if (v >= 1) return `${v.toFixed(1)}M`;
  const kbps = v * 1000;
  return kbps >= 1 ? `${kbps.toFixed(0)}K` : "<1K";
}

export function fmtBpsRate(
  bytesPerSec: number | undefined | null,
  fallback = ""
): string {
  if (!isValidNum(bytesPerSec) || bytesPerSec <= 0) return fallback;
  const bps = bytesPerSec * 8;
  if (bps >= 1e9) return `${(bps / 1e9).toFixed(2)}G`;
  if (bps >= 1e8) return `${Math.round(bps / 1e6)}M`;
  if (bps >= 1e6) return `${(bps / 1e6).toFixed(1)}M`;
  if (bps >= 1e3) return `${Math.round(bps / 1e3)}K`;
  return `${Math.round(bps)}b`;
}

export function fmtGb(v: number | undefined | null): string {
  if (!isValidNum(v) || v < 0) return DASH;
  if (v >= 1024) return `${(v / 1024).toFixed(2)} TB`;
  if (v >= 100) return `${v.toFixed(0)} GB`;
  if (v >= 1) return `${v.toFixed(1)} GB`;
  if (v > 0) return `${(v * 1024).toFixed(0)} MB`;
  return "0 B";
}

export function fmtCount(n: number | undefined | null): string {
  if (!isValidNum(n) || n < 0) return DASH;
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`;
  if (n >= 1000) return `${(n / 1000).toFixed(1)}K`;
  return String(Math.round(n));
}

export const DISPLAY_TIME_ZONE = "Asia/Shanghai";

const SHANGHAI_OFFSET_MS = 8 * 3600 * 1000;
const pad2 = (n: number) => String(n).padStart(2, "0");

export interface ShanghaiDateParts {
  year: number;
  month: number;
  day: number;
  hour: number;
  minute: number;
  second: number;
}

export function shanghaiParts(tsMs: number): ShanghaiDateParts {
  const totalSec = Math.floor((tsMs + SHANGHAI_OFFSET_MS) / 1000);
  const second = ((totalSec % 60) + 60) % 60;
  const totalMin = Math.floor(totalSec / 60);
  const minute = ((totalMin % 60) + 60) % 60;
  const totalHours = Math.floor(totalMin / 60);
  const hour = ((totalHours % 24) + 24) % 24;
  const days = Math.floor(totalHours / 24);
  // Howard Hinnant civil_from_days (exact Gregorian calendar, zero Date/Intl calls).
  const z = days + 719468;
  const era = Math.floor((z >= 0 ? z : z - 146096) / 146097);
  const doe = z - era * 146097;
  const yoe = Math.floor((doe - Math.floor(doe / 1460) + Math.floor(doe / 36524) - Math.floor(doe / 146096)) / 365);
  const y = yoe + era * 400;
  const doy = doe - (365 * yoe + Math.floor(yoe / 4) - Math.floor(yoe / 100));
  const mp = Math.floor((5 * doy + 2) / 153);
  const day = doy - Math.floor((153 * mp + 2) / 5) + 1;
  const month = mp + (mp < 10 ? 3 : -9);
  const year = y + (month <= 2 ? 1 : 0);
  return { year, month, day, hour, minute, second };
}

export function formatClock(tsMs: number | undefined | null): string {
  if (!isValidNum(tsMs) || tsMs <= 0) return DASH;
  const p = shanghaiParts(tsMs);
  return `${pad2(p.hour)}:${pad2(p.minute)}:${pad2(p.second)}`;
}

export function formatChartClock(tsMs: number | undefined | null): string {
  if (!isValidNum(tsMs) || tsMs < 0) return "";
  const p = shanghaiParts(tsMs);
  return `${pad2(p.hour)}:${pad2(p.minute)}:${pad2(p.second)}`;
}

export function formatClockHM(tsMs: number | undefined | null): string {
  if (!isValidNum(tsMs) || tsMs < 0) return "";
  const p = shanghaiParts(tsMs);
  return `${pad2(p.hour)}:${pad2(p.minute)}`;
}

export function fmtTime(ms: number | undefined | null, withDate = true): string {
  if (!isValidNum(ms) || ms <= 0) return DASH;
  if (!withDate) return formatClock(ms);
  const p = shanghaiParts(ms);
  return `${pad2(p.month)}-${pad2(p.day)} ${pad2(p.hour)}:${pad2(p.minute)}:${pad2(p.second)}`;
}

export function fmtUptimeZh(sec: number | undefined | null): string {
  if (!isValidNum(sec) || sec <= 0) return DASH;
  const days = Math.floor(sec / 86400);
  const hours = Math.floor((sec % 86400) / 3600);
  const mins = Math.floor((sec % 3600) / 60);
  if (days > 0) return tr("{0}天 {1}小时", days, hours);
  if (hours > 0) return tr("{0}小时 {1}分", hours, mins);
  return tr("{0}分钟", Math.max(1, mins));
}

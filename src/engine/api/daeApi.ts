import { tr } from "../../i18n/index.ts";
import { expectObject, httpRaw, isRecord } from "../../lib/http.ts";
import { withConfirm } from "../../lib/confirm.ts";

export interface DaeCandidate {
  name: string;
  delayMs: number | null;
  addLatencyMs: number;
  effectiveMs: number | null;
  selfHosted: boolean;
}

export interface DaeGroupStatus {
  name: string;
  policy: string;
  pinned: boolean;
  selected: string;
  checkInterval: string;
  candidates: DaeCandidate[];
}

export interface DaeRuleItem {
  index: number;
  expr: string;
  target: string;
}

export interface DaeProbeResult {
  ok: boolean;
  rtt_ms?: number;
  code?: number;
  ttfb_ms?: number;
}

export interface DaeStatusResponse {
  ok: boolean;
  version: string;
  online: boolean;
  suspended: boolean;
  datapath: string;
  tcxInterface: string;
  tcxEquivalent: boolean;
  tcxIngress: string;
  tcxEgress: string;
  memoryMb: number;
  uptimeSec: number;
  dns: {
    daeListen: string;
    kixdnsOk: boolean;
    adguardOk: boolean;
    egressIp: string;
  };
  sidecar: {
    singboxActive: boolean;
    drCdnPort: number;
    lanV6Socks: number;
    iphoneTproxy: number;
  };
  quality: {
    ok: boolean;
    timestamp: number;
    tcpProbes: Record<string, DaeProbeResult>;
    e2eProbes: Record<string, DaeProbeResult>;
  };
  geodata: {
    geoipSizeMb?: number;
    geoipUpdatedAt?: string;
    geositeSizeMb?: number;
    geositeUpdatedAt?: string;
  };
  subscriptions: Array<{ id: string; count: number; updatedAt: string }>;
  groups: DaeGroupStatus[];
  rules: DaeRuleItem[];
}

export type DaeActionName =
  | "reload"
  | "validate"
  | "suspend"
  | "resume"
  | "update_subs"
  | "update_geodata";

export async function fetchDaeStatus(signal?: AbortSignal): Promise<DaeStatusResponse | null> {
  try {
    const res = await httpRaw("/api/v1/dae/status", { cache: "no-store", signal });
    if (!res.ok) return null;
    const obj = expectObject(await res.json(), tr("DAE 状态"));
    return obj.ok === true ? (obj as unknown as DaeStatusResponse) : null;
  } catch (err) {
    if (err instanceof DOMException && err.name === "AbortError") return null;
    console.warn("[fetchDaeStatus]", err);
    return null;
  }
}

export async function sendDaeAction(
  action: DaeActionName,
): Promise<{ ok: boolean; output?: string; tcxEquivalent?: boolean }> {
  try {
    const exec = async (token?: string) =>
      httpRaw("/api/v1/dae/action", {
        method: "POST",
        body: { action },
        confirmToken: token,
      });
    const res =
      action === "validate"
        ? await exec()
        : await withConfirm("dae-op", action, (token) => exec(token));
    const raw: unknown = await res.json();
    if (isRecord(raw)) {
      return {
        ok: res.ok && raw.ok === true,
        output: typeof raw.output === "string" ? raw.output : typeof raw.error === "string" ? raw.error : undefined,
        tcxEquivalent: typeof raw.tcxEquivalent === "boolean" ? raw.tcxEquivalent : undefined,
      };
    }
    return { ok: res.ok };
  } catch (err) {
    console.warn("[sendDaeAction]", err);
    return { ok: false, output: err instanceof Error ? err.message : tr("操作失败") };
  }
}

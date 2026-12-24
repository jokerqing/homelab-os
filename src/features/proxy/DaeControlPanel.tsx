import { useCallback, useEffect, useMemo, useState } from "react";
import { tr } from "../../i18n/index.ts";
import type { MihomoMode } from "../../types/network";
import {
  fetchDaeStatus,
  sendDaeAction,
  type DaeActionName,
  type DaeStatusResponse,
} from "../../engine/api/daeApi";
import { fmtUptimeZh } from "../../components/v5/UniFiPrimitives";
import { IconSearch as Search } from "../../components/v5/KubaiIcons";

export function isDaeCore(version?: string): boolean {
  return /^dae\b/i.test((version ?? "").trim());
}

export function DaeModePicker({
  mode,
  compact,
  onConfirmMode,
}: {
  mode: MihomoMode;
  compact?: boolean;
  onConfirmMode: (next: MihomoMode) => void;
}) {
  const isSuspended = mode === "direct";
  return (
    <div
      className={`inline-flex rounded-[var(--u5-r-ctrl)] border border-[var(--u5-hairline)] bg-[var(--u5-subtle)] p-0.5 ${
        compact ? "shrink-0" : "w-full"
      }`}
      role="group"
      aria-label={tr("DAE 运行模式")}
    >
      <button
        type="button"
        onClick={() => {
          if (isSuspended) onConfirmMode("rule");
        }}
        aria-pressed={!isSuspended}
        className={`flex-1 rounded-[var(--u5-r-xs)] px-2.5 py-1 text-[length:var(--u5-fs-xs)] font-medium transition ${
          !isSuspended
            ? "bg-[var(--u5-surface)] text-[var(--u5-blue)] shadow-xs"
            : "text-[var(--u5-ink-2)] hover:text-[var(--u5-ink)]"
        }`}
      >
        {compact ? "eBPF" : tr("eBPF 规则分流")}
      </button>
      <button
        type="button"
        onClick={() => {
          if (!isSuspended) onConfirmMode("direct");
        }}
        aria-pressed={isSuspended}
        className={`flex-1 rounded-[var(--u5-r-xs)] px-2.5 py-1 text-[length:var(--u5-fs-xs)] font-medium transition ${
          isSuspended
            ? "bg-[var(--u5-warn-soft)] text-[var(--u5-warn)] shadow-xs"
            : "text-[var(--u5-ink-2)] hover:text-[var(--u5-ink)]"
        }`}
      >
        {compact ? tr("暂停") : tr("暂停直通")}
      </button>
    </div>
  );
}

export function useDaeStatus(enabled: boolean) {
  const [status, setStatus] = useState<DaeStatusResponse | null>(null);
  const [loading, setLoading] = useState(false);

  const reload = useCallback(async (signal?: AbortSignal) => {
    if (!enabled) return;
    setLoading(true);
    try {
      const next = await fetchDaeStatus(signal);
      if (next && !signal?.aborted) setStatus(next);
    } finally {
      if (!signal?.aborted) setLoading(false);
    }
  }, [enabled]);

  useEffect(() => {
    if (!enabled) return;
    const ctrl = new AbortController();
    void reload(ctrl.signal);
    const id = window.setInterval(() => void reload(ctrl.signal), 30000);
    return () => {
      ctrl.abort();
      window.clearInterval(id);
    };
  }, [enabled, reload]);

  return { status, loading, reload };
}

export function DaeEngineBanner({
  status,
  onReload,
}: {
  status: DaeStatusResponse | null;
  onReload: () => Promise<void>;
}) {
  const [busy, setBusy] = useState<DaeActionName | null>(null);
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);

  const trigger = async (action: DaeActionName, label: string) => {
    if (busy) return;
    setBusy(action);
    setMsg(null);
    try {
      const res = await sendDaeAction(action);
      setMsg({
        ok: res.ok,
        text: `${label}: ${res.ok ? tr("成功") : tr("失败")}${res.output ? ` (${res.output.slice(0, 120)})` : ""}`,
      });
      await onReload();
    } finally {
      setBusy(null);
    }
  };

  if (!status) {
    return (
      <section className="rounded-[var(--u5-r-panel)] border border-[var(--u5-hairline)] bg-[var(--u5-surface)] p-4 text-[length:var(--u5-fs-sm)] text-[var(--u5-ink-3)]">
        {tr("正在读取 DAE eBPF 控制面板状态…")}
      </section>
    );
  }

  const probeEntries = [
    ...Object.entries(status.quality?.e2eProbes ?? {}),
    ...Object.entries(status.quality?.tcpProbes ?? {}),
  ];

  const actions: Array<{ id: DaeActionName; label: string }> = [
    { id: "reload", label: tr("热重载") },
    { id: "validate", label: tr("校验配置") },
    { id: "update_subs", label: tr("更新订阅") },
    { id: "update_geodata", label: tr("更新 Geo") },
    status.suspended
      ? { id: "resume", label: tr("恢复分流") }
      : { id: "suspend", label: tr("暂停分流") },
  ];

  return (
    <section className="flex flex-col gap-3 rounded-[var(--u5-r-panel)] border border-[var(--u5-hairline)] bg-[var(--u5-surface)] p-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-[length:var(--u5-fs-md)] font-semibold text-[var(--u5-ink)]">
            {status.version} · {status.datapath}
          </span>
          <span
            className={`u5-badge u5-mono ${
              status.tcxEquivalent
                ? "bg-[var(--u5-ok-soft)] text-[var(--u5-ok)]"
                : "bg-[var(--u5-warn-soft)] text-[var(--u5-warn)]"
            }`}
          >
            {status.tcxEquivalent
              ? tr("TCX 已挂载 ({0})", status.tcxInterface)
              : tr("TCX 未确认")}
          </span>
          {status.suspended && (
            <span className="u5-badge bg-[var(--u5-warn-soft)] text-[var(--u5-warn)]">
              {tr("已暂停")}
            </span>
          )}
        </div>
        <span className="u5-mono text-[length:var(--u5-fs-xs)] text-[var(--u5-ink-3)]">
          {status.memoryMb.toFixed(1)} MB · {tr("运行 {0}", fmtUptimeZh(status.uptimeSec))}
        </span>
      </div>

      <div className="grid grid-cols-1 gap-2 text-[length:var(--u5-fs-xs)] sm:grid-cols-3">
        <div className="rounded-[var(--u5-r-sm)] bg-[var(--u5-subtle)] px-3 py-2">
          <div className="text-[var(--u5-ink-3)]">{tr("DNS 链路")}</div>
          <div className="u5-mono mt-0.5 font-medium text-[var(--u5-ink)]">
            {status.dns.kixdnsOk ? "KixDNS OK" : "KixDNS ERR"} / {status.dns.adguardOk ? "AGH OK" : "AGH ERR"}
          </div>
          {status.dns.egressIp && (
            <div className="u5-mono text-[var(--u5-ink-3)]">{tr("出口 {0}", status.dns.egressIp)}</div>
          )}
        </div>
        <div className="rounded-[var(--u5-r-sm)] bg-[var(--u5-subtle)] px-3 py-2">
          <div className="text-[var(--u5-ink-3)]">sing-box Sidecar</div>
          <div className="u5-mono mt-0.5 font-medium text-[var(--u5-ink)]">
            {status.sidecar.singboxActive ? tr("运行中") : tr("已停止")}
          </div>
          <div className="u5-mono text-[var(--u5-ink-3)]">
            :{status.sidecar.drCdnPort} / :{status.sidecar.lanV6Socks} / :{status.sidecar.iphoneTproxy}
          </div>
        </div>
        <div className="rounded-[var(--u5-r-sm)] bg-[var(--u5-subtle)] px-3 py-2">
          <div className="text-[var(--u5-ink-3)]">{tr("订阅与 Geo 数据")}</div>
          <div className="u5-mono mt-0.5 font-medium text-[var(--u5-ink)]">
            {status.subscriptions.map((s) => `${s.id}(${s.count})`).join(" / ") || "—"}
          </div>
          <div className="u5-mono text-[var(--u5-ink-3)]">
            GeoIP {status.geodata.geoipSizeMb ?? "—"}M · GeoSite {status.geodata.geositeSizeMb ?? "—"}M
          </div>
        </div>
      </div>

      {probeEntries.length > 0 && (
        <div className="flex flex-wrap items-center gap-1.5">
          {probeEntries.map(([k, v]) => {
            const ms = typeof v.ttfb_ms === "number" ? v.ttfb_ms : v.rtt_ms;
            return (
              <span
                key={k}
                className={`u5-badge u5-mono ${
                  v.ok
                    ? "bg-[var(--u5-ok-soft)] text-[var(--u5-ok)]"
                    : "bg-[var(--u5-bad-soft)] text-[var(--u5-bad)]"
                }`}
              >
                {k} {typeof ms === "number" && ms >= 0 ? `${Math.round(ms)}ms` : v.ok ? "OK" : "ERR"}
              </span>
            );
          })}
        </div>
      )}

      <div className="flex flex-wrap items-center gap-2">
        {actions.map((act) => (
          <button
            key={act.id}
            type="button"
            disabled={busy !== null}
            onClick={() => void trigger(act.id, act.label)}
            className="u5-btn u5-btn-secondary disabled:opacity-50"
          >
            {busy === act.id ? tr("执行中...") : act.label}
          </button>
        ))}
        {msg && (
          <span
            className={`u5-mono text-[length:var(--u5-fs-xs)] ${
              msg.ok ? "text-[var(--u5-ok)]" : "text-[var(--u5-bad)]"
            }`}
          >
            {msg.text}
          </span>
        )}
      </div>
    </section>
  );
}

export function DaeRoutingRulesTable({ status }: { status: DaeStatusResponse | null }) {
  const [query, setQuery] = useState("");
  const rules = useMemo(() => {
    const all = status?.rules ?? [];
    const q = query.trim().toLowerCase();
    if (!q) return all;
    return all.filter(
      (r) => r.expr.toLowerCase().includes(q) || r.target.toLowerCase().includes(q),
    );
  }, [status, query]);

  if (!status) {
    return (
      <div className="py-6 text-[length:var(--u5-fs-sm)] text-[var(--u5-ink-3)]">
        {tr("正在加载 DAE 路由规则…")}
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="u5-sec-title">{tr("DAE 路由规则 ({0})", rules.length)}</span>
        <div className="u5-search w-full max-w-[300px]">
          <Search size={13} className="shrink-0 text-[var(--u5-ink-3)]" />
          <input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={tr("搜索域名、IP 或分组")}
            aria-label={tr("搜索域名、IP 或分组")}
          />
        </div>
      </div>

      <div className="overflow-x-auto">
        <table className="u5-table">
          <thead>
            <tr>
              <th className="w-12">#</th>
              <th>{tr("匹配表达式")}</th>
              <th className="w-36">{tr("目标分组")}</th>
            </tr>
          </thead>
          <tbody>
            {rules.map((r) => (
              <tr key={r.index}>
                <td className="u5-mono text-[var(--u5-ink-3)]">{r.index}</td>
                <td className="u5-mono [overflow-wrap:anywhere] text-[length:var(--u5-fs-xs)] text-[var(--u5-ink)]">
                  {r.expr}
                </td>
                <td>
                  <span className="u5-badge u5-mono bg-[var(--u5-blue-soft)] text-[var(--u5-blue)]">
                    {r.target}
                  </span>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}

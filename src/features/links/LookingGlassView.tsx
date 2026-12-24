import { tr } from "../../i18n/index.ts";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { IconCopy as Copy, IconPlay as Play } from "../../components/v5/KubaiIcons";
import { CapsuleSeg } from "../../components/v5/UniFiPrimitives";
import { httpPost } from "../../lib/http";
import { latencyTextClass } from "../../lib/signalTone";
import {
  fmtMs,
  linkKindColorRgba,
  type LinkTopoNode,
  type LinkTopoPath,
  type LinkWANSummary,
  type PathHopResult,
  type ProbeAction,
  type ProbeResponse,
  type ProbeSeed,
  type TraceHopResult,
} from "./linkTopologyTypes";

interface LookingGlassViewProps {
  nodes: LinkTopoNode[];
  paths: LinkTopoPath[];
  wanLinks?: LinkWANSummary[];
  seed?: ProbeSeed | null;
  onTracePath: (pathId: string) => void;
}

export function LookingGlassView({ nodes, paths, wanLinks, seed, onTracePath }: LookingGlassViewProps) {
  const [action, setAction] = useState<ProbeAction>(seed?.action ?? "path_check");
  const [pathId, setPathId] = useState(seed?.pathId ?? paths[0]?.id ?? "");
  const [nodeId, setNodeId] = useState(seed?.nodeId ?? nodes[0]?.id ?? "");
  const [customTarget, setCustomTarget] = useState("");
  const [egress, setEgress] = useState(seed?.egress ?? "auto");
  const [proxyNode, setProxyNode] = useState(seed?.proxyNode ?? paths.find((p) => p.proxyNode)?.proxyNode ?? "");
  const [runState, setRunState] = useState<{ loading: boolean; error: string; result: ProbeResponse | null; copied: boolean }>({
    loading: false,
    error: "",
    result: null,
    copied: false,
  });
  const lastAutoRunRef = useRef<number>(0);

  const proxyOptions = useMemo(() => {
    const out: string[] = [];
    for (const p of paths) if (p.proxyNode && !out.includes(p.proxyNode)) out.push(p.proxyNode);
    for (const n of nodes) for (const pn of n.proxyNodes ?? []) if (!out.includes(pn)) out.push(pn);
    return out;
  }, [paths, nodes]);

  useEffect(() => {
    if (!pathId && paths.length > 0) setPathId(paths[0].id);
    if (!nodeId && nodes.length > 0) setNodeId(nodes[0].id);
    if (!proxyNode && proxyOptions.length > 0) setProxyNode(proxyOptions[0]);
  }, [paths, nodes, proxyOptions, pathId, nodeId, proxyNode]);

  const executeProbe = useCallback(async (override?: Partial<{ action: ProbeAction; pathId: string; nodeId: string; egress: string; proxyNode: string }>) => {
    const act = override?.action ?? action;
    const pid = override?.pathId ?? pathId;
    const nid = override?.nodeId ?? nodeId;
    const eg = override?.egress ?? egress;
    const pn = override?.proxyNode ?? proxyNode;
    const trimmedTarget = override ? "" : customTarget.trim();
    const payload =
      act === "path_check"
        ? { action: act, pathId: pid }
        : act === "proxy_delay"
          ? { action: act, proxyNode: pn }
          : { action: act, nodeId: trimmedTarget ? undefined : nid, target: trimmedTarget || undefined, egress: eg };
    setRunState((prev) => ({ ...prev, loading: true, error: "", copied: false }));
    try {
      const res = await httpPost<ProbeResponse>("/api/v1/link-topology/probe", payload, { timeoutMs: 25_000 });
      setRunState({ loading: false, error: "", result: res, copied: false });
      if (act === "path_check" && pid) onTracePath(pid);
    } catch (err) {
      setRunState({ loading: false, error: err instanceof Error ? err.message : tr("探测执行失败"), result: null, copied: false });
    }
  }, [action, customTarget, egress, nodeId, onTracePath, pathId, proxyNode]);

  useEffect(() => {
    if (!seed) return;
    setAction(seed.action);
    if (seed.pathId) setPathId(seed.pathId);
    if (seed.nodeId) setNodeId(seed.nodeId);
    if (seed.egress) setEgress(seed.egress);
    if (seed.proxyNode) setProxyNode(seed.proxyNode);
    if (seed.autoRun && seed.autoRun !== lastAutoRunRef.current) {
      lastAutoRunRef.current = seed.autoRun;
      void executeProbe({ action: seed.action, pathId: seed.pathId, nodeId: seed.nodeId, egress: seed.egress, proxyNode: seed.proxyNode });
    }
  }, [seed, executeProbe]);

  const res = runState.result;
  const rawText = res?.raw ?? res?.ping?.raw ?? "";
  const copyRaw = () => {
    if (!rawText) return;
    void navigator.clipboard?.writeText(rawText).then(() => {
      setRunState((prev) => ({ ...prev, copied: true }));
    }).catch((err: unknown) => {
      console.warn("clipboard copy failed:", err);
    });
  };

  return (
    <div className="u5-pane-scroll flex min-h-0 flex-1 flex-col gap-4 bg-[var(--u5-canvas)] px-4 py-4 md:px-6 md:py-5">
      {paths.length > 0 && (
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="mr-1 text-[length:var(--u5-fs-xs)] font-medium text-[var(--u5-ink-3)]">{tr("快捷链路")}</span>
          {paths.map((p) => (
            <button
              key={p.id}
              type="button"
              onClick={() => {
                setAction("path_check");
                setPathId(p.id);
                void executeProbe({ action: "path_check", pathId: p.id });
              }}
              className="inline-flex items-center gap-1.5 rounded-full border border-[var(--u5-border)] bg-[var(--u5-surface)] px-2.5 py-1 text-[length:var(--u5-fs-xs)] font-medium text-[var(--u5-ink)] hover:bg-[var(--u5-hover)]"
            >
              <span style={{ backgroundColor: linkKindColorRgba(p.kind) }} className="h-1.5 w-1.5 rounded-full" />
              <span>{p.name}</span>
            </button>
          ))}
        </div>
      )}

      <section className="flex flex-col gap-3 rounded-[var(--u5-r-panel)] border border-[var(--u5-hairline)] bg-[var(--u5-surface)] p-4">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <CapsuleSeg<ProbeAction>
            value={action}
            onChange={setAction}
            options={[
              { id: "path_check", label: tr("分段诊断") },
              { id: "traceroute", label: tr("路由追踪") },
              { id: "ping", label: tr("延迟测试") },
              { id: "proxy_delay", label: tr("代理端到端") },
            ]}
          />
          <button
            type="button"
            disabled={runState.loading}
            onClick={() => void executeProbe()}
            className="u5-btn u5-btn-primary inline-flex items-center gap-1.5"
          >
            <Play size={13} variant="fill" />
            <span>{runState.loading ? tr("探测中…") : tr("开始探测")}</span>
          </button>
        </div>

        {action === "path_check" && (
          <div className="flex flex-wrap gap-1.5">
            {paths.map((p) => (
              <button
                key={p.id}
                type="button"
                onClick={() => setPathId(p.id)}
                className={`rounded-[var(--u5-r-xs)] border px-2.5 py-1 text-[length:var(--u5-fs-xs)] font-medium ${pathId === p.id ? "border-[var(--u5-blue)] bg-[var(--u5-blue-soft)] text-[var(--u5-blue)]" : "border-[var(--u5-border)] text-[var(--u5-ink-2)]"}`}
              >
                {p.name}
              </button>
            ))}
          </div>
        )}

        {(action === "traceroute" || action === "ping") && (
          <div className="flex flex-col gap-2.5">
            <div className="flex flex-wrap items-center gap-1.5">
              <span className="text-[length:var(--u5-fs-xs)] text-[var(--u5-ink-3)]">{tr("出口")}</span>
              {[{ id: "auto", label: tr("自动") }, ...(wanLinks ?? []).map((w) => ({ id: w.id, label: `${w.id} ${w.label}` }))].map((w) => (
                <button
                  key={w.id}
                  type="button"
                  onClick={() => setEgress(w.id)}
                  className={`rounded-[var(--u5-r-xs)] border px-2.5 py-1 text-[length:var(--u5-fs-xs)] font-medium ${egress === w.id ? "border-[var(--u5-blue)] bg-[var(--u5-blue-soft)] text-[var(--u5-blue)]" : "border-[var(--u5-border)] text-[var(--u5-ink-2)]"}`}
                >
                  {w.label}
                </button>
              ))}
            </div>
            <div className="flex flex-wrap items-center gap-1.5">
              <span className="text-[length:var(--u5-fs-xs)] text-[var(--u5-ink-3)]">{tr("节点")}</span>
              {nodes.map((n) => (
                <button
                  key={n.id}
                  type="button"
                  onClick={() => { setNodeId(n.id); setCustomTarget(""); }}
                  className={`rounded-[var(--u5-r-xs)] border px-2 py-1 text-[length:var(--u5-fs-xs)] font-medium ${!customTarget && nodeId === n.id ? "border-[var(--u5-blue)] bg-[var(--u5-blue-soft)] text-[var(--u5-blue)]" : "border-[var(--u5-border)] text-[var(--u5-ink-2)]"}`}
                >
                  {n.code || n.name}
                </button>
              ))}
              <input
                type="text"
                value={customTarget}
                onChange={(e) => setCustomTarget(e.target.value)}
                placeholder={tr("或输入 IP / 域名")}
                className="h-[30px] min-w-[180px] rounded-[var(--u5-r-ctrl)] border border-[var(--u5-border)] bg-[var(--u5-subtle)] px-2.5 text-[length:var(--u5-fs-xs)] text-[var(--u5-ink)] outline-none focus:border-[var(--u5-blue)]"
              />
            </div>
          </div>
        )}

        {action === "proxy_delay" && (
          <div className="flex flex-wrap gap-1.5">
            {proxyOptions.map((pn) => (
              <button
                key={pn}
                type="button"
                onClick={() => setProxyNode(pn)}
                className={`u5-mono rounded-[var(--u5-r-xs)] border px-2.5 py-1 text-[length:var(--u5-fs-xs)] font-medium ${proxyNode === pn ? "border-[var(--u5-blue)] bg-[var(--u5-blue-soft)] text-[var(--u5-blue)]" : "border-[var(--u5-border)] text-[var(--u5-ink-2)]"}`}
              >
                {pn}
              </button>
            ))}
          </div>
        )}

        {runState.error && <div role="alert" className="text-[length:var(--u5-fs-sm)] text-[var(--u5-bad)]">{runState.error}</div>}
      </section>

      {res && res.action === "path_check" && (
        <section className="flex flex-col gap-3 rounded-[var(--u5-r-panel)] border border-[var(--u5-hairline)] bg-[var(--u5-surface)] p-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <span className={`h-2.5 w-2.5 rounded-full ${res.verdict === "healthy" ? "bg-[var(--u5-ok)]" : res.verdict === "degraded" ? "bg-[var(--u5-warn)]" : "bg-[var(--u5-bad)]"}`} />
              <span className="text-[length:var(--u5-fs-md)] font-semibold text-[var(--u5-ink)]">{res.pathName}</span>
              <span className="u5-mono text-[length:var(--u5-fs-xs)] text-[var(--u5-ink-3)]">{res.wanLabel || res.wan}</span>
            </div>
            <div className="u5-mono text-[length:var(--u5-fs-sm)]">
              {res.e2eMs ? <span className={latencyTextClass(res.e2eMs)}>{tr("代理 204")} {fmtMs(res.e2eMs)}</span> : null}
            </div>
          </div>
          <div className="flex flex-col divide-y divide-[var(--u5-hairline)]">
            {((res.hops as PathHopResult[]) ?? []).map((h, i) => (
              <div key={`${h.nodeId}-${i}`} className="flex items-center justify-between gap-3 py-2.5 text-[length:var(--u5-fs-sm)]">
                <div className="flex min-w-0 items-center gap-2.5">
                  <span className={`h-2 w-2 shrink-0 rounded-full ${h.online ? (h.bottleneck ? "bg-[var(--u5-warn)]" : "bg-[var(--u5-ok)]") : "bg-[var(--u5-bad)]"}`} />
                  <div className="min-w-0">
                    <div className="truncate font-medium text-[var(--u5-ink)]">{h.name}</div>
                    <div className="text-[length:var(--u5-fs-xs)] text-[var(--u5-ink-3)]">{[h.cityName, h.role, h.detail].filter(Boolean).join(" / ")}</div>
                  </div>
                </div>
                <div className="u5-mono shrink-0 text-right text-[length:var(--u5-fs-xs)]">
                  <div className={h.online ? latencyTextClass(h.rttMs || 0) : "text-[var(--u5-bad)]"}>{h.online ? fmtMs(h.rttMs) : tr("异常")}</div>
                  {h.segmentMs ? <div className="text-[var(--u5-ink-3)]">+{fmtMs(h.segmentMs)}</div> : null}
                </div>
              </div>
            ))}
          </div>
        </section>
      )}

      {res && res.action === "traceroute" && (
        <section className="flex flex-col gap-3 rounded-[var(--u5-r-panel)] border border-[var(--u5-hairline)] bg-[var(--u5-surface)] p-4">
          <div className="flex items-center justify-between">
            <span className="text-[length:var(--u5-fs-md)] font-semibold text-[var(--u5-ink)]">{tr("路由追踪结果")} ({res.label})</span>
            <button type="button" onClick={copyRaw} className="u5-btn u5-btn-secondary inline-flex items-center gap-1">
              <Copy size={12} />
              <span>{runState.copied ? tr("已复制") : tr("复制结果")}</span>
            </button>
          </div>
          <div className="overflow-x-auto">
            <table className="w-full text-left text-[length:var(--u5-fs-xs)]">
              <thead>
                <tr className="border-b border-[var(--u5-hairline)] text-[var(--u5-ink-3)]">
                  <th className="py-1.5 pr-3 font-medium">#</th>
                  <th className="py-1.5 pr-3 font-medium">IP</th>
                  <th className="py-1.5 pr-3 font-medium">{tr("归属 / 节点")}</th>
                  <th className="py-1.5 pr-3 text-right font-medium">{tr("丢包")}</th>
                  <th className="py-1.5 text-right font-medium">RTT</th>
                </tr>
              </thead>
              <tbody className="u5-mono divide-y divide-[var(--u5-hairline)]">
                {((res.hops as TraceHopResult[]) ?? []).map((h) => (
                  <tr key={h.hop}>
                    <td className="py-1.5 pr-3 text-[var(--u5-ink-3)]">{h.hop}</td>
                    <td className="py-1.5 pr-3 text-[var(--u5-ink)]">{h.ip}</td>
                    <td className="py-1.5 pr-3 text-[var(--u5-ink-2)]">{[h.label, h.asnHint].filter(Boolean).join(" / ") || "—"}</td>
                    <td className={`py-1.5 pr-3 text-right ${h.lossPct > 0 ? "text-[var(--u5-warn)]" : "text-[var(--u5-ink-3)]"}`}>{h.lossPct}%</td>
                    <td className={`py-1.5 text-right ${h.avgMs > 0 ? latencyTextClass(h.avgMs) : "text-[var(--u5-ink-3)]"}`}>{fmtMs(h.avgMs)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </section>
      )}

      {res && res.action === "ping" && res.ping && (
        <section className="grid grid-cols-2 gap-3 rounded-[var(--u5-r-panel)] border border-[var(--u5-hairline)] bg-[var(--u5-surface)] p-4 sm:grid-cols-4">
          <div><div className="text-[length:var(--u5-fs-xs)] text-[var(--u5-ink-3)]">{tr("收发统计")}</div><div className="u5-mono mt-1 text-[length:var(--u5-fs-md)] font-semibold">{res.ping.received}/{res.ping.sent}</div></div>
          <div><div className="text-[length:var(--u5-fs-xs)] text-[var(--u5-ink-3)]">{tr("丢包")}</div><div className="u5-mono mt-1 text-[length:var(--u5-fs-md)] font-semibold">{res.ping.lossPct}%</div></div>
          <div><div className="text-[length:var(--u5-fs-xs)] text-[var(--u5-ink-3)]">{tr("平均延迟")}</div><div className={`u5-mono mt-1 text-[length:var(--u5-fs-md)] font-semibold ${latencyTextClass(res.ping.avgMs)}`}>{fmtMs(res.ping.avgMs)}</div></div>
          <div><div className="text-[length:var(--u5-fs-xs)] text-[var(--u5-ink-3)]">{tr("抖动")}</div><div className="u5-mono mt-1 text-[length:var(--u5-fs-md)] font-semibold">{fmtMs(res.ping.jitterMs)}</div></div>
        </section>
      )}

      {res && res.action === "proxy_delay" && (
        <section className="flex items-center justify-between rounded-[var(--u5-r-panel)] border border-[var(--u5-hairline)] bg-[var(--u5-surface)] p-4">
          <div>
            <div className="u5-mono text-[length:var(--u5-fs-md)] font-semibold text-[var(--u5-ink)]">{res.proxyNode}</div>
            <div className="text-[length:var(--u5-fs-xs)] text-[var(--u5-ink-3)]">{tr("端到端 HTTP 204 探测")}</div>
          </div>
          <div className={`u5-mono text-[length:var(--u5-fs-lg)] font-semibold ${res.delayMs ? latencyTextClass(res.delayMs) : "text-[var(--u5-bad)]"}`}>
            {res.delayMs ? fmtMs(res.delayMs) : tr("超时")}
          </div>
        </section>
      )}

      {rawText && (
        <pre style={{ backgroundColor: "rgba(9, 13, 18, 1)", color: "rgba(203, 213, 225, 1)" }} className="u5-mono overflow-x-auto rounded-[var(--u5-r-panel)] p-3.5 text-[length:var(--u5-fs-xs)] leading-relaxed">
          {rawText}
        </pre>
      )}
    </div>
  );
}

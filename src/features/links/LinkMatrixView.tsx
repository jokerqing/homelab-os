import { tr } from "../../i18n/index.ts";
import { useMemo, useState } from "react";
import { IconRefresh as RefreshCw } from "../../components/v5/KubaiIcons";
import { CapsuleSeg } from "../../components/v5/UniFiPrimitives";
import { latencyTextClass } from "../../lib/signalTone";
import {
  countryFlag,
  fmtMs,
  linkKindColorRgba,
  linkKindLabel,
  type LinkTopoEdge,
  type LinkTopoNode,
  type LinkTopoPath,
} from "./linkTopologyTypes";

interface LinkMatrixViewProps {
  nodes: LinkTopoNode[];
  links: LinkTopoEdge[];
  paths: LinkTopoPath[];
  refreshing: boolean;
  onRefresh: () => void;
  onTracePath: (pathId: string) => void;
  onProbePath: (pathId: string) => void;
  onProbeNode: (nodeId: string, egress?: string) => void;
}

export function LinkMatrixView({
  nodes,
  links,
  paths,
  refreshing,
  onRefresh,
  onTracePath,
  onProbePath,
  onProbeNode,
}: LinkMatrixViewProps) {
  const [regionFilter, setRegionFilter] = useState("all");
  const nodeMap = useMemo(() => new Map(nodes.map((n) => [n.id, n])), [nodes]);

  const regionOptions = useMemo(() => {
    const seen = new Map<string, string>();
    for (const p of paths) {
      if (p.region && !seen.has(p.region)) seen.set(p.region, p.regionLabel || p.region);
    }
    return [
      { id: "all", label: tr("全部地区") },
      ...Array.from(seen.entries()).map(([id, label]) => ({ id, label })),
    ];
  }, [paths]);

  const filteredPaths = useMemo(
    () => (regionFilter === "all" ? paths : paths.filter((p) => p.region === regionFilter)),
    [paths, regionFilter],
  );

  const edgeByProxy = useMemo(() => {
    const map = new Map<string, LinkTopoEdge[]>();
    for (const e of links) {
      if (!e.proxyNode) continue;
      const list = map.get(e.proxyNode) ?? [];
      list.push(e);
      map.set(e.proxyNode, list);
    }
    return map;
  }, [links]);

  const pathBestKindDelay = (node: LinkTopoNode, kind: string): number | undefined => {
    let best: number | undefined;
    for (const p of paths) {
      if (p.kind !== kind) continue;
      if (!p.hops.includes(node.id)) continue;
      if (p.e2eMs && p.e2eMs > 0 && (best == null || p.e2eMs < best)) best = p.e2eMs;
    }
    if (best != null) return best;
    for (const pn of node.proxyNodes ?? []) {
      for (const e of edgeByProxy.get(pn) ?? []) {
        if (e.kind === kind && e.e2eMs && e.e2eMs > 0 && (best == null || e.e2eMs < best)) best = e.e2eMs;
      }
    }
    return best;
  };

  return (
    <div className="u5-pane-scroll flex min-h-0 flex-1 flex-col gap-5 bg-[var(--u5-canvas)] px-4 py-4 md:px-6 md:py-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <CapsuleSeg
          value={regionFilter}
          onChange={setRegionFilter}
          options={regionOptions}
        />
        <button
          type="button"
          onClick={onRefresh}
          disabled={refreshing}
          className="u5-btn u5-btn-secondary inline-flex items-center gap-1.5"
        >
          <RefreshCw size={13} className={refreshing ? "animate-spin" : ""} />
          <span>{tr("刷新全网状态")}</span>
        </button>
      </div>

      <section className="flex flex-col gap-2.5">
        <div className="flex items-center justify-between">
          <h2 className="text-[length:var(--u5-fs-md)] font-semibold text-[var(--u5-ink)]">
            {tr("同地区多线路横向对比")}
          </h2>
          <span className="u5-mono text-[length:var(--u5-fs-xs)] text-[var(--u5-ink-3)]">
            {tr("{0} 条完整链路", filteredPaths.length)}
          </span>
        </div>

        <div className="overflow-x-auto rounded-[var(--u5-r-panel)] border border-[var(--u5-hairline)] bg-[var(--u5-surface)]">
          <table className="w-full min-w-[760px] text-left text-[length:var(--u5-fs-sm)]">
            <thead>
              <tr className="border-b border-[var(--u5-hairline)] text-[length:var(--u5-fs-xs)] text-[var(--u5-ink-3)]">
                <th className="px-3.5 py-2.5 font-medium">{tr("线路名称")}</th>
                <th className="px-3 py-2.5 font-medium">{tr("出口 / 类型")}</th>
                <th className="px-3 py-2.5 font-medium">{tr("完整跳点")}</th>
                <th className="px-3 py-2.5 text-right font-medium">{tr("物理 RTT")}</th>
                <th className="px-3 py-2.5 text-right font-medium">{tr("端到端 204")}</th>
                <th className="px-3.5 py-2.5 text-right font-medium">{tr("操作")}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-[var(--u5-hairline)]">
              {filteredPaths.map((p) => (
                <tr key={p.id} className="transition-colors hover:bg-[var(--u5-hover)]">
                  <td className="px-3.5 py-2.5">
                    <div className="flex items-center gap-2">
                      <span
                        style={{ backgroundColor: linkKindColorRgba(p.kind) }}
                        className="h-2 w-2 shrink-0 rounded-full"
                      />
                      <span className="font-medium text-[var(--u5-ink)]">{p.name}</span>
                      {p.activeGroups?.map((g) => (
                        <span
                          key={g}
                          className="u5-mono rounded-full bg-[var(--u5-blue-soft)] px-2 py-0.5 text-[length:var(--u5-fs-xs)] font-medium text-[var(--u5-blue)]"
                        >
                          {g}
                        </span>
                      ))}
                    </div>
                  </td>
                  <td className="px-3 py-2.5 text-[length:var(--u5-fs-xs)] text-[var(--u5-ink-2)]">
                    <div className="u5-mono">{p.wanLabel || p.wan || "—"}</div>
                    <div className="text-[var(--u5-ink-3)]">{linkKindLabel(p.kind)}</div>
                  </td>
                  <td className="px-3 py-2.5">
                    <div className="flex flex-wrap items-center gap-1 text-[length:var(--u5-fs-xs)] text-[var(--u5-ink-2)]">
                      {p.hops.map((hid, idx) => {
                        const hn = nodeMap.get(hid);
                        return (
                          <span key={`${p.id}-${hid}-${idx}`} className="inline-flex items-center gap-1">
                            {idx > 0 && <span className="text-[var(--u5-ink-3)]">→</span>}
                            <span className="u5-mono rounded-[var(--u5-r-xs)] bg-[var(--u5-subtle)] px-1.5 py-0.5 text-[var(--u5-ink)]">
                              {hn?.code || hn?.cityName || hid}
                            </span>
                          </span>
                        );
                      })}
                    </div>
                  </td>
                  <td className="u5-mono px-3 py-2.5 text-right text-[var(--u5-ink-2)]">
                    {fmtMs(p.underlayMs)}
                  </td>
                  <td className={`u5-mono px-3 py-2.5 text-right font-medium ${p.e2eMs ? latencyTextClass(p.e2eMs) : "text-[var(--u5-ink-3)]"}`}>
                    {fmtMs(p.e2eMs)}
                  </td>
                  <td className="px-3.5 py-2.5 text-right">
                    <div className="inline-flex items-center gap-1.5">
                      <button type="button" onClick={() => onTracePath(p.id)} className="u5-btn u5-btn-secondary">
                        {tr("地球高亮")}
                      </button>
                      <button type="button" onClick={() => onProbePath(p.id)} className="u5-btn u5-btn-primary">
                        {tr("分段诊断")}
                      </button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </section>

      <section className="flex flex-col gap-2.5">
        <h2 className="text-[length:var(--u5-fs-md)] font-semibold text-[var(--u5-ink)]">
          {tr("节点与出口分段延迟矩阵")}
        </h2>
        <div className="overflow-x-auto rounded-[var(--u5-r-panel)] border border-[var(--u5-hairline)] bg-[var(--u5-surface)]">
          <table className="w-full min-w-[780px] text-left text-[length:var(--u5-fs-sm)]">
            <thead>
              <tr className="border-b border-[var(--u5-hairline)] text-[length:var(--u5-fs-xs)] text-[var(--u5-ink-3)]">
                <th className="px-3.5 py-2.5 font-medium">{tr("节点")}</th>
                <th className="px-3 py-2.5 font-medium">{tr("角色")}</th>
                <th className="px-3 py-2.5 text-right font-medium">{tr("基础 RTT")}</th>
                <th className="px-3 py-2.5 text-right font-medium">WAN1</th>
                <th className="px-3 py-2.5 text-right font-medium">WAN2</th>
                <th className="px-3 py-2.5 text-right font-medium">{tr("专线直连")}</th>
                <th className="px-3 py-2.5 text-right font-medium">{tr("隧道干线")}</th>
                <th className="px-3.5 py-2.5 text-right font-medium">{tr("优选 CDN")}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-[var(--u5-hairline)]">
              {nodes.map((n) => {
                const dedicated = pathBestKindDelay(n, "dedicated");
                const tunnel = pathBestKindDelay(n, "tunnel");
                const anycast = pathBestKindDelay(n, "anycast");
                return (
                  <tr key={n.id} className="transition-colors hover:bg-[var(--u5-hover)]">
                    <td className="px-3.5 py-2.5">
                      <button type="button" onClick={() => onProbeNode(n.id)} className="flex items-center gap-2 text-left hover:text-[var(--u5-blue)]">
                        <span className={`h-2 w-2 shrink-0 rounded-full ${n.online ? "bg-[var(--u5-ok)]" : "bg-[var(--u5-bad)]"}`} />
                        <span>{countryFlag(n.countryCode)}</span>
                        <span className="font-medium text-[var(--u5-ink)]">{n.name}</span>
                      </button>
                    </td>
                    <td className="px-3 py-2.5 text-[length:var(--u5-fs-xs)] text-[var(--u5-ink-3)]">{n.role || "—"}</td>
                    <td className="u5-mono px-3 py-2.5 text-right text-[var(--u5-ink-2)]">{fmtMs(n.rttMs)}</td>
                    <td className="u5-mono px-3 py-2.5 text-right">
                      <button type="button" onClick={() => onProbeNode(n.id, "WAN1")} className={n.wan1RttMs ? latencyTextClass(n.wan1RttMs) : "text-[var(--u5-ink-3)]"}>
                        {fmtMs(n.wan1RttMs)}
                      </button>
                    </td>
                    <td className="u5-mono px-3 py-2.5 text-right">
                      <button type="button" onClick={() => onProbeNode(n.id, "WAN2")} className={n.wan2RttMs ? latencyTextClass(n.wan2RttMs) : "text-[var(--u5-ink-3)]"}>
                        {fmtMs(n.wan2RttMs)}
                      </button>
                    </td>
                    <td className={`u5-mono px-3 py-2.5 text-right ${dedicated ? latencyTextClass(dedicated) : "text-[var(--u5-ink-3)]"}`}>{fmtMs(dedicated)}</td>
                    <td className={`u5-mono px-3 py-2.5 text-right ${tunnel ? latencyTextClass(tunnel) : "text-[var(--u5-ink-3)]"}`}>{fmtMs(tunnel)}</td>
                    <td className={`u5-mono px-3.5 py-2.5 text-right ${anycast ? latencyTextClass(anycast) : "text-[var(--u5-ink-3)]"}`}>{fmtMs(anycast)}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      </section>
    </div>
  );
}

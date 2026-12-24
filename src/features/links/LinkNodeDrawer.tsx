import { tr } from "../../i18n/index.ts";
import { IconArrowUpRight as ArrowUpRight, IconX as X } from "../../components/v5/KubaiIcons";
import {
  countryFlag,
  fmtMs,
  linkKindColorRgba,
  linkKindLabel,
  type LinkCityGroup,
  type LinkTopoEdge,
  type LinkTopoNode,
  type LinkTopoPath,
} from "./linkTopologyTypes";

interface LinkNodeDrawerProps {
  city: LinkCityGroup;
  nodes: LinkTopoNode[];
  links: LinkTopoEdge[];
  paths: LinkTopoPath[];
  selectedNodeId: string;
  tracedPathId: string;
  onSelectNode: (nodeId: string) => void;
  onClose: () => void;
  onTracePath: (pathId: string) => void;
  onProbeNode: (nodeId: string) => void;
  onProbePath: (pathId: string) => void;
}

export function LinkNodeDrawer({
  city,
  nodes,
  links,
  paths,
  selectedNodeId,
  tracedPathId,
  onSelectNode,
  onClose,
  onTracePath,
  onProbeNode,
  onProbePath,
}: LinkNodeDrawerProps) {
  const nodeMap = new Map(nodes.map((n) => [n.id, n]));
  const activeNode = city.nodes.find((n) => n.id === selectedNodeId) ?? city.nodes[0];
  if (!activeNode) return null;

  const relatedPaths = paths.filter((p) => p.hops.includes(activeNode.id));
  const peerEdges = links.filter((e) => e.from === activeNode.id || e.to === activeNode.id);

  return (
    <aside
      aria-label={city.cityName}
      style={{
        backgroundColor: "rgba(10, 15, 19, 0.92)",
        borderColor: "rgba(52, 211, 153, 0.24)",
        color: "rgba(241, 245, 249, 0.96)",
      }}
      className="absolute bottom-14 right-3 top-14 z-20 flex w-[min(340px,calc(100%-24px))] flex-col overflow-hidden rounded-[var(--u5-r-panel)] border backdrop-blur-xl"
    >
      <div style={{ borderColor: "rgba(255, 255, 255, 0.08)" }} className="flex items-start justify-between gap-2 border-b px-4 py-3">
        <div className="min-w-0">
          <div className="flex items-center gap-2">
            <span className="text-[length:var(--u5-fs-md)]">{countryFlag(city.countryCode)}</span>
            <span className="truncate text-[length:var(--u5-fs-md)] font-semibold">{city.cityName}</span>
            <span style={{ backgroundColor: "rgba(52, 211, 153, 0.14)", color: "rgba(110, 231, 183, 1)" }} className="u5-mono rounded-full px-2 py-0.5 text-[length:var(--u5-fs-xs)] font-medium">
              {tr("{0} 节点", city.nodes.length)}
            </span>
          </div>
          <div style={{ color: "rgba(148, 163, 184, 1)" }} className="u5-mono mt-1 text-[length:var(--u5-fs-xs)]">
            {city.lat.toFixed(2)}°N, {city.lon.toFixed(2)}°E
          </div>
        </div>
        <button type="button" onClick={onClose} aria-label={tr("关闭城市面板")} style={{ color: "rgba(148, 163, 184, 1)" }} className="rounded-[var(--u5-r-xs)] p-1 hover:opacity-100">
          <X size={16} />
        </button>
      </div>

      <div className="flex flex-1 flex-col gap-3 overflow-y-auto px-4 py-3">
        {city.nodes.length > 1 && (
          <div className="flex flex-wrap gap-1.5">
            {city.nodes.map((n) => {
              const on = n.id === activeNode.id;
              return (
                <button
                  key={n.id}
                  type="button"
                  onClick={() => onSelectNode(n.id)}
                  style={
                    on
                      ? { backgroundColor: "rgba(16, 185, 129, 0.22)", borderColor: "rgba(52, 211, 153, 0.55)", color: "rgba(236, 253, 245, 1)" }
                      : { backgroundColor: "rgba(255, 255, 255, 0.04)", borderColor: "rgba(255, 255, 255, 0.1)", color: "rgba(148, 163, 184, 1)" }
                  }
                  className="rounded-[var(--u5-r-xs)] border px-2.5 py-1 text-[length:var(--u5-fs-xs)] font-medium transition-colors"
                >
                  {n.code || n.name}
                </button>
              );
            })}
          </div>
        )}

        <div style={{ backgroundColor: "rgba(255, 255, 255, 0.04)", borderColor: "rgba(255, 255, 255, 0.08)" }} className="rounded-[var(--u5-r-ctrl)] border p-3">
          <div className="flex items-start justify-between gap-2">
            <div className="min-w-0">
              <div className="truncate text-[length:var(--u5-fs-base)] font-semibold">{activeNode.name}</div>
              <div style={{ color: "rgba(148, 163, 184, 1)" }} className="mt-0.5 text-[length:var(--u5-fs-xs)]">
                {[activeNode.code, activeNode.role].filter(Boolean).join(" / ")}
              </div>
            </div>
            <span
              style={{
                backgroundColor: activeNode.online ? "rgba(16, 185, 129, 0.18)" : "rgba(244, 63, 94, 0.18)",
                color: activeNode.online ? "rgba(110, 231, 183, 1)" : "rgba(253, 164, 175, 1)",
              }}
              className="shrink-0 rounded-full px-2 py-0.5 text-[length:var(--u5-fs-xs)] font-medium"
            >
              {activeNode.online ? tr("在线") : tr("异常")}
            </span>
          </div>

          <div className="u5-mono mt-2.5 grid grid-cols-2 gap-x-3 gap-y-1.5 text-[length:var(--u5-fs-xs)]">
            <div><span style={{ color: "rgba(148, 163, 184, 1)" }}>{tr("运营商 / 架构")}</span><div>{activeNode.carrier || "—"}</div></div>
            <div><span style={{ color: "rgba(148, 163, 184, 1)" }}>{tr("基础 RTT")}</span><div>{fmtMs(activeNode.rttMs)}</div></div>
            {activeNode.wan1RttMs ? <div><span style={{ color: "rgba(148, 163, 184, 1)" }}>WAN1</span><div>{fmtMs(activeNode.wan1RttMs)}</div></div> : null}
            {activeNode.wan2RttMs ? <div><span style={{ color: "rgba(148, 163, 184, 1)" }}>WAN2</span><div>{fmtMs(activeNode.wan2RttMs)}</div></div> : null}
            {activeNode.e2eBestMs ? <div><span style={{ color: "rgba(148, 163, 184, 1)" }}>{tr("代理 204")}</span><div style={{ color: "rgba(110, 231, 183, 1)" }}>{fmtMs(activeNode.e2eBestMs)}</div></div> : null}
            {activeNode.poolSummary ? <div><span style={{ color: "rgba(148, 163, 184, 1)" }}>{tr("后端池")}</span><div style={{ color: "rgba(196, 181, 253, 1)" }}>{activeNode.poolSummary}</div></div> : null}
          </div>

          {activeNode.activeGroups && activeNode.activeGroups.length > 0 && (
            <div className="mt-2.5 flex flex-wrap gap-1">
              {activeNode.activeGroups.map((g) => (
                <span key={g} style={{ backgroundColor: "rgba(59, 139, 255, 0.2)", color: "rgba(147, 197, 253, 1)" }} className="u5-mono rounded-full px-2 py-0.5 text-[length:var(--u5-fs-xs)] font-medium">
                  {g}
                </span>
              ))}
            </div>
          )}

          <button
            type="button"
            onClick={() => onProbeNode(activeNode.id)}
            style={{ backgroundColor: "rgba(16, 185, 129, 0.16)", borderColor: "rgba(52, 211, 153, 0.4)", color: "rgba(110, 231, 183, 1)" }}
            className="mt-3 flex w-full items-center justify-center gap-1.5 rounded-[var(--u5-r-xs)] border py-1.5 text-[length:var(--u5-fs-xs)] font-medium"
          >
            <span>{tr("在探测台测试此节点")}</span>
            <ArrowUpRight size={13} />
          </button>
        </div>

        {relatedPaths.length > 0 && (
          <div className="flex flex-col gap-1.5">
            <div style={{ color: "rgba(148, 163, 184, 1)" }} className="text-[length:var(--u5-fs-xs)] font-medium">{tr("途经完整链路")}</div>
            {relatedPaths.map((p) => {
              const traced = tracedPathId === p.id;
              return (
                <div
                  key={p.id}
                  style={{
                    backgroundColor: traced ? "rgba(251, 191, 36, 0.14)" : "rgba(255, 255, 255, 0.03)",
                    borderColor: traced ? "rgba(251, 191, 36, 0.55)" : "rgba(255, 255, 255, 0.08)",
                  }}
                  className="flex items-center justify-between gap-2 rounded-[var(--u5-r-xs)] border px-2.5 py-2"
                >
                  <button type="button" onClick={() => onTracePath(traced ? "" : p.id)} className="min-w-0 flex-1 text-left">
                    <div className="flex items-center gap-1.5">
                      <span style={{ backgroundColor: linkKindColorRgba(traced ? "trace" : p.kind) }} className="h-2 w-2 shrink-0 rounded-full" />
                      <span className="truncate text-[length:var(--u5-fs-xs)] font-medium">{p.name}</span>
                    </div>
                    <div style={{ color: "rgba(148, 163, 184, 1)" }} className="u5-mono mt-0.5 text-[length:var(--u5-fs-xs)]">
                      {linkKindLabel(p.kind)} {p.e2eMs ? `/ ${fmtMs(p.e2eMs)}` : p.underlayMs ? `/ ${fmtMs(p.underlayMs)}` : ""}
                    </div>
                  </button>
                  <button type="button" onClick={() => onProbePath(p.id)} aria-label={tr("分段诊断")} style={{ color: "rgba(110, 231, 183, 1)" }} className="shrink-0 p-1">
                    <ArrowUpRight size={14} />
                  </button>
                </div>
              );
            })}
          </div>
        )}

        {peerEdges.length > 0 && (
          <div className="flex flex-col gap-1.5">
            <div style={{ color: "rgba(148, 163, 184, 1)" }} className="text-[length:var(--u5-fs-xs)] font-medium">{tr("直连对端")}</div>
            {peerEdges.map((e) => {
              const peerId = e.from === activeNode.id ? e.to : e.from;
              const peer = nodeMap.get(peerId);
              if (!peer) return null;
              return (
                <button
                  key={e.id}
                  type="button"
                  onClick={() => onProbeNode(peer.id)}
                  style={{ borderColor: "rgba(255, 255, 255, 0.06)" }}
                  className="flex items-center justify-between gap-2 rounded-[var(--u5-r-xs)] border px-2.5 py-1.5 text-left hover:opacity-90"
                >
                  <div className="min-w-0">
                    <div className="flex items-center gap-1.5 text-[length:var(--u5-fs-xs)] font-medium">
                      <span style={{ backgroundColor: linkKindColorRgba(e.kind) }} className="h-1.5 w-1.5 rounded-full" />
                      <span className="truncate">{peer.name}</span>
                    </div>
                    <div style={{ color: "rgba(148, 163, 184, 1)" }} className="u5-mono mt-0.5 text-[length:var(--u5-fs-xs)]">
                      {[e.protocol, e.mtu ? `MTU ${e.mtu}` : ""].filter(Boolean).join(" / ")}
                    </div>
                  </div>
                  <span className="u5-mono shrink-0 text-[length:var(--u5-fs-xs)]">{fmtMs(e.segmentMs || e.rttMs || e.e2eMs)}</span>
                </button>
              );
            })}
          </div>
        )}
      </div>
    </aside>
  );
}

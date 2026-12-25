import { tr } from "../../i18n/index.ts";
import { useCallback, useContext, useMemo, useState } from "react";
import { LiveRefresh, pollVisible } from "../../engine/visiblePolling";
import { httpGet } from "../../lib/http";
import { useEffect } from "react";
import { CapsuleSeg } from "./UniFiPrimitives";
import { LinkGlobeCanvas } from "../../features/links/LinkGlobeCanvas";
import { LinkNodeDrawer } from "../../features/links/LinkNodeDrawer";
import { LinkMatrixView } from "../../features/links/LinkMatrixView";
import { LookingGlassView } from "../../features/links/LookingGlassView";
import {
  groupNodesByCity,
  type LinkTopoResponse,
  type LinkTopologySubTab,
  type ProbeSeed,
} from "../../features/links/linkTopologyTypes";

export type { LinkTopologySubTab };

interface LinkTopologyV5Props {
  subTab: LinkTopologySubTab;
  onSubTabChange: (tab: LinkTopologySubTab) => void;
  initialData?: LinkTopoResponse;
}

export function LinkTopologyV5({ subTab, onSubTabChange, initialData }: LinkTopologyV5Props) {
  const live = useContext(LiveRefresh);
  const [data, setData] = useState<LinkTopoResponse | null>(initialData ?? null);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState("");
  const [ui, setUi] = useState<{
    selectedCityId: string;
    selectedNodeId: string;
    tracedPathId: string;
    probeSeed: ProbeSeed | null;
  }>({ selectedCityId: "", selectedNodeId: "", tracedPathId: "", probeSeed: null });

  const loadSnapshot = useCallback(async (force = false) => {
    setRefreshing(true);
    try {
      const url = force ? "/api/v1/link-topology?refresh=1" : "/api/v1/link-topology";
      const res = await httpGet<LinkTopoResponse>(url, { cache: "no-store", timeoutMs: 18_000 });
      if (res && Array.isArray(res.nodes)) {
        setData(res);
        setError("");
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : tr("链路拓扑读取失败"));
    } finally {
      setRefreshing(false);
    }
  }, []);

  useEffect(() => {
    if (initialData) return;
    return pollVisible(() => loadSnapshot(false), () => {}, 25_000, live);
  }, [initialData, live, loadSnapshot]);

  const nodes = useMemo(() => data?.nodes ?? [], [data]);
  const links = useMemo(() => data?.links ?? [], [data]);
  const paths = useMemo(() => data?.paths ?? [], [data]);
  const cities = useMemo(() => groupNodesByCity(nodes), [nodes]);
  const selectedCity = useMemo(
    () => cities.find((c) => c.cityId === ui.selectedCityId) ?? null,
    [cities, ui.selectedCityId],
  );

  const handleSelectCity = useCallback((cityId: string) => {
    const city = cities.find((c) => c.cityId === cityId);
    setUi((prev) => ({
      ...prev,
      selectedCityId: prev.selectedCityId === cityId ? "" : cityId,
      selectedNodeId: city?.nodes[0]?.id ?? "",
    }));
  }, [cities]);

  const handleTracePath = useCallback((pathId: string) => {
    setUi((prev) => ({ ...prev, tracedPathId: pathId }));
    if (pathId && subTab !== "globe") onSubTabChange("globe");
  }, [onSubTabChange, subTab]);

  const handleProbePath = useCallback((pathId: string) => {
    setUi((prev) => ({
      ...prev,
      tracedPathId: pathId,
      probeSeed: { action: "path_check", pathId, autoRun: Date.now() },
    }));
    onSubTabChange("probe");
  }, [onSubTabChange]);

  const handleProbeNode = useCallback((nodeId: string, egress?: string) => {
    const node = nodes.find((n) => n.id === nodeId);
    if (node && node.directProbe === false && !egress) {
      const matchedPath =
        paths.find((p) => p.hops[p.hops.length - 1] === nodeId) ??
        paths.find((p) => p.hops.includes(nodeId));
      if (matchedPath) {
        setUi((prev) => ({
          ...prev,
          tracedPathId: matchedPath.id,
          probeSeed: { action: "path_check", pathId: matchedPath.id, nodeId, autoRun: Date.now() },
        }));
        onSubTabChange("probe");
        return;
      }
      if (node.proxyNodes?.[0]) {
        setUi((prev) => ({
          ...prev,
          probeSeed: { action: "proxy_delay", proxyNode: node.proxyNodes![0], nodeId, autoRun: Date.now() },
        }));
        onSubTabChange("probe");
        return;
      }
    }
    setUi((prev) => ({
      ...prev,
      probeSeed: { action: "traceroute", nodeId, egress: egress || "auto", autoRun: Date.now() },
    }));
    onSubTabChange("probe");
  }, [nodes, onSubTabChange, paths]);

  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
      <div className="flex items-center justify-between gap-2 border-b border-[var(--u5-hairline)] bg-[var(--u5-surface)] px-4 py-2 md:hidden">
        <CapsuleSeg<LinkTopologySubTab>
          value={subTab}
          onChange={onSubTabChange}
          options={[
            { id: "globe", label: tr("全球地球") },
            { id: "matrix", label: tr("延迟矩阵") },
            { id: "probe", label: tr("探测台") },
          ]}
        />
      </div>

      {!data && error ? (
        <div className="flex flex-1 flex-col items-center justify-center gap-3 p-8 text-center">
          <div className="text-[length:var(--u5-fs-sm)] text-[var(--u5-bad)]">{error}</div>
          <button type="button" onClick={() => void loadSnapshot(true)} className="u5-btn u5-btn-primary">
            {tr("重试连接")}
          </button>
        </div>
      ) : !data ? (
        <div className="flex flex-1 items-center justify-center p-8 text-[length:var(--u5-fs-base)] text-[var(--u5-ink-3)]">
          {tr("正在探测全网链路…")}
        </div>
      ) : nodes.length === 0 ? (
        <div className="flex flex-1 items-center justify-center p-8 text-[length:var(--u5-fs-base)] text-[var(--u5-ink-3)]">
          {tr("尚未在 site.json 中配置链路拓扑节点")}
        </div>
      ) : subTab === "globe" ? (
        <LinkGlobeCanvas
          nodes={nodes}
          links={links}
          paths={paths}
          cities={cities}
          selectedCityId={ui.selectedCityId}
          tracedPathId={ui.tracedPathId}
          refreshing={refreshing}
          onSelectCity={handleSelectCity}
          onClearTrace={() => setUi((prev) => ({ ...prev, tracedPathId: "" }))}
          onOpenTraceProbe={handleProbePath}
          onRefresh={() => void loadSnapshot(true)}
          drawer={
            selectedCity ? (
              <LinkNodeDrawer
                city={selectedCity}
                nodes={nodes}
                links={links}
                paths={paths}
                selectedNodeId={ui.selectedNodeId}
                tracedPathId={ui.tracedPathId}
                onSelectNode={(nid) => setUi((prev) => ({ ...prev, selectedNodeId: nid }))}
                onClose={() => setUi((prev) => ({ ...prev, selectedCityId: "" }))}
                onTracePath={(pid) => setUi((prev) => ({ ...prev, tracedPathId: pid }))}
                onProbeNode={(nid) => handleProbeNode(nid)}
                onProbePath={handleProbePath}
              />
            ) : null
          }
        />
      ) : subTab === "matrix" ? (
        <LinkMatrixView
          nodes={nodes}
          links={links}
          paths={paths}
          refreshing={refreshing}
          onRefresh={() => void loadSnapshot(true)}
          onTracePath={handleTracePath}
          onProbePath={handleProbePath}
          onProbeNode={handleProbeNode}
        />
      ) : (
        <LookingGlassView
          nodes={nodes}
          paths={paths}
          wanLinks={data.wanLinks}
          seed={ui.probeSeed}
          onTracePath={(pid) => setUi((prev) => ({ ...prev, tracedPathId: pid }))}
        />
      )}
    </div>
  );
}

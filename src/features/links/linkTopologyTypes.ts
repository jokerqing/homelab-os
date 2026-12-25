import { tr } from "../../i18n/index.ts";

export type LinkTopologySubTab = "globe" | "matrix" | "probe";
export type LinkKind = "dedicated" | "tunnel" | "direct" | "anycast";
export type CorridorFilter = "all" | "active" | "apac" | "transpacific";
export type GlobePreset = "global" | "home" | "apac" | "na";
export type ProbeAction = "path_check" | "traceroute" | "ping" | "proxy_delay";

export interface LinkTopoNode {
  id: string;
  name: string;
  code?: string;
  cityId: string;
  cityName: string;
  countryCode?: string;
  region?: string;
  lat: number;
  lon: number;
  tier?: string;
  role?: string;
  carrier?: string;
  endpoint?: string;
  protocols?: string[];
  proxyNodes?: string[];
  directProbe?: boolean;
  online: boolean;
  rttMs?: number;
  wan1RttMs?: number;
  wan2RttMs?: number;
  lossPct?: number;
  e2eBestMs?: number;
  activeGroups?: string[];
  poolSummary?: string;
  checkedAt?: number;
}

export interface LinkTopoEdge {
  id: string;
  from: string;
  to: string;
  kind: LinkKind;
  corridor?: string;
  label?: string;
  protocol?: string;
  wan?: string;
  mtu?: number;
  proxyNode?: string;
  rttMs?: number;
  segmentMs?: number;
  e2eMs?: number;
  active: boolean;
  activeGroups?: string[];
}

export interface LinkTopoPath {
  id: string;
  name: string;
  region?: string;
  regionLabel?: string;
  kind: LinkKind;
  wan?: string;
  wanLabel?: string;
  proxyNode?: string;
  policyGroup?: string;
  hops: string[];
  edgeIds?: string[];
  note?: string;
  underlayMs?: number;
  e2eMs?: number;
  active: boolean;
  activeGroups?: string[];
  status: string;
}

export interface LinkWANSummary {
  id: string;
  iface: string;
  label: string;
  online: boolean;
  ipv4?: string;
}

export interface LinkTopoResponse {
  ok: boolean;
  title?: string;
  sampledAt: number;
  nodes: LinkTopoNode[];
  links: LinkTopoEdge[];
  paths: LinkTopoPath[];
  wanLinks?: LinkWANSummary[];
}

export interface LinkCityGroup {
  cityId: string;
  cityName: string;
  countryCode: string;
  lat: number;
  lon: number;
  online: boolean;
  onlineCount: number;
  nodes: LinkTopoNode[];
}

export interface ProbeSeed {
  action: ProbeAction;
  pathId?: string;
  nodeId?: string;
  proxyNode?: string;
  egress?: string;
  autoRun?: number;
}

export interface PathHopResult {
  nodeId: string;
  name: string;
  code?: string;
  cityName: string;
  role?: string;
  online: boolean;
  rttMs?: number;
  segmentMs?: number;
  lossPct?: number;
  detail?: string;
  bottleneck?: boolean;
}

export interface TraceHopResult {
  hop: number;
  ip: string;
  label?: string;
  asnHint?: string;
  lossPct: number;
  avgMs: number;
  samples?: number[];
}

export interface PingProbeStats {
  sent: number;
  received: number;
  lossPct: number;
  minMs: number;
  avgMs: number;
  maxMs: number;
  jitterMs: number;
  samples?: number[];
  raw: string;
}

export interface ProbeResponse {
  ok: boolean;
  action: ProbeAction;
  label?: string;
  pathId?: string;
  pathName?: string;
  wan?: string;
  wanLabel?: string;
  egress?: string;
  dscp?: number;
  proxyNode?: string;
  delayMs?: number;
  verdict?: string;
  bottleneck?: string;
  e2eMs?: number;
  elapsedMs?: number;
  hops?: PathHopResult[] | TraceHopResult[];
  ping?: PingProbeStats;
  raw?: string;
}

export function groupNodesByCity(nodes: LinkTopoNode[]): LinkCityGroup[] {
  const map = new Map<string, LinkCityGroup>();
  for (const n of nodes) {
    const cid = n.cityId || n.id;
    let grp = map.get(cid);
    if (!grp) {
      grp = {
        cityId: cid,
        cityName: n.cityName || n.name,
        countryCode: (n.countryCode || "").toUpperCase(),
        lat: n.lat,
        lon: n.lon,
        online: false,
        onlineCount: 0,
        nodes: [],
      };
      map.set(cid, grp);
    }
    grp.nodes.push(n);
    if (n.online) {
      grp.online = true;
      grp.onlineCount += 1;
    }
  }
  return Array.from(map.values());
}

export function linkKindColorRgba(kind: string, alpha = 1): string {
  if (kind === "dedicated") return `rgba(52, 211, 153, ${alpha})`;
  if (kind === "tunnel") return `rgba(56, 189, 248, ${alpha})`;
  if (kind === "anycast") return `rgba(167, 139, 250, ${alpha})`;
  if (kind === "trace") return `rgba(251, 191, 36, ${alpha})`;
  return `rgba(45, 212, 191, ${alpha})`;
}

export function linkKindLabel(kind: string): string {
  if (kind === "dedicated") return tr("专线直连");
  if (kind === "tunnel") return tr("隧道干线");
  if (kind === "anycast") return tr("优选 CDN");
  if (kind === "trace") return tr("追踪路径");
  return tr("国际直连");
}

export function countryFlag(code?: string): string {
  const cc = (code || "").toUpperCase();
  if (cc.length !== 2) return "";
  return String.fromCodePoint(cc.charCodeAt(0) + 127397, cc.charCodeAt(1) + 127397);
}

export function fmtMs(val?: number | null): string {
  if (val == null || !Number.isFinite(val) || val <= 0) return "—";
  return val >= 100 ? `${Math.round(val)} ms` : `${val.toFixed(1)} ms`;
}

export function filterVisibleLinks(
  links: LinkTopoEdge[],
  paths: LinkTopoPath[],
  corridor: CorridorFilter,
  tracedPathId: string,
): { visibleIds: Set<string>; tracedEdgeIds: Set<string> } {
  const tracedPath = tracedPathId ? paths.find((p) => p.id === tracedPathId) : undefined;
  const tracedEdgeIds = new Set<string>(tracedPath?.edgeIds ?? []);
  const visibleIds = new Set<string>();
  for (const e of links) {
    if (tracedEdgeIds.has(e.id)) {
      visibleIds.add(e.id);
      continue;
    }
    if (corridor === "all") visibleIds.add(e.id);
    else if (corridor === "active" && e.active) visibleIds.add(e.id);
    else if (corridor === "apac" && (e.corridor === "apac" || e.corridor === "local")) visibleIds.add(e.id);
    else if (corridor === "transpacific" && (e.corridor === "transpacific" || e.corridor === "local")) visibleIds.add(e.id);
  }
  return { visibleIds, tracedEdgeIds };
}

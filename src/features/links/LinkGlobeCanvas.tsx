import { tr } from "../../i18n/index.ts";
import React, { useEffect, useMemo, useRef, useState } from "react";
import { IconRefresh as RefreshCw, IconX as X } from "../../components/v5/KubaiIcons";
import {
  GLOBE_PRESETS,
  getWorldCoastlineRings,
  layoutCityLabels,
  lerpLon,
  projectPoint,
  sampleArc3D,
  type GlobeCamera,
} from "./globeMath";
import { drawGlobeFrame, type GlobeArcItem } from "./globeRenderer";
import {
  filterVisibleLinks,
  linkKindColorRgba,
  type CorridorFilter,
  type GlobePreset,
  type LinkCityGroup,
  type LinkTopoEdge,
  type LinkTopoNode,
  type LinkTopoPath,
} from "./linkTopologyTypes";

interface LinkGlobeCanvasProps {
  nodes: LinkTopoNode[];
  links: LinkTopoEdge[];
  paths: LinkTopoPath[];
  cities: LinkCityGroup[];
  selectedCityId: string;
  tracedPathId: string;
  refreshing: boolean;
  onSelectCity: (cityId: string) => void;
  onClearTrace: () => void;
  onOpenTraceProbe: (pathId: string) => void;
  onRefresh: () => void;
  drawer?: React.ReactNode;
}

interface MarkerPos {
  city: LinkCityGroup;
  anchorX: number;
  anchorY: number;
  x: number;
  y: number;
}

export function LinkGlobeCanvas({
  nodes,
  links,
  paths,
  cities,
  selectedCityId,
  tracedPathId,
  refreshing,
  onSelectCity,
  onClearTrace,
  onOpenTraceProbe,
  onRefresh,
  drawer,
}: LinkGlobeCanvasProps) {
  const wrapRef = useRef<HTMLDivElement>(null);
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const camRef = useRef<GlobeCamera>({ ...GLOBE_PRESETS.global });
  const targetCamRef = useRef<GlobeCamera | null>(null);
  const dragRef = useRef<{ x: number; y: number; lat: number; lon: number } | null>(null);
  const [corridor, setCorridor] = useState<CorridorFilter>("all");
  const [preset, setPreset] = useState<GlobePreset>("global");
  const [autoRotate, setAutoRotate] = useState(true);
  const [markers, setMarkers] = useState<MarkerPos[]>([]);

  const nodeMap = useMemo(() => new Map(nodes.map((n) => [n.id, n])), [nodes]);
  const activeCountryCodes = useMemo(
    () => new Set(nodes.map((n) => (n.countryCode || "").toUpperCase()).filter(Boolean)),
    [nodes],
  );
  const tracedPath = useMemo(() => paths.find((p) => p.id === tracedPathId) ?? null, [paths, tracedPathId]);
  const onlineCount = useMemo(() => nodes.filter((n) => n.online).length, [nodes]);
  const { visibleIds, tracedEdgeIds } = useMemo(
    () => filterVisibleLinks(links, paths, corridor, tracedPathId),
    [links, paths, corridor, tracedPathId],
  );

  const arcData = useMemo<GlobeArcItem[]>(() => {
    const pairCounts = new Map<string, number>();
    return links
      .map((link) => {
        const a = nodeMap.get(link.from);
        const b = nodeMap.get(link.to);
        if (!a || !b || a.cityId === b.cityId) return null;
        const pk = [a.cityId, b.cityId].sort().join("|");
        const idx = pairCounts.get(pk) ?? 0;
        pairCounts.set(pk, idx + 1);
        const lane = idx === 0 ? 0 : idx % 2 === 1 ? Math.ceil(idx / 2) : -Math.ceil(idx / 2);
        return { link, points: sampleArc3D(a.lat, a.lon, b.lat, b.lon, lane, 42) };
      })
      .filter((x): x is GlobeArcItem => x !== null);
  }, [links, nodeMap]);

  useEffect(() => {
    if (!selectedCityId) return;
    const city = cities.find((c) => c.cityId === selectedCityId);
    if (city) {
      setAutoRotate(false);
      targetCamRef.current = { lat: city.lat, lon: city.lon, zoom: Math.max(camRef.current.zoom, 1.45) };
    }
  }, [selectedCityId, cities]);

  useEffect(() => {
    const rings = getWorldCoastlineRings();
    const reduceMotion = typeof window !== "undefined" && window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;
    let raf = 0;
    let lastMarkerSync = 0;
    let frameTime = 0;

    const draw = (now: number) => {
      const wrap = wrapRef.current;
      const canvas = canvasRef.current;
      if (!wrap || !canvas) return;
      const w = wrap.clientWidth;
      const h = wrap.clientHeight;
      if (w <= 0 || h <= 0) return;
      const dpr = Math.min(window.devicePixelRatio || 1, 2);
      if (canvas.width !== Math.round(w * dpr) || canvas.height !== Math.round(h * dpr)) {
        canvas.width = Math.round(w * dpr);
        canvas.height = Math.round(h * dpr);
      }
      const ctx = canvas.getContext("2d");
      if (!ctx) return;

      const cam = camRef.current;
      if (targetCamRef.current) {
        const tgt = targetCamRef.current;
        cam.lat += (tgt.lat - cam.lat) * 0.1;
        cam.lon = lerpLon(cam.lon, tgt.lon, 0.1);
        cam.zoom += (tgt.zoom - cam.zoom) * 0.1;
        if (Math.abs(tgt.lat - cam.lat) < 0.15 && Math.abs(tgt.zoom - cam.zoom) < 0.01) targetCamRef.current = null;
      } else if (autoRotate && !dragRef.current && !reduceMotion) {
        cam.lon = lerpLon(cam.lon, cam.lon + 0.04, 1);
      }

      ctx.save();
      ctx.scale(dpr, dpr);
      const { cx, cy, radius } = drawGlobeFrame({
        ctx,
        width: w,
        height: h,
        cam,
        rings,
        activeCountryCodes,
        arcData,
        visibleIds,
        tracedEdgeIds,
        tPulse: ((now || frameTime) * 0.00028) % 1,
        reduceMotion: Boolean(reduceMotion),
      });
      ctx.restore();

      if (now - lastMarkerSync > 50 || lastMarkerSync === 0) {
        lastMarkerSync = now;
        const cands = cities
          .map((city) => ({ city, p: projectPoint(city.lat, city.lon, cam.lat, cam.lon, radius, cx, cy) }))
          .filter(({ p }) => p.z > 0.08 && p.x > 16 && p.x < w - 16 && p.y > 56 && p.y < h - 56);
        const placed = layoutCityLabels(cands.map(({ city, p }) => ({ id: city.cityId, x: p.x, y: p.y, width: city.nodes.length > 1 ? 82 : 64, height: 26 })));
        const pMap = new Map(placed.map((pl) => [pl.id, pl]));
        setMarkers(
          cands.map(({ city, p }) => {
            const pl = pMap.get(city.cityId);
            return { city, anchorX: p.x, anchorY: p.y, x: pl?.x ?? p.x, y: pl?.y ?? p.y };
          }),
        );
      }

      frameTime += 16;
      if (!reduceMotion) raf = window.requestAnimationFrame(draw);
    };

    raf = window.requestAnimationFrame(draw);
    return () => window.cancelAnimationFrame(raf);
  }, [activeCountryCodes, arcData, autoRotate, cities, tracedEdgeIds, visibleIds]);

  const applyPreset = (next: GlobePreset) => {
    setPreset(next);
    setAutoRotate(next === "global");
    targetCamRef.current = { ...GLOBE_PRESETS[next] };
  };

  const corridorOptions: Array<{ id: CorridorFilter; label: string }> = [
    { id: "all", label: tr("全网") },
    { id: "active", label: tr("当前主用") },
    { id: "apac", label: tr("亚太专线") },
    { id: "transpacific", label: tr("跨太平洋") },
  ];
  const presetOptions: Array<{ id: GlobePreset; label: string }> = [
    { id: "global", label: tr("全景") },
    { id: "home", label: tr("境内") },
    { id: "apac", label: tr("亚太") },
    { id: "na", label: tr("北美") },
  ];

  return (
    <div
      ref={wrapRef}
      style={{ backgroundColor: "rgba(6, 9, 11, 1)" }}
      className="relative h-[calc(100dvh-100px)] min-h-[520px] w-full flex-1 overflow-hidden md:h-auto"
      onPointerDown={(e) => {
        if ((e.target as HTMLElement).closest("button,aside")) return;
        dragRef.current = { x: e.clientX, y: e.clientY, lat: camRef.current.lat, lon: camRef.current.lon };
        targetCamRef.current = null;
        setAutoRotate(false);
      }}
      onPointerMove={(e) => {
        const d = dragRef.current;
        if (!d) return;
        const speed = 0.24 / Math.max(0.8, camRef.current.zoom);
        camRef.current.lon = d.lon - (e.clientX - d.x) * speed;
        camRef.current.lat = Math.max(-75, Math.min(75, d.lat + (e.clientY - d.y) * speed));
      }}
      onPointerUp={() => { dragRef.current = null; }}
      onPointerLeave={() => { dragRef.current = null; }}
      onWheel={(e) => {
        targetCamRef.current = null;
        camRef.current.zoom = Math.max(0.72, Math.min(2.6, camRef.current.zoom - e.deltaY * 0.001));
      }}
    >
      <canvas ref={canvasRef} className="block h-full w-full cursor-grab active:cursor-grabbing" aria-label={tr("全球骨干链路地球视图")} />

      <svg className="pointer-events-none absolute inset-0 h-full w-full" aria-hidden="true">
        {markers.map((m) => (
          <g key={m.city.cityId}>
            <line x1={m.anchorX} y1={m.anchorY} x2={m.x} y2={m.y} stroke="rgba(52, 211, 153, 0.35)" strokeWidth="0.9" />
            <circle cx={m.anchorX} cy={m.anchorY} r="3" fill={m.city.online ? "rgba(52, 211, 153, 1)" : "rgba(248, 113, 113, 1)"} />
          </g>
        ))}
      </svg>

      {markers.map((m) => {
        const active = selectedCityId === m.city.cityId;
        return (
          <button
            key={m.city.cityId}
            type="button"
            onClick={() => onSelectCity(m.city.cityId)}
            style={{
              left: `${m.x}px`,
              top: `${m.y}px`,
              transform: "translate(-50%, -50%)",
              backgroundColor: active ? "rgba(16, 185, 129, 0.24)" : "rgba(12, 18, 22, 0.84)",
              borderColor: active ? "rgba(52, 211, 153, 0.9)" : "rgba(52, 211, 153, 0.32)",
              color: "rgba(241, 245, 249, 0.95)",
            }}
            className="absolute inline-flex items-center gap-1.5 whitespace-nowrap rounded-full border px-2 py-0.5 text-[length:var(--u5-fs-xs)] font-medium backdrop-blur-sm transition-colors"
          >
            <span style={{ backgroundColor: m.city.online ? "rgba(52, 211, 153, 1)" : "rgba(244, 63, 94, 1)" }} className="h-1.5 w-1.5 rounded-full" />
            <span>{m.city.cityName}</span>
            {m.city.nodes.length > 1 && <span style={{ color: "rgba(148, 163, 184, 1)" }} className="u5-mono">{m.city.nodes.length}</span>}
          </button>
        );
      })}

      <div className="pointer-events-none absolute inset-x-3 top-3 flex flex-wrap items-center justify-between gap-2">
        <div className="pointer-events-auto flex flex-wrap items-center gap-2">
          <div style={{ backgroundColor: "rgba(12, 18, 22, 0.82)", borderColor: "rgba(255, 255, 255, 0.1)" }} className="flex items-center gap-1 rounded-[var(--u5-r-ctrl)] border p-0.5 backdrop-blur-md">
            {corridorOptions.map((o) => (
              <button
                key={o.id}
                type="button"
                onClick={() => setCorridor(o.id)}
                style={corridor === o.id ? { backgroundColor: "rgba(16, 185, 129, 0.22)", color: "rgba(110, 231, 183, 1)" } : { color: "rgba(148, 163, 184, 1)" }}
                className="rounded-[var(--u5-r-xs)] px-2.5 py-1 text-[length:var(--u5-fs-xs)] font-medium transition-colors"
              >
                {o.label}
              </button>
            ))}
          </div>
          <div style={{ backgroundColor: "rgba(12, 18, 22, 0.82)", borderColor: "rgba(255, 255, 255, 0.1)" }} className="flex items-center gap-1 rounded-[var(--u5-r-ctrl)] border p-0.5 backdrop-blur-md">
            {presetOptions.map((o) => (
              <button
                key={o.id}
                type="button"
                onClick={() => applyPreset(o.id)}
                style={preset === o.id ? { backgroundColor: "rgba(255, 255, 255, 0.14)", color: "rgba(248, 250, 252, 1)" } : { color: "rgba(148, 163, 184, 1)" }}
                className="rounded-[var(--u5-r-xs)] px-2.5 py-1 text-[length:var(--u5-fs-xs)] font-medium transition-colors"
              >
                {o.label}
              </button>
            ))}
          </div>
        </div>
        <div className="pointer-events-auto flex items-center gap-1.5">
          <button
            type="button"
            onClick={() => setAutoRotate((v) => !v)}
            style={autoRotate ? { backgroundColor: "rgba(16, 185, 129, 0.22)", borderColor: "rgba(52, 211, 153, 0.45)", color: "rgba(110, 231, 183, 1)" } : { backgroundColor: "rgba(12, 18, 22, 0.82)", borderColor: "rgba(255, 255, 255, 0.12)", color: "rgba(203, 213, 225, 1)" }}
            className="rounded-[var(--u5-r-ctrl)] border px-2.5 py-1 text-[length:var(--u5-fs-xs)] font-medium backdrop-blur-md"
          >
            {autoRotate ? tr("自转中") : tr("已暂停")}
          </button>
          <button
            type="button"
            onClick={onRefresh}
            disabled={refreshing}
            style={{ backgroundColor: "rgba(12, 18, 22, 0.82)", borderColor: "rgba(255, 255, 255, 0.12)", color: "rgba(226, 232, 240, 1)" }}
            className="inline-flex items-center gap-1 rounded-[var(--u5-r-ctrl)] border px-2.5 py-1 text-[length:var(--u5-fs-xs)] font-medium backdrop-blur-md disabled:opacity-50"
          >
            <RefreshCw size={12} className={refreshing ? "animate-spin" : ""} />
            <span>{tr("刷新全网状态")}</span>
          </button>
        </div>
      </div>

      {tracedPath && (
        <div
          style={{ backgroundColor: "rgba(12, 18, 22, 0.9)", borderColor: "rgba(251, 191, 36, 0.55)", color: "rgba(254, 243, 199, 1)" }}
          className="absolute bottom-14 left-1/2 flex -translate-x-1/2 items-center gap-2 rounded-full border px-3.5 py-1.5 text-[length:var(--u5-fs-xs)] font-medium backdrop-blur-md"
        >
          <span style={{ backgroundColor: "rgba(251, 191, 36, 1)" }} className="h-2 w-2 rounded-full" />
          <span>{tracedPath.name}</span>
          <button type="button" onClick={() => onOpenTraceProbe(tracedPath.id)} style={{ color: "rgba(251, 191, 36, 1)" }} className="underline">
            {tr("探测台")}
          </button>
          <button type="button" onClick={onClearTrace} aria-label={tr("清除路径")} className="opacity-75 hover:opacity-100">
            <X size={13} />
          </button>
        </div>
      )}

      <div className="pointer-events-none absolute inset-x-3 bottom-3 flex flex-wrap items-center justify-between gap-2">
        <div style={{ backgroundColor: "rgba(12, 18, 22, 0.8)", borderColor: "rgba(255, 255, 255, 0.1)", color: "rgba(203, 213, 225, 1)" }} className="flex flex-wrap items-center gap-3 rounded-[var(--u5-r-ctrl)] border px-3 py-1.5 text-[length:var(--u5-fs-xs)] backdrop-blur-md">
          <span className="inline-flex items-center gap-1.5"><i style={{ backgroundColor: linkKindColorRgba("dedicated") }} className="h-0.5 w-3.5 rounded-full" />{tr("专线直连")}</span>
          <span className="inline-flex items-center gap-1.5"><i style={{ backgroundColor: linkKindColorRgba("tunnel") }} className="h-0.5 w-3.5 rounded-full" />{tr("隧道干线")}</span>
          <span className="inline-flex items-center gap-1.5"><i style={{ borderTop: `2px dashed ${linkKindColorRgba("direct")}` }} className="h-0 w-3.5" />{tr("国际直连")}</span>
          <span className="inline-flex items-center gap-1.5"><i style={{ backgroundColor: linkKindColorRgba("anycast") }} className="h-0.5 w-3.5 rounded-full" />{tr("优选 CDN")}</span>
          <span className="inline-flex items-center gap-1.5"><i style={{ backgroundColor: linkKindColorRgba("trace") }} className="h-0.5 w-3.5 rounded-full" />{tr("追踪路径")}</span>
        </div>
        <div style={{ backgroundColor: "rgba(12, 18, 22, 0.8)", borderColor: "rgba(255, 255, 255, 0.1)", color: "rgba(148, 163, 184, 1)" }} className="u5-mono rounded-[var(--u5-r-ctrl)] border px-3 py-1.5 text-[length:var(--u5-fs-xs)] backdrop-blur-md">
          {tr("{0} 城市 / {1}/{2} 节点 / {3} 链路", cities.length, onlineCount, nodes.length, links.length)}
        </div>
      </div>

      {drawer}
    </div>
  );
}

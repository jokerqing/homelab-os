import { tr } from "../../i18n/index.ts";
import React, { useEffect, useMemo, useRef, useState } from "react";
import { IconRefresh as RefreshCw, IconX as X } from "../../components/v5/KubaiIcons";
import { GLOBE_PRESETS, getWorldCoastlineRings, latLonToVec3, sampleArcVerts3D, wrapLon, type GlobeCamera } from "./globeMath";
import { drawGlobeFrame, projectCitiesOnGlobe, stepGlobeCamera, type CityVecItem, type GlobeArcItem } from "./globeRenderer";
import {
  filterVisibleLinks, linkKindColorRgba, type CorridorFilter, type GlobePreset,
  type LinkCityGroup, type LinkTopoEdge, type LinkTopoNode, type LinkTopoPath,
} from "./linkTopologyTypes";

interface LinkGlobeCanvasProps {
  nodes: LinkTopoNode[]; links: LinkTopoEdge[]; paths: LinkTopoPath[]; cities: LinkCityGroup[];
  selectedCityId: string; tracedPathId: string; refreshing: boolean;
  onSelectCity: (cityId: string) => void; onClearTrace: () => void;
  onOpenTraceProbe: (pathId: string) => void; onRefresh: () => void; drawer?: React.ReactNode;
}

interface DragState {
  id: number; x: number; y: number; startX: number; startY: number; t: number; moved: boolean; captured: boolean;
}

export function LinkGlobeCanvas({
  nodes, links, paths, cities, selectedCityId, tracedPathId, refreshing,
  onSelectCity, onClearTrace, onOpenTraceProbe, onRefresh, drawer,
}: LinkGlobeCanvasProps) {
  const wrapRef = useRef<HTMLDivElement>(null);
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const pillRefs = useRef(new Map<string, HTMLButtonElement>());
  const camRef = useRef<GlobeCamera>({ ...GLOBE_PRESETS.global });
  const targetCamRef = useRef<GlobeCamera | null>(null);
  const targetZoomRef = useRef(GLOBE_PRESETS.global.zoom);
  const dragRef = useRef<DragState | null>(null);
  const suppressClickRef = useRef(false);
  const velRef = useRef({ lon: 0, lat: 0 });
  const sizeRef = useRef({ w: 0, h: 0 });
  const lastInteractRef = useRef(0);
  const autoRampRef = useRef(1);
  const [corridor, setCorridor] = useState<CorridorFilter>("all");
  const [preset, setPreset] = useState<GlobePreset>("global");
  const [autoRotate, setAutoRotate] = useState(true);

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
        return { link, verts: sampleArcVerts3D(a.lat, a.lon, b.lat, b.lon, lane, 44) };
      })
      .filter((x): x is GlobeArcItem => x !== null);
  }, [links, nodeMap]);

  const cityItems = useMemo<CityVecItem<LinkCityGroup>[]>(
    () => cities.map((city) => {
      const [vx, vy, vz] = latLonToVec3(city.lat, city.lon);
      return { city, vx, vy, vz, width: city.nodes.length > 1 ? 82 : 64 };
    }),
    [cities],
  );

  const sceneRef = useRef({ activeCountryCodes, arcData, visibleIds, tracedEdgeIds, cityItems, autoRotate, selectedCityId });
  sceneRef.current = { activeCountryCodes, arcData, visibleIds, tracedEdgeIds, cityItems, autoRotate, selectedCityId };

  useEffect(() => {
    if (!selectedCityId) return;
    const city = cities.find((c) => c.cityId === selectedCityId);
    if (!city) return;
    const z = Math.max(camRef.current.zoom, 1.45);
    targetZoomRef.current = z;
    velRef.current = { lon: 0, lat: 0 };
    targetCamRef.current = { lat: city.lat, lon: city.lon, zoom: z };
  }, [selectedCityId, cities]);

  useEffect(() => {
    const wrap = wrapRef.current;
    if (!wrap) return;
    sizeRef.current = { w: wrap.clientWidth, h: wrap.clientHeight };
    const ro = typeof ResizeObserver === "undefined" ? null : new ResizeObserver((entries) => {
      const rect = entries[0]?.contentRect;
      if (rect) sizeRef.current = { w: Math.round(rect.width), h: Math.round(rect.height) };
    });
    ro?.observe(wrap);
    const onWheel = (e: WheelEvent) => {
      if ((e.target as HTMLElement | null)?.closest("aside")) return;
      e.preventDefault();
      targetCamRef.current = null;
      targetZoomRef.current = Math.max(0.72, Math.min(2.6, targetZoomRef.current * Math.exp(-e.deltaY * 0.0012)));
      lastInteractRef.current = performance.now();
    };
    const onPointerDown = (e: PointerEvent) => {
      if (e.pointerType === "mouse" && e.button !== 0) return;
      const target = e.target as HTMLElement | null;
      if (target?.closest("[data-globe-hud],aside")) return;
      const onCityBtn = Boolean(target?.closest("button"));
      const pid = e.pointerId ?? 1;
      suppressClickRef.current = false;
      if (!onCityBtn) {
        try { wrap.setPointerCapture?.(pid); } catch (err) { void err; }
      }
      dragRef.current = {
        id: pid, x: e.clientX, y: e.clientY, startX: e.clientX, startY: e.clientY,
        t: performance.now(), moved: false, captured: !onCityBtn,
      };
      targetCamRef.current = null;
      velRef.current = { lon: 0, lat: 0 };
      autoRampRef.current = 0;
    };
    const onPointerMove = (e: PointerEvent) => {
      const d = dragRef.current;
      const pid = e.pointerId ?? 1;
      if (!d || d.id !== pid) return;
      if (!d.moved) {
        if (Math.hypot(e.clientX - d.startX, e.clientY - d.startY) <= 4) return;
        d.moved = true;
        suppressClickRef.current = true;
        if (!d.captured) {
          try { wrap.setPointerCapture?.(pid); } catch (err) { void err; }
          d.captured = true;
        }
      }
      const now = performance.now();
      const dx = e.clientX - d.x;
      const dy = e.clientY - d.y;
      const dtMove = Math.max(0.004, Math.min(0.08, (now - d.t) / 1000));
      const degPerPx = Math.max(0.11, Math.min(0.38, 0.23 / Math.max(0.75, camRef.current.zoom)));
      const dLon = -dx * degPerPx;
      const dLat = dy * degPerPx;
      camRef.current.lon = wrapLon(camRef.current.lon + dLon);
      camRef.current.lat = Math.max(-75, Math.min(75, camRef.current.lat + dLat));
      velRef.current.lon = Math.max(-520, Math.min(520, velRef.current.lon * 0.3 + (dLon / dtMove) * 0.7));
      velRef.current.lat = Math.max(-340, Math.min(340, velRef.current.lat * 0.3 + (dLat / dtMove) * 0.7));
      d.x = e.clientX;
      d.y = e.clientY;
      d.t = now;
    };
    const endDrag = (e: PointerEvent | FocusEvent, zeroVel: boolean) => {
      const d = dragRef.current;
      if (!d) return;
      const pid = "pointerId" in e ? (e.pointerId ?? 1) : d.id;
      if (d.id !== pid) return;
      try { if (d.captured) wrap.releasePointerCapture?.(pid); } catch (err) { void err; }
      if (zeroVel || !d.moved || performance.now() - d.t > 120) velRef.current = { lon: 0, lat: 0 };
      dragRef.current = null;
      lastInteractRef.current = performance.now();
      if (d.moved) window.setTimeout(() => { suppressClickRef.current = false; }, 0);
    };
    const onPointerUp = (e: PointerEvent) => endDrag(e, false);
    const onPointerCancel = (e: PointerEvent) => endDrag(e, true);
    const onBlur = (e: FocusEvent) => endDrag(e, true);
    wrap.addEventListener("wheel", onWheel, { passive: false });
    wrap.addEventListener("pointerdown", onPointerDown);
    window.addEventListener("pointermove", onPointerMove);
    window.addEventListener("pointerup", onPointerUp);
    window.addEventListener("pointercancel", onPointerCancel);
    window.addEventListener("blur", onBlur);
    return () => {
      ro?.disconnect();
      wrap.removeEventListener("wheel", onWheel);
      wrap.removeEventListener("pointerdown", onPointerDown);
      window.removeEventListener("pointermove", onPointerMove);
      window.removeEventListener("pointerup", onPointerUp);
      window.removeEventListener("pointercancel", onPointerCancel);
      window.removeEventListener("blur", onBlur);
    };
  }, []);

  useEffect(() => {
    const rings = getWorldCoastlineRings();
    let raf = 0;
    let prevNow = 0;

    const draw = (now: number) => {
      const wrap = wrapRef.current;
      const canvas = canvasRef.current;
      if (!wrap || !canvas) {
        raf = window.requestAnimationFrame(draw);
        return;
      }
      const scene = sceneRef.current;
      let { w, h } = sizeRef.current;
      if (w <= 0 || h <= 0) {
        w = wrap.clientWidth;
        h = wrap.clientHeight;
        sizeRef.current = { w, h };
      }
      if (w <= 0 || h <= 0) {
        raf = window.requestAnimationFrame(draw);
        return;
      }
      const dpr = Math.min(window.devicePixelRatio || 1, 2);
      const pw = Math.round(w * dpr);
      const ph = Math.round(h * dpr);
      if (canvas.width !== pw || canvas.height !== ph) {
        canvas.width = pw;
        canvas.height = ph;
      }
      const ctx = canvas.getContext("2d");
      if (!ctx) {
        raf = window.requestAnimationFrame(draw);
        return;
      }

      const dt = prevNow > 0 ? Math.min(0.05, Math.max(0.001, (now - prevNow) / 1000)) : 1 / 60;
      prevNow = now;
      const cam = camRef.current;
      const stepped = stepGlobeCamera(cam, velRef.current, targetCamRef.current, targetZoomRef.current, {
        dt, now, dragging: Boolean(dragRef.current), autoRotate: scene.autoRotate,
        selected: Boolean(scene.selectedCityId), lastInteract: lastInteractRef.current, autoRamp: autoRampRef.current,
      });
      targetCamRef.current = stepped.targetCam;
      targetZoomRef.current = stepped.targetZoom;
      autoRampRef.current = stepped.autoRamp;

      const cx = w * 0.5;
      const cy = h * 0.51;
      const radius = Math.min(w, h) * 0.41 * cam.zoom;
      const proj = projectCitiesOnGlobe(scene.cityItems, cam, w, h, cx, cy, radius);

      ctx.save();
      ctx.scale(dpr, dpr);
      drawGlobeFrame({
        ctx, width: w, height: h, dpr, cam, rings,
        activeCountryCodes: scene.activeCountryCodes,
        arcData: scene.arcData,
        visibleIds: scene.visibleIds,
        tracedEdgeIds: scene.tracedEdgeIds,
        tPulse: (now * 0.00028) % 1,
        cityLeaders: proj.leaders,
      });
      ctx.restore();

      for (let i = 0; i < proj.visible.length; i++) {
        const v = proj.visible[i];
        const el = pillRefs.current.get(v.id);
        if (!el) continue;
        el.style.transform = `translate3d(${v.lx.toFixed(1)}px, ${v.ly.toFixed(1)}px, 0) translate(-50%, -50%)`;
        el.style.opacity = v.alpha.toFixed(2);
        el.style.pointerEvents = v.alpha > 0.2 ? "auto" : "none";
      }
      for (let i = 0; i < proj.hiddenIds.length; i++) {
        const el = pillRefs.current.get(proj.hiddenIds[i]);
        if (!el) continue;
        el.style.opacity = "0";
        el.style.pointerEvents = "none";
      }
      raf = window.requestAnimationFrame(draw);
    };

    raf = window.requestAnimationFrame(draw);
    return () => window.cancelAnimationFrame(raf);
  }, []);

  const applyPreset = (next: GlobePreset) => {
    setPreset(next);
    setAutoRotate(next === "global");
    const target = { ...GLOBE_PRESETS[next] };
    targetZoomRef.current = target.zoom;
    velRef.current = { lon: 0, lat: 0 };
    targetCamRef.current = target;
  };

  const corridorOptions: Array<{ id: CorridorFilter; label: string }> = [
    { id: "all", label: tr("全网") }, { id: "active", label: tr("当前主用") },
    { id: "apac", label: tr("亚太专线") }, { id: "transpacific", label: tr("跨太平洋") },
  ];
  const presetOptions: Array<{ id: GlobePreset; label: string }> = [
    { id: "global", label: tr("全景") }, { id: "home", label: tr("境内") },
    { id: "apac", label: tr("亚太") }, { id: "na", label: tr("北美") },
  ];

  return (
    <div
      ref={wrapRef}
      style={{ backgroundColor: "rgba(6, 9, 11, 1)" }}
      className="relative h-[calc(100dvh-100px)] min-h-[520px] w-full flex-1 touch-none select-none overflow-hidden md:h-[calc(100dvh-44px)]"
    >
      <canvas ref={canvasRef} className="absolute inset-0 block h-full w-full cursor-grab touch-none active:cursor-grabbing" aria-label={tr("全球骨干链路地球视图")} />
      {cities.map((city) => {
        const active = selectedCityId === city.cityId;
        return (
          <button
            key={city.cityId}
            ref={(el) => { if (el) pillRefs.current.set(city.cityId, el); else pillRefs.current.delete(city.cityId); }}
            type="button"
            onClick={() => { if (suppressClickRef.current) { suppressClickRef.current = false; return; } onSelectCity(city.cityId); }}
            style={{
              left: 0, top: 0, opacity: 0, pointerEvents: "none", willChange: "transform, opacity",
              backgroundColor: active ? "rgba(16, 185, 129, 0.28)" : "rgba(10, 16, 20, 0.9)",
              borderColor: active ? "rgba(52, 211, 153, 0.9)" : "rgba(52, 211, 153, 0.34)",
              color: "rgba(241, 245, 249, 0.95)",
            }}
            className="absolute inline-flex items-center gap-1.5 whitespace-nowrap rounded-full border px-2 py-0.5 text-[length:var(--u5-fs-xs)] font-medium transition-colors"
          >
            <span style={{ backgroundColor: city.online ? "rgba(52, 211, 153, 1)" : "rgba(244, 63, 94, 1)" }} className="h-1.5 w-1.5 rounded-full" />
            <span>{city.cityName}</span>
            {city.nodes.length > 1 && <span style={{ color: "rgba(148, 163, 184, 1)" }} className="u5-mono">{city.nodes.length}</span>}
          </button>
        );
      })}
      <div data-globe-hud="1" className="pointer-events-none absolute inset-x-3 top-3 flex flex-wrap items-center justify-between gap-2">
        <div className="pointer-events-auto flex flex-wrap items-center gap-2">
          <div style={{ backgroundColor: "rgba(12, 18, 22, 0.82)", borderColor: "rgba(255, 255, 255, 0.1)" }} className="flex items-center gap-1 rounded-[var(--u5-r-ctrl)] border p-0.5 backdrop-blur-md">
            {corridorOptions.map((o) => (
              <button key={o.id} type="button" onClick={() => setCorridor(o.id)} style={corridor === o.id ? { backgroundColor: "rgba(16, 185, 129, 0.22)", color: "rgba(110, 231, 183, 1)" } : { color: "rgba(148, 163, 184, 1)" }} className="rounded-[var(--u5-r-xs)] px-2.5 py-1 text-[length:var(--u5-fs-xs)] font-medium transition-colors">{o.label}</button>
            ))}
          </div>
          <div style={{ backgroundColor: "rgba(12, 18, 22, 0.82)", borderColor: "rgba(255, 255, 255, 0.1)" }} className="flex items-center gap-1 rounded-[var(--u5-r-ctrl)] border p-0.5 backdrop-blur-md">
            {presetOptions.map((o) => (
              <button key={o.id} type="button" onClick={() => applyPreset(o.id)} style={preset === o.id ? { backgroundColor: "rgba(255, 255, 255, 0.14)", color: "rgba(248, 250, 252, 1)" } : { color: "rgba(148, 163, 184, 1)" }} className="rounded-[var(--u5-r-xs)] px-2.5 py-1 text-[length:var(--u5-fs-xs)] font-medium transition-colors">{o.label}</button>
            ))}
          </div>
        </div>
        <div className="pointer-events-auto flex items-center gap-1.5">
          <button type="button" onClick={() => setAutoRotate((v) => !v)} style={autoRotate ? { backgroundColor: "rgba(16, 185, 129, 0.22)", borderColor: "rgba(52, 211, 153, 0.45)", color: "rgba(110, 231, 183, 1)" } : { backgroundColor: "rgba(12, 18, 22, 0.82)", borderColor: "rgba(255, 255, 255, 0.12)", color: "rgba(203, 213, 225, 1)" }} className="rounded-[var(--u5-r-ctrl)] border px-2.5 py-1 text-[length:var(--u5-fs-xs)] font-medium backdrop-blur-md">{autoRotate ? tr("自转中") : tr("已暂停")}</button>
          <button type="button" onClick={onRefresh} disabled={refreshing} style={{ backgroundColor: "rgba(12, 18, 22, 0.82)", borderColor: "rgba(255, 255, 255, 0.12)", color: "rgba(226, 232, 240, 1)" }} className="inline-flex items-center gap-1 rounded-[var(--u5-r-ctrl)] border px-2.5 py-1 text-[length:var(--u5-fs-xs)] font-medium backdrop-blur-md disabled:opacity-50">
            <RefreshCw size={12} className={refreshing ? "animate-spin" : ""} />
            <span>{tr("刷新全网状态")}</span>
          </button>
        </div>
      </div>
      {tracedPath && (
        <div data-globe-hud="1" style={{ backgroundColor: "rgba(12, 18, 22, 0.9)", borderColor: "rgba(251, 191, 36, 0.55)", color: "rgba(254, 243, 199, 1)" }} className="absolute bottom-14 left-1/2 flex -translate-x-1/2 items-center gap-2 rounded-full border px-3.5 py-1.5 text-[length:var(--u5-fs-xs)] font-medium backdrop-blur-md">
          <span style={{ backgroundColor: "rgba(251, 191, 36, 1)" }} className="h-2 w-2 rounded-full" />
          <span>{tracedPath.name}</span>
          <button type="button" onClick={() => onOpenTraceProbe(tracedPath.id)} style={{ color: "rgba(251, 191, 36, 1)" }} className="underline">{tr("探测台")}</button>
          <button type="button" onClick={onClearTrace} aria-label={tr("清除路径")} className="opacity-75 hover:opacity-100"><X size={13} /></button>
        </div>
      )}
      <div data-globe-hud="1" className="pointer-events-none absolute inset-x-3 bottom-3 flex flex-wrap items-center justify-between gap-2">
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

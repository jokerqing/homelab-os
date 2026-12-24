import {
  projectPoint,
  type GlobeCamera,
  type SphericalRing,
} from "./globeMath";
import { linkKindColorRgba, type LinkTopoEdge } from "./linkTopologyTypes";

export interface GlobeArcItem {
  link: LinkTopoEdge;
  points: Array<{ lat: number; lon: number; alt: number }>;
}

export interface DrawGlobeParams {
  ctx: CanvasRenderingContext2D;
  width: number;
  height: number;
  cam: GlobeCamera;
  rings: SphericalRing[];
  activeCountryCodes: Set<string>;
  arcData: GlobeArcItem[];
  visibleIds: Set<string>;
  tracedEdgeIds: Set<string>;
  tPulse: number;
  reduceMotion: boolean;
}

export function drawGlobeFrame({
  ctx,
  width: w,
  height: h,
  cam,
  rings,
  activeCountryCodes,
  arcData,
  visibleIds,
  tracedEdgeIds,
  tPulse,
  reduceMotion,
}: DrawGlobeParams): { cx: number; cy: number; radius: number } {
  const cx = w * 0.5;
  const cy = h * 0.51;
  const radius = Math.min(w, h) * 0.41 * cam.zoom;

  ctx.fillStyle = "rgba(6, 9, 11, 1)";
  ctx.fillRect(0, 0, w, h);

  const halo = ctx.createRadialGradient(cx, cy, radius * 0.85, cx, cy, radius * 1.24);
  halo.addColorStop(0, "rgba(16, 185, 129, 0.14)");
  halo.addColorStop(0.55, "rgba(6, 78, 59, 0.08)");
  halo.addColorStop(1, "rgba(6, 9, 11, 0)");
  ctx.fillStyle = halo;
  ctx.beginPath();
  ctx.arc(cx, cy, radius * 1.24, 0, Math.PI * 2);
  ctx.fill();

  const sphereGrad = ctx.createRadialGradient(cx - radius * 0.25, cy - radius * 0.25, radius * 0.08, cx, cy, radius);
  sphereGrad.addColorStop(0, "rgba(13, 28, 30, 0.98)");
  sphereGrad.addColorStop(0.75, "rgba(8, 16, 20, 0.98)");
  sphereGrad.addColorStop(1, "rgba(6, 10, 14, 1)");
  ctx.fillStyle = sphereGrad;
  ctx.beginPath();
  ctx.arc(cx, cy, radius, 0, Math.PI * 2);
  ctx.fill();
  ctx.strokeStyle = "rgba(52, 211, 153, 0.26)";
  ctx.lineWidth = 1.2;
  ctx.stroke();

  ctx.save();
  ctx.beginPath();
  ctx.arc(cx, cy, radius, 0, Math.PI * 2);
  ctx.clip();

  ctx.strokeStyle = "rgba(52, 211, 153, 0.07)";
  ctx.lineWidth = 0.7;
  for (let lat = -60; lat <= 60; lat += 30) {
    ctx.beginPath();
    let pen = false;
    for (let lon = -180; lon <= 180; lon += 6) {
      const p = projectPoint(lat, lon, cam.lat, cam.lon, radius, cx, cy);
      if (p.visible) {
        if (!pen) ctx.moveTo(p.x, p.y);
        else ctx.lineTo(p.x, p.y);
        pen = true;
      } else pen = false;
    }
    ctx.stroke();
  }
  for (let lon = -180; lon < 180; lon += 30) {
    ctx.beginPath();
    let pen = false;
    for (let lat = -84; lat <= 84; lat += 6) {
      const p = projectPoint(lat, lon, cam.lat, cam.lon, radius, cx, cy);
      if (p.visible) {
        if (!pen) ctx.moveTo(p.x, p.y);
        else ctx.lineTo(p.x, p.y);
        pen = true;
      } else pen = false;
    }
    ctx.stroke();
  }

  for (const ring of rings) {
    const isPop = activeCountryCodes.has(ring.code);
    ctx.beginPath();
    let pen = false;
    for (let i = 0; i < ring.points.length; i++) {
      const p = projectPoint(ring.points[i][0], ring.points[i][1], cam.lat, cam.lon, radius, cx, cy);
      if (p.z > -0.05) {
        if (!pen) ctx.moveTo(p.x, p.y);
        else ctx.lineTo(p.x, p.y);
        pen = true;
      } else pen = false;
    }
    if (pen) {
      ctx.fillStyle = isPop ? "rgba(16, 185, 129, 0.14)" : "rgba(15, 36, 38, 0.55)";
      ctx.strokeStyle = isPop ? "rgba(52, 211, 153, 0.5)" : "rgba(52, 211, 153, 0.2)";
      ctx.lineWidth = isPop ? 0.9 : 0.55;
      ctx.fill();
      ctx.stroke();
    }
  }
  ctx.restore();

  for (const item of arcData) {
    const { link, points } = item;
    if (!visibleIds.has(link.id)) continue;
    const isTraced = tracedEdgeIds.has(link.id);
    const dim = tracedEdgeIds.size > 0 && !isTraced;
    ctx.save();
    ctx.beginPath();
    let pen = false;
    for (let i = 0; i < points.length; i++) {
      const p = projectPoint(points[i].lat, points[i].lon, cam.lat, cam.lon, radius, cx, cy, points[i].alt);
      if (p.z > -0.18) {
        if (!pen) ctx.moveTo(p.x, p.y);
        else ctx.lineTo(p.x, p.y);
        pen = true;
      } else pen = false;
    }
    ctx.strokeStyle = isTraced ? linkKindColorRgba("trace", 0.95) : linkKindColorRgba(link.kind, dim ? 0.15 : link.active ? 0.85 : 0.42);
    ctx.lineWidth = isTraced ? 2.8 : link.active ? 1.8 : 1.15;
    if (link.kind === "direct" && !isTraced) ctx.setLineDash([5, 5]);
    if (link.kind === "anycast" && !isTraced) ctx.setLineDash([2, 4]);
    ctx.stroke();
    ctx.setLineDash([]);

    if (!dim && !reduceMotion) {
      const idx = Math.floor(((tPulse + (link.id.charCodeAt(0) % 7) * 0.13) % 1) * (points.length - 1));
      const pt = projectPoint(points[idx].lat, points[idx].lon, cam.lat, cam.lon, radius, cx, cy, points[idx].alt);
      if (pt.z > -0.05) {
        ctx.fillStyle = isTraced ? "rgba(253, 224, 71, 0.98)" : linkKindColorRgba(link.kind, 0.95);
        ctx.beginPath();
        ctx.arc(pt.x, pt.y, isTraced ? 3.5 : 2.3, 0, Math.PI * 2);
        ctx.fill();
      }
    }
    ctx.restore();
  }

  return { cx, cy, radius };
}

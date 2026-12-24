import {
  getGraticuleLines,
  layoutCityLabels,
  lerpLon,
  wrapLon,
  type GlobeCamera,
  type SphericalRing,
} from "./globeMath";
import { linkKindColorRgba, type LinkTopoEdge } from "./linkTopologyTypes";

export interface GlobeArcItem {
  link: LinkTopoEdge;
  verts: Float32Array;
}

export interface CityLeader {
  ax: number;
  ay: number;
  lx: number;
  ly: number;
  online: boolean;
  alpha: number;
}

export interface CityVecItem<T = { cityId: string; online: boolean }> {
  city: T;
  vx: number;
  vy: number;
  vz: number;
  width: number;
}

export interface ProjectedCity<T = { cityId: string; online: boolean }> {
  id: string;
  city: T;
  ax: number;
  ay: number;
  lx: number;
  ly: number;
  alpha: number;
}

export function stepGlobeCamera(
  cam: GlobeCamera,
  vel: { lon: number; lat: number },
  targetCam: GlobeCamera | null,
  targetZoom: number,
  opts: { dt: number; now: number; dragging: boolean; autoRotate: boolean; selected: boolean; lastInteract: number; autoRamp: number },
): { targetCam: GlobeCamera | null; targetZoom: number; autoRamp: number } {
  let nextTarget = targetCam;
  let nextZoom = targetZoom;
  let nextRamp = opts.autoRamp;
  if (nextTarget) {
    const k = 1 - Math.exp(-8.5 * opts.dt);
    cam.lat += (nextTarget.lat - cam.lat) * k;
    cam.lon = lerpLon(cam.lon, nextTarget.lon, k);
    cam.zoom += (nextTarget.zoom - cam.zoom) * k;
    nextZoom = nextTarget.zoom;
    let lonDiff = Math.abs(nextTarget.lon - cam.lon);
    if (lonDiff > 180) lonDiff = 360 - lonDiff;
    if (Math.abs(nextTarget.lat - cam.lat) < 0.08 && lonDiff < 0.08 && Math.abs(nextTarget.zoom - cam.zoom) < 0.005) {
      cam.lat = nextTarget.lat;
      cam.lon = wrapLon(nextTarget.lon);
      cam.zoom = nextTarget.zoom;
      nextTarget = null;
    }
    return { targetCam: nextTarget, targetZoom: nextZoom, autoRamp: nextRamp };
  }
  cam.zoom += (nextZoom - cam.zoom) * (1 - Math.exp(-14 * opts.dt));
  if (!opts.dragging) {
    if (Math.abs(vel.lon) > 0.05 || Math.abs(vel.lat) > 0.05) {
      cam.lon = wrapLon(cam.lon + vel.lon * opts.dt);
      cam.lat = Math.max(-75, Math.min(75, cam.lat + vel.lat * opts.dt));
      const decay = Math.pow(0.04, opts.dt);
      vel.lon *= decay;
      vel.lat *= decay;
    } else {
      vel.lon = 0;
      vel.lat = 0;
    }
    if (opts.autoRotate && !opts.selected && opts.now - opts.lastInteract > 1200) {
      nextRamp = Math.min(1, nextRamp + opts.dt * 1.6);
      cam.lon = wrapLon(cam.lon + 8.0 * nextRamp * opts.dt);
    } else {
      nextRamp = 0;
    }
  }
  return { targetCam: nextTarget, targetZoom: nextZoom, autoRamp: nextRamp };
}

export function projectCitiesOnGlobe<T extends { cityId: string; online: boolean }>(
  items: CityVecItem<T>[],
  cam: GlobeCamera,
  w: number,
  h: number,
  cx: number,
  cy: number,
  radius: number,
): { visible: ProjectedCity<T>[]; hiddenIds: string[]; leaders: CityLeader[] } {
  const phi0 = cam.lat * DEG;
  const lam0 = cam.lon * DEG;
  const sinPhi0 = Math.sin(phi0);
  const cosPhi0 = Math.cos(phi0);
  const sinLam0 = Math.sin(lam0);
  const cosLam0 = Math.cos(lam0);
  const front: Array<{ item: CityVecItem<T>; ax: number; ay: number; alpha: number }> = [];
  const hiddenIds: string[] = [];
  for (let i = 0; i < items.length; i++) {
    const it = items[i];
    const x3 = it.vx * cosLam0 - it.vz * sinLam0;
    const rz = it.vz * cosLam0 + it.vx * sinLam0;
    const y3 = cosPhi0 * it.vy - sinPhi0 * rz;
    const z3 = sinPhi0 * it.vy + cosPhi0 * rz;
    const ax = cx + x3 * radius;
    const ay = cy - y3 * radius;
    if (z3 > 0.03 && ax > 16 && ax < w - 16 && ay > 52 && ay < h - 52) {
      front.push({ item: it, ax, ay, alpha: Math.min(1, Math.max(0, (z3 - 0.03) / 0.18)) });
    } else {
      hiddenIds.push(it.city.cityId);
    }
  }
  const placed = layoutCityLabels(front.map((f) => ({ id: f.item.city.cityId, x: f.ax, y: f.ay, width: f.item.width, height: 26 })));
  const pMap = new Map(placed.map((pl) => [pl.id, pl]));
  const visible: ProjectedCity<T>[] = front.map((f) => {
    const pl = pMap.get(f.item.city.cityId);
    return { id: f.item.city.cityId, city: f.item.city, ax: f.ax, ay: f.ay, lx: pl?.x ?? f.ax, ly: pl?.y ?? f.ay, alpha: f.alpha };
  });
  const leaders: CityLeader[] = visible.map((v) => ({ ax: v.ax, ay: v.ay, lx: v.lx, ly: v.ly, online: v.city.online, alpha: v.alpha }));
  return { visible, hiddenIds, leaders };
}

export interface DrawGlobeParams {
  ctx: CanvasRenderingContext2D;
  width: number;
  height: number;
  dpr?: number;
  cam: GlobeCamera;
  rings: SphericalRing[];
  activeCountryCodes: Set<string>;
  arcData: GlobeArcItem[];
  visibleIds: Set<string>;
  tracedEdgeIds: Set<string>;
  tPulse: number;
  cityLeaders?: CityLeader[];
}

const DEG = Math.PI / 180;

let sphereCacheKey = "";
let sphereCacheCanvas: HTMLCanvasElement | null = null;

function paintSphereBase(ctx: CanvasRenderingContext2D, w: number, h: number, cx: number, cy: number, radius: number) {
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
}

function drawCachedBase(
  ctx: CanvasRenderingContext2D,
  w: number,
  h: number,
  dpr: number,
  cx: number,
  cy: number,
  radius: number,
) {
  if (typeof document === "undefined") {
    paintSphereBase(ctx, w, h, cx, cy, radius);
    return;
  }
  const pw = Math.round(w * dpr);
  const ph = Math.round(h * dpr);
  const key = `${pw}x${ph}:${Math.round(radius * 10)}`;
  if (!sphereCacheCanvas || sphereCacheKey !== key) {
    if (!sphereCacheCanvas) sphereCacheCanvas = document.createElement("canvas");
    sphereCacheCanvas.width = pw;
    sphereCacheCanvas.height = ph;
    const octx = sphereCacheCanvas.getContext("2d");
    if (!octx) {
      paintSphereBase(ctx, w, h, cx, cy, radius);
      return;
    }
    octx.save();
    octx.scale(dpr, dpr);
    paintSphereBase(octx, w, h, cx, cy, radius);
    octx.restore();
    sphereCacheKey = key;
  }
  ctx.drawImage(sphereCacheCanvas, 0, 0, w, h);
}

interface RingEntry {
  ring: SphericalRing;
  dot: number;
}

function traceRingsFill(
  ctx: CanvasRenderingContext2D,
  bucket: RingEntry[],
  cosLam0: number,
  sinLam0: number,
  cosPhi0: number,
  sinPhi0: number,
  cx: number,
  cy: number,
  radius: number,
) {
  if (bucket.length === 0) return;
  ctx.beginPath();
  for (let b = 0; b < bucket.length; b++) {
    const { ring, dot } = bucket[b];
    const verts = ring.verts;
    const len = verts.length;
    if (len < 9) continue;
    if (dot > ring.sinRad) {
      // Entire ring lies cleanly in the front hemisphere.
      for (let i = 0; i < len; i += 3) {
        const ux = verts[i];
        const uy = verts[i + 1];
        const uz = verts[i + 2];
        const x3 = ux * cosLam0 - uz * sinLam0;
        const rz = uz * cosLam0 + ux * sinLam0;
        const y3 = cosPhi0 * uy - sinPhi0 * rz;
        if (i === 0) ctx.moveTo(cx + x3 * radius, cy - y3 * radius);
        else ctx.lineTo(cx + x3 * radius, cy - y3 * radius);
      }
      ctx.closePath();
      continue;
    }
    // Straddling horizon: clamp back vertices onto the limb circle with interpolated crossings.
    let started = false;
    let px = 0;
    let py = 0;
    let pz = 0;
    for (let i = 0; i <= len; i += 3) {
      const idx = i === len ? 0 : i;
      const ux = verts[idx];
      const uy = verts[idx + 1];
      const uz = verts[idx + 2];
      const x3 = ux * cosLam0 - uz * sinLam0;
      const rz = uz * cosLam0 + ux * sinLam0;
      const y3 = cosPhi0 * uy - sinPhi0 * rz;
      const z3 = sinPhi0 * uy + cosPhi0 * rz;
      if (i > 0 && (pz >= 0) !== (z3 >= 0)) {
        const t = pz / (pz - z3);
        const ix = px + (x3 - px) * t;
        const iy = py + (y3 - py) * t;
        const inv = radius / (Math.hypot(ix, iy) || 1);
        ctx.lineTo(cx + ix * inv, cy - iy * inv);
      }
      let sx: number;
      let sy: number;
      if (z3 >= 0) {
        sx = cx + x3 * radius;
        sy = cy - y3 * radius;
      } else {
        const inv = radius / (Math.hypot(x3, y3) || 1);
        sx = cx + x3 * inv;
        sy = cy - y3 * inv;
      }
      if (!started) {
        ctx.moveTo(sx, sy);
        started = true;
      } else if (i < len) {
        ctx.lineTo(sx, sy);
      }
      px = x3;
      py = y3;
      pz = z3;
    }
    ctx.closePath();
  }
  ctx.fill();
}

function traceRingsStroke(
  ctx: CanvasRenderingContext2D,
  bucket: RingEntry[],
  cosLam0: number,
  sinLam0: number,
  cosPhi0: number,
  sinPhi0: number,
  cx: number,
  cy: number,
  radius: number,
) {
  if (bucket.length === 0) return;
  ctx.beginPath();
  for (let b = 0; b < bucket.length; b++) {
    const { ring, dot } = bucket[b];
    const verts = ring.verts;
    const len = verts.length;
    if (len < 9) continue;
    if (dot > ring.sinRad) {
      for (let i = 0; i < len; i += 3) {
        const ux = verts[i];
        const uy = verts[i + 1];
        const uz = verts[i + 2];
        const x3 = ux * cosLam0 - uz * sinLam0;
        const rz = uz * cosLam0 + ux * sinLam0;
        const y3 = cosPhi0 * uy - sinPhi0 * rz;
        if (i === 0) ctx.moveTo(cx + x3 * radius, cy - y3 * radius);
        else ctx.lineTo(cx + x3 * radius, cy - y3 * radius);
      }
      ctx.closePath();
      continue;
    }
    let pen = false;
    let px = 0;
    let py = 0;
    let pz = 0;
    for (let i = 0; i <= len; i += 3) {
      const idx = i === len ? 0 : i;
      const ux = verts[idx];
      const uy = verts[idx + 1];
      const uz = verts[idx + 2];
      const x3 = ux * cosLam0 - uz * sinLam0;
      const rz = uz * cosLam0 + ux * sinLam0;
      const y3 = cosPhi0 * uy - sinPhi0 * rz;
      const z3 = sinPhi0 * uy + cosPhi0 * rz;
      if (i > 0 && (pz >= 0) !== (z3 >= 0)) {
        const t = pz / (pz - z3);
        const ix = px + (x3 - px) * t;
        const iy = py + (y3 - py) * t;
        const inv = radius / (Math.hypot(ix, iy) || 1);
        if (z3 >= 0) {
          ctx.moveTo(cx + ix * inv, cy - iy * inv);
          ctx.lineTo(cx + x3 * radius, cy - y3 * radius);
          pen = true;
        } else {
          ctx.lineTo(cx + ix * inv, cy - iy * inv);
          pen = false;
        }
      } else if (z3 >= 0) {
        if (!pen) {
          ctx.moveTo(cx + x3 * radius, cy - y3 * radius);
          pen = true;
        } else {
          ctx.lineTo(cx + x3 * radius, cy - y3 * radius);
        }
      } else {
        pen = false;
      }
      px = x3;
      py = y3;
      pz = z3;
    }
  }
  ctx.stroke();
}

export function drawGlobeFrame({
  ctx,
  width: w,
  height: h,
  dpr = 1,
  cam,
  rings,
  activeCountryCodes,
  arcData,
  visibleIds,
  tracedEdgeIds,
  tPulse,
  cityLeaders,
}: DrawGlobeParams): { cx: number; cy: number; radius: number } {
  const cx = w * 0.5;
  const cy = h * 0.51;
  const radius = Math.min(w, h) * 0.41 * cam.zoom;

  drawCachedBase(ctx, w, h, dpr, cx, cy, radius);

  const phi0 = cam.lat * DEG;
  const lam0 = cam.lon * DEG;
  const sinPhi0 = Math.sin(phi0);
  const cosPhi0 = Math.cos(phi0);
  const sinLam0 = Math.sin(lam0);
  const cosLam0 = Math.cos(lam0);
  const camX = cosPhi0 * sinLam0;
  const camY = sinPhi0;
  const camZ = cosPhi0 * cosLam0;

  // 1. Batched graticule (1 beginPath + 1 stroke).
  const graticule = getGraticuleLines();
  ctx.strokeStyle = "rgba(52, 211, 153, 0.075)";
  ctx.lineWidth = 0.7;
  ctx.beginPath();
  for (let g = 0; g < graticule.length; g++) {
    const line = graticule[g];
    let pen = false;
    for (let i = 0; i < line.length; i += 3) {
      const ux = line[i];
      const uy = line[i + 1];
      const uz = line[i + 2];
      const x3 = ux * cosLam0 - uz * sinLam0;
      const rz = uz * cosLam0 + ux * sinLam0;
      const y3 = cosPhi0 * uy - sinPhi0 * rz;
      const z3 = sinPhi0 * uy + cosPhi0 * rz;
      if (z3 >= 0) {
        if (!pen) {
          ctx.moveTo(cx + x3 * radius, cy - y3 * radius);
          pen = true;
        } else {
          ctx.lineTo(cx + x3 * radius, cy - y3 * radius);
        }
      } else {
        pen = false;
      }
    }
  }
  ctx.stroke();

  // 2. Partition visible rings into regular & PoP buckets (backface sphere culling).
  const regularRings: RingEntry[] = [];
  const popRings: RingEntry[] = [];
  for (let r = 0; r < rings.length; r++) {
    const ring = rings[r];
    const dot = ring.cx * camX + ring.cy * camY + ring.cz * camZ;
    if (dot <= -ring.sinRad) continue;
    if (activeCountryCodes.has(ring.code)) popRings.push({ ring, dot });
    else regularRings.push({ ring, dot });
  }

  ctx.fillStyle = "rgba(15, 36, 38, 0.56)";
  traceRingsFill(ctx, regularRings, cosLam0, sinLam0, cosPhi0, sinPhi0, cx, cy, radius);
  ctx.strokeStyle = "rgba(52, 211, 153, 0.21)";
  ctx.lineWidth = 0.6;
  traceRingsStroke(ctx, regularRings, cosLam0, sinLam0, cosPhi0, sinPhi0, cx, cy, radius);

  ctx.fillStyle = "rgba(16, 185, 129, 0.16)";
  traceRingsFill(ctx, popRings, cosLam0, sinLam0, cosPhi0, sinPhi0, cx, cy, radius);
  ctx.strokeStyle = "rgba(52, 211, 153, 0.54)";
  ctx.lineWidth = 0.95;
  traceRingsStroke(ctx, popRings, cosLam0, sinLam0, cosPhi0, sinPhi0, cx, cy, radius);

  // 3. Crisp globe rim on top.
  ctx.strokeStyle = "rgba(52, 211, 153, 0.28)";
  ctx.lineWidth = 1.2;
  ctx.beginPath();
  ctx.arc(cx, cy, radius, 0, Math.PI * 2);
  ctx.stroke();

  // 4. 3D arcs with sphere occlusion & animated pulse orbs.
  for (let a = 0; a < arcData.length; a++) {
    const { link, verts } = arcData[a];
    if (!visibleIds.has(link.id)) continue;
    const isTraced = tracedEdgeIds.has(link.id);
    const dim = tracedEdgeIds.size > 0 && !isTraced;
    ctx.beginPath();
    let pen = false;
    for (let i = 0; i < verts.length; i += 3) {
      const vx = verts[i];
      const vy = verts[i + 1];
      const vz = verts[i + 2];
      const x3 = vx * cosLam0 - vz * sinLam0;
      const rz = vz * cosLam0 + vx * sinLam0;
      const y3 = cosPhi0 * vy - sinPhi0 * rz;
      const z3 = sinPhi0 * vy + cosPhi0 * rz;
      if (z3 >= 0 || x3 * x3 + y3 * y3 >= 1) {
        if (!pen) {
          ctx.moveTo(cx + x3 * radius, cy - y3 * radius);
          pen = true;
        } else {
          ctx.lineTo(cx + x3 * radius, cy - y3 * radius);
        }
      } else {
        pen = false;
      }
    }
    ctx.strokeStyle = isTraced
      ? linkKindColorRgba("trace", 0.95)
      : linkKindColorRgba(link.kind, dim ? 0.15 : link.active ? 0.85 : 0.42);
    ctx.lineWidth = isTraced ? 2.8 : link.active ? 1.8 : 1.15;
    if (link.kind === "direct" && !isTraced) ctx.setLineDash([5, 5]);
    else if (link.kind === "anycast" && !isTraced) ctx.setLineDash([2, 4]);
    else ctx.setLineDash([]);
    ctx.stroke();

    if (!dim) {
      const count = verts.length / 3;
      const idx = Math.floor(((tPulse + (link.id.charCodeAt(0) % 7) * 0.13) % 1) * (count - 1)) * 3;
      const vx = verts[idx];
      const vy = verts[idx + 1];
      const vz = verts[idx + 2];
      const x3 = vx * cosLam0 - vz * sinLam0;
      const rz = vz * cosLam0 + vx * sinLam0;
      const y3 = cosPhi0 * vy - sinPhi0 * rz;
      const z3 = sinPhi0 * vy + cosPhi0 * rz;
      if (z3 >= 0 || x3 * x3 + y3 * y3 >= 1) {
        ctx.fillStyle = isTraced ? "rgba(253, 224, 71, 0.98)" : linkKindColorRgba(link.kind, 0.95);
        ctx.beginPath();
        ctx.arc(cx + x3 * radius, cy - y3 * radius, isTraced ? 3.5 : 2.3, 0, Math.PI * 2);
        ctx.fill();
      }
    }
  }
  ctx.setLineDash([]);

  // 5. City leader lines & glowing surface dots drawn directly on canvas.
  if (cityLeaders && cityLeaders.length > 0) {
    ctx.lineWidth = 0.9;
    for (let i = 0; i < cityLeaders.length; i++) {
      const c = cityLeaders[i];
      ctx.strokeStyle = `rgba(52, 211, 153, ${(0.38 * c.alpha).toFixed(2)})`;
      ctx.beginPath();
      ctx.moveTo(c.ax, c.ay);
      ctx.lineTo(c.lx, c.ly);
      ctx.stroke();
      ctx.fillStyle = c.online
        ? `rgba(52, 211, 153, ${c.alpha.toFixed(2)})`
        : `rgba(248, 113, 113, ${c.alpha.toFixed(2)})`;
      ctx.beginPath();
      ctx.arc(c.ax, c.ay, 3, 0, Math.PI * 2);
      ctx.fill();
      if (c.online) {
        const frac = (tPulse * 2.2 + i * 0.19) % 1;
        ctx.strokeStyle = `rgba(52, 211, 153, ${((1 - frac) * 0.42 * c.alpha).toFixed(2)})`;
        ctx.beginPath();
        ctx.arc(c.ax, c.ay, 3.5 + frac * 6.5, 0, Math.PI * 2);
        ctx.stroke();
      }
    }
  }

  return { cx, cy, radius };
}

import { world } from "../../data/trafficMap";
import type { GlobePreset } from "./linkTopologyTypes";

export interface GlobeCamera {
  lat: number;
  lon: number;
  zoom: number;
}

export interface SphericalRing {
  code: string;
  points: Array<[number, number]>; // [lat, lon]
  verts: Float32Array; // flat unit sphere [x, y, z, ...]
  cx: number;
  cy: number;
  cz: number;
  sinRad: number;
}

export interface ProjectedPoint {
  x: number;
  y: number;
  z: number;
  visible: boolean;
}

export interface LabelCandidate {
  id: string;
  x: number;
  y: number;
  width: number;
  height: number;
}

export interface PlacedLabel {
  id: string;
  anchorX: number;
  anchorY: number;
  x: number;
  y: number;
}

const DEG = Math.PI / 180;

export const GLOBE_PRESETS: Record<GlobePreset, GlobeCamera> = {
  global: { lat: 24, lon: 158, zoom: 1.02 },
  home: { lat: 26, lon: 113, zoom: 2.05 },
  apac: { lat: 27, lon: 126, zoom: 1.48 },
  na: { lat: 34, lon: -118, zoom: 1.55 },
};

export function wrapLon(lon: number): number {
  let next = ((lon + 180) % 360 + 360) % 360 - 180;
  if (next === -180 && lon > 0) next = 180;
  return next;
}

function mapXYToLonLat(x: number, y: number): [number, number] {
  let lon = x * 0.36 - 26;
  if (lon > 180) lon -= 360;
  if (lon < -180) lon += 360;
  const lat = Math.max(-85, Math.min(85, 84 - y * 0.36));
  return [lat, lon];
}

function subdivideRing(raw: Array<[number, number]>): Array<[number, number]> {
  if (raw.length < 2) return raw;
  const out: Array<[number, number]> = [];
  for (let i = 0; i < raw.length; i++) {
    const a = raw[i];
    const b = raw[(i + 1) % raw.length];
    out.push(a);
    let dLon = b[1] - a[1];
    if (dLon > 180) dLon -= 360;
    if (dLon < -180) dLon += 360;
    const dLat = b[0] - a[0];
    const dist = Math.hypot(dLat, dLon);
    if (dist > 4.5 && dist < 90) {
      const steps = Math.min(8, Math.ceil(dist / 4.5));
      for (let s = 1; s < steps; s++) {
        const t = s / steps;
        out.push([a[0] + dLat * t, a[1] + dLon * t]);
      }
    }
  }
  return out;
}

function buildSphericalRing(code: string, points: Array<[number, number]>): SphericalRing {
  const n = points.length;
  const verts = new Float32Array(n * 3);
  let sx = 0;
  let sy = 0;
  let sz = 0;
  for (let i = 0; i < n; i++) {
    const [vx, vy, vz] = latLonToVec3(points[i][0], points[i][1]);
    verts[i * 3] = vx;
    verts[i * 3 + 1] = vy;
    verts[i * 3 + 2] = vz;
    sx += vx;
    sy += vy;
    sz += vz;
  }
  const len = Math.hypot(sx, sy, sz) || 1;
  const cx = sx / len;
  const cy = sy / len;
  const cz = sz / len;
  let minDot = 1;
  for (let i = 0; i < n; i++) {
    const d = cx * verts[i * 3] + cy * verts[i * 3 + 1] + cz * verts[i * 3 + 2];
    if (d < minDot) minDot = d;
  }
  const maxAng = Math.acos(Math.max(-1, Math.min(1, minDot)));
  const sinRad = Math.min(0.99, Math.sin(maxAng) + 0.02);
  return { code, points, verts, cx, cy, cz, sinRad };
}

function parseSvgRings(code: string, pathData: string): SphericalRing[] {
  const rings: SphericalRing[] = [];
  if (!pathData) return rings;
  const chunks = pathData.split("M").filter(Boolean);
  for (const chunk of chunks) {
    const nums = chunk.replace(/Z/gi, "").trim().split(/[\s,]+/).map(Number);
    const pts: Array<[number, number]> = [];
    for (let i = 0; i + 1 < nums.length; i += 2) {
      if (Number.isFinite(nums[i]) && Number.isFinite(nums[i + 1])) {
        pts.push(mapXYToLonLat(nums[i], nums[i + 1]));
      }
    }
    if (pts.length >= 3) {
      rings.push(buildSphericalRing(code, subdivideRing(pts)));
    }
  }
  return rings;
}

let cachedRings: SphericalRing[] | null = null;

export function getWorldCoastlineRings(): SphericalRing[] {
  if (cachedRings) return cachedRings;
  const rings: SphericalRing[] = [];
  for (const [code, entry] of Object.entries(world)) {
    if (code === "__" || !entry[2]) continue;
    rings.push(...parseSvgRings(code, entry[2]));
  }
  cachedRings = rings;
  return rings;
}

let cachedGraticule: Float32Array[] | null = null;

export function getGraticuleLines(): Float32Array[] {
  if (cachedGraticule) return cachedGraticule;
  const lines: Float32Array[] = [];
  for (let lat = -60; lat <= 60; lat += 30) {
    const steps = 72; // -180..180 step 5
    const arr = new Float32Array((steps + 1) * 3);
    for (let i = 0; i <= steps; i++) {
      const [vx, vy, vz] = latLonToVec3(lat, -180 + i * 5);
      arr[i * 3] = vx;
      arr[i * 3 + 1] = vy;
      arr[i * 3 + 2] = vz;
    }
    lines.push(arr);
  }
  for (let lon = -180; lon < 180; lon += 30) {
    const count = 35; // -84..84 step 5 (34*5=170 -> last clamped to 84)
    const arr = new Float32Array(count * 3);
    for (let i = 0; i < count; i++) {
      const lat = Math.min(84, -84 + i * 5);
      const [vx, vy, vz] = latLonToVec3(lat, lon);
      arr[i * 3] = vx;
      arr[i * 3 + 1] = vy;
      arr[i * 3 + 2] = vz;
    }
    lines.push(arr);
  }
  cachedGraticule = lines;
  return lines;
}

export function latLonToVec3(lat: number, lon: number): [number, number, number] {
  const phi = lat * DEG;
  const lam = lon * DEG;
  const cosPhi = Math.cos(phi);
  return [cosPhi * Math.sin(lam), Math.sin(phi), cosPhi * Math.cos(lam)];
}

export function projectPoint(
  lat: number,
  lon: number,
  camLat: number,
  camLon: number,
  radius: number,
  cx: number,
  cy: number,
  alt = 1,
): ProjectedPoint {
  const phi = lat * DEG;
  const lam = lon * DEG;
  const phi0 = camLat * DEG;
  const lam0 = camLon * DEG;
  const dLam = lam - lam0;
  const sinPhi = Math.sin(phi);
  const cosPhi = Math.cos(phi);
  const sinPhi0 = Math.sin(phi0);
  const cosPhi0 = Math.cos(phi0);
  const cosDLam = Math.cos(dLam);
  const x3 = cosPhi * Math.sin(dLam);
  const y3 = cosPhi0 * sinPhi - sinPhi0 * cosPhi * cosDLam;
  const z3 = sinPhi0 * sinPhi + cosPhi0 * cosPhi * cosDLam;
  return {
    x: cx + x3 * radius * alt,
    y: cy - y3 * radius * alt,
    z: z3,
    visible: z3 >= -0.02,
  };
}

export function sampleArc3D(
  lat1: number,
  lon1: number,
  lat2: number,
  lon2: number,
  laneOffset = 0,
  steps = 44,
): Array<{ lat: number; lon: number; alt: number }> {
  const verts = sampleArcVerts3D(lat1, lon1, lat2, lon2, laneOffset, steps);
  const pts: Array<{ lat: number; lon: number; alt: number }> = [];
  for (let i = 0; i <= steps; i++) {
    const x = verts[i * 3];
    const y = verts[i * 3 + 1];
    const z = verts[i * 3 + 2];
    const alt = Math.hypot(x, y, z) || 1;
    pts.push({
      lat: Math.asin(Math.max(-1, Math.min(1, y / alt))) / DEG,
      lon: Math.atan2(x / alt, z / alt) / DEG,
      alt,
    });
  }
  return pts;
}

export function sampleArcVerts3D(
  lat1: number,
  lon1: number,
  lat2: number,
  lon2: number,
  laneOffset = 0,
  steps = 44,
): Float32Array {
  const a = latLonToVec3(lat1, lon1);
  const b = latLonToVec3(lat2, lon2);
  const dot = Math.max(-1, Math.min(1, a[0] * b[0] + a[1] * b[1] + a[2] * b[2]));
  const omega = Math.acos(dot);
  const sinOmega = Math.sin(omega);
  const lift = omega < 0.04 ? 0.06 : Math.min(0.36, 0.07 + (omega / Math.PI) * 0.42);
  const crossX = a[1] * b[2] - a[2] * b[1];
  const crossY = a[2] * b[0] - a[0] * b[2];
  const crossZ = a[0] * b[1] - a[1] * b[0];
  const crossLen = Math.hypot(crossX, crossY, crossZ) || 1;
  const nx = crossX / crossLen;
  const ny = crossY / crossLen;
  const nz = crossZ / crossLen;
  const out = new Float32Array((steps + 1) * 3);
  for (let i = 0; i <= steps; i++) {
    const t = i / steps;
    let x: number;
    let y: number;
    let z: number;
    if (sinOmega < 1e-4) {
      x = a[0];
      y = a[1];
      z = a[2];
    } else {
      const k1 = Math.sin((1 - t) * omega) / sinOmega;
      const k2 = Math.sin(t * omega) / sinOmega;
      x = a[0] * k1 + b[0] * k2;
      y = a[1] * k1 + b[1] * k2;
      z = a[2] * k1 + b[2] * k2;
    }
    const bend = laneOffset * 0.08 * Math.sin(Math.PI * t);
    x += nx * bend;
    y += ny * bend;
    z += nz * bend;
    const alt = 1 + lift * 4 * t * (1 - t);
    const scale = alt / (Math.hypot(x, y, z) || 1);
    out[i * 3] = x * scale;
    out[i * 3 + 1] = y * scale;
    out[i * 3 + 2] = z * scale;
  }
  return out;
}

export function layoutCityLabels(items: LabelCandidate[]): PlacedLabel[] {
  const sorted = [...items].sort((a, b) => a.y - b.y || a.x - b.x);
  const placed: Array<PlacedLabel & { w: number; h: number }> = [];
  const offsets: Array<[number, number]> = [
    [0, -20],
    [16, 0],
    [-16, 0],
    [0, 22],
    [32, -22],
    [-32, -22],
    [38, 20],
    [-38, 20],
    [0, -40],
    [0, 42],
  ];
  for (const item of sorted) {
    let bestX = item.x;
    let bestY = item.y - 20;
    for (const [ox, oy] of offsets) {
      const cx = item.x + ox;
      const cy = item.y + oy;
      const hit = placed.some(
        (p) =>
          Math.abs(p.x - cx) < (p.w + item.width) / 2 + 8 &&
          Math.abs(p.y - cy) < (p.h + item.height) / 2 + 6,
      );
      if (!hit) {
        bestX = cx;
        bestY = cy;
        break;
      }
    }
    placed.push({ id: item.id, anchorX: item.x, anchorY: item.y, x: bestX, y: bestY, w: item.width, h: item.height });
  }
  return placed.map(({ id, anchorX, anchorY, x, y }) => ({ id, anchorX, anchorY, x, y }));
}

export function lerpLon(from: number, to: number, alpha: number): number {
  let diff = to - from;
  if (diff > 180) diff -= 360;
  if (diff < -180) diff += 360;
  let next = from + diff * alpha;
  if (next > 180) next -= 360;
  if (next < -180) next += 360;
  return next;
}

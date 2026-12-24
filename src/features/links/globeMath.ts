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
      rings.push({ code, points: subdivideRing(pts) });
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
  const a = latLonToVec3(lat1, lon1);
  const b = latLonToVec3(lat2, lon2);
  const dot = Math.max(-1, Math.min(1, a[0] * b[0] + a[1] * b[1] + a[2] * b[2]));
  const omega = Math.acos(dot);
  const sinOmega = Math.sin(omega);
  const lift = omega < 0.04 ? 0.06 : Math.min(0.36, 0.07 + (omega / Math.PI) * 0.42);
  const cross: [number, number, number] = [
    a[1] * b[2] - a[2] * b[1],
    a[2] * b[0] - a[0] * b[2],
    a[0] * b[1] - a[1] * b[0],
  ];
  const crossLen = Math.hypot(cross[0], cross[1], cross[2]) || 1;
  const nx = cross[0] / crossLen;
  const ny = cross[1] / crossLen;
  const nz = cross[2] / crossLen;
  const pts: Array<{ lat: number; lon: number; alt: number }> = [];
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
    const len = Math.hypot(x, y, z) || 1;
    const lat = Math.asin(Math.max(-1, Math.min(1, y / len))) / DEG;
    const lon = Math.atan2(x / len, z / len) / DEG;
    pts.push({ lat, lon, alt: 1 + lift * 4 * t * (1 - t) });
  }
  return pts;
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

// Geometry of the map's constellation cards, pure: where each person's dot
// sits around the company in one card's square (inner ring first, a second
// ring when the first would be crowded).

export const CARD = 232;
export const CENTER = CARD / 2;
export const CORE_R = 28; // the company's circle
export const HALO_R = 35; // the company's attention contour
export const RING_R = [64, 94] as const;
export const DOT_R = 7;
/** The most dots one ring holds before they crowd (centres ~30px apart). */
export const RING_CAP = [12, 20] as const;
export const MAX_DOTS = RING_CAP[0] + RING_CAP[1];

export interface DotPos {
  x: number;
  y: number;
  ring: 0 | 1;
  angle: number; // radians, 0 = up, clockwise
}

/** ringSplit: how many of n dots go on the inner and the outer ring. Up to
 *  the inner cap, all inside; past it, shared by circumference so both rings
 *  are equally dense; past both caps, the rest are not drawn. */
export function ringSplit(n: number): [number, number] {
  const shown = Math.max(0, Math.min(n, MAX_DOTS));
  if (shown <= RING_CAP[0]) {
    return [shown, 0];
  }
  const inner = Math.min(RING_CAP[0], Math.max(1, Math.round((shown * RING_R[0]) / (RING_R[0] + RING_R[1]))));
  const outer = Math.min(RING_CAP[1], shown - inner);
  return [shown - outer, outer];
}

/** dotPositions: evenly spaced angles from the top, clockwise; the outer
 *  ring turned half a step so its rays pass between the inner dots. */
export function dotPositions(n: number): DotPos[] {
  const [inner, outer] = ringSplit(n);
  const out: DotPos[] = [];
  const place = (count: number, ring: 0 | 1) => {
    const step = (2 * Math.PI) / Math.max(1, count);
    const turn = ring === 1 ? step / 2 : 0;
    for (let i = 0; i < count; i++) {
      const angle = turn + i * step;
      const r = RING_R[ring];
      out.push({
        x: round(CENTER + r * Math.sin(angle)),
        y: round(CENTER - r * Math.cos(angle)),
        ring,
        angle,
      });
    }
  };
  place(inner, 0);
  place(outer, 1);
  return out;
}

/** rayStart: where a dot's ray leaves the company's contour. */
export function rayStart(p: DotPos): { x: number; y: number } {
  const r = HALO_R + 3;
  return { x: round(CENTER + r * Math.sin(p.angle)), y: round(CENTER - r * Math.cos(p.angle)) };
}

/** initials: up to two letters for a company without a logo. */
export function initials(name: string): string {
  const words = name
    .replace(/[^\p{L}\p{N}\s]/gu, " ")
    .split(/\s+/)
    .filter(Boolean);
  if (words.length === 0) {
    return "?";
  }
  if (words.length === 1) {
    return words[0].slice(0, 2).toUpperCase();
  }
  return (words[0][0] + words[1][0]).toUpperCase();
}

/** logoUrl: the favicon service's address for a domain (a bare host, a URL, or nothing). */
export function logoUrl(domain: string | undefined): string | undefined {
  const host = (domain ?? "")
    .trim()
    .replace(/^https?:\/\//i, "")
    .replace(/\/.*$/, "")
    .toLowerCase();
  return host ? `https://icons.duckduckgo.com/ip3/${host}.ico` : undefined;
}

function round(v: number): number {
  return Math.round(v * 100) / 100;
}

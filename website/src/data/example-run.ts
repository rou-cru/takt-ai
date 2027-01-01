import type { Role } from "./roles";

export interface Unit {
  /** Label: the piece of work, as a lowercase noun. */
  readonly id: string;
  readonly role: Role;
  /** Horizontal center in viewBox units. */
  readonly x: number;
  readonly y: number;
  /** Working time in milliseconds of animation. */
  readonly ms: number;
  readonly after: readonly string[];
  /** Expanded lane the unit belongs to, drawn as one group. */
  readonly lane?: string;
}

export interface Run {
  readonly id: string;
  readonly label: string;
  readonly units: readonly Unit[];
}

interface Timed extends Unit {
  readonly w: number;
  readonly start: number;
  readonly end: number;
}

export const VIEW = { width: 440, height: 370, unitHeight: 34 } as const;

/** Time a finished unit's result takes to travel along an edge. */
export const EDGE_MS = 450;
/** Time each run shows its plan before the first unit starts. */
export const LEAD_MS = 700;
/** Time each run holds on its finished state before the next one. */
export const HOLD_MS = 2600;

/** Glyph, label in Iosevka at 13px (0.5em advance), padding. */
export const unitWidth = (id: string) => 42 + id.length * 6.5;

/**
 * Two graphs the orchestrator would commit, with at most four units in parallel:
 * a planning phase that hands a build to vertical-slice fragments (takt-sdd-workflow topology reference)
 * and a planning phase with an expanded design lane (planning-dag-examples §7, plus qa).
 * Units are listed in dependency order.
 */
export const RUNS: readonly [Run, ...Run[]] = [
  {
    id: "feature",
    label:
      "Build graph: UX design and architecture feed the spec and the work plan; storage, API, UI and tests are built in parallel, then integrated and accepted.",
    units: [
      { id: "ux design", role: "product-designer", x: 130, y: 0, ms: 1500, after: [] },
      { id: "architecture", role: "architect", x: 310, y: 0, ms: 2000, after: [] },
      { id: "spec", role: "spec", x: 220, y: 64, ms: 1200, after: ["ux design", "architecture"] },
      { id: "work plan", role: "tpm", x: 220, y: 128, ms: 800, after: ["spec"] },
      { id: "storage", role: "dev", x: 70, y: 192, ms: 1300, after: ["work plan"], lane: "dev" },
      { id: "api", role: "dev", x: 172, y: 192, ms: 1500, after: ["work plan"], lane: "dev" },
      { id: "ui", role: "dev", x: 258, y: 192, ms: 1900, after: ["work plan"], lane: "dev" },
      { id: "tests", role: "test", x: 380, y: 192, ms: 1100, after: ["work plan"] },
      { id: "integration", role: "dev", x: 220, y: 272, ms: 900, after: ["storage", "api", "ui", "tests"] },
      { id: "acceptance", role: "verify", x: 220, y: 336, ms: 1000, after: ["integration"] },
    ],
  },
  {
    id: "game",
    label:
      "Planning graph: requirements feed three designers, for art, music and UX, and the architecture; the designs merge, then the spec and the test plan.",
    units: [
      { id: "requirements", role: "pm", x: 220, y: 24, ms: 1100, after: [] },
      { id: "art", role: "product-designer", x: 71, y: 104, ms: 1500, after: ["requirements"], lane: "design" },
      { id: "music", role: "product-designer", x: 157, y: 104, ms: 1900, after: ["requirements"], lane: "design" },
      { id: "ux", role: "product-designer", x: 240, y: 104, ms: 1200, after: ["requirements"], lane: "design" },
      { id: "architecture", role: "architect", x: 370, y: 104, ms: 2200, after: ["requirements"] },
      { id: "merge", role: "product-designer", x: 156, y: 168, ms: 800, after: ["art", "music", "ux"], lane: "design" },
      { id: "spec", role: "spec", x: 250, y: 248, ms: 1200, after: ["merge", "architecture"] },
      { id: "test plan", role: "qa", x: 250, y: 312, ms: 1000, after: ["spec"] },
    ],
  },
];

/** Resolve timing and geometry together, in dependency order, before playback. */
export function schedule(run: Run) {
  const byId = new Map<string, Timed>();
  const edges: { key: string; role: Role; start: number; d: string }[] = [];
  const groups = new Map<string, [Timed, ...Timed[]]>();
  const units = run.units.map((unit) => {
    let start = LEAD_MS;
    for (const id of unit.after) {
      const from = byId.get(id);
      if (!from) throw new Error(`${run.id}: ${unit.id} runs before ${id}`);
      start = Math.max(start, from.end + EDGE_MS);
      const y = from.y + VIEW.unitHeight;
      const mid = (y + unit.y) / 2;
      edges.push({
        key: `${id}-${unit.id}`,
        role: from.role,
        start: from.end,
        d: `M${from.x} ${y}C${from.x} ${mid} ${unit.x} ${mid} ${unit.x} ${unit.y}`,
      });
    }
    const timed = { ...unit, w: unitWidth(unit.id), start, end: start + unit.ms };
    byId.set(unit.id, timed);
    if (unit.lane) {
      const group = groups.get(unit.lane);
      if (group) group.push(timed);
      else groups.set(unit.lane, [timed]);
    }
    return timed;
  });
  const lanes = Array.from(groups, ([name, members]) => {
    const x = Math.min(...members.map((m) => m.x - m.w / 2)) - 14;
    const y = Math.min(...members.map((m) => m.y)) - 14;
    const right = Math.max(...members.map((m) => m.x + m.w / 2)) + 14;
    const bottom = Math.max(...members.map((m) => m.y)) + VIEW.unitHeight + 26;
    const start = Math.min(...members.map((m) => m.start));
    return { name, x, y, width: right - x, height: bottom - y, start, role: members[0].role };
  });
  return { ...run, units, edges, lanes, total: Math.max(...units.map((unit) => unit.end)) };
}

export type UnitState = "planned" | "running" | "done";

export interface Unit {
  readonly id: string;
  readonly agent: string;
  readonly x: number;
  readonly y: number;
  /** Beat on which the unit runs; it is done on every later beat. */
  readonly beat: number;
  readonly after: readonly string[];
}

export const GOAL = "Add rate limiting to the public API";

export const UNIT_SIZE = { width: 188, height: 52 } as const;

export const UNITS: readonly Unit[] = [
  { id: "limit-scenarios", agent: "takt-spec", x: 126, y: 0, beat: 1, after: [] },
  { id: "limiter-contract", agent: "takt-architect", x: 126, y: 88, beat: 2, after: ["limit-scenarios"] },
  { id: "acceptance-tests", agent: "takt-test", x: 12, y: 176, beat: 3, after: ["limiter-contract"] },
  { id: "limiter-core", agent: "takt-dev", x: 240, y: 176, beat: 3, after: ["limiter-contract"] },
  { id: "verify-limiter", agent: "takt-verify", x: 126, y: 264, beat: 4, after: ["acceptance-tests", "limiter-core"] },
];

/** What happens on each beat, in order. */
export const BEATS: readonly string[] = [
  "The plan is set. Nothing has run yet.",
  "The goal becomes scenarios you can check.",
  "The interface is agreed before anyone builds on it.",
  "Tests are written without seeing the code, while the code is written.",
  "A verifier who did not write the change checks it.",
  "Takt AI moves the verified change from staging into your files.",
  "Done. Your files changed only after verification.",
];

export const CONSOLIDATE_BEAT = 5;

export function stateAt(unitBeat: number, beat: number): UnitState {
  if (beat < unitBeat) return "planned";
  return beat === unitBeat ? "running" : "done";
}

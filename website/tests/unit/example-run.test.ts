import { expect, test } from "vitest";
import { RUNS, schedule } from "../../src/data/example-run";

// The hero graphs must stay feasible under the crew's ceiling of four concurrent specialists.
test.each(RUNS.map((run) => [run.id, run] as const))("%s never runs more than four units at once", (_, run) => {
  const { units } = schedule(run);
  for (const { start } of units) {
    expect(units.filter((u) => u.start <= start && start < u.end).length).toBeLessThanOrEqual(4);
  }
  for (const unit of units) {
    for (const id of unit.after) {
      expect(unit.start).toBeGreaterThan(units.find((u) => u.id === id)?.end ?? Infinity);
    }
  }
});

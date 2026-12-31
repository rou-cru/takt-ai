import { expect, test } from "vitest";
import { parseNotes } from "../../src/lib/releases";

const sha = "0".repeat(40);

test("keeps user-facing changes and drops upkeep, authors and the install footer", () => {
  const notes = [
    "## Changelog",
    "### Breaking changes",
    `* ${sha}: feat(chart)!: replace a value (#145) (@someone)`,
    "### Fixes",
    `* ${sha}: fix: repair the (rare) case (@someone)`,
    "### Others",
    `* ${sha}: chore(release): sync chart appVersion to 0.1.7 (@github-actions[bot])`,
    "",
    "## Install",
    "### Fixes",
    `* ${sha}: fix: not part of the changelog (@someone)`,
  ].join("\n");

  expect(parseNotes(notes)).toEqual([
    { title: "Breaking changes", changes: [{ scope: "chart", summary: "replace a value", pull: "145" }] },
    { title: "Fixes", changes: [{ scope: undefined, summary: "repair the (rare) case", pull: undefined }] },
  ]);
});

test("a release with only upkeep has no groups", () => {
  expect(parseNotes(`## Changelog\n### Others\n* ${sha}: chore: tidy up (@someone)`)).toEqual([]);
});

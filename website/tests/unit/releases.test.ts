import { afterEach, expect, test, vi } from "vitest";
import { fetchReleases, parseNotes } from "../../src/lib/releases";

const sha = "0".repeat(40);

afterEach(() => vi.unstubAllGlobals());

test("keeps user-facing changes and drops upkeep, authors and the install footer", () => {
  const notes = [
    "## Changelog",
    "### Breaking changes",
    `* ${sha}: feat(chart)!: replace a value (#145) (@someone)`,
    "### Fixes",
    `* ${sha}: fix: repair the (rare) case (@someone)`,
    `* ${sha}: fix(cli): accept a flag (#7) (Some One <someone@example.test>)`,
    "### Others",
    `* ${sha}: chore(release): sync chart appVersion to 0.1.7 (@github-actions[bot])`,
    "",
    "## Install",
    "### Fixes",
    `* ${sha}: fix: not part of the changelog (@someone)`,
  ].join("\n");

  expect(parseNotes(notes)).toEqual([
    { title: "Breaking changes", changes: [{ scope: "chart", summary: "replace a value", pull: "145" }] },
    {
      title: "Fixes",
      changes: [
        { scope: undefined, summary: "repair the (rare) case", pull: undefined },
        { scope: "cli", summary: "accept a flag", pull: "7" },
      ],
    },
  ]);
});

test("a release with only upkeep has no groups", () => {
  expect(parseNotes(`## Changelog\n### Others\n* ${sha}: chore: tidy up (@someone)`)).toEqual([]);
});

test("leaves out drafts, which GitHub lists for tokens with write access", async () => {
  const release = { html_url: "https://example.test", body: null };
  const listed = [
    { ...release, tag_name: "v0.0.2", draft: true, published_at: null },
    { ...release, tag_name: "v0.0.1", draft: false, published_at: "2026-01-02T00:00:00Z" },
  ];
  vi.stubGlobal("fetch", async () => Response.json(listed));

  expect((await fetchReleases(2)).map(({ tag }) => tag)).toEqual(["v0.0.1"]);
});

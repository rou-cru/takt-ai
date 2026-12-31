import { expect, test } from "vitest";
import { resolveDocLink } from "../../src/lib/doc-links";

const BLOB = "https://github.com/rou-cru/takt-ai/blob/main";

test.each([
  ["environment.md", "/docs/environment"],
  ["cli.md#exit-codes", "/docs/cli#exit-codes"],
  ["releasing.md", `${BLOB}/docs/releasing.md`],
  ["../SECURITY.md#verifying-releases", `${BLOB}/SECURITY.md#verifying-releases`],
  ["../deploy/workspace/README.md", `${BLOB}/deploy/workspace/README.md`],
  ["#commands", "#commands"],
  ["https://example.com/a.md", "https://example.com/a.md"],
])("%s resolves to %s", (link, expected) => {
  expect(resolveDocLink(link)).toBe(expected);
});

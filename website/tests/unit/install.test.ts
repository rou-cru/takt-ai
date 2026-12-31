import { readFileSync } from "node:fs";
import { expect, test } from "vitest";
import { INSTALL_METHODS } from "../../src/data/install";

const read = (path: string) => readFileSync(new URL(`../../../${path}`, import.meta.url), "utf8");
const documented = read("README.md") + read("charts/takt-ai/README.md");

test.each(INSTALL_METHODS.flatMap(({ label, commands }) => commands.map((command) => [label, command])))(
  "%s command is documented in the repository: %s",
  (_, command) => {
    expect(documented).toContain(command);
  },
);

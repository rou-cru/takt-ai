import type { PUBLISHED_DOCS } from "../lib/doc-links";

export const DOCS: Record<(typeof PUBLISHED_DOCS)[number], { label: string; description: string }> = {
  cli: {
    label: "CLI reference",
    description: "Every takt-ai command, its flags and exit codes, and how to run setup without the TUI.",
  },
  environment: {
    label: "Environment variables",
    description: "The variables that change how takt-ai behaves, from color and logo to the memory directory.",
  },
  maintenance: {
    label: "Maintenance",
    description: "Check the health of a Takt AI installation, update it, uninstall it and recover replaced files.",
  },
};

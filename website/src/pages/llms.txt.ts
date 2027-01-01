import type { APIRoute } from "astro";
import { DOCS } from "../data/docs";
import { INTERNALS, SITE } from "../data/site";

export const GET: APIRoute = ({ site }) => {
  const link = (path: string) => new URL(path, site).href;
  const docs = Object.entries(DOCS).map(
    ([slug, { label, description }]) => `- [${label}](${link(`/docs/${slug}`)}): ${description}`,
  );
  return new Response(
    [
      `# ${SITE.name}`,
      `> ${SITE.description}`,
      "Takt AI is not a model or a standalone agent. It installs into OpenCode v2 and adds specialized agents, staged changes, independent verification, enforced limits and a local memory service. It is pre-v1 and licensed under AGPL-3.0-or-later.",
      "## Product",
      [
        `- [How it works](${link("/how-it-works")}): one task from goal to consolidated files`,
        `- [The crew](${link("/crew")}): every agent and what it may touch`,
        `- [Install](${link("/install")}): on your machine, in a container, or on Kubernetes as the base of an AI Factory`,
        `- [Changelog](${link("/changelog")}): changes in each release`,
      ].join("\n"),
      "## Docs",
      docs.join("\n"),
      "## Internals",
      INTERNALS.map(({ label, href, description }) => `- [${label}](${href}): ${description}`).join("\n"),
      "## Source",
      `- [Repository](${SITE.repository})\n- [License: AGPL-3.0-or-later](${SITE.license})\n- [Parent site](${SITE.parent})`,
      "## Optional",
      `- [All docs in one file](${link("/llms-full.txt")}): ${Object.values(DOCS)
        .map(({ label }) => label)
        .join(", ")}`,
    ].join("\n\n") + "\n",
  );
};

import type { APIRoute } from "astro";
import { DOCS } from "../data/docs";
import { SITE } from "../data/site";

export const GET: APIRoute = ({ site }) => {
  const link = (path: string) => new URL(path, site).href;
  const docs = Object.entries(DOCS).map(([slug, doc]) => `- [${doc.label}](${link(`/docs/${slug}`)}): ${doc.description}`);

  return new Response(
    [
      `# ${SITE.name}`,
      `> ${SITE.description}`,
      "## Pages",
      [
        `- [How it works](${link("/how-it-works")}): from goal to verified, consolidated files`,
        `- [Crew](${link("/crew")}): every specialist role and workspace permission`,
        `- [AI Factory](${link("/ai-factory")}): reference architecture for zero-secret Kubernetes workspace fleets`,
        `- [Install](${link("/install")}): script, Homebrew, Docker, and Kubernetes`,
      ].join("\n"),
      "## Specs & Reference",
      docs.join("\n"),
      "## Internals & Source",
      [
        `- [DeepWiki](${SITE.deepwiki}): indexed codebase architecture, packages, and Q&A`,
        `- [Repository](${SITE.repository})`,
        `- [Releases](${SITE.releases})`,
        `- [License: AGPL-3.0-or-later](${SITE.license})`,
        `- [Parent site](${SITE.parent})`,
      ].join("\n"),
      "## Optional",
      `- [All reference docs in one file](${link("/llms-full.txt")}): ${Object.values(DOCS)
        .map(({ label }) => label)
        .join(", ")}`,
    ].join("\n\n") + "\n",
  );
};

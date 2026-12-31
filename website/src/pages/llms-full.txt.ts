import type { APIRoute } from "astro";
import { getEntry } from "astro:content";
import { DOCS } from "../data/docs";
import { SITE } from "../data/site";
import { PUBLISHED_DOCS } from "../lib/doc-links";

/** Every published doc in one Markdown file, for tools that read a whole site at once. */
export const GET: APIRoute = async ({ site }) => {
  const pages = await Promise.all(
    PUBLISHED_DOCS.map(async (slug) => {
      const entry = await getEntry("docs", slug);
      if (!entry?.body) throw new Error(`docs/${slug}.md was not loaded`);
      return `<!-- ${new URL(`/docs/${slug}`, site).href} -->\n\n${entry.body.trim()}`;
    }),
  );
  return new Response([`# ${SITE.name} docs`, `> ${SITE.description}`, ...pages].join("\n\n") + "\n");
};

import type { APIRoute } from "astro";
import { getEntry } from "astro:content";
import remarkGfm from "remark-gfm";
import remarkParse from "remark-parse";
import remarkStringify from "remark-stringify";
import { unified } from "unified";
import { SITE } from "../data/site";
import { PUBLISHED_DOCS, remarkDocLinks } from "../lib/doc-links";

const markdown = unified().use(remarkParse).use(remarkGfm, { tablePipeAlign: false }).use(remarkStringify);

/** Every published reference doc in one Markdown file, for tools that read a whole site at once. */
export const GET: APIRoute = async ({ site }) => {
  const pages = await Promise.all(
    PUBLISHED_DOCS.map(async (slug) => {
      const entry = await getEntry("docs", slug);
      if (!entry?.body) throw new Error(`docs/${slug}.md was not loaded`);
      const base = new URL(`/docs/${slug}`, site);
      const doc = await markdown().use(remarkDocLinks, { base }).process(entry.body);
      return `<!-- ${base.href} -->\n\n${doc.toString().trim()}`;
    }),
  );
  return new Response([`# ${SITE.name} docs`, `> ${SITE.description}`, ...pages].join("\n\n") + "\n");
};

import path from "node:path";
import { SITE } from "../data/site";

/** Pages of the repository's docs/ folder that the site publishes, by file name without extension. */
export const PUBLISHED_DOCS = ["cli", "environment", "maintenance"] as const;

const isPublished = (name: string) => PUBLISHED_DOCS.some((doc) => doc === name);

/**
 * Resolves a link written in docs/<file>.md: to the site when the target page is
 * published there, to the repository on GitHub otherwise.
 */
export function resolveDocLink(url: string): string {
  if (url.startsWith("#") || url.startsWith("/") || URL.canParse(url)) return url;
  const [target = "", hash] = url.split("#");
  const anchor = hash ? `#${hash}` : "";
  const repoPath = path.posix.normalize(path.posix.join("docs", target));
  const page = path.posix.basename(repoPath, ".md");
  if (repoPath === `docs/${page}.md` && isPublished(page)) return `/docs/${page}${anchor}`;
  return `${SITE.repository}/blob/main/${repoPath}${anchor}`;
}

interface Node {
  type: string;
  url?: string;
  children?: Node[];
}

/** Remark plugin applying resolveDocLink to every link of a document. */
export function remarkDocLinks({ base }: { base?: URL } = {}) {
  return function visit(node: Node): void {
    if ((node.type === "link" || node.type === "definition") && node.url) {
      const target = resolveDocLink(node.url);
      node.url = base ? new URL(target, base).href : target;
    }
    node.children?.forEach(visit);
  };
}

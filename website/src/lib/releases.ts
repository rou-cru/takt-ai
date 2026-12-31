import { SITE } from "../data/site";

export interface Change {
  readonly scope: string | undefined;
  readonly summary: string;
  readonly pull: string | undefined;
}

export interface ChangeGroup {
  readonly title: string;
  readonly changes: readonly Change[];
}

export interface Release {
  readonly tag: string;
  readonly url: string;
  readonly date: Date;
  readonly groups: readonly ChangeGroup[];
}

/** Groups GoReleaser writes for changes users notice; "Others" is upkeep. */
const USER_FACING = new Set(["Breaking changes", "Features", "Fixes"]);

/** GoReleaser signs a change with the GitHub handle, or with name and email when it has none. */
const AUTHOR = / \((?:@[^)]+|[^()]*<[^>]+>)\)$/;

function parseChange(line: string): Change | undefined {
  const match = /^\* [0-9a-f]{40}: \w+(?:\(([^)]+)\))?!?: (.+?)(?: \(#(\d+)\))?$/.exec(line.replace(AUTHOR, ""));
  if (!match?.[2]) return undefined;
  return { scope: match[1], summary: match[2], pull: match[3] };
}

/** Reads the user-facing changes out of the notes GoReleaser generates (.goreleaser.yaml). */
export function parseNotes(body: string): ChangeGroup[] {
  const changelog = body.split(/^## Install$/m)[0] ?? "";
  return changelog
    .split(/^### /m)
    .slice(1)
    .map((section) => {
      const [title = "", ...lines] = section.trim().split(/\r?\n/);
      return { title, changes: lines.map(parseChange).filter((change) => change !== undefined) };
    })
    .filter(({ title, changes }) => USER_FACING.has(title) && changes.length > 0);
}

interface ApiRelease {
  tag_name: string;
  html_url: string;
  /** Null for drafts, which GitHub lists for tokens with write access. */
  published_at: string | null;
  body: string | null;
}

/** Latest published releases, newest first. A failed request fails the build. */
export async function fetchReleases(limit: number): Promise<Release[]> {
  const token = process.env["GITHUB_TOKEN"];
  const repo = new URL(SITE.repository).pathname;
  const response = await fetch(`https://api.github.com/repos${repo}/releases?per_page=${limit}`, {
    headers: {
      Accept: "application/vnd.github+json",
      ...(token ? { Authorization: `Bearer ${token}` } : {}),
    },
  });
  if (!response.ok) throw new Error(`GitHub releases request failed: ${response.status} ${response.statusText}`);
  const releases = (await response.json()) as ApiRelease[];
  return releases.flatMap(({ tag_name, html_url, published_at, body }) =>
    published_at
      ? [{ tag: tag_name, url: html_url, date: new Date(published_at), groups: parseNotes(body ?? "") }]
      : [],
  );
}

export const SITE = {
  name: "Takt AI",
  title: "Takt AI: an engineering crew for your coding agent",
  description:
    "Takt AI is an open source meta harness for agent teams. It coordinates specialized agents on top of OpenCode v2 and the models you choose.",
  repository: "https://github.com/rou-cru/takt-ai",
  license: "https://github.com/rou-cru/takt-ai/blob/main/LICENSE",
  deepwiki: "https://deepwiki.com/rou-cru/takt-ai",
  parent: "https://roura.xyz",
  author: "Alberto Roura",
} as const;

export const NAV = [
  { label: "The crew", href: "/crew" },
  { label: "How it works", href: "/how-it-works" },
  { label: "Docs", href: "/docs/cli" },
  { label: "Changelog", href: "/changelog" },
] as const;

/** Technical documentation that lives outside the site: how Takt AI is built inside. */
export const INTERNALS = [
  {
    label: "DeepWiki",
    href: SITE.deepwiki,
    description: "Generated from the source code: every package and how they connect. Ask it questions.",
  },
  {
    label: "Architecture",
    href: `${SITE.repository}/blob/main/docs/design/architecture/README.md`,
    description: "Every component and state machine, including what is specified but not built yet.",
  },
  {
    label: "API reference",
    href: `${SITE.repository}/tree/main/docs/api`,
    description: "The Go packages, generated from their doc comments.",
  },
] as const;

export const INSTALL_COMMAND =
  "curl -fsSL https://raw.githubusercontent.com/rou-cru/takt-ai/main/install.sh | bash";

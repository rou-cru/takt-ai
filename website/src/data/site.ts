export const SITE = {
  name: "Takt AI",
  title: "Takt AI — Engineering crew for your coding agent",
  description:
    "Open-source meta-harness for specialized engineering agents. Staged workspaces, independent verification, and persistent local memory.",
  repository: "https://github.com/rou-cru/takt-ai",
  releases: "https://github.com/rou-cru/takt-ai/releases",
  license: "https://github.com/rou-cru/takt-ai/blob/main/LICENSE",
  deepwiki: "https://deepwiki.com/rou-cru/takt-ai",
  parent: "https://roura.xyz",
  author: "Alberto Roura",
} as const;

export const NAV = [
  { label: "How it works", href: "/how-it-works" },
  { label: "Crew", href: "/crew" },
  { label: "AI Factory", href: "/ai-factory" },
  { label: "Docs", href: "/docs/cli" },
  { label: "Install", href: "/install" },
] as const;

export const INSTALL_COMMAND =
  "curl -fsSL https://raw.githubusercontent.com/rou-cru/takt-ai/main/install.sh | bash";

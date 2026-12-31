export const SITE = {
  name: "Takt AI",
  title: "Takt AI: an engineering crew for your coding agent",
  description:
    "Takt AI is an open source meta harness for agent teams. It coordinates specialized agents on top of OpenCode v2 and the models you choose.",
  repository: "https://github.com/rou-cru/takt-ai",
  parent: "https://roura.xyz",
  author: "Alberto Roura",
} as const;

export const NAV = [
  { label: "The crew", href: "/crew" },
  { label: "How it works", href: "/how-it-works" },
  { label: "Docs", href: "/docs/cli" },
  { label: "Changelog", href: "/changelog" },
] as const;

export const INSTALL_COMMAND =
  "curl -fsSL https://raw.githubusercontent.com/rou-cru/takt-ai/main/install.sh | bash";

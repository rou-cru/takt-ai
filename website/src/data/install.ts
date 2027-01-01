import type { IconName } from "../lib/icons";
import { INSTALL_COMMAND, SITE } from "./site";

export interface InstallMethod {
  readonly id: string;
  readonly label: string;
  readonly icon: IconName;
  readonly commands: readonly string[];
  /** What this method needs on the target. */
  readonly requirements: readonly Requirement[];
  /** Where this method runs and how it ships. */
  readonly targets: readonly Requirement[];
}

/** A term and its value, with an optional external link. */
export interface Requirement {
  readonly term: string;
  readonly value: string;
  readonly href?: string;
}

const OPENCODE: Requirement = { term: "Runtime", value: "OpenCode v2", href: "https://opencode.ai" };
const CONFINEMENT: Requirement = { term: "Linux confinement", value: "Kernel 6.2+ with Landlock LSM" };
const HOST: Requirement = { term: "Host", value: "macOS and Linux · ARM64, AMD64" };
const IMAGE = "linux/amd64, linux/arm64";

/** Commands match README.md and charts/takt-ai/README.md; tests/unit/install.test.ts checks it. */
export const INSTALL_METHODS: readonly InstallMethod[] = [
  {
    id: "script",
    label: "Script",
    icon: "terminal",
    commands: [INSTALL_COMMAND],
    requirements: [OPENCODE, CONFINEMENT],
    targets: [HOST, { term: "Linux packages", value: ".deb, .rpm, .apk, Arch", href: SITE.releases }],
  },
  {
    id: "homebrew",
    label: "Homebrew",
    icon: "package",
    commands: [
      "brew tap rou-cru/takt-ai",
      "brew trust --cask rou-cru/takt-ai/takt-ai",
      "brew install --cask rou-cru/takt-ai/takt-ai",
    ],
    requirements: [OPENCODE, CONFINEMENT],
    targets: [HOST],
  },
  {
    id: "docker",
    label: "Docker",
    icon: "container",
    commands: [
      'docker run --rm -p 4096:4096 -e OPENCODE_PASSWORD=change-me -v "$PWD:/workspace" roucru/takt-ai:latest',
    ],
    requirements: [
      { term: "Runtime", value: "OCI container runtime" },
      { term: "Linux mount", value: "Writable by UID 10001" },
    ],
    targets: [{ term: "Image", value: IMAGE }],
  },
  {
    id: "kubernetes",
    label: "Kubernetes",
    icon: "boxes",
    commands: [
      "helm install demo oci://ghcr.io/rou-cru/charts/takt-ai --namespace takt-workspaces",
    ],
    requirements: [CONFINEMENT],
    targets: [
      { term: "Nodes", value: IMAGE },
      { term: "Helm chart", value: "Chart values & policies", href: `${SITE.repository}/blob/main/charts/takt-ai/README.md` },
    ],
  },
];

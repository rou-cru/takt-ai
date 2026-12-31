import { INSTALL_COMMAND } from "./site";

/** Where Takt AI runs: each one is a separate way of using it, not only of installing it. */
export type UseCase = "local" | "container" | "kubernetes";

export interface InstallMethod {
  readonly id: string;
  readonly useCase: UseCase;
  readonly label: string;
  readonly intro: string;
  readonly commands: readonly string[];
  readonly after: string;
}

const RUN_TUI = "Then run takt-ai and choose Install. The interface guides the rest.";

/** Commands match README.md and charts/takt-ai/README.md; tests/unit/install.test.ts checks it. */
export const INSTALL_METHODS: readonly InstallMethod[] = [
  {
    id: "script",
    useCase: "local",
    label: "Script",
    intro: "For macOS and Linux. The script checks the download against its published checksums.",
    commands: [INSTALL_COMMAND],
    after: RUN_TUI,
  },
  {
    id: "homebrew",
    useCase: "local",
    label: "Homebrew",
    intro: "Homebrew 6 and later loads a cask from a third-party tap only after you trust it.",
    commands: [
      "brew tap rou-cru/takt-ai",
      "brew trust --cask rou-cru/takt-ai/takt-ai",
      "brew install --cask rou-cru/takt-ai/takt-ai",
    ],
    after: RUN_TUI,
  },
  {
    id: "go",
    useCase: "local",
    label: "Go",
    intro: "Builds from source. The resulting binary is named cli.",
    commands: ["go install github.com/rou-cru/takt-ai/takt/cli@latest"],
    after: "Rename the binary to takt-ai, then run it and choose Install.",
  },
  {
    id: "docker",
    useCase: "container",
    label: "Docker",
    intro: "A ready workspace with OpenCode and Takt AI inside, without changing the tools on your machine.",
    commands: [
      'docker run --rm -p 4096:4096 -e OPENCODE_PASSWORD=change-me -v "$PWD:/workspace" roucru/takt-ai:latest',
    ],
    after:
      "Open http://localhost:4096 and sign in as opencode. On Linux, the mounted folder must be writable by UID 10001.",
  },
  {
    id: "kubernetes",
    useCase: "kubernetes",
    label: "Kubernetes",
    intro: "One disposable workspace per Helm release. Create the namespace first: it carries the security labels.",
    commands: [
      "kubectl apply -f https://raw.githubusercontent.com/rou-cru/takt-ai/main/deploy/workspace/namespace.yaml",
      "helm install demo oci://ghcr.io/rou-cru/charts/takt-ai --namespace takt-workspaces",
    ],
    after: "Values, network policies and approvals are described in the chart's README.",
  },
];

export const AGENT_PROMPT = `Install Takt AI on this machine by following https://takt-ai.roura.xyz/install.
Save the output of "takt-ai setup default-request" to a temporary file, request.json.
Run "takt-ai setup install --input request.json --plan-only" and show me what would change.
Run "takt-ai setup install --input request.json --yes" only after I approve.`;

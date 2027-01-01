<script lang="ts">
  import { SvelteSet } from "svelte/reactivity";
  import { diagramFocus } from "../lib/diagram-focus";

  type NodeTone = "petrol" | "amber" | "emerald" | "rose" | "slate";
  type NodeKind = "agent" | "control" | "service" | "storage";
  type EdgeTone = "orchestration" | "invariant" | "filesystem" | "discovery";

  interface ArchNode {
    readonly id: string;
    readonly kind: NodeKind;
    readonly tone: NodeTone;
    readonly label: string;
    readonly sub: string;
    readonly chips?: readonly string[];
    readonly x: number;
    readonly y: number;
    readonly w: number;
    readonly h: number;
  }

  interface ArchEdge {
    readonly id: string;
    readonly from: string;
    readonly to: string;
    readonly tone: EdgeTone;
    readonly d: string;
    readonly dashed?: boolean;
    readonly bidir?: boolean;
    readonly label?: {
      readonly text: string;
      readonly x: number;
      readonly y: number;
      readonly anchor?: "start" | "middle" | "end";
    };
  }

  const NODES: readonly ArchNode[] = [
    // Plane 1: Platform Control Plane
    {
      id: "portal",
      kind: "agent",
      tone: "petrol",
      label: "Developer Portal",
      sub: "Backstage · self-service",
      x: 40,
      y: 54,
      w: 228,
      h: 68,
    },
    {
      id: "provisioner",
      kind: "control",
      tone: "petrol",
      label: "Fleet Provisioner",
      sub: "Crossplane · GitOps Helm",
      chips: ["Workspace CRD", "CDEvents"],
      x: 40,
      y: 162,
      w: 228,
      h: 84,
    },
    {
      id: "baseline",
      kind: "storage",
      tone: "amber",
      label: "Fleet Baseline",
      sub: "18-role map · policy · OTEL",
      chips: ["vanilla takt-ai chart"],
      x: 40,
      y: 286,
      w: 228,
      h: 84,
    },
    {
      id: "ingress",
      kind: "control",
      tone: "emerald",
      label: "Platform TLS Gateway",
      sub: "SSO · Gateway API HTTPRoute",
      x: 40,
      y: 444,
      w: 228,
      h: 68,
    },

    // Plane 2: Ephemeral Workspace Pod (1 Helm Release)
    {
      id: "toolchain",
      kind: "storage",
      tone: "slate",
      label: "Toolchain Init",
      sub: "linters · SAST · MCP bins",
      chips: ["read-only emptyDir"],
      x: 356,
      y: 54,
      w: 212,
      h: 82,
    },
    {
      id: "crew",
      kind: "agent",
      tone: "petrol",
      label: "Crew Container",
      sub: "UID 10001 · Landlock shells",
      chips: ["zero secrets", "127.0.0.1"],
      x: 356,
      y: 162,
      w: 212,
      h: 112,
    },
    {
      id: "pvc",
      kind: "storage",
      tone: "emerald",
      label: "Ephemeral PVC",
      sub: "repo + out-of-tree VFS",
      x: 356,
      y: 302,
      w: 212,
      h: 68,
    },
    {
      id: "gateway",
      kind: "control",
      tone: "rose",
      label: "agentgateway",
      sub: "127.0.0.1 credential proxy",
      chips: ["Workload IAM", "OIDC", "ESO"],
      x: 600,
      y: 54,
      w: 204,
      h: 316,
    },

    // Perimeter Policy
    {
      id: "netpol",
      kind: "control",
      tone: "rose",
      label: "Cilium / NetworkPolicy",
      sub: "IMDS 169.254.0.0/16 denied · lateral cluster egress blocked",
      x: 340,
      y: 444,
      w: 480,
      h: 68,
    },

    // Plane 3: Enterprise Backing Planes
    {
      id: "idp_mcp",
      kind: "service",
      tone: "amber",
      label: "Internal Portal MCP",
      sub: "catalog · health · templates",
      chips: ["audience OIDC token"],
      x: 888,
      y: 54,
      w: 232,
      h: 82,
    },
    {
      id: "models",
      kind: "service",
      tone: "amber",
      label: "Cloud & Private LLMs",
      sub: "Bedrock · Vertex · gateways",
      chips: ["SigV4 · API keys"],
      x: 888,
      y: 162,
      w: 232,
      h: 82,
    },
    {
      id: "git",
      kind: "service",
      tone: "emerald",
      label: "Private Git & Vault",
      sub: "GitHub · GitLab · ESO Vault",
      chips: ["scoped tokens"],
      x: 888,
      y: 270,
      w: 232,
      h: 82,
    },
    {
      id: "o11y",
      kind: "service",
      tone: "slate",
      label: "Fleet Observability",
      sub: "OTLP collector · agent traces",
      x: 888,
      y: 444,
      w: 232,
      h: 68,
    },
  ];

  const EDGES: readonly ArchEdge[] = [
    // Control plane
    { id: "portal-prov", from: "portal", to: "provisioner", tone: "orchestration", bidir: true, d: "M154 122V162" },
    { id: "base-prov", from: "baseline", to: "provisioner", tone: "invariant", d: "M154 286V246" },
    {
      id: "prov-crew",
      from: "provisioner",
      to: "crew",
      tone: "orchestration",
      d: "M268 204H356",
      label: { text: "helm", x: 312, y: 195 },
    },

    // Ingress & Network guard
    {
      id: "ingress-crew",
      from: "ingress",
      to: "crew",
      tone: "filesystem",
      d: "M268 478H308V236H356",
      label: { text: ":4096", x: 316, y: 360, anchor: "start" },
    },
    { id: "netpol-pod", from: "netpol", to: "gateway", tone: "discovery", dashed: true, d: "M702 444V388" },

    // Inside Pod
    { id: "tools-crew", from: "toolchain", to: "crew", tone: "discovery", dashed: true, d: "M462 136V162" },
    { id: "crew-pvc", from: "crew", to: "pvc", tone: "filesystem", bidir: true, d: "M462 274V302" },
    { id: "crew-gw", from: "crew", to: "gateway", tone: "orchestration", d: "M568 218H600" },

    // Gateway sidecar -> Enterprise planes
    {
      id: "gw-mcp",
      from: "gateway",
      to: "idp_mcp",
      tone: "invariant",
      d: "M804 95H888",
      label: { text: "OIDC", x: 846, y: 86 },
    },
    {
      id: "gw-models",
      from: "gateway",
      to: "models",
      tone: "invariant",
      d: "M804 203H888",
      label: { text: "SigV4", x: 846, y: 194 },
    },
    {
      id: "gw-git",
      from: "gateway",
      to: "git",
      tone: "filesystem",
      d: "M804 311H888",
      label: { text: "token", x: 846, y: 302 },
    },
    {
      id: "gw-o11y",
      from: "gateway",
      to: "o11y",
      tone: "discovery",
      dashed: true,
      d: "M804 352H846V478H888",
      label: { text: "OTLP", x: 856, y: 422, anchor: "start" },
    },
  ];

  let active = $state<string | null>(null);

  const renderedEdges = $derived(
    EDGES.map((edge) => {
      const lit = active !== null && (edge.from === active || edge.to === active);
      return { edge, lit, dimmed: active !== null && !lit };
    }),
  );

  const linked = $derived.by(() => {
    const neighbors = new SvelteSet<string>();
    for (const { edge, lit } of renderedEdges) {
      if (lit) neighbors.add(edge.from === active ? edge.to : edge.from);
    }
    return neighbors;
  });

  function chipOffsets(chips: readonly string[]): readonly { text: string; x: number; w: number }[] {
    let x = 12;
    return chips.map((text) => {
      const w = text.length * 5.9 + 14;
      const entry = { text, x, w };
      x += w + 6;
      return entry;
    });
  }
</script>

<figure class="card hidden overflow-hidden xl:block">
  <div
    class="flex flex-wrap items-center gap-x-5 gap-y-1.5 border-b border-border-subtle bg-surface/50 px-4 py-2.5 font-mono text-xs text-text-muted sm:px-6"
  >
    <span class="inline-flex items-center gap-1.5">
      <span class="size-2 rounded-xs border border-petrol-300 bg-petrol-950"></span>
      Control &amp; Crew
    </span>
    <span class="inline-flex items-center gap-1.5">
      <span class="size-2 rounded-xs border border-[#fca5a5] bg-[#450a0a]/70"></span>
      Zero-Secret Pod &amp; Policy
    </span>
    <span class="inline-flex items-center gap-1.5">
      <span class="size-2 rounded-xs border border-[#fcd34d] bg-[#451a03]/70"></span>
      IDP MCP &amp; Model Gateways
    </span>
    <span class="inline-flex items-center gap-1.5">
      <span class="size-2 rounded-xs border border-[#6ee7b7] bg-[#022c22]/70"></span>
      Ingress, PVC &amp; Git
    </span>
  </div>

  <div class="p-3 sm:p-5">
    <svg
      viewBox="0 0 1160 536"
      class="mx-auto block w-full"
      role="group"
      aria-label="AI Factory reference architecture: Developer Portal and Fleet Provisioner deploy ephemeral Takt AI workspace releases with a zero-secret crew container and an agentgateway sidecar authenticating to Internal Portal MCP via projected OIDC, Cloud LLMs via Workload IAM, Private Git via ESO secrets, and Fleet Observability over OTLP."
    >
      <defs>
        <marker
          id="af-orchestration"
          viewBox="0 0 8 8"
          refX="7"
          refY="4"
          markerWidth="5.5"
          markerHeight="5.5"
          orient="auto"
        >
          <path d="M1 1.5L7 4L1 6.5" fill="none" stroke="#80c3cb" stroke-width="1.5" stroke-linecap="round" />
        </marker>
        <marker
          id="af-orchestration-start"
          viewBox="0 0 8 8"
          refX="1"
          refY="4"
          markerWidth="5.5"
          markerHeight="5.5"
          orient="auto"
        >
          <path d="M7 1.5L1 4L7 6.5" fill="none" stroke="#80c3cb" stroke-width="1.5" stroke-linecap="round" />
        </marker>
        <marker
          id="af-invariant"
          viewBox="0 0 8 8"
          refX="7"
          refY="4"
          markerWidth="5.5"
          markerHeight="5.5"
          orient="auto"
        >
          <path d="M1 1.5L7 4L1 6.5" fill="none" stroke="#fcd34d" stroke-width="1.5" stroke-linecap="round" />
        </marker>
        <marker
          id="af-filesystem"
          viewBox="0 0 8 8"
          refX="7"
          refY="4"
          markerWidth="5.5"
          markerHeight="5.5"
          orient="auto"
        >
          <path d="M1 1.5L7 4L1 6.5" fill="none" stroke="#6ee7b7" stroke-width="1.5" stroke-linecap="round" />
        </marker>
        <marker
          id="af-filesystem-start"
          viewBox="0 0 8 8"
          refX="1"
          refY="4"
          markerWidth="5.5"
          markerHeight="5.5"
          orient="auto"
        >
          <path d="M7 1.5L1 4L7 6.5" fill="none" stroke="#6ee7b7" stroke-width="1.5" stroke-linecap="round" />
        </marker>
        <marker
          id="af-discovery"
          viewBox="0 0 8 8"
          refX="7"
          refY="4"
          markerWidth="5.5"
          markerHeight="5.5"
          orient="auto"
        >
          <path d="M1 1.5L7 4L1 6.5" fill="none" stroke="#9eb0c7" stroke-width="1.5" stroke-linecap="round" />
        </marker>
      </defs>

      <!-- Containers -->
      <g class="zone zone-petrol">
        <rect x="24" y="18" width="260" height="370" rx="10" />
        <text x="40" y="38">CONTROL PLANE</text>
      </g>

      <g class="zone zone-vfs">
        <rect x="340" y="18" width="480" height="370" rx="10" />
        <text x="356" y="38">WORKSPACE POD · RESTRICTED PSS + LANDLOCK</text>
      </g>

      <g class="zone zone-mcp">
        <rect x="872" y="18" width="264" height="508" rx="10" />
        <text x="888" y="38">ENTERPRISE PLANES</text>
      </g>

      <!-- Edges -->
      {#each renderedEdges as { edge, lit, dimmed } (edge.id)}
        <g class={["edge-wrap", `edge-${edge.tone}`, { lit, dimmed }]}>
          <path
            d={edge.d}
            class={["edge-line", { dashed: edge.dashed, animated: !edge.dashed }]}
            marker-end={`url(#af-${edge.tone})`}
            marker-start={edge.bidir ? `url(#af-${edge.tone}-start)` : undefined}
          />
          {#if edge.label}
            <text x={edge.label.x} y={edge.label.y} text-anchor={edge.label.anchor ?? "middle"} class="edge-text">
              {edge.label.text}
            </text>
          {/if}
        </g>
      {/each}

      <!-- Nodes -->
      {#each NODES as node (node.id)}
        <g
          transform="translate({node.x} {node.y})"
          class={["node", `tone-${node.tone}`, {
            active: active === node.id,
            linked: linked.has(node.id),
            dimmed: active !== null && active !== node.id && !linked.has(node.id),
          }]}
          role="group"
          aria-label={`${node.label}: ${node.sub}`}
          {@attach diagramFocus((lit) => (active = lit ? node.id : null))}
        >
          <rect width={node.w} height={node.h} rx={node.kind === "service" ? 9 : 7} class="box" />

          {#if node.kind === "agent"}
            <circle cx="16" cy="21" r="3.8" class="kind-dot" />
          {:else if node.kind === "control"}
            <rect x="12" y="17" width="7.5" height="7.5" rx="1.5" class="kind-dot" />
          {:else if node.kind === "service"}
            <ellipse cx="17" cy="21" rx="5" ry="3.5" class="kind-ring" />
          {:else}
            <rect x="12" y="17" width="8.5" height="7.5" rx="1" class="kind-ring" />
          {/if}

          <text x="27" y="25" class="node-title">{node.label}</text>
          <text x="14" y="44" class="node-sub">{node.sub}</text>

          {#if node.chips}
            {#each chipOffsets(node.chips) as chip (chip.text)}
              <g transform="translate({chip.x} {node.h - 26})">
                <rect width={chip.w} height="17" rx="3.5" class="policy-pill" />
                <text x="7" y="12" class="policy-text">{chip.text}</text>
              </g>
            {/each}
          {/if}
        </g>
      {/each}
    </svg>
  </div>
</figure>

<style>
  .zone rect {
    stroke-width: 1.25;
  }
  .zone text {
    font-family: var(--font-mono);
    font-size: 10px;
    font-weight: 700;
    letter-spacing: 0.08em;
  }

  .zone-petrol rect {
    fill: rgba(16, 38, 48, 0.35);
    stroke: rgba(128, 195, 203, 0.38);
    stroke-dasharray: 5 4;
  }
  .zone-petrol text {
    fill: #80c3cb;
  }

  .zone-vfs rect {
    fill: rgba(69, 10, 10, 0.28);
    stroke: rgba(248, 113, 113, 0.56);
  }
  .zone-vfs text {
    fill: #fca5a5;
  }

  .zone-mcp rect {
    fill: color-mix(in oklch, var(--color-surface) 70%, transparent);
    stroke: var(--color-border-control);
    stroke-dasharray: 3 3;
  }
  .zone-mcp text {
    fill: var(--color-text-muted);
  }

  .edge-wrap {
    transition: opacity 200ms var(--ease-standard);
  }
  .edge-wrap.dimmed {
    opacity: 0.14;
  }
  .edge-line {
    fill: none;
    stroke-width: 1.65;
  }
  .edge-wrap.lit .edge-line {
    stroke-width: 2.3;
  }
  .edge-orchestration .edge-line {
    stroke: #80c3cb;
  }
  .edge-invariant .edge-line {
    stroke: #fcd34d;
  }
  .edge-filesystem .edge-line {
    stroke: #6ee7b7;
  }
  .edge-discovery .edge-line {
    stroke: #9eb0c7;
    stroke-width: 1.35;
  }

  .edge-line.dashed {
    stroke-dasharray: 4 4;
  }
  .edge-line.animated {
    stroke-dasharray: 8 4;
    animation: flow 1.5s linear infinite;
  }

  .edge-text {
    font-family: var(--font-mono);
    font-size: 10px;
    font-weight: 700;
  }
  .edge-orchestration .edge-text {
    fill: #80c3cb;
  }
  .edge-invariant .edge-text {
    fill: #fcd34d;
  }
  .edge-filesystem .edge-text {
    fill: #6ee7b7;
  }
  .edge-discovery .edge-text {
    fill: #9eb0c7;
  }

  .node {
    transition: opacity 200ms var(--ease-standard);
  }
  .node.dimmed {
    opacity: 0.22;
  }
  .node .box {
    stroke-width: 1.35;
    transition:
      stroke-width 180ms var(--ease-standard),
      stroke 180ms var(--ease-standard),
      fill 180ms var(--ease-standard);
  }

  .tone-petrol .box {
    fill: #102630;
    stroke: #4ba3b0;
  }
  .tone-petrol .kind-dot {
    fill: #80c3cb;
  }

  .tone-amber .box {
    fill: #241507;
    stroke: rgba(251, 191, 36, 0.65);
  }
  .tone-amber .kind-ring {
    fill: none;
    stroke: #fcd34d;
    stroke-width: 1.6;
  }

  .tone-emerald .box {
    fill: #05261e;
    stroke: rgba(52, 211, 153, 0.68);
  }
  .tone-emerald .kind-dot {
    fill: #6ee7b7;
  }
  .tone-emerald .kind-ring {
    fill: none;
    stroke: #6ee7b7;
    stroke-width: 1.6;
  }

  .tone-rose .box {
    fill: #2a0c10;
    stroke: rgba(248, 113, 113, 0.68);
  }
  .tone-rose .kind-dot {
    fill: #fca5a5;
  }

  .tone-slate .box {
    fill: #161b24;
    stroke: #64748b;
  }
  .tone-slate .kind-ring {
    fill: none;
    stroke: #9eb0c7;
    stroke-width: 1.6;
  }

  .node.active .box,
  .node:focus-visible .box {
    stroke-width: 2.3;
    filter: brightness(1.18);
  }
  .node.linked .box {
    stroke-width: 1.9;
  }

  .node-title {
    font-family: var(--font-reading);
    font-size: 13.5px;
    font-weight: 700;
    fill: var(--color-text-high);
  }
  .node-sub {
    font-family: var(--font-mono);
    font-size: 10.5px;
    fill: var(--color-text-medium);
  }

  .policy-pill {
    fill: rgba(0, 0, 0, 0.38);
    stroke: rgba(255, 255, 255, 0.24);
    stroke-width: 1;
    stroke-dasharray: 3 2.5;
  }
  .policy-text {
    font-family: var(--font-mono);
    font-size: 9.5px;
    fill: var(--color-text-muted);
  }

  @keyframes flow {
    to {
      stroke-dashoffset: -24;
    }
  }
</style>

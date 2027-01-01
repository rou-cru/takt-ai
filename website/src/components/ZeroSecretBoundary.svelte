<script lang="ts">
  import { diagramFocus } from "../lib/diagram-focus";

  interface BlockVector {
    readonly id: string;
    readonly attempt: string;
    readonly guard: string;
    readonly y: number;
  }

  interface RouteTarget {
    readonly id: string;
    readonly label: string;
    readonly auth: string;
    readonly tone: "amber" | "emerald";
    readonly y: number;
  }

  const BLOCKS: readonly BlockVector[] = [
    { id: "secrets", attempt: "Secret / SA token mount", guard: "Helm render fail", y: 196 },
    { id: "imds", attempt: "Cloud IMDS 169.254.0.0/16", guard: "Cilium egressDeny", y: 248 },
    { id: "lateral", attempt: "Cluster-internal services", guard: "NetworkPolicy drop", y: 300 },
  ];

  const TARGETS: readonly RouteTarget[] = [
    { id: "mcp", label: "Internal Portal MCP", auth: "Audience OIDC", tone: "amber", y: 54 },
    { id: "llm", label: "Cloud & Private LLMs", auth: "SigV4 · API key", tone: "amber", y: 156 },
    { id: "git", label: "Private Git & APIs", auth: "Scoped token", tone: "emerald", y: 258 },
  ];

  let focus = $state<"allowed" | "blocked" | null>(null);
</script>

<figure class="card hidden overflow-hidden xl:block">
  <div
    class="flex flex-wrap items-center gap-x-5 gap-y-1.5 border-b border-border-subtle bg-surface/50 px-4 py-2.5 font-mono text-xs text-text-muted sm:px-6"
  >
    <span class="inline-flex items-center gap-1.5">
      <span class="size-2 rounded-xs border border-[#6ee7b7] bg-[#022c22]/70"></span>
      Allowed loopback route
    </span>
    <span class="inline-flex items-center gap-1.5">
      <span class="size-2 rounded-xs border border-[#fca5a5] bg-[#450a0a]/70"></span>
      Mechanical hard block
    </span>
    <span class="inline-flex items-center gap-1.5">
      <span class="size-2 rounded-xs border border-[#fcd34d] bg-[#451a03]/70"></span>
      Sidecar-only credentials
    </span>
  </div>

  <div class="p-3 sm:p-5">
    <svg
      viewBox="0 0 1160 368"
      class="mx-auto block w-full"
      role="group"
      aria-label="Zero-secret pod isolation: Crew container sends unsigned loopback requests to agentgateway while Secret mounts, Cloud IMDS, and lateral cluster traffic hit mechanical hard blocks."
    >
      <defs>
        <marker
          id="zs-allow"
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
          id="zs-cred"
          viewBox="0 0 8 8"
          refX="7"
          refY="4"
          markerWidth="5.5"
          markerHeight="5.5"
          orient="auto"
        >
          <path d="M1 1.5L7 4L1 6.5" fill="none" stroke="#fcd34d" stroke-width="1.5" stroke-linecap="round" />
        </marker>
      </defs>

      <!-- Zone 1: Untrusted Crew Sandbox -->
      <g class="zone zone-sandbox">
        <rect x="24" y="18" width="388" height="332" rx="10" />
        <text x="40" y="38">CREW CONTAINER · UID 10001 + LANDLOCK 6.2+</text>
      </g>

      <!-- Zone 2: Isolated Sidecar Boundary -->
      <g class="zone zone-sidecar">
        <rect x="456" y="18" width="304" height="332" rx="10" />
        <text x="472" y="38">GATEWAY SIDECAR · 127.0.0.1</text>
      </g>

      <!-- Zone 3: Upstreams -->
      <g class="zone zone-upstream">
        <rect x="816" y="18" width="320" height="332" rx="10" />
        <text x="832" y="38">AUTHENTICATED UPSTREAMS</text>
      </g>

      <!-- Allowed Group -->
      <g
        class={["group-flow", { dimmed: focus === "blocked" }]}
        role="group"
        aria-label="Allowed path: unsigned loopback calls from Crew Container are authenticated per route by agentgateway"
        {@attach diagramFocus((lit) => (focus = lit ? "allowed" : null))}
      >
        <!-- Crew process node -->
        <g transform="translate(40 54)">
          <rect width="340" height="86" rx="7" class="box-petrol" />
          <circle cx="16" cy="22" r="3.8" fill="#80c3cb" />
          <text x="27" y="26" class="node-title">Crew &amp; Specialist Shells</text>
          <text x="14" y="46" class="node-sub">aws · gcloud · kubectl · helm scrubbed</text>
          <g transform="translate(12 58)">
            <rect width="90" height="17" rx="3.5" class="pill" />
            <text x="7" y="12" class="pill-text">drop: ALL</text>
          </g>
          <g transform="translate(108 58)">
            <rect width="126" height="17" rx="3.5" class="pill" />
            <text x="7" y="12" class="pill-text">Bottlerocket-ready</text>
          </g>
        </g>

        <!-- Unsigned loopback edge -->
        <path d="M380 97H474" class="line-allow animated" marker-end="url(#zs-allow)" />
        <text x="427" y="87" text-anchor="middle" class="label-allow">unsigned</text>

        <!-- agentgateway node -->
        <g transform="translate(474 54)">
          <rect width="268" height="114" rx="7" class="box-emerald" />
          <rect x="12" y="18" width="8" height="8" rx="1.5" fill="#6ee7b7" />
          <text x="27" y="26" class="node-title">agentgateway</text>
          <text x="14" y="46" class="node-sub">admin off · path-pinned routes</text>
          <g transform="translate(12 84)">
            <rect width="114" height="17" rx="3.5" class="pill" />
            <text x="7" y="12" class="pill-text">injects auth</text>
          </g>
          <g transform="translate(132 84)">
            <rect width="122" height="17" rx="3.5" class="pill" />
            <text x="7" y="12" class="pill-text">TLS termination</text>
          </g>
        </g>

        <!-- Sidecar-only credential store -->
        <g transform="translate(474 226)">
          <rect width="268" height="106" rx="7" class="box-amber" />
          <ellipse cx="17" cy="22" rx="5" ry="3.5" fill="none" stroke="#fcd34d" stroke-width="1.6" />
          <text x="28" y="26" class="node-title">Sidecar-Only Identity</text>
          <text x="14" y="46" class="node-sub">EKS skip-containers · GKE WIF</text>
          <g transform="translate(12 76)">
            <rect width="112" height="17" rx="3.5" class="pill" />
            <text x="7" y="12" class="pill-text">Audience OIDC</text>
          </g>
          <g transform="translate(130 76)">
            <rect width="96" height="17" rx="3.5" class="pill" />
            <text x="7" y="12" class="pill-text">ESO Secrets</text>
          </g>
        </g>

        <path d="M608 226V168" class="line-cred animated" marker-end="url(#zs-cred)" />

        <!-- Outbound authenticated routes -->
        {#each TARGETS as target (target.id)}
          <path
            d={`M742 111H782V${target.y + 37}H834`}
            class="line-allow animated"
            marker-end="url(#zs-allow)"
          />
          <g transform="translate(834 {target.y})">
            <rect width="284" height="74" rx="8" class={target.tone === "amber" ? "box-amber" : "box-emerald"} />
            <text x="16" y="27" class="node-title">{target.label}</text>
            <text x="16" y="48" class="tag-allow">{target.auth}</text>
          </g>
        {/each}
      </g>

      <!-- Blocked Vectors Group -->
      <g
        class={["group-flow", { dimmed: focus === "allowed" }]}
        role="group"
        aria-label="Blocked paths: Secret mounts fail Helm render, Cloud IMDS is denied by Cilium, and lateral cluster traffic is dropped by NetworkPolicy"
        {@attach diagramFocus((lit) => (focus = lit ? "blocked" : null))}
      >
        {#each BLOCKS as block (block.id)}
          <g transform="translate(40 {block.y - 20})">
            <rect width="204" height="40" rx="6" class="box-attempt" />
            <text x="12" y="24" class="attempt-text">{block.attempt}</text>
          </g>

          <path d={`M244 ${block.y}H396`} class="line-block" />

          <!-- Hard Stop X Badge on Sandbox Wall -->
          <g transform="translate(396 {block.y})">
            <circle r="11" fill="#450a0a" stroke="#f87171" stroke-width="1.6" />
            <path d="M-4 -4L4 4M4 -4L-4 4" stroke="#fca5a5" stroke-width="1.8" stroke-linecap="round" />
          </g>

          <rect x="262" y={block.y - 11} width="118" height="22" rx="4" fill="#2a0c10" stroke="#7f1d1d" />
          <text x="321" y={block.y + 3.5} text-anchor="middle" class="guard-text">{block.guard}</text>
        {/each}
      </g>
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

  .zone-sandbox rect {
    fill: rgba(69, 10, 10, 0.2);
    stroke: rgba(248, 113, 113, 0.5);
  }
  .zone-sandbox text {
    fill: #fca5a5;
  }

  .zone-sidecar rect {
    fill: rgba(2, 44, 34, 0.22);
    stroke: rgba(110, 231, 183, 0.45);
  }
  .zone-sidecar text {
    fill: #6ee7b7;
  }

  .zone-upstream rect {
    fill: color-mix(in oklch, var(--color-surface) 70%, transparent);
    stroke: var(--color-border-control);
    stroke-dasharray: 3 3;
  }
  .zone-upstream text {
    fill: var(--color-text-muted);
  }

  .group-flow {
    transition: opacity 200ms var(--ease-standard);
  }
  .group-flow.dimmed {
    opacity: 0.22;
  }

  .box-petrol {
    fill: #102630;
    stroke: #4ba3b0;
    stroke-width: 1.35;
  }
  .box-emerald {
    fill: #05261e;
    stroke: rgba(52, 211, 153, 0.68);
    stroke-width: 1.35;
  }
  .box-amber {
    fill: #241507;
    stroke: rgba(251, 191, 36, 0.65);
    stroke-width: 1.35;
  }
  .box-attempt {
    fill: #1c1014;
    stroke: rgba(248, 113, 113, 0.35);
    stroke-width: 1.1;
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
  .attempt-text {
    font-family: var(--font-mono);
    font-size: 10.5px;
    fill: #fca5a5;
  }
  .guard-text {
    font-family: var(--font-mono);
    font-size: 9.5px;
    font-weight: 700;
    fill: #fca5a5;
  }
  .tag-allow {
    font-family: var(--font-mono);
    font-size: 10.5px;
    font-weight: 700;
    fill: #6ee7b7;
  }

  .pill {
    fill: rgba(0, 0, 0, 0.38);
    stroke: rgba(255, 255, 255, 0.24);
    stroke-width: 1;
    stroke-dasharray: 3 2.5;
  }
  .pill-text {
    font-family: var(--font-mono);
    font-size: 9.5px;
    fill: var(--color-text-muted);
  }

  .line-allow {
    fill: none;
    stroke: #6ee7b7;
    stroke-width: 1.75;
  }
  .line-cred {
    fill: none;
    stroke: #fcd34d;
    stroke-width: 1.75;
  }
  .line-block {
    fill: none;
    stroke: #f87171;
    stroke-width: 1.5;
    stroke-dasharray: 4 3;
  }
  .animated {
    stroke-dasharray: 8 4;
    animation: march 1.5s linear infinite;
  }

  .label-allow {
    font-family: var(--font-mono);
    font-size: 10px;
    font-weight: 700;
    fill: #6ee7b7;
  }

  @keyframes march {
    to {
      stroke-dashoffset: -24;
    }
  }
</style>

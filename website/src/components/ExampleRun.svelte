<script lang="ts">
  import { onMount } from "svelte";
  import { BEATS, CONSOLIDATE_BEAT, GOAL, stateAt, UNIT_SIZE, UNITS } from "../data/example-run";

  const BEAT_MS = 1900;
  const LAST = BEATS.length - 1;
  const { width, height } = UNIT_SIZE;

  let beat = $state(0);
  let playing = $state(false);

  const units = $derived(UNITS.map((unit) => ({ ...unit, state: stateAt(unit.beat, beat) })));
  const consolidation = $derived(stateAt(CONSOLIDATE_BEAT, beat));
  const control = $derived(playing ? "Pause" : beat === LAST ? "Replay" : "Play");

  const edges = UNITS.flatMap((unit) =>
    unit.after.map((id) => {
      const from = UNITS.find((candidate) => candidate.id === id);
      if (!from) throw new Error(`Unknown prerequisite: ${id}`);
      const [x1, y1] = [from.x + width / 2, from.y + height];
      const [x2, y2] = [unit.x + width / 2, unit.y];
      const mid = (y1 + y2) / 2;
      return { key: `${id}-${unit.id}`, beat: unit.beat, d: `M${x1} ${y1}C${x1} ${mid} ${x2} ${mid} ${x2} ${y2}` };
    }),
  );

  // The beats sit on the wave that joins "Takt" and "AI" in the signature.
  const wave = (t: number) => 18 - Math.sin(t * Math.PI * 2) * 10;
  const trail = Array.from({ length: LAST * 6 + 1 }, (_, i) => {
    const t = i / (LAST * 6);
    return { t, x: 8 + t * 424, y: wave(t), main: i % 6 === 0 };
  });

  $effect(() => {
    if (!playing) return;
    const timer = setInterval(() => {
      beat += 1;
      if (beat >= LAST) playing = false;
    }, BEAT_MS);
    return () => clearInterval(timer);
  });

  onMount(() => {
    if (matchMedia("(prefers-reduced-motion: reduce)").matches) beat = LAST;
    else playing = true;
  });

  function toggle() {
    if (!playing && beat === LAST) beat = 0;
    playing = !playing;
  }
</script>

<figure class={["card overflow-hidden", { paused: !playing }]}>
  <figcaption class="flex items-center justify-between gap-4 border-b border-border-subtle px-5 py-3">
    <span class="min-w-0">
      <span class="block text-ui text-text-muted">Example run</span>
      <span class="block font-bold">{GOAL}</span>
    </span>
    <button
      type="button"
      onclick={toggle}
      class="h-10 min-w-20 shrink-0 cursor-pointer rounded-sm bg-overlay px-3 font-mono text-ui font-bold transition-colors hover:text-petrol-300"
      >{control}</button
    >
  </figcaption>

  <div class="px-3 pt-6 sm:px-6">
    <svg
      viewBox="0 -1 440 373"
      class="mx-auto block w-full max-w-[30rem]"
      role="img"
      aria-label="Work graph: limit-scenarios, then limiter-contract, then acceptance-tests and limiter-core in parallel, then verify-limiter. Takt AI then consolidates the change."
    >
      {#each edges as edge (edge.key)}
        <path d={edge.d} class={["edge", { lit: beat >= edge.beat }]} />
      {/each}
      <path d="M220 316V340" class={["edge handoff", { lit: beat >= CONSOLIDATE_BEAT }]} />

      {#each units as { state, ...unit } (unit.id)}
        <g transform="translate({unit.x} {unit.y})" class="unit {state}">
          <rect {width} {height} rx="6" class="box" />
          <g transform="translate(20 26)" class="glyph">
            <circle r="6" />
            {#if state === "done"}<path d="M-3 0.2 -0.8 2.4 3.2 -2.2" />{/if}
          </g>
          <text x="38" y="22" class="name">{unit.id}</text>
          <text x="38" y="39" class="agent">{unit.agent}</text>
        </g>
      {/each}

      <g class="unit {consolidation}">
        <text x="220" y="360" text-anchor="middle" class="name">consolidate into your files</text>
      </g>
    </svg>
  </div>

  <div class="mt-4 border-t border-border-subtle px-5 py-4">
    <svg viewBox="0 0 440 36" class="block w-full" aria-hidden="true">
      {#each trail as bead (bead.t)}
        <circle
          cx={bead.x}
          cy={bead.y}
          r={bead.main ? 4.5 : 1.6}
          class={["bead", { lit: bead.t * LAST <= beat, now: bead.main && Math.round(bead.t * LAST) === beat }]}
        />
      {/each}
    </svg>
    <p class="mt-3 min-h-12 text-text-medium">{BEATS[beat]}</p>
  </div>
</figure>

<style>
  .edge {
    fill: none;
    stroke: var(--color-border-subtle);
    stroke-width: 1.5;
    transition: stroke 400ms;
  }
  .edge.lit {
    stroke: var(--color-petrol-400);
  }
  .handoff {
    stroke-dasharray: 3 4;
  }

  .box {
    fill: var(--color-surface);
    stroke: var(--color-border-subtle);
    transition:
      fill 400ms,
      stroke 400ms;
  }
  .running .box {
    fill: var(--color-petrol-950);
    stroke: var(--color-petrol-300);
  }
  .done .box {
    stroke: var(--color-petrol-700);
  }

  .glyph circle {
    fill: none;
    stroke: var(--color-text-muted);
    stroke-width: 1.5;
    stroke-dasharray: 2.4 2.3;
  }
  .running .glyph circle {
    fill: var(--color-petrol-300);
    stroke: var(--color-petrol-300);
    stroke-dasharray: none;
    animation: beat 950ms ease-in-out infinite alternate;
  }
  .paused .running .glyph circle {
    animation-play-state: paused;
  }
  .done .glyph circle {
    fill: var(--color-petrol-300);
    stroke: var(--color-petrol-300);
    stroke-dasharray: none;
  }
  .glyph path {
    fill: none;
    stroke: var(--color-petrol-950);
    stroke-width: 1.8;
    stroke-linecap: round;
    stroke-linejoin: round;
  }

  text {
    font-family: var(--font-mono);
    font-size: 14.5px;
    fill: var(--color-text-medium);
    transition: fill 400ms;
  }
  .agent {
    font-size: 12.5px;
    fill: var(--color-text-muted);
  }
  .running .name,
  .done .name {
    fill: var(--color-text-high);
  }

  .bead {
    fill: var(--color-border-subtle);
    transition: fill 400ms;
  }
  .bead.lit {
    fill: var(--color-petrol-400);
  }
  .bead.now {
    fill: var(--color-petrol-200);
  }

  @keyframes beat {
    to {
      opacity: 0.55;
      transform: scale(0.78);
    }
  }
</style>

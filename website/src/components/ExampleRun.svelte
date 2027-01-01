<script lang="ts">
  import { onMount } from "svelte";
  import { prefersReducedMotion } from "svelte/motion";
  import { fade } from "svelte/transition";
  import { EDGE_MS, HOLD_MS, RUNS, schedule, VIEW } from "../data/example-run";
  import { ROLE_TONE as TONE } from "../data/roles";

  const h = VIEW.unitHeight;
  const BEADS = 37;
  const clamp = (t: number) => Math.min(1, Math.max(0, t));
  const ease = (t: number) => (t < 0.5 ? 4 * t ** 3 : 1 - (-2 * t + 2) ** 3 / 2);

  const first = schedule(RUNS[0]);
  const plans = [first, ...RUNS.slice(1).map(schedule)];
  let index = $state(0);
  const plan = $derived(plans[index] ?? first);
  let figure: HTMLElement;
  let visible = $state(false);
  let mounted = $state(false);
  let hidden = $state(false);
  let animate = $state(true);
  let elapsed = $state(0);
  const still = $derived(!mounted || prefersReducedMotion.current);
  const playing = $derived(!still && animate && visible && !hidden);
  const now = $derived(still ? plan.total : elapsed);

  const units = $derived(
    plan.units.map((unit) => {
      const p = clamp((now - unit.start) / unit.ms);
      const state = now < unit.start ? "planned" : p < 1 ? "running" : "done";
      return { ...unit, p, state };
    }),
  );

  // Beads trace the wave joining the Takt AI signature and fill with the run's progress.
  const wave = (t: number) => 16 - Math.sin(t * Math.PI * 2) * 8;
  const head = $derived(Math.floor(clamp(now / plan.total) * (BEADS - 1)));
  const trail = Array.from({ length: BEADS }, (_, i) => {
    const t = i / (BEADS - 1);
    return { i, x: 8 + t * 424, y: wave(t), main: i % 6 === 0 };
  });

  onMount(() => {
    const observer = new IntersectionObserver(([entry]) => {
      if (entry) visible = entry.isIntersecting;
    });
    observer.observe(figure);
    hidden = document.hidden;
    mounted = true;
    return () => observer.disconnect();
  });

  $effect(() => {
    if (!playing) return;
    let last = performance.now();
    const step = (time: number) => {
      elapsed += Math.max(0, time - last);
      last = time;
      if (elapsed > plan.total + HOLD_MS) {
        index = (index + 1) % plans.length;
        elapsed = 0;
      }
      frame = requestAnimationFrame(step);
    };
    let frame = requestAnimationFrame(step);
    return () => cancelAnimationFrame(frame);
  });
</script>

<svelte:document onvisibilitychange={() => (hidden = document.hidden)} />

<figure bind:this={figure} class={["card relative overflow-hidden", { playing }]}>
  {#if !still}
    <input
      type="checkbox"
      aria-label="Animate example run"
      bind:checked={animate}
      class="absolute inset-0 z-10 size-full cursor-pointer appearance-none rounded-lg -outline-offset-4"
    />
  {/if}
  <div class="px-1 pt-7 sm:px-6">
    <svg
      viewBox="0 -1 {VIEW.width} {VIEW.height + 2}"
      class="mx-auto block w-full max-w-[30rem]"
      role="img"
      aria-label={plan.label}
    >
      {#key plan.id}
        <g in:fade={{ duration: 500, delay: 200 }} out:fade={{ duration: 300 }}>
          {#each plan.lanes as lane (lane.name)}
            <g class={["lane", { active: now >= lane.start }]} style:--tone={TONE[lane.role]}>
              <rect x={lane.x} y={lane.y} width={lane.width} height={lane.height} rx="10" />
              <text x={lane.x + 12} y={lane.y + lane.height - 10}>{lane.name}</text>
            </g>
          {/each}
          {#each plan.edges as edge (edge.key)}
            <path d={edge.d} class="edge" />
            <path
              d={edge.d}
              class="flow"
              pathLength="1"
              stroke-dashoffset={1 - ease(clamp((now - edge.start) / EDGE_MS))}
              style:--tone={TONE[edge.role]}
            />
          {/each}
          {#each units as { state, w, p, ...unit } (unit.id)}
            <g transform="translate({unit.x - w / 2} {unit.y})" class="unit {state}" style:--tone={TONE[unit.role]}>
              <rect width={w} height={h} rx="6" class="box" />
              <rect x="8" y={h - 4} width={(w - 16) * p} height="1.5" rx="0.75" class="bar" />
              <g transform="translate(15 {h / 2})" class="glyph">
                <circle r="5" />
                <path d="M-2.5 0.2 -0.7 2 2.7 -1.8" pathLength="1" />
              </g>
              <text x="27" y={h / 2} dominant-baseline="central" class="name">{unit.id}</text>
            </g>
          {/each}
        </g>
      {/key}
    </svg>
  </div>

  <div class="mt-4 border-t border-border-subtle px-5 py-3">
    <svg viewBox="0 0 440 32" class="block w-full" aria-hidden="true">
      {#each trail as bead (bead.i)}
        <circle
          cx={bead.x}
          cy={bead.y}
          r={bead.main ? 4 : 1.5}
          class={["bead", { lit: bead.i <= head, now: bead.i === head && now < plan.total }]}
        />
      {/each}
    </svg>
  </div>
</figure>

<style>
  .lane rect {
    fill: none;
    stroke: var(--color-border-subtle);
    stroke-dasharray: 3 4;
    transition: stroke 600ms;
  }
  .lane.active rect {
    stroke: oklch(from var(--tone) 0.45 c h);
  }
  .lane text {
    font-size: 11px;
    fill: var(--color-text-muted);
  }

  .edge,
  .flow {
    fill: none;
    stroke-width: 1.5;
  }
  .edge {
    stroke: var(--color-border-subtle);
  }
  .flow {
    stroke: oklch(from var(--tone) 0.68 c h);
    stroke-dasharray: 1;
  }

  .box {
    fill: var(--color-surface);
    stroke: var(--color-border-subtle);
    transition:
      fill 500ms ease-out,
      stroke 500ms ease-out;
  }
  .running .box {
    fill: oklch(from var(--tone) 0.25 calc(c * 0.6) h);
    stroke: var(--tone);
  }
  .done .box {
    stroke: oklch(from var(--tone) 0.45 c h);
  }

  .bar {
    fill: var(--tone);
    opacity: 0;
    transition: opacity 400ms;
  }
  .running .bar {
    opacity: 0.8;
  }

  .glyph circle {
    fill: transparent;
    stroke: var(--color-text-muted);
    stroke-width: 1.5;
    stroke-dasharray: 2.4 2.3;
    transform-box: fill-box;
    transform-origin: center;
    transition:
      fill 400ms,
      stroke 400ms;
  }
  .running .glyph circle {
    stroke: var(--tone);
    animation: spin 1.6s linear infinite paused;
  }
  .playing .running .glyph circle {
    animation-play-state: running;
  }
  .done .glyph circle {
    fill: var(--tone);
    stroke: var(--tone);
    stroke-dasharray: none;
  }
  .glyph path {
    fill: none;
    stroke: var(--color-surface);
    stroke-width: 1.8;
    stroke-linecap: round;
    stroke-linejoin: round;
    stroke-dasharray: 1;
    stroke-dashoffset: 1;
    transition: stroke-dashoffset 350ms ease-out 150ms;
  }
  .done .glyph path {
    stroke-dashoffset: 0;
  }

  text {
    font-family: var(--font-mono);
    font-size: 13px;
    fill: var(--color-text-medium);
    transition: fill 500ms;
  }
  .running .name,
  .done .name {
    fill: var(--color-text-high);
  }
  @media (width < 40rem) {
    .name {
      font-size: 14px;
    }
  }

  .bead {
    fill: var(--color-border-subtle);
    transition: fill 500ms;
  }
  .bead.lit {
    fill: var(--color-petrol-400);
  }
  .bead.now {
    fill: var(--color-petrol-200);
  }

  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
</style>

<script lang="ts">
  import type { IconName } from "../lib/icons";
  import TabList from "./TabList.svelte";

  export interface TuiScreen {
    readonly id: string;
    readonly label: string;
    readonly icon: IconName;
    readonly alt: string;
    readonly src: string;
    readonly width: number;
    readonly height: number;
  }

  interface Props {
    screens: readonly TuiScreen[];
  }
  const { screens }: Props = $props();

  // One scale for every capture, so terminal text keeps the same size across tabs.
  const widest = $derived(Math.max(...screens.map((screen) => screen.width)));
  let selected = $state(0);
</script>

<div class="card hidden overflow-hidden lg:block">
  <TabList items={screens} prefix="tui-" label="Takt AI terminal views" bind:selected />

  <!-- Reserve the stage, but fetch only the selected capture. -->
  <div class="bg-black p-4 sm:p-6">
    <div class="mx-auto aspect-[10/7] max-w-[880px]">
      {#each screens as screen, i (screen.id)}
        <div
          role="tabpanel"
          id="tui-panel-{screen.id}"
          aria-labelledby="tui-tab-{screen.id}"
          hidden={selected !== i}
          class="flex h-full items-center justify-center"
        >
          {#if selected === i}
            <img
              src={screen.src}
              alt={screen.alt}
              width={screen.width}
              height={screen.height}
              loading="lazy"
              decoding="async"
              style:width="{(screen.width / widest) * 100}%"
              class="block h-auto max-h-full object-contain"
            />
          {/if}
        </div>
      {/each}
    </div>
  </div>
</div>

<script lang="ts">
  import type { InstallMethod } from "../data/install";
  import CopyCommand from "./CopyCommand.svelte";

  interface Props {
    methods: readonly InstallMethod[];
  }
  const { methods }: Props = $props();

  let selected = $state(0);
  let tabs: HTMLButtonElement[] = $state([]);

  function onkeydown(event: KeyboardEvent) {
    const last = methods.length - 1;
    const target = {
      ArrowRight: selected === last ? 0 : selected + 1,
      ArrowLeft: selected === 0 ? last : selected - 1,
      Home: 0,
      End: last,
    }[event.key];
    if (target === undefined) return;
    event.preventDefault();
    selected = target;
    tabs[target]?.focus();
  }
</script>

<div class="card">
  <div role="tablist" aria-label="Install method" class="flex overflow-x-auto overflow-y-hidden border-b border-border-subtle px-2">
    {#each methods as method, i (method.id)}
      <button
        bind:this={tabs[i]}
        type="button"
        role="tab"
        id="tab-{method.id}"
        aria-controls="panel-{method.id}"
        aria-selected={selected === i}
        tabindex={selected === i ? 0 : -1}
        onclick={() => (selected = i)}
        {onkeydown}
        class="-mb-px shrink-0 cursor-pointer border-b-2 border-transparent px-4 py-4 font-mono text-ui font-bold text-text-medium -outline-offset-4 transition-colors hover:text-petrol-300 aria-selected:border-petrol-300 aria-selected:text-text-high"
        >{method.label}</button
      >
    {/each}
  </div>
  {#each methods as method, i (method.id)}
    <div
      role="tabpanel"
      id="panel-{method.id}"
      aria-labelledby="tab-{method.id}"
      hidden={selected !== i}
      class="p-5 sm:p-6"
    >
      <p class="text-text-medium">{method.intro}</p>
      <div class="mt-5 grid grid-cols-[minmax(0,1fr)] gap-3">
        {#each method.commands as command (command)}
          <CopyCommand {command} label="Copy command: {command}" />
        {/each}
      </div>
      <p class="mt-5 text-text-medium">{method.after}</p>
    </div>
  {/each}
</div>

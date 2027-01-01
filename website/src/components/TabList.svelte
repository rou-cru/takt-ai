<script lang="ts">
  import { onMount } from "svelte";
  import type { IconName } from "../lib/icons";
  import Icon from "./Icon.svelte";

  interface Props {
    items: readonly { id: string; label: string; icon: IconName }[];
    label: string;
    prefix?: string;
    selected: number;
  }

  let { items, label, prefix = "", selected = $bindable() }: Props = $props();
  // A server-rendered tab must not accept focus before its key handler is attached.
  let ready = $state(false);
  onMount(() => {
    ready = true;
  });

  let tabs: HTMLButtonElement[] = $state([]);

  function onkeydown(event: KeyboardEvent) {
    const last = items.length - 1;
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

<div role="tablist" aria-label={label} class="flex border-b border-border-subtle sm:px-2">
  {#each items as item, i (item.id)}
    <button
      bind:this={tabs[i]}
      disabled={!ready}
      type="button"
      role="tab"
      id="{prefix}tab-{item.id}"
      aria-controls="{prefix}panel-{item.id}"
      aria-selected={selected === i}
      tabindex={selected === i ? 0 : -1}
      onclick={() => (selected = i)}
      {onkeydown}
      class="-mb-px inline-flex flex-auto cursor-pointer items-center justify-center gap-2 border-b-2 border-transparent px-2 py-4 font-mono text-xs font-bold text-text-medium -outline-offset-4 transition-colors hover:text-petrol-300 aria-selected:border-petrol-300 aria-selected:text-text-high sm:flex-none sm:px-4 sm:text-ui"
    >
      <Icon name={item.icon} class="hidden size-4 sm:block" />
      {item.label}
    </button>
  {/each}
</div>

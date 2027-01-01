<script lang="ts">
  import { INSTALL_METHODS, type Requirement } from "../data/install";
  import CopyCommand from "./CopyCommand.svelte";
  import Icon from "./Icon.svelte";
  import TabList from "./TabList.svelte";

  let selected = $state(0);
</script>

<div class="card">
  <TabList items={INSTALL_METHODS} label="Install method" bind:selected />
  {#each INSTALL_METHODS as method, i (method.id)}
    <div
      role="tabpanel"
      id="panel-{method.id}"
      aria-labelledby="tab-{method.id}"
      hidden={selected !== i}
    >
      <CopyCommand commands={method.commands} label="Copy {method.label} install commands" />
    </div>
  {/each}
</div>

{#snippet list(title: string, rows: readonly Requirement[])}
  <div class="border-t border-border-subtle pt-6">
    <h2 class="text-title font-bold">{title}</h2>
    <dl class="mt-5 grid gap-3 text-ui">
      {#each rows as { term, value, href } (term)}
        <div class="flex flex-wrap justify-between gap-x-6 gap-y-1 border-b border-border-subtle pb-3 last:border-b-0 last:pb-0">
          <dt class="text-text-muted">{term}</dt>
          <dd>
            {#if href}
              <a {href} target="_blank" rel="noopener noreferrer"
                class="inline-flex items-center gap-1 text-petrol-300 underline-offset-4 hover:underline">
                {value}<Icon name="external-link" class="size-3" />
              </a>
            {:else}{value}{/if}
          </dd>
        </div>
      {/each}
    </dl>
  </div>
{/snippet}

<!-- Both lists follow the selected method. -->
<div class="grid gap-10 pt-14 lg:grid-cols-2 lg:gap-16 lg:py-20">
  {#each INSTALL_METHODS as method, i (method.id)}
    {#if selected === i}
      {@render list("Requirements", method.requirements)}
      {@render list("Targets & packages", method.targets)}
    {/if}
  {/each}
</div>

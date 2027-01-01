<script lang="ts">
  import { ICONS, type IconName } from "../lib/icons";

  interface Props {
    name: IconName;
    class?: string;
  }

  const { name, class: className = "size-4" }: Props = $props();
  const icon = $derived(ICONS[name]);
  const isFill = $derived("fill" in icon && icon.fill);
</script>

<svg
  viewBox={icon.viewBox}
  fill={isFill ? "currentColor" : "none"}
  stroke={isFill ? "none" : "currentColor"}
  stroke-width={isFill ? undefined : "1.75"}
  stroke-linecap={isFill ? undefined : "round"}
  stroke-linejoin={isFill ? undefined : "round"}
  aria-hidden="true"
  class="shrink-0 {className}"
>
  {#each icon.paths as d (d)}
    <path {d} />
  {/each}
</svg>

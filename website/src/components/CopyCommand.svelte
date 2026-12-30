<script lang="ts">
  interface Props {
    command: string;
    /** What the button copies, for assistive technology. */
    label?: string;
  }
  const { command, label: name = "Copy install command" }: Props = $props();

  let status = $state<"idle" | "copied" | "failed">("idle");
  const label = $derived({ idle: "Copy", copied: "Copied", failed: "Select it" }[status]);

  async function copy() {
    try {
      await navigator.clipboard.writeText(command);
      status = "copied";
    } catch {
      status = "failed";
    }
    setTimeout(() => (status = "idle"), 2000);
  }
</script>

<div class="card flex items-center gap-2 py-1.5 pr-1.5 pl-4">
  <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
  <code
    tabindex="0"
    class="min-w-0 flex-1 overflow-x-auto py-2 font-mono text-ui whitespace-nowrap text-text-medium [scrollbar-width:none]"
    ><span class="mr-2 text-petrol-300 select-none">$</span>{command}</code
  >
  <button
    type="button"
    onclick={copy}
    aria-live="polite"
    aria-label={status === "idle" ? name : label}
    class="h-10 min-w-20 shrink-0 cursor-pointer rounded-sm bg-overlay px-3 font-mono text-ui font-bold transition-colors hover:text-petrol-300"
    >{label}</button
  >
</div>

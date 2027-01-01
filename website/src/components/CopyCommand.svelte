<script lang="ts">
  import Icon from "./Icon.svelte";

  interface Props {
    commands: readonly string[];
    /** What the button copies, for assistive technology. */
    label?: string;
  }
  const { commands, label: name = "Copy commands" }: Props = $props();

  let status = $state<"idle" | "copied" | "failed">("idle");
  const text = $derived(commands.join("\n"));
  const buttonLabel = $derived({ idle: "Copy", copied: "Copied", failed: "Select it" }[status]);

  async function copy() {
    try {
      await navigator.clipboard.writeText(text);
      status = "copied";
    } catch {
      status = "failed";
    }
    setTimeout(() => (status = "idle"), 2000);
  }
</script>

<div class="flex items-start justify-between gap-3 py-3 pr-3 pl-4 sm:pl-6">
  <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
  <code
    tabindex="0"
    class="min-w-0 flex-1 py-1 font-mono text-ui leading-7 text-text-medium"
    >{#each commands as line (line)}<span class="block break-all"
        ><span class="mr-2 text-petrol-300 select-none">$</span>{line}</span
      >{/each}</code
  >
  <button
    type="button"
    onclick={copy}
    aria-live="polite"
    aria-label={status === "idle" ? name : buttonLabel}
    class="inline-flex h-9 shrink-0 cursor-pointer items-center gap-1.5 rounded-sm bg-overlay px-3 font-mono text-ui font-bold text-text-medium transition-colors hover:text-petrol-300"
  >
    <Icon name={status === "copied" ? "check" : "copy"} class="size-3.5" />
    <span>{buttonLabel}</span>
  </button>
</div>

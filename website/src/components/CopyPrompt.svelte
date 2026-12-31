<script lang="ts">
  interface Props {
    prompt: string;
  }
  const { prompt }: Props = $props();

  let status = $state("Copy prompt");

  async function copy() {
    try {
      await navigator.clipboard.writeText(prompt);
      status = "Copied";
    } catch {
      status = "Select the text to copy it";
    }
    setTimeout(() => (status = "Copy prompt"), 2000);
  }
</script>

<div class="card p-5 sm:p-6">
  <p class="font-mono text-ui leading-relaxed whitespace-pre-line text-text-medium">{prompt}</p>
  <button
    type="button"
    onclick={copy}
    aria-live="polite"
    class="mt-5 h-10 cursor-pointer rounded-sm bg-overlay px-4 font-mono text-ui font-bold transition-colors hover:text-petrol-300"
    >{status}</button
  >
</div>

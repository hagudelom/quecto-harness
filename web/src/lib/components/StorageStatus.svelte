<script lang="ts">
  import { onMount } from "svelte";
  import { api, type TrashFailure } from "../api";
  import CopyButton from "./CopyButton.svelte";

  let failures = $state<TrashFailure[] | null>(null);

  function status(failure: TrashFailure): string {
    if (failure.foreign) return "Another entry went to the trash in its place";
    if (failure.waiting) return "Not checked yet";
    return failure.kept ? "Kept" : "Move failed";
  }
  let error = $state("");

  onMount(() => {
    let closed = false;
    let timer: ReturnType<typeof setTimeout>;
    async function refresh() {
      try {
        const latest = await api.trashFailures();
        if (closed) return;
        failures = latest;
        error = "";
      } catch (err) {
        if (closed) return;
        error = err instanceof Error ? err.message : "Could not read storage status";
      }
      timer = setTimeout(refresh, 15_000);
    }
    void refresh();
    return () => { closed = true; clearTimeout(timer); };
  });
</script>

<div class="field-card">
  <h4 class="field-head">Storage</h4>
  {#if error}
    <p class="text-[12px] text-muted">{error}</p>
  {/if}
  {#if failures?.length}
    <p class="text-[12px] text-muted">Folders to check</p>
    {#each failures as failure, i (i)}
      <div>
        <div class="flex items-center gap-1">
          <code class="min-w-0 select-all break-all">{failure.path}</code>
          <CopyButton text={failure.path} label="Copy folder path" />
        </div>
        <p class="break-words text-[12px] text-muted">{status(failure)} ({failure.reason}).</p>
        {#if failure.trash}
          <p class="text-[12px] text-muted">{failure.foreign ? "That entry is now in the trash at:" : "It is in the trash at:"}</p>
          <div class="flex items-center gap-1">
            <code class="min-w-0 select-all break-all">{failure.trash}</code>
            <CopyButton text={failure.trash} label="Copy trash path" />
          </div>
        {/if}
        {#if failure.kept && !failure.record}
          <p class="text-[12px] text-muted">It is no longer moved to the trash. Delete it yourself when you no longer need it.</p>
        {/if}
        {#if failure.record}
          <p class="text-[12px] text-muted">Repair this record, or remove it to keep the folder where it is:</p>
          <div class="flex items-center gap-1">
            <code class="min-w-0 select-all break-all">{failure.record}</code>
            <CopyButton text={failure.record} label="Copy record path" />
          </div>
        {/if}
      </div>
    {/each}
  {:else if !error}
    <p class="text-[12px] text-muted">{failures ? "No folders to check." : "Checking folder status…"}</p>
  {/if}
</div>

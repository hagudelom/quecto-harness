<script lang="ts">
  import { onMount } from "svelte";
  import { api, type TrashFailure } from "../api";
  import CopyButton from "./CopyButton.svelte";

  let failures = $state<TrashFailure[] | null>(null);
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
    <p class="text-[12px] text-muted">Folders kept instead of moved to the trash</p>
    {#each failures as failure (failure.path)}
      <div>
        <div class="flex items-center gap-1">
          <code class="min-w-0 select-all break-all">{failure.path}</code>
          <CopyButton text={failure.path} label="Copy folder path" />
        </div>
        <p class="break-words text-[12px] text-muted">{failure.kept ? "Kept" : "Move failed"} ({failure.reason}).</p>
        {#if failure.record}
          <p class="text-[12px] text-muted">Repair or remove this record:</p>
          <div class="flex items-center gap-1">
            <code class="min-w-0 select-all break-all">{failure.record}</code>
            <CopyButton text={failure.record} label="Copy record path" />
          </div>
        {/if}
      </div>
    {/each}
  {:else if !error}
    <p class="text-[12px] text-muted">{failures ? "No failed moves to the trash." : "Checking folder status…"}</p>
  {/if}
</div>

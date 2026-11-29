<script lang="ts">
  import CaretRight from "phosphor-svelte/lib/CaretRightIcon";
  import { inspectRun, routines, routineDeleted, runOrigins, runLabels, runTime, runTimeTitle } from "../state/routines.svelte";
  import type { RoutineRun } from "../api";

  let { runs, selected }: {
    runs: RoutineRun[];
    selected?: string;
  } = $props();
</script>

{#if routines.error}
  <p class="inbox-note px-4 py-3 text-[13px]" role="alert">{routines.error}</p>
{/if}
{#each runs as run (run.id)}
  <button class="rail-row routine-entry" class:is-active={selected === run.id}
    aria-current={selected === run.id ? "true" : undefined} onclick={() => inspectRun(run)}>
    {#if run.revision > run.seen}<span class="finished" role="img" aria-label="Unread"></span>{/if}
    <span class="min-w-0 flex-1">
      <span class="block truncate font-medium">{run.name}</span>
      <span class="block text-[12px]" title={runTimeTitle(run.scheduledAt || run.startedAt)}>{runOrigins[run.trigger]} · {runTime(run.scheduledAt || run.startedAt)}</span>
      {#if routineDeleted(run.routineId)}<span class="block text-[12px]">Routine deleted</span>{/if}
      <span class="block text-[12px]">{run.status === "skipped" && (run.blockingRun || run.detail === "Overlaps an active execution") ? "Skipped (overlap)" : runLabels[run.status]}</span>
    </span>
    <CaretRight size={14} class="rail-chevron" />
  </button>
{:else}
  {#if !routines.error}
    <p class="inbox-note px-4 py-5 text-[13px]">{routines.loaded ? "No runs need attention." : "Loading routine runs"}</p>
  {/if}
{/each}

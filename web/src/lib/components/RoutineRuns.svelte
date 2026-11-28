<script lang="ts">
  import CaretRight from "phosphor-svelte/lib/CaretRightIcon";
  import { openRoutineRun, routines, routineDeleted, runLabels, runTone, runTime } from "../state/routines.svelte";
  import type { RoutineRun } from "../api";

  let { runs, onopen = openRoutineRun }: {
    runs: RoutineRun[];
    onopen?: (run: RoutineRun) => void;
  } = $props();
  const triggers = { manual: "Manual", scheduled: "Scheduled", recovered: "Recovered" };
</script>

{#if routines.error}
  <p class="px-4 py-3 text-[13px] text-crit" role="alert">{routines.error}</p>
{/if}
{#each runs as run (run.id)}
  <button class="routine-run" onclick={() => onopen(run)}>
    <span class="routine-dot" class:is-unread={run.revision > run.seen} aria-label={run.revision > run.seen ? "Unread" : undefined}></span>
    <span class="min-w-0 flex-1">
      <span class="block truncate font-medium">{run.name}</span>
      {#if routineDeleted(run.routineId)}<span class="block text-[12px] text-muted">Routine deleted</span>{/if}
      <span class="block truncate text-[12px] text-muted">{triggers[run.trigger]} · {runTime(run.scheduledAt || run.startedAt)}</span>
    </span>
    <span class={`text-right text-[12px] ${runTone(run.status)}`}>{run.status === "skipped" && run.blockingRun ? "Skipped (overlap)" : runLabels[run.status]}</span>
    <CaretRight size={14} class="shrink-0 text-muted" />
  </button>
{:else}
  {#if !routines.error}
    <p class="px-4 py-5 text-[13px] text-muted">{routines.loaded ? "No routine runs yet." : "Loading routine runs"}</p>
  {/if}
{/each}

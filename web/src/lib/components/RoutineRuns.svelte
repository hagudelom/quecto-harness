<script lang="ts">
  import CaretRight from "phosphor-svelte/lib/CaretRightIcon";
  import { openRoutineRun, routines, routineDeleted, runOrigins, runLabels, runTone, runTime } from "../state/routines.svelte";
  import type { RoutineRun } from "../api";

  let { runs, rail = false, selected, onopen = openRoutineRun }: {
    runs: RoutineRun[];
    rail?: boolean;
    selected?: string;
    onopen?: (run: RoutineRun) => void;
  } = $props();
</script>

{#if routines.error}
  <p class="px-4 py-3 text-[13px]" class:text-crit={!rail} class:inbox-note={rail} role="alert">{routines.error}</p>
{/if}
{#each runs as run (run.id)}
  <button class={rail ? "rail-row routine-entry" : "routine-run border-b border-hair"} class:is-active={selected === run.id}
    aria-current={selected === run.id ? "true" : undefined} onclick={() => onopen(run)}>
    {#if run.revision > run.seen}<span class="finished" role="img" aria-label="Unread"></span>{/if}
    <span class="min-w-0 flex-1">
      <span class="block truncate font-medium">{run.name}</span>
      <span class="block text-[12px]">{runOrigins[run.trigger]} · {runTime(run.scheduledAt || run.startedAt)}</span>
      {#if routineDeleted(run.routineId)}<span class="block text-[12px]">Routine deleted</span>{/if}
      <span class={`block text-[12px] ${rail ? "" : runTone(run.status)}`}>{run.status === "skipped" && (run.blockingRun || run.detail === "Overlaps an active execution") ? "Skipped (overlap)" : runLabels[run.status]}</span>
    </span>
    <CaretRight size={14} class={rail ? "rail-chevron" : "shrink-0 text-muted"} />
  </button>
{:else}
  {#if !routines.error}
    <p class="px-4 py-5 text-[13px]" class:text-muted={!rail} class:inbox-note={rail}>{routines.loaded ? "No runs need attention." : "Loading routine runs"}</p>
  {/if}
{/each}

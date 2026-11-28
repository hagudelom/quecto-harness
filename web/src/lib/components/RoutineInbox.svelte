<script lang="ts">
  import { app } from "../state/app.svelte";
  import { inspectRun, markRunRead, openRoutineRun, routines, routineDeleted, runLabels, runTone, runTime } from "../state/routines.svelte";
  import RoutineRuns from "./RoutineRuns.svelte";
  import Modal from "./Modal.svelte";

  const detail = $derived(routines.runs.find((r) => r.id === routines.detailId));
  function manage() {
    routines.inboxOpen = false;
    app.settingsAt = "routines";
  }
</script>

<Modal title="Routine inbox" width={660} onclose={() => (routines.inboxOpen = false)}>
  <div class="flex items-center justify-between gap-3 border-b border-hair px-5 py-3">
    {#if detail}
      <button class="btn btn-sm btn-ghost" onclick={() => (routines.detailId = "")}>All runs</button>
    {:else}
      <span class="text-[13px] text-muted">{routines.unread} unread</span>
    {/if}
    <button class="btn btn-sm btn-ghost" onclick={manage}>Manage routines</button>
  </div>
  <div class="max-h-[65vh] min-h-0 overflow-y-auto">
    {#if detail}
      <div class="flex flex-col items-start gap-3 p-5">
        <h3 class="text-[16px] font-medium">{detail.name}</h3>
        {#if routineDeleted(detail.routineId)}<p class="text-[13px] text-muted">Routine deleted</p>{/if}
        <span class="text-[13px] text-muted"><span class={runTone(detail.status)}>{runLabels[detail.status]}</span> · {runTime(detail.scheduledAt || detail.startedAt)}</span>
        <p class="break-all text-[13px] text-muted">{detail.project}</p>
        {#if detail.trigger === "recovered"}
          <dl class="grid grid-cols-[auto_1fr] gap-x-4 text-[13px]">
            <dt class="text-muted">Scheduled for</dt><dd>{runTime(detail.scheduledAt)}</dd>
            <dt class="text-muted">Recovered at</dt><dd>{runTime(detail.startedAt)}</dd>
          </dl>
        {/if}
        {#if detail.category}<p class="text-[13px]">Error category: {detail.category}</p>{/if}
        {#if detail.detail}<p class="whitespace-pre-wrap break-words text-[13px]">{detail.detail}</p>{/if}
        {#if detail.firstScheduledAt && detail.firstScheduledAt !== detail.scheduledAt}
          <p class="text-[13px]">Missed from {runTime(detail.firstScheduledAt)} to {runTime(detail.scheduledAt)}.</p>
        {/if}
        {#if detail.skippedCount !== undefined}
          <p class="text-[13px]">Skipped occurrences: {detail.skippedCount}</p>
        {/if}
        {#if detail.blockingRun}
          {@const blocking = routines.runs.find((run) => run.id === detail.blockingRun)}
          {#if blocking}<button class="btn btn-sm btn-ghost" onclick={() => inspectRun(blocking)}>Open blocking run</button>{/if}
        {/if}
        {#if detail.sessionId}
          <button class="btn btn-sm btn-primary" onclick={() => openRoutineRun(detail)}>Open conversation</button>
        {:else if detail.sessionDeleted}
          <p class="text-[13px] text-muted">The conversation for this run was deleted.</p>
        {:else}
          <p class="text-[13px] text-muted">No conversation was created for this run.</p>
        {/if}
        {#if detail.seen < detail.revision}
          <button class="btn btn-sm btn-ghost" onclick={() => markRunRead(detail)}>Mark as read</button>
        {/if}
      </div>
    {:else}
      <RoutineRuns runs={routines.runs} onopen={inspectRun} />
    {/if}
  </div>
</Modal>

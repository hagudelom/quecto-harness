<script lang="ts">
  import type { RoutineRun } from "../api";
  import { app, sessionsOf } from "../state/app.svelte";
  import { inspectRun, markRunRead, openRoutineRun, routines, routineDeleted, runOrigins, runLabels, runTone, runTime } from "../state/routines.svelte";
  import CaretLeft from "phosphor-svelte/lib/CaretLeftIcon";
  import { fileName } from "../format";
  import RoutineFacts from "./RoutineFacts.svelte";
  import RoutineRuns from "./RoutineRuns.svelte";
  import Modal from "./Modal.svelte";

  let receipt = $state<RoutineRun>();
  const live = $derived(routines.runs.find((r) => r.id === routines.detailId));
  const detail = $derived(live ?? (receipt?.id === routines.detailId ? receipt : undefined));
  const hasSession = $derived(detail?.sessionId && (live || sessionsOf(detail.project).some((s) => s.id === detail.sessionId)));

  // The final result stays readable in this dialog after its inbox row is removed.
  $effect(() => {
    if (!live?.dismissOnRead || (receipt?.id === live.id && receipt.revision === live.revision)) return;
    receipt = { ...live, seen: live.revision };
    void markRunRead(live);
  });

  function manage() {
    routines.inboxOpen = false;
    app.settingsAt = "routines";
  }
</script>

<Modal title="Routine inbox" width={660} onclose={() => (routines.inboxOpen = false)}>
  <div class="flex items-center justify-between gap-3 border-b border-hair px-5 py-3">
    {#if detail}
      <button class="detail-back" onclick={() => (routines.detailId = "")}><CaretLeft size={14} />All runs</button>
    {:else}
      <span class="text-[13px] text-muted">{routines.unread} unread</span>
    {/if}
    <button class="btn btn-sm btn-ghost" onclick={manage}>Manage routines</button>
  </div>
  <div class="max-h-[65vh] min-h-0 overflow-y-auto">
    {#if detail}
      {@const blocking = detail.blockingRun ? routines.runs.find((r) => r.id === detail.blockingRun) : undefined}
      <div class="flex flex-col gap-3 p-5">
        <div class="flex flex-wrap items-baseline gap-x-2">
          <h3 class="break-words text-[16px] font-medium">{detail.name}</h3>
          {#if routineDeleted(detail.routineId)}<span class="text-[12px] text-muted">Routine deleted</span>{/if}
        </div>
        <RoutineFacts>
          <dt class="text-muted">Project</dt>
          <dd class="break-all" title={detail.project}>{app.projects.find((p) => p.path === detail.project)?.name ?? fileName(detail.project)}</dd>
          <dt class="text-muted">Origin</dt><dd>{runOrigins[detail.trigger]}</dd>
          <dt class="text-muted">Status</dt><dd class={runTone(detail.status)}>{runLabels[detail.status]}</dd>
          <dt class="text-muted">{detail.trigger === "manual" ? "Started at" : "Scheduled for"}</dt>
          <dd>{runTime(detail.trigger === "manual" ? detail.startedAt : detail.scheduledAt)}</dd>
          {#if detail.trigger === "recovered"}
            <dt class="text-muted">Recovered at</dt><dd>{runTime(detail.startedAt)}</dd>
          {/if}
          {#if detail.category}<dt class="text-muted">Error category</dt><dd>{detail.category}</dd>{/if}
          {#if detail.detail}<dt class="text-muted">Reason</dt><dd class="whitespace-pre-wrap break-words">{detail.detail}</dd>{/if}
          {#if detail.firstScheduledAt && detail.firstScheduledAt !== detail.scheduledAt}
            <dt class="text-muted">Missed from</dt><dd>{runTime(detail.firstScheduledAt)} to {runTime(detail.scheduledAt)}</dd>
          {/if}
          {#if detail.skippedCount !== undefined}
            <dt class="text-muted">Skipped</dt><dd>{detail.skippedCount}</dd>
          {/if}
          {#if !hasSession}
            <dt class="text-muted">Conversation</dt><dd class="text-muted">{detail.sessionDeleted || detail.sessionId ? "Deleted" : "None created"}</dd>
          {/if}
        </RoutineFacts>
        {#if blocking || hasSession || detail.seen < detail.revision}
          <div class="flex flex-wrap items-center gap-2 border-t border-hair pt-3">
            {#if blocking}<button class="btn btn-sm btn-ghost" onclick={() => inspectRun(blocking)}>Open blocking run</button>{/if}
            {#if hasSession}<button class="btn btn-sm btn-primary" onclick={() => openRoutineRun(detail)}>Open conversation</button>{/if}
            {#if detail.seen < detail.revision}<button class="btn btn-sm btn-ghost" onclick={() => markRunRead(detail)}>Mark as read</button>{/if}
          </div>
        {/if}
      </div>
    {:else}
      <RoutineRuns runs={routines.runs} onopen={inspectRun} />
    {/if}
  </div>
</Modal>

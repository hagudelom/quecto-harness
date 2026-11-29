<script lang="ts">
  import type { RoutineRun } from "../api";
  import { app } from "../state/app.svelte";
  import { inspectRun, markRunRead, openRoutineRun, routines, routineDeleted, runOrigins, runLabels, runTone, runTime, runTimeTitle } from "../state/routines.svelte";
  import { fileName } from "../format";
  import RoutineFacts from "./RoutineFacts.svelte";
  import RoutineRuns from "./RoutineRuns.svelte";
  import SplitDialog from "./SplitDialog.svelte";

  const errorLabels: Record<string, string> = {
    admission: "Run startup", auth: "Authentication", bad_request: "Invalid request",
    canceled: "Canceled", context_overflow: "Context limit", internal: "Internal error",
    malformed: "Invalid response", model_loading: "Model loading", not_found: "Not found",
    save: "Session storage", shutdown: "Server shutdown", stalled: "Response stalled",
    tool_limit: "Tool limit", unreachable: "Connection", upstream: "Server error",
  };

  let receipt = $state<RoutineRun>();
  const live = $derived(routines.runs.find((r) => r.id === routines.detailId));
  const record = $derived(routines.detailId ? live : routines.runs[0]);
  const selected = $derived(record ?? (receipt?.id === routines.detailId ? receipt : undefined));
  const hasSession = $derived(selected?.sessionId && (record || Object.values(app.sessions).some((sessions) => sessions.some((s) => s.id === selected.sessionId))));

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

<SplitDialog title="Routine inbox" label="Routine inbox" detailFirst={!!routines.detailId} onlist={() => (routines.detailId = "")} onclose={() => (routines.inboxOpen = false)}>
  {#snippet rail()}
    <nav class="min-h-0 flex-1 overflow-y-auto" aria-label="Routine runs">
      <div class="rail-group">
        <RoutineRuns runs={routines.runs} selected={selected?.id} />
      </div>
    </nav>
    <button class="inbox-manage" onclick={manage}>Manage routines</button>
  {/snippet}
  {#snippet detail()}
    {#if selected}
      {@const blocking = selected.blockingRun ? routines.runs.find((r) => r.id === selected.blockingRun) : undefined}
      <div class="flex min-h-0 flex-col gap-3 overflow-y-auto p-5">
        <div class="flex flex-wrap items-baseline gap-x-2 border-b border-hair pb-3 pr-8">
          <h3 class="break-words text-[16px] font-medium">{selected.name}</h3>
          {#if routineDeleted(selected.routineId)}<span class="text-[12px] text-muted">Routine deleted</span>{/if}
        </div>
        <RoutineFacts>
          <dt class="text-muted">Project</dt>
          <dd class="break-all" title={selected.project}>{app.projects.find((p) => p.path === selected.project)?.name ?? fileName(selected.project)}</dd>
          <dt class="text-muted">Origin</dt><dd>{runOrigins[selected.trigger]}</dd>
          <dt class="text-muted">Status</dt><dd class={runTone(selected.status)}>{runLabels[selected.status]}</dd>
          {#if selected.firstScheduledAt && selected.scheduledAt && selected.firstScheduledAt !== selected.scheduledAt}
            <dt class="text-muted">Missed from</dt><dd><span title={runTimeTitle(selected.firstScheduledAt)}>{runTime(selected.firstScheduledAt)}</span> to <span title={runTimeTitle(selected.scheduledAt)}>{runTime(selected.scheduledAt)}</span></dd>
          {:else}
            <dt class="text-muted">{selected.trigger === "manual" ? "Started at" : "Scheduled for"}</dt>
            <dd title={runTimeTitle(selected.trigger === "manual" ? selected.startedAt : selected.scheduledAt)}>{runTime(selected.trigger === "manual" ? selected.startedAt : selected.scheduledAt)}</dd>
          {/if}
          {#if selected.trigger === "recovered"}
            <dt class="text-muted">Recovered at</dt><dd title={runTimeTitle(selected.startedAt)}>{runTime(selected.startedAt)}</dd>
          {/if}
          {#if selected.category}<dt class="text-muted">Error category</dt><dd>{errorLabels[selected.category] ?? "Other"}</dd>{/if}
          {#if selected.detail}<dt class="text-muted">Reason</dt><dd class="whitespace-pre-wrap break-words">{selected.detail}</dd>{/if}
          {#if (selected.skippedCount ?? 0) > 1}
            <dt class="text-muted">Skipped</dt><dd>{selected.skippedCount}</dd>
          {/if}
          {#if !hasSession && (selected.status !== "skipped" || selected.sessionDeleted || selected.sessionId)}
            <dt class="text-muted">Conversation</dt><dd class="text-muted">{selected.sessionDeleted || selected.sessionId ? "Deleted" : "None created"}</dd>
          {/if}
        </RoutineFacts>
        {#if blocking || hasSession || selected.seen < selected.revision}
          <div class="flex flex-wrap items-center gap-2 border-t border-hair pt-3">
            {#if blocking}<button class="btn btn-sm btn-ghost" onclick={() => inspectRun(blocking)}>Open blocking run</button>{/if}
            {#if hasSession}<button class="btn btn-sm btn-primary" onclick={() => openRoutineRun(selected)}>Open conversation</button>{/if}
            {#if selected.seen < selected.revision}<button class="btn btn-sm btn-ghost" onclick={() => live ? markRunRead(selected) : inspectRun(selected)}>Mark as read</button>{/if}
          </div>
        {/if}
      </div>
    {/if}
  {/snippet}
</SplitDialog>

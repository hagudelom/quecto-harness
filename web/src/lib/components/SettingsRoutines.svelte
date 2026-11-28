<script lang="ts">
  import RoutineScheduleField from "./RoutineScheduleField.svelte";
  import { missedRunLabels, readSchedule } from "../routineSchedule";
  import Clock from "phosphor-svelte/lib/ClockIcon";
  import { api, ApiError, type Routine, type RoutineDraft, type RoutineRun } from "../api";
  import { app } from "../state/app.svelte";
  import { confirm } from "../state/confirm.svelte";
  import { toast } from "../state/toast.svelte";
  import { refreshRoutines, routines, runLabels, runTone, runTime, startRoutine } from "../state/routines.svelte";

  let { onopen }: { onopen: (run?: RoutineRun) => void } = $props();
  let draft = $state<RoutineDraft | null>(null);
  let original = $state("");
  let editing = $state("");
  let busy = $state(false);
  let error = $state("");
  let conflictId = $state("");

  let preview = $state("");
  let previewError = $state(false);

  $effect(() => {
    const schedule = draft?.schedule.trim();
    const id = editing;
    previewError = false;
    preview = "";
    if (!schedule) return;
    let current = true;
    const timer = setTimeout(async () => {
      try {
        const result = await api.previewRoutine(schedule, id);
        if (current && result.next) preview = `Next run: ${runTime(result.next, result.zone)}`;
      } catch (err) {
        if (!current) return;
        previewError = true;
        preview = err instanceof Error ? err.message : "Could not preview the schedule.";
      }
    }, 250);
    return () => {
      current = false;
      clearTimeout(timer);
    };
  });

  export function flush() {}

  export async function canLeave() {
    if (busy) return false;
    if (!draft || JSON.stringify(draft) === original) return true;
    return confirm({ title: "Discard routine changes?", body: "Your changes have not been saved.", confirmLabel: "Discard" });
  }

  function edit(r?: Routine) {
    editing = r?.id ?? "";
    draft = {
      name: r?.name ?? "", prompt: r?.prompt ?? "", schedule: r?.schedule ?? "@daily",
      project: r?.project ?? app.projects.find((p) => p.path === app.projectPath)?.path ?? app.projects[0]?.path ?? "",
      agent: r?.agent ?? "",
      mode: r?.mode ?? "ask", missed: r?.missed ?? "run_once", enabled: r?.enabled ?? true,
    };
    original = JSON.stringify(draft);
    error = "";
  }

  async function act(work: () => Promise<void>) {
    if (busy) return;
    busy = true;
    error = "";
    conflictId = "";
    try {
      await work();
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) {
        const run = err.body?.run;
        if (run && typeof run === "object" && "id" in run && typeof run.id === "string") conflictId = run.id;
      }
      error = err instanceof Error ? err.message : "Could not change the routine.";
    } finally {
      busy = false;
    }
  }

  function save() {
    if (!draft) return;
    const changes = $state.snapshot(draft);
    void act(async () => {
      if (editing) await api.updateRoutine(editing, changes);
      else await api.createRoutine(changes);
      draft = null;
      await refreshRoutines();
    });
  }

  function pause(r: Routine) {
    void act(async () => {
      await api.updateRoutine(r.id, { enabled: !r.enabled });
      await refreshRoutines();
    });
  }

  async function remove(r: Routine) {
    if (!(await confirm({ title: `Delete ${r.name}?`, body: "Future runs are removed from the schedule. Existing runs stay in the inbox.", confirmLabel: "Delete" }))) return;
    await act(async () => {
      await api.deleteRoutine(r.id);
      await refreshRoutines();
    });
  }

  function run(r: Routine) {
    void act(async () => {
      const result = await startRoutine(r.id);
      toast(`${r.name}: ${runLabels[result.status]}`, "info");
    });
  }
</script>

{#if routines.error || error}
  <p class="text-[13px] text-crit" role="alert">{error || routines.error}</p>
  {#if conflictId}
    {@const active = routines.runs.find((r) => r.id === conflictId)}
    {#if active}<button class="btn btn-sm btn-ghost self-start" onclick={() => onopen(active)}>Open active run</button>{/if}
  {/if}
{/if}

{#if draft}
  <form class="field-card" onsubmit={(e) => { e.preventDefault(); save(); }}>
    <h4 class="field-head">{editing ? "Edit routine" : "New routine"}</h4>
    <label class="grid gap-1"><span class="label">Name</span><input class="input" required bind:value={draft.name} /></label>
    <label class="grid gap-1"><span class="label">Project</span>
      <select class="input" required bind:value={draft.project}>
        {#if !app.projects.some((p) => p.path === draft?.project)}<option value="">Choose a project</option>{/if}
        {#each app.projects as p (p.path)}<option value={p.path}>{p.name}</option>{/each}
      </select>
      <span class="text-[12px] text-muted">Runs use this folder directly, including uncommitted changes.</span>
    </label>
    <label class="grid gap-1"><span class="label">Prompt</span><textarea class="input min-h-20" required bind:value={draft.prompt}></textarea></label>
    <RoutineScheduleField bind:value={draft.schedule} zone={routines.zone} />
    {#if preview}<p class="text-[12px]" class:text-muted={!previewError} class:text-crit={previewError} role="status">{preview}</p>{/if}
    <div class="grid gap-3 sm:grid-cols-2">
      <label class="grid gap-1"><span class="label">Permissions</span>
        <select class="input" bind:value={draft.mode}><option value="ask">Ask</option><option value="allowlist">Allowlist</option></select>
      </label>
      <label class="grid gap-1"><span class="label">Missed runs</span>
        <select class="input" bind:value={draft.missed}>
          {#each Object.entries(missedRunLabels) as [value, label] (value)}
            <option {value}>{label}</option>
          {/each}
        </select>
      </label>
    </div>
    <label class="grid gap-1"><span class="label">Agent</span>
      <select class="input" bind:value={draft.agent}>
        <option value="">Active agent at run time</option>
        {#if draft.agent && !app.agents.some((a) => a.enabled && a.id === draft?.agent)}
          <option value={draft.agent}>{draft.agent} (unavailable)</option>
        {/if}
        {#each app.agents.filter((a) => a.enabled) as agent (agent.id)}<option value={agent.id}>{agent.name}</option>{/each}
      </select>
    </label>
    <label class="flex items-center gap-2 text-[13px]"><input type="checkbox" bind:checked={draft.enabled} /> Enable schedule</label>
    <div class="flex justify-end gap-2">
      <button type="button" class="btn btn-sm btn-ghost" disabled={busy} onclick={async () => { if (await canLeave()) { draft = null; error = ""; } }}>Cancel</button>
      <button class="btn btn-sm btn-primary" disabled={busy}>Save routine</button>
    </div>
  </form>
{:else}
  <div class="flex flex-wrap items-center justify-between gap-2">
    <span class="flex items-center gap-1.5 text-[12px] text-muted"><Clock size={15} />{routines.zone || "Schedule time zone unavailable"}</span>
    <div class="flex flex-wrap gap-2">
      <button class="btn btn-sm btn-ghost" onclick={() => onopen()}>Open inbox{routines.unread ? ` (${routines.unread} unread)` : ""}</button>
      <button class="btn btn-sm btn-primary" disabled={busy || !app.projects.length || !routines.loaded || !!routines.error} onclick={() => edit()}>New routine</button>
    </div>
  </div>
  {#each routines.definitions as r (r.id)}
    {@const last = routines.runs.find((run) => run.routineId === r.id)}
    <div class="field-card">
      <div class="flex items-baseline justify-between gap-3"><h4 class="field-head">{r.name}</h4><span class="text-[12px] text-muted">{r.enabled ? "Enabled" : "Paused"}</span></div>
      <p class="text-[13px] text-muted">{app.projects.find((p) => p.path === r.project)?.name ?? r.project} · <span title={r.schedule}>{readSchedule(r.schedule).label}</span></p>
      <dl class="grid grid-cols-[auto_1fr] items-baseline gap-x-4 gap-y-1.5 text-[13px]">
        <dt class="text-muted">Next run</dt><dd>{r.enabled && r.next ? runTime(r.next) : r.enabled ? "Unavailable" : "Paused"}</dd>
        <dt class="text-muted">Last run</dt><dd>
          {#if last}<button class={`text-left hover:underline ${runTone(last.status) || "text-accent"}`} onclick={() => onopen(last)}>{runLabels[last.status]} · {runTime(last.scheduledAt || last.startedAt)}</button>{:else}No runs yet{/if}
        </dd>
      </dl>
      <div class="flex flex-wrap gap-2 border-t border-hair pt-3">
        <button class="btn btn-sm btn-ghost" disabled={busy} onclick={() => run(r)}>Run now</button>
        <button class="btn btn-sm btn-ghost" disabled={busy} onclick={() => pause(r)}>{r.enabled ? "Pause" : "Resume"}</button>
        <button class="btn btn-sm btn-ghost" disabled={busy} onclick={() => edit(r)}>Edit</button>
        <button class="btn btn-sm btn-ghost ml-auto" disabled={busy} onclick={() => remove(r)}>Delete</button>
      </div>
    </div>
  {:else}
    <p class="text-[13px] text-muted">{!routines.loaded ? "Loading routines" : app.projects.length ? "No routines yet." : "Add a project to schedule a routine."}</p>
  {/each}
{/if}

<script lang="ts">
  import DockEmpty from "./DockEmpty.svelte";
  import OptionPicker from "./OptionPicker.svelte";
  import RoutineFacts from "./RoutineFacts.svelte";
  import RoutineScheduleField from "./RoutineScheduleField.svelte";
  import { missedRunLabels, onceLabel, onScheduleElapsed, readSchedule, zoneSuffix } from "../routineSchedule";
  import { fileName } from "../format";
  import { api, ApiError, type Routine, type RoutineDraft } from "../api";
  import { app } from "../state/app.svelte";
  import { confirm } from "../state/confirm.svelte";
  import { toast } from "../state/toast.svelte";
  import { inspectRun, openRoutineRun, refreshRoutines, routines, runLabels, runTone, runTime, startRoutine } from "../state/routines.svelte";

  let { onleave }: { onleave: () => Promise<boolean> } = $props();
  let draft = $state<RoutineDraft | null>(null);
  let original = $state<RoutineDraft | null>(null);
  let editing = $state("");
  let advanced = $state(false);
  const consumed = $derived(routines.definitions.find(r => r.id === editing)?.consumed);
  const armed = $derived(draft?.enabled || (consumed && draft?.schedule !== original?.schedule));
  const dirty = $derived(!!draft && JSON.stringify(draft) !== JSON.stringify(original));
  let busy = $state(false);
  let error = $state("");
  let conflictId = $state("");

  const permissionChoices: { value: RoutineDraft["mode"]; label: string }[] = [
    { value: "ask", label: "Ask" }, { value: "allowlist", label: "Allowlist" },
  ];
  const missedChoices = (Object.keys(missedRunLabels) as RoutineDraft["missed"][]).map((value) => ({
    value, label: missedRunLabels[value],
  }));
  const projects = $derived(app.projects.map((p) => ({ value: p.path, label: p.name })));
  const agentChoices = $derived.by(() => {
    const choices = [{ value: "", label: "Active agent at run time" }, ...app.agents
      .filter((a) => a.enabled).map((a) => ({ value: a.id, label: a.name }))];
    if (draft?.agent && !choices.some((a) => a.value === draft?.agent)) {
      choices.push({ value: draft.agent, label: `${draft.agent} (unavailable)` });
    }
    return choices;
  });
  let preview = $state<{ next?: string; zone: string }>();
  let previewError = $state("");
  let invalidSchedule = $state(false);
  let elapsed = $state(false);
  $effect(() => {
    elapsed = false;
    if (draft && armed && (!original?.enabled || !editing || draft.schedule !== original.schedule) &&
        draft.schedule.trim().startsWith("@once") && preview?.next) {
      return onScheduleElapsed(preview.next, () => elapsed = true);
    }
  });

  $effect(() => {
    const schedule = draft?.schedule.trim();
    const id = editing;
    // Resuming an interval gives it a new anchor.
    void draft?.enabled;
    // A new server zone changes the next occurrence of a wall-clock schedule.
    void routines.zone;
    previewError = "";
    invalidSchedule = false;
    preview = undefined;
    if (!schedule) return;
    let current = true;
    const timer = setTimeout(async () => {
      try {
        const result = await api.previewRoutine(schedule, id);
        if (current) preview = result;
      } catch (err) {
        if (!current) return;
        invalidSchedule = err instanceof ApiError && err.status === 400;
        previewError = err instanceof Error ? err.message : "Could not preview the schedule.";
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
    if (!dirty) return true;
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
    advanced = draft.mode !== "ask" || draft.missed !== "run_once" || !!draft.agent;
    original = $state.snapshot(draft);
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
        if (err.body?.code === "once_elapsed") elapsed = true;
        const run = err.body?.run;
        if (run && typeof run === "object" && "id" in run && typeof run.id === "string") conflictId = run.id;
      }
      error = err instanceof Error ? err.message : "Could not change the routine.";
    } finally {
      busy = false;
    }
  }

  function save(runNow = false) {
    if (!draft || (editing && !dirty) || !draft.schedule.trim() || invalidSchedule) return;
    const changes = $state.snapshot(draft);
    void act(async () => {
      if (editing && original) {
        const patch = Object.fromEntries(Object.entries(changes).filter(([key, value]) =>
          original?.[key as keyof RoutineDraft] !== value));
        if (changes.schedule !== original.schedule) patch.enabled = !!armed;
        await api.updateRoutine(editing, { ...patch, runNow });
      } else {
        await api.createRoutine({ ...changes, runNow });
      }
      draft = null;
      await refreshRoutines();
    });
  }

  function setEnabled(id: string, enabled: boolean) {
    if (enabled && editing === id && draft && original && draft.schedule !== original.schedule) {
      draft.enabled = true;
      return;
    }
    void act(async () => {
      try {
        await api.updateRoutine(id, { enabled });
      } catch (err) {
        if (!(err instanceof ApiError && err.body?.code === "once_elapsed")) throw err;
        if (!draft) {
          const routine = routines.definitions.find(r => r.id === id);
          if (!routine) throw err;
          edit(routine);
        }
        if (draft) draft.enabled = true;
        return;
      }
      if (editing === id && draft && original) {
        draft.enabled = enabled;
        original.enabled = enabled;
      }
      await refreshRoutines();
    });
  }

  async function remove(r: Routine) {
    const active = routines.runs.some((run) => run.routineId === r.id && !run.finishedAt);
    const body = active
      ? "Its conversations stay in the sidebar. The current run continues until it finishes."
      : "Its conversations stay in the sidebar.";
    if (!(await confirm({ title: `Delete ${r.name}?`, body, confirmLabel: "Delete" }))) return;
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
    {#if active?.sessionId}<button class="btn btn-sm btn-ghost self-start" onclick={async () => { if (await onleave()) await openRoutineRun(active); }}>Open active run</button>{/if}
  {/if}
{/if}

{#if draft}
  <form class="field-card" onsubmit={(e) => { e.preventDefault(); if (!elapsed) save(); }}>
    <h4 class="field-head">{editing ? "Edit routine" : "New routine"}</h4>
    <div class="grid gap-3 sm:grid-cols-2">
      <label class="flex min-w-0 flex-col gap-1.5">
        <span class="label">Name</span>
        <input class="input" required bind:value={draft.name} />
      </label>
      <div class="flex min-w-0 flex-col gap-1.5">
        <span class="label">Project</span>
        <OptionPicker label="Project" value={draft.project} options={projects} placeholder="Choose a project"
          onpick={(value) => { if (draft) draft.project = value; }} />
        <span class="text-[11.5px] text-muted">Runs use this folder directly, including uncommitted changes.</span>
      </div>
    </div>
    <label class="flex flex-col gap-1.5">
      <span class="label">Prompt</span><textarea class="input" rows="2" required bind:value={draft.prompt}></textarea>
    </label>
    <RoutineScheduleField bind:value={draft.schedule} creating={!editing}
      zoneMark={zoneSuffix(preview?.zone || routines.zone, routines.browserZone)}
      nextRun={preview?.next && armed ? runTime(preview.next, preview.zone) : ""}
      error={previewError} {elapsed} />
    <details bind:open={advanced}>
      <summary class="cursor-pointer text-[13px] font-medium">Advanced</summary>
      <div class="mt-3 grid gap-3 sm:grid-cols-2">
        <div class="flex min-w-0 flex-col gap-1.5">
          <span class="label">Permissions</span>
          <OptionPicker label="Permissions" value={draft.mode} options={permissionChoices} onpick={(value) => { if (draft) draft.mode = value; }} />
        </div>
        <div class="flex min-w-0 flex-col gap-1.5">
          <span class="label">Missed runs</span>
          <OptionPicker label="Missed runs" value={draft.missed} options={missedChoices} onpick={(value) => { if (draft) draft.missed = value; }} />
        </div>
        <div class="flex min-w-0 flex-col gap-1.5">
          <span class="label">Agent</span>
          <OptionPicker label="Agent" value={draft.agent ?? ""} options={agentChoices} onpick={(value) => { if (draft) draft.agent = value; }} />
        </div>
      </div>
    </details>
    <div class="flex flex-wrap justify-end gap-2 border-t border-hair pt-3">
      <button type="button" class="btn btn-sm btn-ghost" disabled={busy} onclick={async () => { if (await canLeave()) { draft = null; error = ""; } }}>Cancel</button>
      {#if editing && !consumed}
        <button type="button" class="btn btn-sm btn-ghost" disabled={busy}
          onclick={() => {
            if (!draft || !original) return;
            if (draft.enabled !== original.enabled) draft.enabled = original.enabled;
            else setEnabled(editing, !draft.enabled);
          }}>{draft.enabled !== original?.enabled ? "Cancel resume" : draft.enabled ? "Pause" : "Resume"}</button>
      {/if}
      {#if elapsed}
        <button type="button" class="btn btn-sm btn-primary" disabled={busy || !projects.some((p) => p.value === draft?.project)}
          onclick={(e) => { if (e.currentTarget.form?.reportValidity()) save(true); }}>Run now</button>
      {:else}
        <button class="btn btn-sm btn-primary" disabled={busy || (!!editing && !dirty) || !draft.schedule.trim() || invalidSchedule || !projects.some((p) => p.value === draft?.project)}>
          {editing ? "Save routine" : "Create routine"}
        </button>
      {/if}
    </div>
  </form>
{:else}
  {#if routines.definitions.length}
  <div class="flex justify-end">
    <button class="btn btn-sm btn-primary" disabled={busy || !app.projects.length || !routines.loaded || !!routines.error} onclick={() => edit()}>New routine</button>
  </div>
  {/if}
  {#each routines.definitions as r (r.id)}
    {@const last = routines.runs.find((run) => run.routineId === r.id)}
    {@const schedule = readSchedule(r.schedule)}
    {@const label = r.consumed ? "Once" : schedule.date ?
      onceLabel(schedule.date, schedule.time, r.next, routines.today) + zoneSuffix(routines.zone, routines.browserZone) : schedule.label}
    <div class="field-card routine-summary">
      <div class="flex items-center justify-between gap-3">
        <h4 class="field-head min-w-0 break-words">{r.name}</h4>
        {#if r.consumed && last && last.seen < last.revision}
          <span class="finished" role="img" aria-label="Unread"></span>
        {:else if !r.enabled && !r.consumed}
          <span class="shrink-0 text-[12px] text-muted">Paused</span>
        {/if}
      </div>
      <p class="truncate text-[13px] text-muted" title={r.prompt}>{r.prompt}</p>
      <p class="text-[13px] text-muted">{app.projects.find((p) => p.path === r.project)?.name ?? fileName(r.project)} · <span title={r.schedule}>{label}</span></p>
      {#snippet result()}
        {#if last}
          <button class={`max-w-full text-left hover:underline ${runTone(last.status) || "text-accent"}`}
            onclick={async () => { if (await onleave()) inspectRun(last); }}>{runTime(last.scheduledAt || last.startedAt)} · {runLabels[last.status]}</button>
        {:else}No runs yet{/if}
      {/snippet}
      {#if r.consumed}
        <div class="text-[13px]">{@render result()}</div>
      {:else}
        <RoutineFacts>
          {#if r.enabled}
            <dt class="text-muted">Next run</dt><dd>{r.next ? runTime(r.next) : "Unavailable"}</dd>
          {/if}
          <dt class="text-muted">Last run</dt><dd>{@render result()}</dd>
        </RoutineFacts>
      {/if}
      <div class="flex flex-wrap gap-2 border-t border-hair pt-3">
        <button class="btn btn-sm btn-ghost" disabled={busy} onclick={() => run(r)}>{r.consumed ? "Run again" : "Run now"}</button>
        {#if !r.consumed}
          <button class="btn btn-sm btn-ghost" disabled={busy} onclick={() => setEnabled(r.id, !r.enabled)}>{r.enabled ? "Pause" : "Resume"}</button>
        {/if}
        <button class="btn btn-sm btn-ghost" disabled={busy} onclick={() => edit(r)}>Edit</button>
        <button class="btn btn-sm btn-ghost ml-auto" disabled={busy} onclick={() => remove(r)}>Delete</button>
      </div>
    </div>
  {:else}
    {#if !routines.error}
      {#if routines.loaded}
        <DockEmpty title="No routines yet"
          description="Run a prompt on a schedule in one of your projects.">
          {#snippet graphic()}
            <svg class="stopwatch" width="56" height="62" viewBox="0 0 88 98" aria-hidden="true"
              fill="none" stroke="currentColor" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round">
              <path d="M37.5 18.5 37.3 12 28 12.1 27.8 4.2Q43.5 3.6 60 4L60.2 11.9 50.8 12 51 18.5" />
              <path class="dial" d="M44 16.8C65.4 16.5 82.8 33.5 82.9 55.3 83 77.6 66.1 94 44.3 94.2 22.2 94.4 5.3 77.9 5 56.1 4.7 34.8 21.8 17.1 44 16.8Z" />
              <path d="M43.7 27.9 43.9 59.1Q43.9 60.2 45 59.6L64.2 49" />
            </svg>
          {/snippet}
          <button class="btn btn-ghost mt-2" disabled={busy || !projects.length}
            title={!projects.length ? "Add a project to schedule a routine." : undefined}
            onclick={() => edit()}>New routine</button>
        </DockEmpty>
      {:else}
        <p class="grid flex-1 place-items-center px-6 text-center text-[13px] text-muted">Loading routines</p>
      {/if}
    {/if}
  {/each}
{/if}

<style>
  .stopwatch {
    flex-shrink: 0;
    margin-bottom: 8px;
    color: var(--text-2);
  }
  .dial { fill: color-mix(in srgb, var(--surface-2) 82%, var(--brand)); }
  .routine-summary .finished { position: static; flex-shrink: 0; margin: 0; }
  .routine-summary { container-type: inline-size; }
  @container (max-width: 285px) {
    .routine-summary :global(dl) { grid-template-columns: minmax(0, 1fr); }
    .routine-summary :global(dt:not(:first-child)) { margin-top: 0.25rem; }
  }
</style>

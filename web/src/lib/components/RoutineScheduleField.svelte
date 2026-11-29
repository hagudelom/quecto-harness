<script lang="ts">
  import OptionPicker from "./OptionPicker.svelte";
  import { untrack } from "svelte";
  import { presetSchedule, readSchedule, zoneSuffix, weekdays, type Preset } from "../routineSchedule";

  let { value = $bindable(), zone, serverZone, browserZone, occurrence, creating, nextRun, nextTitle, error, elapsed }: {
    value: string; zone: string; serverZone: string; browserZone: string; occurrence?: string; creating: boolean; nextRun: string; nextTitle?: string; error: string; elapsed: boolean;
  } = $props();
  const presets: { value: Preset; label: string }[] = [
    { value: "hourly", label: "Hourly" },
    { value: "daily", label: "Daily" },
    { value: "weekdays", label: "Weekdays" },
    { value: "weekly", label: "Weekly" },
    { value: "once", label: "Once" },
    { value: "custom", label: "Custom" },
  ];
  const zoneMark = $derived(zoneSuffix(serverZone, browserZone, occurrence, zone));
  const days = weekdays.map((label, i) => ({ label, value: String(i) }));
  let source = untrack(() => value);
  const initial = readSchedule(source);
  let preset = $state<Preset>(initial.preset);
  let expanded = $state(untrack(() => creating && initial.preset !== "hourly"));
  let time = $state(initial.time);
  let day = $state(initial.day);
  let date = $state(initial.date ?? "");

  function choose(next: Preset) {
    if (preset === "custom") {
      source = value;
      const parsed = readSchedule(source);
      if (parsed.preset !== "custom") {
        time = parsed.time;
        day = parsed.day;
        if (parsed.date) date = parsed.date;
      }
    }
    preset = next;
    expanded = next !== "hourly";
    update();
  }

  function update() {
    const saved = readSchedule(source);
    if (preset === "custom") {
      if (saved.preset === "custom") value = source;
      return;
    }
    const cron = presetSchedule(preset, time, day, date);
    value = saved.preset === preset && presetSchedule(preset, saved.time, saved.day, saved.date) === cron ? source : cron;
  }
</script>

<div class="min-w-0 space-y-2.5 rounded-xl border border-hair p-3">
  <div class="grid gap-3 sm:grid-cols-2">
    <div class="flex min-w-0 flex-col gap-1.5">
      <span class="label" title={zoneMark ? zone : undefined}>Schedule<span class="normal-case tracking-normal">{zoneMark}</span></span>
      <OptionPicker label={"Schedule" + zoneMark} value={preset} options={presets} onpick={choose} />
    </div>
  </div>
  <div class="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
    <p class="min-w-0 flex-1 break-words text-[12px] text-muted" role="status">
      {#if error}<span class="text-crit">{error}</span>
      {:else if elapsed}The scheduled time has passed. Run now or choose another time.
      {:else}{readSchedule(value, occurrence).label}{#if nextRun} · <span title={nextTitle}>Next run {nextRun}</span>{/if}{/if}
    </p>
    <button type="button" class="chip chip-plain shrink-0" aria-expanded={expanded}
      onclick={() => expanded = !expanded}>{expanded ? "Hide rule" : "Edit rule"}</button>
  </div>
  {#if expanded && (preset === "custom" || preset === "hourly")}
    <label class="flex flex-col gap-1.5">
      <span class="label">Cron expression</span>
      <input class="input font-mono" aria-label="Cron expression" aria-describedby="routine-cron-help" required {value}
        oninput={(e) => { preset = "custom"; value = e.currentTarget.value; }} />
      <span id="routine-cron-help" class="text-[11.5px] text-muted">Use five cron fields, @hourly, @daily or @every followed by a whole-minute interval.</span>
    </label>
  {:else if expanded && preset !== "hourly"}
    <div class="grid gap-3 sm:grid-cols-2">
      {#if preset === "once"}
        <label class="flex min-w-0 flex-col gap-1.5">
          <span class="label">Date</span>
          <input type="date" class="input num" required value={date} oninput={(e) => { date = e.currentTarget.value; update(); }} />
        </label>
      {:else if preset === "weekly"}
        <div class="flex min-w-0 flex-col gap-1.5">
          <span class="label">Day</span>
          <OptionPicker label="Day" value={String(day)} options={days} onpick={(v) => { day = Number(v); update(); }} />
        </div>
      {/if}
      <label class="flex min-w-0 flex-col gap-1.5">
        <span class="label">Time</span>
        <input type="time" class="input num" required aria-label="Time" value={time} oninput={(e) => { time = e.currentTarget.value; update(); }} />
      </label>
    </div>
  {/if}
</div>

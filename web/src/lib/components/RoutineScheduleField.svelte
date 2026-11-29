<script lang="ts">
  import OptionPicker from "./OptionPicker.svelte";
  import { untrack } from "svelte";
  import { presetSchedule, readSchedule, weekdays, type Preset } from "../routineSchedule";

  let { value = $bindable(), zoneMark }: { value: string; zoneMark: string } = $props();
  const presets: { value: Preset; label: string }[] = [
    { value: "once", label: "Once" },
    { value: "hourly", label: "Hourly" },
    { value: "daily", label: "Daily" },
    { value: "weekdays", label: "Weekdays" },
    { value: "weekly", label: "Weekly" },
    { value: "custom", label: "Custom cron" },
  ];
  const days = weekdays.map((label, i) => ({ label, value: String(i) }));
  let source = untrack(() => value);
  const initial = readSchedule(source);
  let preset = $state<Preset>(initial.preset);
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

<div class="flex flex-col gap-3">
  <div class="grid gap-3 sm:grid-cols-2">
    <div class="flex min-w-0 flex-col gap-1.5">
      <span class="label">Schedule<span class="normal-case tracking-normal">{zoneMark}</span></span>
      <OptionPicker label={"Schedule" + zoneMark} value={preset} options={presets} onpick={choose} />
    </div>
  </div>
  {#if preset === "custom"}
    <label class="flex flex-col gap-1.5">
      <span class="label">Cron expression</span>
      <input class="input font-mono" required bind:value />
      <span class="text-[11.5px] text-muted">Use five cron fields, @hourly, @daily or @every followed by a whole-minute interval.</span>
    </label>
  {:else if preset !== "hourly"}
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
        <input class="input num" required placeholder="HH:MM" aria-label="Time" title="24-hour time (HH:MM)"
          pattern="([01][0-9]|2[0-3]):[0-5][0-9]" value={time} oninput={(e) => { time = e.currentTarget.value; update(); }} />
      </label>
    </div>
  {/if}
</div>

<script lang="ts">
  import { untrack } from "svelte";
  import { presetSchedule, readSchedule, weekdays, type Preset } from "../routineSchedule";

  let { value = $bindable(), zone }: { value: string; zone: string } = $props();
  let source = untrack(() => value);
  const initial = readSchedule(source);
  let preset = $state<Preset>(initial.preset);
  let time = $state(initial.time);
  let day = $state(initial.day);

  function choose(next: Preset) {
    if (preset === "custom") {
      source = value;
      const parsed = readSchedule(source);
      if (parsed.preset !== "custom") {
        time = parsed.time;
        day = parsed.day;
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
    const cron = presetSchedule(preset, time, day);
    value = saved.preset === preset && presetSchedule(preset, saved.time, saved.day) === cron ? source : cron;
  }
</script>

<div class="grid gap-2">
  <label class="grid gap-1">
    <span class="label">Schedule{zone ? ` (${zone})` : ""}</span>
    <select class="input" value={preset} onchange={(e) => choose(e.currentTarget.value as Preset)}>
      <option value="hourly">Hourly</option>
      <option value="daily">Daily</option>
      <option value="weekdays">Weekdays</option>
      <option value="weekly">Weekly</option>
      <option value="custom">Custom cron</option>
    </select>
  </label>
  {#if preset === "custom"}
    <label class="grid gap-1">
      <span class="label">Cron expression</span>
      <input class="input font-mono" required bind:value />
      <span class="text-[12px] text-muted">Use five cron fields, @hourly, @daily or @every followed by a whole-minute interval.</span>
    </label>
  {:else if preset !== "hourly"}
    <div class="flex flex-wrap gap-3">
      {#if preset === "weekly"}
        <label class="grid gap-1">
          <span class="label">Day</span>
          <select class="input" value={day} onchange={(e) => { day = Number(e.currentTarget.value); update(); }}>
            {#each weekdays as name, index}<option value={index}>{name}</option>{/each}
          </select>
        </label>
      {/if}
      <label class="grid gap-1">
        <span class="label">Time</span>
        <input class="input" type="time" required value={time} oninput={(e) => { time = e.currentTarget.value; update(); }} />
      </label>
    </div>
  {/if}
</div>

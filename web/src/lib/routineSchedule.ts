import type { RoutineDraft } from "./api/types";

export const missedRunLabels = {
  run_once: "Recover latest within 7 days",
  skip: "Skip",
} satisfies Record<RoutineDraft["missed"], string>;

export function zoneSuffix(zone: string, browserZone: string): string {
  if (!zone || zone === browserZone) return "";
  try {
    if (Intl.DateTimeFormat(undefined, { timeZone: zone }).resolvedOptions().timeZone === browserZone) return "";
  } catch {
    // The server can supply a display name when it cannot identify its zone.
  }
  return ` (${zone})`;
}

export const weekdays = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];
export type Preset = "once" | "hourly" | "daily" | "weekdays" | "weekly" | "custom";

interface Schedule {
  date?: string;
  preset: Preset;
  time: string;
  day: number;
  label: string;
}

function durationLabel(value: string): string | undefined {
  const match = /^@every\s+\+?(\S+)$/.exec(value);
  if (!match) return;
  const duration = match[1];
  const units: Record<string, string> = { h: "hour", m: "minute", s: "second" };
  const parts = [];
  let end = 0;
  for (const token of duration.matchAll(/(\d+(?:\.\d*)?|\.\d+)([hms])/g)) {
    if (token.index !== end) return;
    end += token[0].length;
    const amount = token[1];
    if (Number(amount) > 0) {
      const unit = units[token[2]] + (Number(amount) === 1 ? "" : "s");
      parts.push(`${amount.startsWith(".") ? "0" : ""}${amount} ${unit}`);
    }
  }
  if (end === duration.length && parts.length) return `Every ${parts.join(" ")}`;
}

export function readSchedule(raw: string): Schedule {
  const value = raw.trim();
  const custom: Schedule = { preset: "custom", time: "09:00", day: 1, label: durationLabel(value) ?? raw };
  const once = /^@once\s+(\d{4}-\d{2}-\d{2})T(\d{2}:\d{2})$/.exec(value);
  if (once) return { ...custom, preset: "once", date: once[1], time: once[2], label: `Once on ${once[1]} at ${once[2]}` };
  const cron = value === "@hourly" ? "0 * * * *" : value === "@daily" ? "0 0 * * *" : value;
  const fields = cron.split(/\s+/);
  if (fields.length !== 5) return custom;
  const [minute, hour, date, month, week] = fields;
  if (hour === "*" && date === "*" && month === "*" && week === "*") {
    if (minute === "*") return { ...custom, label: "Every minute" };
    const step = /^\*\/(\d+)$/.exec(minute);
    if (step && 60 % Number(step[1]) === 0) {
      const n = Number(step[1]);
      return { ...custom, label: n === 1 ? "Every minute" : `Every ${n} minutes` };
    }
  }
  if (/^\d+$/.test(date) && +date >= 1 && +date <= 31 && /^\d+$/.test(month) && +month >= 1 && +month <= 12
      && week === "*" && /^\d+$/.test(hour) && +hour < 24 && /^\d+$/.test(minute) && +minute < 60) {
    const monthName = new Date(Date.UTC(2000, +month - 1, 1)).toLocaleString("en-US", { month: "short", timeZone: "UTC" });
    const time = `${String(+hour).padStart(2, "0")}:${String(+minute).padStart(2, "0")}`;
    return { ...custom, label: `Every year on ${monthName} ${+date} at ${time}` };
  }
  if (/^\d+$/.test(date) && Number(date) >= 1 && Number(date) <= 31 && month === "*" && week === "*"
      && /^\d+$/.test(hour) && Number(hour) < 24 && /^\d+$/.test(minute) && Number(minute) < 60) {
    const time = `${String(Number(hour)).padStart(2, "0")}:${String(Number(minute)).padStart(2, "0")}`;
    return { ...custom, label: `Monthly on day ${Number(date)} at ${time}` };
  }
  if (!/^\d+$/.test(minute) || Number(minute) > 59 || date !== "*" || month !== "*") return custom;
  const mm = String(Number(minute)).padStart(2, "0");
  if (week === "*" && (hour === "*" || /^\*\/\d+$/.test(hour))) {
    const step = hour === "*" ? 1 : Number(hour.slice(2));
    if (step < 1 || 24 % step !== 0) return custom;
    if (step === 1 && Number(minute) === 0) return { ...custom, preset: "hourly", label: "Every hour" };
    const label = step === 1 ? "Every hour" : `Every ${step} hours`;
    return { ...custom, label: Number(minute) === 0 ? label : `${label} at :${mm}` };
  }
  if (!/^\d+$/.test(hour) || Number(hour) > 23) return custom;
  const time = `${String(Number(hour)).padStart(2, "0")}:${mm}`;
  if (week === "*") return { ...custom, preset: "daily", time, label: `Daily at ${time}` };
  if (week === "1-5" || week === "1,2,3,4,5") return { ...custom, preset: "weekdays", time, label: `Weekdays at ${time}` };
  if (/^[0-7]$/.test(week)) {
    const day = Number(week) % 7;
    return { preset: "weekly", time, day, label: `Every ${weekdays[day]} at ${time}` };
  }
  return custom;
}

export function presetSchedule(preset: Exclude<Preset, "custom">, time: string, day: number, date = ""): string {
  if (preset === "hourly") return "@hourly";
  if (!/^([01]\d|2[0-3]):[0-5]\d$/.test(time)) return "";
  if (preset === "once") return /^\d{4}-\d{2}-\d{2}$/.test(date) ? `@once ${date}T${time}` : "";
  const [hour, minute] = time.split(":").map(Number);
  const week = preset === "weekly" ? day : preset === "weekdays" ? "1-5" : "*";
  return `${minute} ${hour} * * ${week}`;
}

export function onScheduleElapsed(next: string, expired: () => void): () => void {
  const instant = Date.parse(next);
  let timer: ReturnType<typeof setTimeout>;
  function check() {
    const remaining = instant - Date.now();
    if (remaining <= 0) expired();
    else if (Number.isFinite(remaining)) timer = setTimeout(check, Math.min(remaining, 2_147_483_647));
  }
  check();
  return () => clearTimeout(timer);
}

// The snapshot supplies both civil dates in the server's calendar zone.
export function onceLabel(date: string, time: string, next: string | undefined, today: string): string {
  const wall = next?.slice(0, 16) ?? `${date}T${time}`;
  const civil = new Date(wall + ":00Z");
  const distance = (Date.parse(wall.slice(0, 10)) - Date.parse(today)) / 86_400_000;
  const day = distance === 0 ? "today" : distance === 1 ? "tomorrow" :
    civil.toLocaleDateString("en-US", { month: "short", day: "numeric", timeZone: "UTC",
      year: today.slice(0, 4) === wall.slice(0, 4) ? undefined : "numeric" });
  const clock = civil.toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit", timeZone: "UTC" });
  return `Once, ${day} at ${clock}`;
}

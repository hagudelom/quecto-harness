import type { TrashFailure } from "./api/types";

/** What Settings says about a folder Storage names, line by line. */
export interface Notice {
  status: string;
  /** Labels the trash path, when the notice has one. */
  trash?: string;
  /** What the person can do about a kept folder. */
  advice?: string;
  /** Labels the damaged record, when the notice names one. */
  record?: string;
}

export function notice(failure: TrashFailure): Notice {
  let status = failure.kept ? "Kept" : "Move failed";
  if (failure.waiting) status = failure.trash ? "Move awaiting verification" : "Not moved yet";
  if (failure.foreign) status = "Another entry went to the trash in its place";
  const out: Notice = { status: `${status} (${failure.reason}).` };
  if (failure.trash) out.trash = failure.foreign ? "That entry is now in the trash at:" : "Trash path to check:";
  if (failure.kept && !failure.record) {
    out.advice = "It is no longer moved to the trash. Delete it yourself when you no longer need it.";
  }
  if (failure.record) out.record = "Record to inspect or repair:";
  return out;
}

<script lang="ts">
  import X from "phosphor-svelte/lib/XIcon";
  import { app } from "../state/app.svelte";
  import { routines } from "../state/routines.svelte";
  import Dialog from "./Dialog.svelte";
  import RoutineRuns from "./RoutineRuns.svelte";

  const close = () => (routines.inboxOpen = false);

  function manage() {
    close();
    app.settingsAt = "routines";
  }
</script>

<Dialog label="Routine inbox" width={560} onclose={close}>
  <div class="flex max-h-[min(640px,80vh)] w-full flex-col">
    <header class="flex shrink-0 items-center gap-2 border-b border-hair py-3 pr-3 pl-5">
      <h3 class="flex-1 text-[15px] font-medium">Routine inbox</h3>
      <button class="btn btn-sm btn-ghost" onclick={manage}>Manage routines</button>
      <button class="icon-btn" aria-label="Close" onclick={close}><X size={14} /></button>
    </header>
    <nav class="min-h-0 flex-1 overflow-y-auto" aria-label="Routine runs">
      <RoutineRuns runs={routines.runs} />
    </nav>
  </div>
</Dialog>

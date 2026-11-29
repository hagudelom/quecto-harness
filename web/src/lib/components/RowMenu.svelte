<script lang="ts">
  import DotsThree from "phosphor-svelte/lib/DotsThreeIcon";
  import PencilSimple from "phosphor-svelte/lib/PencilSimpleIcon";
  import Trash from "phosphor-svelte/lib/TrashIcon";
  import { tick } from "svelte";
  import ProjectChoices from "./ProjectChoices.svelte";
  import type { Project } from "../api/types";
  import Popover from "./Popover.svelte";

  let {
    actions,
    label = "Row options",
    disabled = false,
    onrename,
    projects = [],
    onmove,
    ondelete,
    deleteLabel = "Delete",
  }: {
    projects?: Project[];
    onmove?: (project: Project) => void;
    actions?: { label: string; icon: typeof Trash; select: () => void }[];
    label?: string;
    disabled?: boolean;
    onrename?: () => void;
    ondelete: () => void;
    deleteLabel?: string;
  } = $props();

  let open = $state(false);
  let choosing = $state(false);
  let trigger: HTMLButtonElement;
  let choices = $state<HTMLDivElement>();

  async function chooseProject() {
    choosing = true;
    await tick();
    choices?.querySelector("button")?.focus();
  }

  let items = $state<HTMLDivElement>();

  function navigate(event: KeyboardEvent) {
    if (!items) return;
    const buttons = Array.from(items.querySelectorAll("button"));
    const i = buttons.indexOf(document.activeElement as HTMLButtonElement);
    let next: number;
    switch (event.key) {
      case "Tab": close(); return;
      case "Home": next = 0; break;
      case "End": next = buttons.length - 1; break;
      case "ArrowDown": next = (i + 1) % buttons.length; break;
      case "ArrowUp": next = (i + buttons.length - 1) % buttons.length; break;
      default: return;
    }
    event.preventDefault();
    buttons[next].focus();
  }

  function close() {
    if (items?.contains(document.activeElement)) trigger.focus();
    open = false;
    choosing = false;
  }
</script>

<div class="relative">
  <button
    bind:this={trigger}
    class="row-menu"
    class:is-open={open}
    {disabled}
    aria-label={label}
    aria-haspopup="menu"
    aria-expanded={open}
    onclick={async (e) => {
      e.stopPropagation();
      if (open) close();
      else {
        open = true;
        if (actions) {
          await tick();
          items?.querySelector("button")?.focus();
        }
      }
    }}
  >
    <DotsThree weight="bold" />
  </button>

  {#if open}
    <Popover onclose={close} align="right" width={choosing ? 260 : 180}>
      {#if actions}
        <div role="menu" tabindex="-1" aria-label={label} bind:this={items} onkeydown={navigate}
          onfocusout={(e) => { if (e.relatedTarget && e.relatedTarget !== trigger && !items?.contains(e.relatedTarget as Node)) open = false; }}>
          {#each actions as action (action.label)}
            <button class="popover-item" role="menuitem" tabindex="-1" onclick={() => { close(); action.select(); }}>
              <action.icon size={15} />{action.label}
            </button>
          {/each}
          <div class="popover-sep" role="separator"></div>
          <button class="popover-item text-crit" role="menuitem" tabindex="-1" onclick={() => { close(); ondelete(); }}>
            <Trash size={15} />{deleteLabel}
          </button>
        </div>
      {:else if choosing && onmove}
        <div class="max-h-[50vh] overflow-y-auto" bind:this={choices}>
          <ProjectChoices {projects} onpick={(project) => {
            close();
            trigger.focus();
            onmove?.(project);
          }} />
        </div>
      {:else}
        {#if onrename}
          <button
            class="popover-item"
            onclick={() => {
              close();
              onrename();
            }}
          >
            <PencilSimple size={15} />
            Rename
          </button>
        {/if}
        {#if onmove && projects.length}
          <button class="popover-item" onclick={chooseProject}>Move to project…</button>
        {/if}
        <button
          class="popover-item text-crit"
          onclick={() => {
            close();
            ondelete();
          }}
        >
          <Trash size={15} />
          {deleteLabel}
        </button>
      {/if}
    </Popover>
  {/if}
</div>
